package uptime

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/sentrix/server/internal/notifications"
)

const (
	tickEvery   = 15 * time.Second
	parallelism = 8
)

var errProbeSuperseded = errors.New("monitor changed while the probe was running")

type monitorRow struct {
	ID                  string
	Name                string
	URL                 string
	TimeoutSeconds      int
	ExpectedStatus      int
	FailureThreshold    int
	CertWarnDays        int
	State               string
	ConsecutiveFailures int
	StateChangedAt      *time.Time
	CertAlerted         bool
	LastCheckedAt       *time.Time
	UpdatedAt           time.Time
}

// StartRunner probes every due monitor every 15 seconds.
func StartRunner(ctx context.Context, pool *pgxpool.Pool) {
	slog.Info("uptime monitor runner started")
	t := time.NewTicker(tickEvery)
	defer t.Stop()
	for {
		runDue(ctx, pool)
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

func runDue(ctx context.Context, pool *pgxpool.Pool) {
	rows, err := pool.Query(ctx, selectMonitors+`
		WHERE enabled = true
		  AND (last_checked_at IS NULL
		       OR last_checked_at + make_interval(secs => interval_seconds) <= NOW() + INTERVAL '2 seconds')
	`)
	if err != nil {
		slog.Error("uptime runner failed to list monitors", "error", err)
		return
	}
	due, err := pgx.CollectRows(rows, scanMonitor)
	if err != nil {
		slog.Error("uptime runner failed to read monitors", "error", err)
		return
	}

	sem := make(chan struct{}, parallelism)
	var wg sync.WaitGroup
	for _, m := range due {
		wg.Add(1)
		sem <- struct{}{}
		go func(m monitorRow) {
			defer wg.Done()
			defer func() { <-sem }()
			if _, err := runOne(ctx, pool, m, ProbePublic); err != nil && !errors.Is(err, errProbeSuperseded) {
				slog.Error("uptime runner failed to apply probe", "monitor", m.Name, "error", err)
			}
		}(m)
	}
	wg.Wait()
}

const selectMonitors = `
	SELECT id::text, name, url, timeout_seconds, expected_status, failure_threshold,
	       cert_warn_days, state, consecutive_failures, state_changed_at, cert_alerted, last_checked_at, updated_at
	FROM uptime_monitors`

func scanMonitor(row pgx.CollectableRow) (monitorRow, error) {
	var m monitorRow
	err := row.Scan(&m.ID, &m.Name, &m.URL, &m.TimeoutSeconds, &m.ExpectedStatus, &m.FailureThreshold,
		&m.CertWarnDays, &m.State, &m.ConsecutiveFailures, &m.StateChangedAt, &m.CertAlerted, &m.LastCheckedAt, &m.UpdatedAt)
	return m, err
}

func loadMonitor(ctx context.Context, pool *pgxpool.Pool, id string) (monitorRow, error) {
	rows, err := pool.Query(ctx, selectMonitors+` WHERE id = $1`, id)
	if err != nil {
		return monitorRow{}, err
	}
	return pgx.CollectExactlyOneRow(rows, scanMonitor)
}

// runOne probes a monitor, stores the result, moves its UP/DOWN state and
// sends notifications on state changes and certificate expiry.
func runOne(ctx context.Context, pool *pgxpool.Pool, m monitorRow, probe ProbeFunc) (ProbeResult, error) {
	res := probe(ctx, m.URL, time.Duration(m.TimeoutSeconds)*time.Second, m.ExpectedStatus)

	tx, err := pool.Begin(ctx)
	if err != nil {
		return res, err
	}
	defer tx.Rollback(ctx)

	prev := m.State
	failures := m.ConsecutiveFailures
	state := prev
	if res.OK {
		failures = 0
		state = "UP"
	} else {
		failures++
		if failures >= m.FailureThreshold {
			state = "DOWN"
		}
	}
	if !canTransitionMonitorState(prev, state) {
		return res, fmt.Errorf("invalid monitor state transition: %s -> %s", prev, state)
	}

	certAlerted := m.CertAlerted
	notifyCert := false
	var daysLeft float64
	if res.CertExpiry != nil {
		daysLeft = time.Until(*res.CertExpiry).Hours() / 24
		if daysLeft <= float64(m.CertWarnDays) && !certAlerted {
			certAlerted, notifyCert = true, true
		} else if daysLeft > float64(m.CertWarnDays) && certAlerted {
			certAlerted = false // renewed
		}
	}

	tag, err := tx.Exec(ctx, `
		UPDATE uptime_monitors SET
			state = $2,
			consecutive_failures = $3,
			last_checked_at = NOW(),
			last_status_code = NULLIF($4, 0),
			last_latency_ms = $5,
			last_error = NULLIF($6, ''),
			state_changed_at = CASE WHEN state <> $2 THEN NOW() ELSE state_changed_at END,
			cert_expires_at = COALESCE($7, cert_expires_at),
			cert_issuer = COALESCE(NULLIF($8, ''), cert_issuer),
			cert_alerted = $9
		WHERE id = $1
		  AND last_checked_at IS NOT DISTINCT FROM $10
		  AND updated_at = $11
	`, m.ID, state, failures, res.StatusCode, res.LatencyMs, res.Error, res.CertExpiry, res.CertIssuer, certAlerted, m.LastCheckedAt, m.UpdatedAt)
	if err != nil {
		return res, err
	}
	if tag.RowsAffected() == 0 {
		return res, errProbeSuperseded
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO uptime_results (time, monitor_id, ok, status_code, latency_ms, error)
		VALUES (NOW(), $1, $2, NULLIF($3, 0), $4, NULLIF($5, ''))
	`, m.ID, res.OK, res.StatusCode, res.LatencyMs, res.Error); err != nil {
		return res, err
	}

	base := func() map[string]any {
		return map[string]any{
			"source_type":  "uptime",
			"monitor_id":   m.ID,
			"monitor_name": m.Name,
			"url":          m.URL,
			"status_code":  res.StatusCode,
			"latency_ms":   res.LatencyMs,
		}
	}

	if state == "DOWN" && prev != "DOWN" {
		p := base()
		p["title"] = "Website down: " + m.Name
		p["message"] = fmt.Sprintf("%s is not responding correctly: %s", m.URL, res.Error)
		p["error"] = res.Error
		if _, err := notifications.QueueEvent(ctx, tx, "monitor.down", "", "CRITICAL", p); err != nil {
			return res, err
		}
	}
	if state == "UP" && prev == "DOWN" {
		p := base()
		down := ""
		if m.StateChangedAt != nil {
			down = fmt.Sprintf(" after %s down", time.Since(*m.StateChangedAt).Round(time.Second))
		}
		p["title"] = "Website back up: " + m.Name
		p["message"] = fmt.Sprintf("%s is responding again%s (HTTP %d, %d ms).", m.URL, down, res.StatusCode, res.LatencyMs)
		if _, err := notifications.QueueEvent(ctx, tx, "monitor.up", "", "INFO", p); err != nil {
			return res, err
		}
	}
	if notifyCert {
		p := base()
		days := int(math.Floor(daysLeft))
		p["title"] = fmt.Sprintf("SSL certificate expires in %d days: %s", days, m.Name)
		p["message"] = fmt.Sprintf("The TLS certificate for %s expires on %s (issuer: %s).",
			m.URL, res.CertExpiry.UTC().Format("2006-01-02"), res.CertIssuer)
		p["cert_expires_at"] = res.CertExpiry.UTC().Format(time.RFC3339)
		p["cert_days_left"] = days
		sev := "WARNING"
		if days <= 3 {
			sev = "CRITICAL"
		}
		if _, err := notifications.QueueEvent(ctx, tx, "ssl.expiring", "", sev, p); err != nil {
			return res, err
		}
	}
	return res, tx.Commit(ctx)
}
