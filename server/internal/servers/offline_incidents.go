package servers

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/sentrix/server/internal/alerts"
	"github.com/sentrix/server/internal/incidents"
	"github.com/sentrix/server/internal/notifications"
	"github.com/sentrix/server/internal/realtime"
)

const (
	incidentSourceOffline = "SERVER_OFFLINE"
	offlineSeverity       = "CRITICAL"

	// Servers silent for longer than this (a Postgres interval) are treated as
	// decommissioned, so a SentriX restart or upgrade doesn't page for long-dead
	// servers.
	offlineAlertMaxAge = "24 hours"
)

type offlineServer struct {
	ID       string
	Name     string
	LastSeen time.Time
}

// syncOfflineIncidents opens an incident (and notifies) for each server that is
// OFFLINE, and resolves it (and notifies) once the server is ONLINE again.
//
// It is level-based rather than tied to the status transition, so an outage is
// still caught after a SentriX restart or after a maintenance window ends. Each
// outage gets at most one incident: if a user resolves it by hand while the
// server is still down, it isn't reopened until the server has reported again.
// The partial unique index makes this safe with several server replicas.
func syncOfflineIncidents(ctx context.Context, pool *pgxpool.Pool) {
	openOfflineIncidents(ctx, pool)
	resolveOfflineIncidents(ctx, pool)
}

func openOfflineIncidents(ctx context.Context, pool *pgxpool.Pool) {
	rows, err := pool.Query(ctx, `
		SELECT s.id, s.name, s.last_seen_at
		FROM servers s
		WHERE s.status = 'OFFLINE'
		  AND s.last_seen_at IS NOT NULL
		  AND s.last_seen_at > NOW() - $1::interval
		  AND NOT EXISTS (
			SELECT 1 FROM incidents i
			WHERE i.server_id = s.id
			  AND i.source = $2
			  AND i.started_at >= s.last_seen_at
		  )
	`, offlineAlertMaxAge, incidentSourceOffline)
	if err != nil {
		slog.Error("offline monitor failed to list offline servers", "error", err)
		return
	}
	candidates, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (offlineServer, error) {
		var s offlineServer
		err := row.Scan(&s.ID, &s.Name, &s.LastSeen)
		return s, err
	})
	if err != nil {
		slog.Error("offline monitor failed to read offline servers", "error", err)
		return
	}

	for _, srv := range candidates {
		if alerts.IsServerSilenced(ctx, pool, srv.ID) {
			continue
		}

		if err := openOfflineIncident(ctx, pool, srv); err != nil {
			slog.Error("offline monitor failed to open incident", "server_id", srv.ID, "error", err)
		}
	}
}

func openOfflineIncident(ctx context.Context, pool *pgxpool.Pool, srv offlineServer) error {
	tx, err := pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)

	var currentID string
	err = tx.QueryRow(ctx, `
		SELECT id FROM servers
		WHERE id = $1 AND status = 'OFFLINE' AND last_seen_at = $2
		FOR UPDATE
	`, srv.ID, srv.LastSeen).Scan(&currentID)
	if err == pgx.ErrNoRows {
		return nil
	}
	if err != nil {
		return err
	}

	title := fmt.Sprintf("Server offline: %s", srv.Name)
	summary := fmt.Sprintf("No heartbeat from %s since %s.", srv.Name, srv.LastSeen.UTC().Format(time.RFC3339))
	var incidentID string
	err = tx.QueryRow(ctx, `
		INSERT INTO incidents (id, server_id, title, severity, status, started_at, summary, source)
		SELECT $1, $2, $3, $4, 'OPEN', NOW(), $5, $6
		WHERE NOT EXISTS (
			SELECT 1 FROM incidents WHERE server_id = $2 AND source = $6 AND started_at >= $7
		)
		ON CONFLICT DO NOTHING
		RETURNING id
	`, uuid.New(), currentID, title, offlineSeverity, summary, incidentSourceOffline, srv.LastSeen).Scan(&incidentID)
	if err == pgx.ErrNoRows {
		return nil
	}
	if err != nil {
		return err
	}
	if err := incidents.WriteTimelineTx(ctx, tx, incidentID, nil, "OPENED",
		"Server stopped sending heartbeats. Opened automatically by the server monitor."); err != nil {
		return err
	}
	if err := notifications.QueueServerNotification(ctx, tx, notifications.ServerEventParams{
		EventType: "server.offline", ServerID: srv.ID, ServerName: srv.Name, IncidentID: incidentID,
		Severity: offlineSeverity, Title: title, Message: summary, LastSeenAt: srv.LastSeen,
	}); err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return err
	}
	realtime.PublishIncidentUpdated(incidentID, srv.ID)
	return nil
}

func resolveOfflineIncidents(ctx context.Context, pool *pgxpool.Pool) {
	if err := resolveAndNotifyOfflineIncidents(ctx, pool); err != nil {
		slog.Error("offline monitor failed to resolve incidents", "error", err)
	}
}

func resolveAndNotifyOfflineIncidents(ctx context.Context, pool *pgxpool.Pool) error {
	tx, err := pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)

	rows, err := tx.Query(ctx, `
		UPDATE incidents i
		SET status = 'RESOLVED', resolved_at = NOW(), updated_at = NOW()
		FROM servers s
		WHERE i.server_id = s.id
		  AND s.status = 'ONLINE'
		  AND s.last_seen_at >= i.started_at
		  AND i.source = $1
		  AND i.status IN ('OPEN', 'ACKNOWLEDGED', 'INVESTIGATING')
		RETURNING i.id, s.id, s.name, s.last_seen_at, i.started_at, i.severity
	`, incidentSourceOffline)
	if err != nil {
		return err
	}

	type resolved struct {
		IncidentID string
		Server     offlineServer
		StartedAt  time.Time
		Severity   string
	}
	done, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (resolved, error) {
		var r resolved
		err := row.Scan(&r.IncidentID, &r.Server.ID, &r.Server.Name, &r.Server.LastSeen, &r.StartedAt, &r.Severity)
		return r, err
	})
	if err != nil {
		return err
	}

	for _, r := range done {
		downtime := time.Since(r.StartedAt).Round(time.Second)
		message := fmt.Sprintf("%s is sending heartbeats again (incident open for %s).", r.Server.Name, downtime)

		if err := incidents.WriteTimelineTx(ctx, tx, r.IncidentID, nil, "RESOLVED",
			"Server is back online. Resolved automatically by the server monitor."); err != nil {
			return err
		}

		if err := notifications.QueueServerNotification(ctx, tx, notifications.ServerEventParams{
			EventType:  "server.online",
			ServerID:   r.Server.ID,
			ServerName: r.Server.Name,
			IncidentID: r.IncidentID,
			Severity:   r.Severity,
			Title:      fmt.Sprintf("Server back online: %s", r.Server.Name),
			Message:    message,
			LastSeenAt: r.Server.LastSeen,
		}); err != nil {
			return err
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return err
	}
	for _, r := range done {
		realtime.PublishIncidentUpdated(r.IncidentID, r.Server.ID)
	}
	return nil
}
