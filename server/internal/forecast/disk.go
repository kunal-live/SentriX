// Package forecast predicts when each server's disk fills up, from the disk
// usage history SentriX already stores, and opens an incident ahead of time.
package forecast

import (
	"context"
	"fmt"
	"log/slog"
	"math"
	"net/http"
	"sort"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/sentrix/server/internal/alerts"
	"github.com/sentrix/server/internal/api"
	"github.com/sentrix/server/internal/incidents"
	"github.com/sentrix/server/internal/notifications"
	"github.com/sentrix/server/internal/realtime"
)

const (
	incidentSource = "DISK_FORECAST"
	severity       = "WARNING"

	// Open an incident when the disk is predicted to be full within this many
	// days; resolve it once the prediction moves past resolveDays (the gap
	// stops it flapping around the threshold).
	alertDays   = 7.0
	resolveDays = 10.0

	historyWindow = "7 days"
	// Need at least this much history (and this many hourly points) before
	// trusting a trend; otherwise a single burst of writes looks like a crisis.
	minSpanHours = 24.0
	minPoints    = 12
	checkEvery   = 30 * time.Minute
)

// DiskForecast is one server's disk trend.
type DiskForecast struct {
	ServerID      string     `json:"server_id"`
	ServerName    string     `json:"server_name"`
	MountPoint    string     `json:"mount_point"`
	CurrentPct    float64    `json:"current_pct"`
	GrowthPerDay  float64    `json:"growth_pct_per_day"` // percentage points per day
	DaysUntilFull *float64   `json:"days_until_full"`    // nil = not filling up / not enough data
	FullAt        *time.Time `json:"full_at"`
	Status        string     `json:"status"` // CRITICAL / WARNING / OK / STABLE / LEARNING
	HistoryHours  float64    `json:"history_hours"`
	Points        int        `json:"points"`
}

type point struct {
	t time.Time
	v float64
}

// Compute returns a forecast for every server that has reported disk usage
// in the last 7 days, most urgent first.
func Compute(ctx context.Context, pool *pgxpool.Pool) ([]DiskForecast, error) {
	rows, err := pool.Query(ctx, `
		SELECT d.server_id::text,
		       COALESCE(s.name, s.hostname, d.server_id::text),
		       COALESCE(d.mount_point, '/'),
		       time_bucket('1 hour', d.time) AS bucket,
		       avg(d.value)
		FROM metric_disk d
		JOIN servers s ON s.id = d.server_id
		WHERE d.time > NOW() - $1::interval
		GROUP BY 1, 2, 3, 4
		ORDER BY 1, 3, 4
	`, historyWindow)
	if err != nil {
		return nil, err
	}

	type key struct{ server, name, mount string }
	series := map[key][]point{}
	var order []key
	for rows.Next() {
		var k key
		var p point
		if err := rows.Scan(&k.server, &k.name, &k.mount, &p.t, &p.v); err != nil {
			rows.Close()
			return nil, err
		}
		if _, ok := series[k]; !ok {
			order = append(order, k)
		}
		series[k] = append(series[k], p)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}

	out := make([]DiskForecast, 0, len(order))
	for _, k := range order {
		f := Fit(series[k], time.Now())
		f.ServerID, f.ServerName, f.MountPoint = k.server, k.name, k.mount
		out = append(out, f)
	}

	sort.SliceStable(out, func(i, j int) bool {
		a, b := out[i].DaysUntilFull, out[j].DaysUntilFull
		switch {
		case a != nil && b != nil:
			return *a < *b
		case a != nil:
			return true
		case b != nil:
			return false
		}
		return out[i].CurrentPct > out[j].CurrentPct
	})
	return out, nil
}

// Fit runs a least-squares line through hourly usage points and projects when
// it crosses 100%.
func Fit(points []point, now time.Time) DiskForecast {
	f := DiskForecast{Points: len(points), Status: "LEARNING"}
	if len(points) == 0 {
		return f
	}
	f.CurrentPct = round1(points[len(points)-1].v)
	f.HistoryHours = round1(points[len(points)-1].t.Sub(points[0].t).Hours())
	if len(points) < minPoints || f.HistoryHours < minSpanHours {
		return f
	}

	t0 := points[0].t
	var sx, sy, sxx, sxy float64
	n := float64(len(points))
	for _, p := range points {
		x := p.t.Sub(t0).Hours()
		sx += x
		sy += p.v
		sxx += x * x
		sxy += x * p.v
	}
	den := n*sxx - sx*sx
	if den == 0 {
		return f
	}
	slopePerHour := (n*sxy - sx*sy) / den
	f.GrowthPerDay = round2(slopePerHour * 24)

	// Less than ~0.05 points/day is noise (a year+ to grow 20%).
	if slopePerHour*24 < 0.05 {
		f.Status = "STABLE"
		return f
	}

	days := (100 - f.CurrentPct) / (slopePerHour * 24)
	if days < 0 {
		days = 0
	}
	days = round1(days)
	full := now.Add(time.Duration(days * 24 * float64(time.Hour)))
	f.DaysUntilFull = &days
	f.FullAt = &full

	switch {
	case days <= 3:
		f.Status = "CRITICAL"
	case days <= alertDays:
		f.Status = "WARNING"
	default:
		f.Status = "OK"
	}
	return f
}

func round1(v float64) float64 { return math.Round(v*10) / 10 }
func round2(v float64) float64 { return math.Round(v*100) / 100 }

// GET /api/v1/forecast/disk
func HandleDiskForecast(pool *pgxpool.Pool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		list, err := Compute(r.Context(), pool)
		if err != nil {
			slog.Error("disk forecast failed", "error", err)
			api.RespondError(w, r, http.StatusInternalServerError, "FORECAST_FAILED", "could not compute disk forecast")
			return
		}
		api.RespondJSON(w, http.StatusOK, map[string]any{
			"forecasts":    list,
			"alert_days":   alertDays,
			"generated_at": time.Now().UTC(),
		})
	}
}

// StartMonitor re-evaluates forecasts every 30 minutes and opens / resolves
// "Disk full soon" incidents.
func StartMonitor(ctx context.Context, pool *pgxpool.Pool) {
	slog.Info("disk forecast monitor started", "alert_days", alertDays)
	t := time.NewTicker(checkEvery)
	defer t.Stop()
	// First pass shortly after startup, once some telemetry has arrived.
	first := time.After(2 * time.Minute)
	for {
		select {
		case <-ctx.Done():
			return
		case <-first:
			sync(ctx, pool)
		case <-t.C:
			sync(ctx, pool)
		}
	}
}

// RunOnce evaluates all forecasts once and opens / resolves incidents.
func RunOnce(ctx context.Context, pool *pgxpool.Pool) { sync(ctx, pool) }

func sync(ctx context.Context, pool *pgxpool.Pool) {
	list, err := Compute(ctx, pool)
	if err != nil {
		slog.Error("disk forecast monitor failed", "error", err)
		return
	}
	for _, f := range list {
		key := f.ServerID + ":" + f.MountPoint
		soon := f.DaysUntilFull != nil && *f.DaysUntilFull <= alertDays
		safe := f.Status == "STABLE" || (f.DaysUntilFull != nil && *f.DaysUntilFull > resolveDays)
		switch {
		case soon:
			openIncident(ctx, pool, f, key)
		case safe:
			resolveIncident(ctx, pool, f, key)
		}
	}
}

func openIncident(ctx context.Context, pool *pgxpool.Pool, f DiskForecast, key string) {
	if alerts.IsServerSilenced(ctx, pool, f.ServerID) {
		return
	}
	title := fmt.Sprintf("Disk full soon: %s (%s)", f.ServerName, f.MountPoint)
	summary := fmt.Sprintf("%s on %s is %.1f%% used and growing %.2f points/day; predicted full in %.1f days (around %s).",
		f.MountPoint, f.ServerName, f.CurrentPct, f.GrowthPerDay, *f.DaysUntilFull, f.FullAt.UTC().Format("2006-01-02"))

	tx, err := pool.Begin(ctx)
	if err != nil {
		slog.Error("disk forecast could not start incident transaction", "error", err)
		return
	}
	defer tx.Rollback(ctx)

	var incidentID string
	err = tx.QueryRow(ctx, `
		INSERT INTO incidents (id, server_id, title, severity, status, started_at, summary, source, source_key)
		VALUES ($1, $2, $3, $4, 'OPEN', NOW(), $5, $6, $7)
		ON CONFLICT DO NOTHING
		RETURNING id
	`, uuid.New(), f.ServerID, title, severity, summary, incidentSource, key).Scan(&incidentID)
	if err == pgx.ErrNoRows {
		return // already open
	}
	if err != nil {
		slog.Error("disk forecast failed to open incident", "server_id", f.ServerID, "error", err)
		return
	}

	if err := incidents.WriteTimelineTx(ctx, tx, incidentID, nil, "OPENED",
		"Opened automatically by the disk forecast: "+summary); err != nil {
		slog.Error("disk forecast failed to record timeline", "error", err)
		return
	}

	if _, err := notifications.QueueEvent(ctx, tx, "disk.forecast", f.ServerID, severity, map[string]any{
		"source_type":        "forecast",
		"server_id":          f.ServerID,
		"server_name":        f.ServerName,
		"incident_id":        incidentID,
		"mount_point":        f.MountPoint,
		"title":              title,
		"message":            summary,
		"current_pct":        f.CurrentPct,
		"growth_pct_per_day": f.GrowthPerDay,
		"days_until_full":    *f.DaysUntilFull,
		"full_at":            f.FullAt.UTC().Format(time.RFC3339),
	}); err != nil {
		slog.Error("disk forecast failed to queue notification", "error", err)
		return
	}
	if err := tx.Commit(ctx); err != nil {
		slog.Error("disk forecast incident commit failed", "error", err)
		return
	}
	realtime.PublishIncidentUpdated(incidentID, f.ServerID)
}

func resolveIncident(ctx context.Context, pool *pgxpool.Pool, f DiskForecast, key string) {
	tx, err := pool.Begin(ctx)
	if err != nil {
		slog.Error("disk forecast could not start recovery transaction", "error", err)
		return
	}
	defer tx.Rollback(ctx)

	rows, err := tx.Query(ctx, `
		UPDATE incidents
		SET status = 'RESOLVED', resolved_at = NOW(), updated_at = NOW()
		WHERE source = $1 AND source_key = $2
		  AND status IN ('OPEN', 'ACKNOWLEDGED', 'INVESTIGATING')
		RETURNING id
	`, incidentSource, key)
	if err != nil {
		slog.Error("disk forecast failed to resolve incident", "server_id", f.ServerID, "error", err)
		return
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return
	}
	for _, id := range ids {
		msg := fmt.Sprintf("Disk trend on %s (%s) is no longer heading for full within %.0f days (now %.1f%% used, %.2f points/day).",
			f.ServerName, f.MountPoint, resolveDays, f.CurrentPct, f.GrowthPerDay)
		if err := incidents.WriteTimelineTx(ctx, tx, id, nil, "RESOLVED", msg); err != nil {
			slog.Error("disk forecast failed to record timeline", "error", err)
			return
		}
		if _, err := notifications.QueueEvent(ctx, tx, "disk.forecast.resolved", f.ServerID, "INFO", map[string]any{
			"source_type": "forecast",
			"server_id":   f.ServerID,
			"server_name": f.ServerName,
			"incident_id": id,
			"mount_point": f.MountPoint,
			"title":       fmt.Sprintf("Disk trend OK: %s (%s)", f.ServerName, f.MountPoint),
			"message":     msg,
		}); err != nil {
			slog.Error("disk forecast failed to queue recovery notification", "error", err)
			return
		}
	}
	if err := tx.Commit(ctx); err != nil {
		slog.Error("disk forecast recovery commit failed", "error", err)
		return
	}
	for _, id := range ids {
		realtime.PublishIncidentUpdated(id, f.ServerID)
	}
}
