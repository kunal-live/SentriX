// Package reports builds the weekly health digest: uptime per server,
// incidents, the busiest CPU/memory/disk, website uptime and disk forecasts.
package reports

import (
	"context"
	"fmt"
	"log/slog"
	"math"
	"net/http"
	"os"
	"sort"
	"strings"
	"time"
	_ "time/tzdata" // so SENTRIX_DIGEST_TZ works even without system zoneinfo

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/sentrix/server/internal/api"
	"github.com/sentrix/server/internal/forecast"
	"github.com/sentrix/server/internal/notifications"
)

type ServerSummary struct {
	ServerID      string   `json:"server_id"`
	Name          string   `json:"name"`
	Status        string   `json:"status"`
	UptimePct     *float64 `json:"uptime_pct"`
	Incidents     int      `json:"incidents"`
	CPUAvg        *float64 `json:"cpu_avg"`
	CPUPeak       *float64 `json:"cpu_peak"`
	MemoryAvg     *float64 `json:"memory_avg"`
	MemoryPeak    *float64 `json:"memory_peak"`
	DiskLatest    *float64 `json:"disk_latest"`
	DiskPeak      *float64 `json:"disk_peak"`
	DaysUntilFull *float64 `json:"days_until_full"`
}

type MonitorSummary struct {
	Name         string   `json:"name"`
	URL          string   `json:"url"`
	State        string   `json:"state"`
	UptimePct    *float64 `json:"uptime_pct"`
	AvgLatencyMs *float64 `json:"avg_latency_ms"`
	CertDaysLeft *int     `json:"cert_days_left"`
}

type Busiest struct {
	Name  string  `json:"name"`
	Value float64 `json:"value"`
}

type WeeklyReport struct {
	PeriodStart    time.Time        `json:"period_start"`
	PeriodEnd      time.Time        `json:"period_end"`
	FleetUptimePct *float64         `json:"fleet_uptime_pct"`
	IncidentsTotal int              `json:"incidents_total"`
	IncidentsBySev map[string]int   `json:"incidents_by_severity"`
	IncidentsOpen  int              `json:"incidents_open"`
	BusiestCPU     *Busiest         `json:"busiest_cpu"`
	BusiestMemory  *Busiest         `json:"busiest_memory"`
	BusiestDisk    *Busiest         `json:"busiest_disk"`
	Servers        []ServerSummary  `json:"servers"`
	Monitors       []MonitorSummary `json:"monitors"`
	Text           string           `json:"text"`
}

// Build collects the digest for [start, end).
func Build(ctx context.Context, pool *pgxpool.Pool, start, end time.Time) (*WeeklyReport, error) {
	rep := &WeeklyReport{PeriodStart: start, PeriodEnd: end, IncidentsBySev: map[string]int{}}

	// Per-server uptime: share of 5-minute buckets (since the server was
	// registered) in which it sent at least one CPU sample.
	rows, err := pool.Query(ctx, `
		WITH win AS (
			SELECT s.id, COALESCE(s.name, s.hostname, s.id::text) AS name, COALESCE(s.status, 'OFFLINE') AS status,
			       GREATEST($1::timestamptz, COALESCE(s.registered_at, $1::timestamptz)) AS ws,
			       LEAST($2::timestamptz, NOW()) AS we
			FROM servers s
		)
		SELECT w.id::text, w.name, w.status,
		       CASE WHEN w.we > w.ws THEN
		         LEAST(100.0, 100.0 * (
		           SELECT count(DISTINCT time_bucket('5 minutes', c.time))
		           FROM metric_cpu c WHERE c.server_id = w.id AND c.time >= w.ws AND c.time < w.we
		         ) / GREATEST(1, ceil(extract(epoch FROM (w.we - w.ws)) / 300.0)))
		       END::float8,
		       (SELECT count(*) FROM incidents i WHERE i.server_id = w.id AND i.started_at >= $1 AND i.started_at < $2)::int,
		       (SELECT avg(value) FROM metric_cpu WHERE server_id = w.id AND time >= $1 AND time < $2)::float8,
		       (SELECT max(v) FROM (SELECT avg(value) v FROM metric_cpu WHERE server_id = w.id AND time >= $1 AND time < $2 GROUP BY time_bucket('1 hour', time)) x)::float8,
		       (SELECT avg(value) FROM metric_memory WHERE server_id = w.id AND time >= $1 AND time < $2)::float8,
		       (SELECT max(v) FROM (SELECT avg(value) v FROM metric_memory WHERE server_id = w.id AND time >= $1 AND time < $2 GROUP BY time_bucket('1 hour', time)) x)::float8,
		       (SELECT value FROM metric_disk WHERE server_id = w.id AND time < $2 ORDER BY time DESC LIMIT 1)::float8,
		       (SELECT max(value) FROM metric_disk WHERE server_id = w.id AND time >= $1 AND time < $2)::float8
		FROM win w
		ORDER BY w.name
	`, start, end)
	if err != nil {
		return nil, fmt.Errorf("server summary: %w", err)
	}
	rep.Servers, err = pgx.CollectRows(rows, func(row pgx.CollectableRow) (ServerSummary, error) {
		var s ServerSummary
		err := row.Scan(&s.ServerID, &s.Name, &s.Status, &s.UptimePct, &s.Incidents, &s.CPUAvg, &s.CPUPeak,
			&s.MemoryAvg, &s.MemoryPeak, &s.DiskLatest, &s.DiskPeak)
		return s, err
	})
	if err != nil {
		return nil, fmt.Errorf("server summary: %w", err)
	}

	// Incidents by severity and still open.
	rows, err = pool.Query(ctx, `
		SELECT upper(severity), count(*)::int FROM incidents
		WHERE started_at >= $1 AND started_at < $2 GROUP BY 1
	`, start, end)
	if err != nil {
		return nil, fmt.Errorf("incidents: %w", err)
	}
	type sevCount struct {
		sev string
		n   int
	}
	sevs, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (sevCount, error) {
		var c sevCount
		return c, row.Scan(&c.sev, &c.n)
	})
	if err != nil {
		return nil, fmt.Errorf("incidents: %w", err)
	}
	for _, c := range sevs {
		rep.IncidentsBySev[c.sev] = c.n
		rep.IncidentsTotal += c.n
	}
	_ = pool.QueryRow(ctx, `SELECT count(*)::int FROM incidents WHERE status IN ('OPEN','ACKNOWLEDGED','INVESTIGATING')`).Scan(&rep.IncidentsOpen)

	// Website monitors.
	rows, err = pool.Query(ctx, `
		SELECT m.name, m.url, m.state,
		       (SELECT round(100.0 * avg(CASE WHEN ok THEN 1 ELSE 0 END), 2) FROM uptime_results r
		        WHERE r.monitor_id = m.id AND r.time >= $1 AND r.time < $2)::float8,
		       (SELECT round(avg(latency_ms)) FROM uptime_results r
		        WHERE r.monitor_id = m.id AND r.ok AND r.time >= $1 AND r.time < $2)::float8,
		       m.cert_expires_at
		FROM uptime_monitors m WHERE m.enabled ORDER BY m.name
	`, start, end)
	if err != nil {
		return nil, fmt.Errorf("monitors: %w", err)
	}
	rep.Monitors, err = pgx.CollectRows(rows, func(row pgx.CollectableRow) (MonitorSummary, error) {
		var m MonitorSummary
		var exp *time.Time
		if err := row.Scan(&m.Name, &m.URL, &m.State, &m.UptimePct, &m.AvgLatencyMs, &exp); err != nil {
			return m, err
		}
		if exp != nil {
			d := int(time.Until(*exp).Hours() / 24)
			m.CertDaysLeft = &d
		}
		return m, nil
	})
	if err != nil {
		return nil, fmt.Errorf("monitors: %w", err)
	}

	// Disk forecasts.
	if fc, err := forecast.Compute(ctx, pool); err == nil {
		byServer := map[string]*float64{}
		for _, f := range fc {
			if f.DaysUntilFull != nil {
				if cur, ok := byServer[f.ServerID]; !ok || *f.DaysUntilFull < *cur {
					d := *f.DaysUntilFull
					byServer[f.ServerID] = &d
				}
			}
		}
		for i := range rep.Servers {
			rep.Servers[i].DaysUntilFull = byServer[rep.Servers[i].ServerID]
		}
	}

	// Fleet uptime and busiest servers.
	var upSum float64
	var upN int
	for _, s := range rep.Servers {
		if s.UptimePct != nil {
			upSum += *s.UptimePct
			upN++
		}
		rep.BusiestCPU = pickMax(rep.BusiestCPU, s.Name, s.CPUPeak)
		rep.BusiestMemory = pickMax(rep.BusiestMemory, s.Name, s.MemoryPeak)
		rep.BusiestDisk = pickMax(rep.BusiestDisk, s.Name, s.DiskLatest)
	}
	if upN > 0 {
		v := round(upSum/float64(upN), 2)
		rep.FleetUptimePct = &v
	}
	for i := range rep.Servers {
		s := &rep.Servers[i]
		for _, p := range []**float64{&s.UptimePct, &s.CPUAvg, &s.CPUPeak, &s.MemoryAvg, &s.MemoryPeak, &s.DiskLatest, &s.DiskPeak} {
			if *p != nil {
				v := round(**p, 1)
				*p = &v
			}
		}
	}
	sort.SliceStable(rep.Servers, func(i, j int) bool {
		return val(rep.Servers[i].UptimePct, 101) < val(rep.Servers[j].UptimePct, 101)
	})

	rep.Text = renderText(rep)
	return rep, nil
}

func pickMax(cur *Busiest, name string, v *float64) *Busiest {
	if v == nil {
		return cur
	}
	if cur == nil || *v > cur.Value {
		return &Busiest{Name: name, Value: round(*v, 1)}
	}
	return cur
}

func val(p *float64, d float64) float64 {
	if p == nil {
		return d
	}
	return *p
}

func round(v float64, places int) float64 {
	m := math.Pow(10, float64(places))
	return math.Round(v*m) / m
}

func pct(p *float64) string {
	if p == nil {
		return "n/a"
	}
	return fmt.Sprintf("%.1f%%", *p)
}

// renderText is a plain-text version for chat/email channels.
func renderText(r *WeeklyReport) string {
	var b strings.Builder
	fmt.Fprintf(&b, "SentriX weekly health digest: %s to %s\n\n",
		r.PeriodStart.Format("Mon 2 Jan"), r.PeriodEnd.Add(-time.Second).Format("Mon 2 Jan 2006"))
	fmt.Fprintf(&b, "Fleet uptime: %s across %d servers\n", pct(r.FleetUptimePct), len(r.Servers))
	fmt.Fprintf(&b, "Incidents: %d opened", r.IncidentsTotal)
	if len(r.IncidentsBySev) > 0 {
		var parts []string
		for _, sev := range []string{"CRITICAL", "WARNING", "INFO"} {
			if n := r.IncidentsBySev[sev]; n > 0 {
				parts = append(parts, fmt.Sprintf("%d %s", n, strings.ToLower(sev)))
			}
		}
		if len(parts) > 0 {
			fmt.Fprintf(&b, " (%s)", strings.Join(parts, ", "))
		}
	}
	fmt.Fprintf(&b, ", %d still open\n", r.IncidentsOpen)
	if r.BusiestCPU != nil {
		fmt.Fprintf(&b, "Busiest CPU: %s (peak hourly avg %.1f%%)\n", r.BusiestCPU.Name, r.BusiestCPU.Value)
	}
	if r.BusiestMemory != nil {
		fmt.Fprintf(&b, "Busiest memory: %s (peak hourly avg %.1f%%)\n", r.BusiestMemory.Name, r.BusiestMemory.Value)
	}
	if r.BusiestDisk != nil {
		fmt.Fprintf(&b, "Fullest disk: %s (%.1f%% used)\n", r.BusiestDisk.Name, r.BusiestDisk.Value)
	}

	b.WriteString("\nServers:\n")
	for _, s := range r.Servers {
		fmt.Fprintf(&b, "- %s: uptime %s, %d incidents, CPU avg %s, mem avg %s, disk %s",
			s.Name, pct(s.UptimePct), s.Incidents, pct(s.CPUAvg), pct(s.MemoryAvg), pct(s.DiskLatest))
		if s.DaysUntilFull != nil && *s.DaysUntilFull <= 30 {
			fmt.Fprintf(&b, " (disk full in ~%.0f days!)", *s.DaysUntilFull)
		}
		b.WriteString("\n")
	}
	if len(r.Monitors) > 0 {
		b.WriteString("\nWebsites:\n")
		for _, m := range r.Monitors {
			fmt.Fprintf(&b, "- %s: uptime %s", m.Name, pct(m.UptimePct))
			if m.AvgLatencyMs != nil {
				fmt.Fprintf(&b, ", avg %.0f ms", *m.AvgLatencyMs)
			}
			if m.CertDaysLeft != nil {
				fmt.Fprintf(&b, ", certificate %d days left", *m.CertDaysLeft)
			}
			b.WriteString("\n")
		}
	}
	return b.String()
}

func digestPayload(rep *WeeklyReport) map[string]any {
	return map[string]any{
		"source_type":  "digest",
		"title":        "SentriX weekly health digest",
		"message":      rep.Text,
		"period_start": rep.PeriodStart.UTC().Format(time.RFC3339),
		"period_end":   rep.PeriodEnd.UTC().Format(time.RFC3339),
		"report":       rep,
	}
}

// GET /api/v1/reports/weekly — the last 7 days, for preview.
func HandleWeeklyReport(pool *pgxpool.Pool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		end := time.Now()
		rep, err := Build(r.Context(), pool, end.Add(-7*24*time.Hour), end)
		if err != nil {
			slog.Error("weekly report failed", "error", err)
			api.RespondError(w, r, http.StatusInternalServerError, "REPORT_FAILED", "could not build the weekly report")
			return
		}
		api.RespondJSON(w, http.StatusOK, rep)
	}
}

// POST /api/v1/reports/weekly/send — send the last 7 days to all channels now.
func HandleSendWeeklyReport(pool *pgxpool.Pool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var channels int
		_ = pool.QueryRow(r.Context(), `SELECT count(*)::int FROM notification_channels WHERE enabled`).Scan(&channels)
		if channels == 0 {
			api.RespondError(w, r, http.StatusBadRequest, "NO_CHANNELS", "add an enabled notification channel first")
			return
		}
		end := time.Now()
		rep, err := Build(r.Context(), pool, end.Add(-7*24*time.Hour), end)
		if err != nil {
			slog.Error("weekly report failed", "error", err)
			api.RespondError(w, r, http.StatusInternalServerError, "REPORT_FAILED", "could not build the weekly report")
			return
		}
		if _, err := notifications.QueueEvent(r.Context(), pool, "digest.weekly", "", "INFO", digestPayload(rep)); err != nil {
			http.Error(w, "failed to queue weekly digest", http.StatusInternalServerError)
			return
		}
		api.RespondJSON(w, http.StatusOK, map[string]any{"status": "queued", "channels": channels})
	}
}

// StartScheduler sends the digest for the previous Monday–Sunday every Monday
// at 09:00 in SENTRIX_DIGEST_TZ (default: the server's time zone). Set
// SENTRIX_DIGEST=off to disable it.
func StartScheduler(ctx context.Context, pool *pgxpool.Pool) {
	if strings.EqualFold(os.Getenv("SENTRIX_DIGEST"), "off") {
		slog.Info("weekly digest disabled (SENTRIX_DIGEST=off)")
		return
	}
	loc := time.Local
	if tz := os.Getenv("SENTRIX_DIGEST_TZ"); tz != "" {
		if l, err := time.LoadLocation(tz); err == nil {
			loc = l
		} else {
			slog.Warn("invalid SENTRIX_DIGEST_TZ, using server time zone", "tz", tz, "error", err)
		}
	}
	slog.Info("weekly digest scheduler started", "when", "Monday 09:00", "tz", loc.String())

	t := time.NewTicker(10 * time.Minute)
	defer t.Stop()
	for {
		maybeSend(ctx, pool, loc)
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// LastWeek returns the most recent complete Monday 00:00 → Monday 00:00 week.
func LastWeek(now time.Time, loc *time.Location) (time.Time, time.Time) {
	n := now.In(loc)
	daysSinceMonday := (int(n.Weekday()) + 6) % 7
	thisMonday := time.Date(n.Year(), n.Month(), n.Day()-daysSinceMonday, 0, 0, 0, 0, loc)
	return thisMonday.AddDate(0, 0, -7), thisMonday
}

func maybeSend(ctx context.Context, pool *pgxpool.Pool, loc *time.Location) {
	now := time.Now().In(loc)
	start, end := LastWeek(now, loc)
	// Only from Monday 09:00 until the end of Monday, so a server that was
	// down on Monday doesn't send a stale digest on Wednesday.
	if now.Weekday() != time.Monday || now.Hour() < 9 {
		return
	}

	var channels int
	_ = pool.QueryRow(ctx, `SELECT count(*)::int FROM notification_channels WHERE enabled`).Scan(&channels)
	if channels == 0 {
		return
	}

	var queued bool
	if err := pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM digest_runs WHERE period_start = $1)`, start.Format("2006-01-02")).Scan(&queued); err != nil || queued {
		return
	}
	rep, err := Build(ctx, pool, start, end)
	if err != nil {
		slog.Error("weekly digest failed", "error", err)
		return
	}
	tx, err := pool.Begin(ctx)
	if err != nil {
		slog.Error("weekly digest transaction failed", "error", err)
		return
	}
	defer tx.Rollback(ctx)
	tag, err := tx.Exec(ctx, `INSERT INTO digest_runs (period_start) VALUES ($1) ON CONFLICT DO NOTHING`, start.Format("2006-01-02"))
	if err != nil || tag.RowsAffected() == 0 {
		return
	}
	count, err := notifications.QueueEvent(ctx, tx, "digest.weekly", "", "INFO", digestPayload(rep))
	if err != nil {
		slog.Error("weekly digest enqueue failed", "error", err)
		return
	}
	if count == 0 {
		return
	}
	if err := tx.Commit(ctx); err != nil {
		slog.Error("weekly digest commit failed", "error", err)
		return
	}
	slog.Info("weekly digest queued", "period_start", start.Format("2006-01-02"))
}
