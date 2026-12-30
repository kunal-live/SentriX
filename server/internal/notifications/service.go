package notifications

import (
	"context"
	"encoding/json"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

type AlertEventParams struct {
	EventType    string
	RuleID       string
	ServerID     string
	Severity     string
	Title        string
	Message      string
	CurrentValue float64
	Threshold    float64
}

// EnqueueAlertNotification queues an alert-rule event (alert.firing /
// alert.resolved) for every enabled notification channel.
func EnqueueAlertNotification(
	ctx context.Context,
	pool *pgxpool.Pool,
	params AlertEventParams,
) {
	payload := map[string]any{
		"event_type":    params.EventType,
		"source_type":   "alert",
		"rule_id":       params.RuleID,
		"server_id":     params.ServerID,
		"server_name":   serverName(ctx, pool, params.ServerID),
		"severity":      params.Severity,
		"title":         params.Title,
		"message":       params.Message,
		"current_value": params.CurrentValue,
		"threshold":     params.Threshold,
		"timestamp":     time.Now().UTC().Format(time.RFC3339),
	}

	ruleID := params.RuleID
	enqueue(ctx, pool, params.EventType, &ruleID, params.ServerID, params.Severity, payload)
}

type ServerEventParams struct {
	EventType  string // server.offline / server.online
	ServerID   string
	ServerName string
	IncidentID string
	Severity   string
	Title      string
	Message    string
	LastSeenAt time.Time
}

// QueueServerNotification queues a heartbeat event in the caller's transaction.
func QueueServerNotification(
	ctx context.Context,
	db jobWriter,
	params ServerEventParams,
) error {
	payload := map[string]any{
		"event_type":   params.EventType,
		"source_type":  "server",
		"server_id":    params.ServerID,
		"server_name":  params.ServerName,
		"incident_id":  params.IncidentID,
		"severity":     params.Severity,
		"title":        params.Title,
		"message":      params.Message,
		"last_seen_at": params.LastSeenAt.UTC().Format(time.RFC3339),
		"timestamp":    time.Now().UTC().Format(time.RFC3339),
	}

	_, err := insertJobs(ctx, db, params.EventType, nil, params.ServerID, params.Severity, payload)
	return err
}

// EnqueueEvent queues any other event (disk forecast, website monitor, weekly
// digest) for every enabled channel. serverID may be empty. event_type,
// severity and timestamp are added to the payload.
func EnqueueEvent(
	ctx context.Context,
	pool *pgxpool.Pool,
	eventType string,
	serverID string,
	severity string,
	payload map[string]any,
) {
	if _, err := QueueEvent(ctx, pool, eventType, serverID, severity, payload); err != nil {
		slog.Error("failed to enqueue notification", "event_type", eventType, "error", err)
	}
}

type jobWriter interface {
	Exec(context.Context, string, ...any) (pgconn.CommandTag, error)
}

// QueueEvent can join the transaction that changes the source state.
func QueueEvent(
	ctx context.Context, db jobWriter, eventType, serverID, severity string, payload map[string]any,
) (int64, error) {
	payload["event_type"] = eventType
	payload["severity"] = severity
	if _, ok := payload["timestamp"]; !ok {
		payload["timestamp"] = time.Now().UTC().Format(time.RFC3339)
	}
	return insertJobs(ctx, db, eventType, nil, serverID, severity, payload)
}

func serverName(ctx context.Context, pool *pgxpool.Pool, serverID string) string {
	var name string
	if err := pool.QueryRow(ctx, `SELECT name FROM servers WHERE id = $1`, serverID).Scan(&name); err != nil {
		return serverID
	}
	return name
}

func enqueue(
	ctx context.Context,
	pool *pgxpool.Pool,
	eventType string,
	ruleID *string,
	serverID string,
	severity string,
	payload map[string]any,
) {
	count, err := insertJobs(ctx, pool, eventType, ruleID, serverID, severity, payload)
	if err != nil {
		slog.Error("failed to enqueue notification jobs", "event_type", eventType, "error", err)
		return
	}
	if count > 0 {
		slog.Info("notification jobs enqueued", "event_type", eventType, "server_id", serverID, "channels", count)
	}
}

func insertJobs(ctx context.Context, db jobWriter, eventType string, ruleID *string, serverID, severity string, payload map[string]any) (int64, error) {
	payloadJSON, err := json.Marshal(payload)
	if err != nil {
		return 0, err
	}

	// Events that aren't about one server (website monitors, the weekly
	// digest) are stored with a NULL server_id.
	var serverRef any
	if serverID != "" {
		serverRef = serverID
	}

	tag, err := db.Exec(ctx, `
		INSERT INTO notification_jobs (channel_id, event_type, alert_rule_id, server_id, severity, payload)
		SELECT id, $1, $2, $3, $4, $5 FROM notification_channels WHERE enabled
	`, eventType, ruleID, serverRef, severity, payloadJSON)
	return tag.RowsAffected(), err
}
