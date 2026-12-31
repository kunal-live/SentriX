package uptime

import (
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/sentrix/server/internal/api"
	"github.com/sentrix/server/internal/auth"
)

type recentResult struct {
	Time      time.Time `json:"time"`
	OK        bool      `json:"ok"`
	LatencyMs *int      `json:"latency_ms"`
}

type monitorView struct {
	ID               string         `json:"id"`
	Name             string         `json:"name"`
	URL              string         `json:"url"`
	IntervalSeconds  int            `json:"interval_seconds"`
	TimeoutSeconds   int            `json:"timeout_seconds"`
	ExpectedStatus   int            `json:"expected_status"`
	FailureThreshold int            `json:"failure_threshold"`
	CertWarnDays     int            `json:"cert_warn_days"`
	Enabled          bool           `json:"enabled"`
	State            string         `json:"state"`
	LastCheckedAt    *time.Time     `json:"last_checked_at"`
	LastStatusCode   *int           `json:"last_status_code"`
	LastLatencyMs    *int           `json:"last_latency_ms"`
	LastError        *string        `json:"last_error"`
	StateChangedAt   *time.Time     `json:"state_changed_at"`
	CertExpiresAt    *time.Time     `json:"cert_expires_at"`
	CertIssuer       *string        `json:"cert_issuer"`
	CertDaysLeft     *int           `json:"cert_days_left"`
	Uptime24h        *float64       `json:"uptime_24h"`
	Uptime7d         *float64       `json:"uptime_7d"`
	AvgLatency24h    *float64       `json:"avg_latency_24h"`
	Recent           []recentResult `json:"recent"`
}

// GET /api/v1/uptime/monitors
func HandleListMonitors(pool *pgxpool.Pool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		rows, err := pool.Query(ctx, `
			SELECT m.id::text, m.name, m.url, m.interval_seconds, m.timeout_seconds, m.expected_status,
			       m.failure_threshold, m.cert_warn_days, m.enabled, m.state, m.last_checked_at,
			       m.last_status_code, m.last_latency_ms, m.last_error, m.state_changed_at,
			       m.cert_expires_at, m.cert_issuer,
			       st.up24, st.up7, st.lat24
			FROM uptime_monitors m
			LEFT JOIN LATERAL (
				SELECT
					round(100.0 * avg(CASE WHEN ok THEN 1 ELSE 0 END) FILTER (WHERE time > NOW() - INTERVAL '24 hours'), 2)::float8 AS up24,
					round(100.0 * avg(CASE WHEN ok THEN 1 ELSE 0 END), 2)::float8 AS up7,
					round(avg(latency_ms) FILTER (WHERE ok AND time > NOW() - INTERVAL '24 hours'), 0)::float8 AS lat24
				FROM uptime_results
				WHERE monitor_id = m.id AND time > NOW() - INTERVAL '7 days'
			) st ON true
			ORDER BY m.created_at ASC
		`)
		if err != nil {
			api.RespondError(w, r, http.StatusInternalServerError, "DB_ERROR", "failed to list monitors")
			return
		}
		list, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (monitorView, error) {
			var v monitorView
			err := row.Scan(&v.ID, &v.Name, &v.URL, &v.IntervalSeconds, &v.TimeoutSeconds, &v.ExpectedStatus,
				&v.FailureThreshold, &v.CertWarnDays, &v.Enabled, &v.State, &v.LastCheckedAt,
				&v.LastStatusCode, &v.LastLatencyMs, &v.LastError, &v.StateChangedAt,
				&v.CertExpiresAt, &v.CertIssuer, &v.Uptime24h, &v.Uptime7d, &v.AvgLatency24h)
			return v, err
		})
		if err != nil {
			api.RespondError(w, r, http.StatusInternalServerError, "DB_ERROR", "failed to read monitors")
			return
		}

		// Last 40 results per monitor for the status bar (read after the
		// first result set is fully consumed).
		for i := range list {
			v := &list[i]
			if v.CertExpiresAt != nil {
				d := int(time.Until(*v.CertExpiresAt).Hours() / 24)
				v.CertDaysLeft = &d
			}
			rr, err := pool.Query(ctx, `
				SELECT time, ok, latency_ms FROM (
					SELECT time, ok, latency_ms FROM uptime_results
					WHERE monitor_id = $1 AND time > NOW() - INTERVAL '2 days'
					ORDER BY time DESC LIMIT 40
				) t ORDER BY time ASC
			`, v.ID)
			if err == nil {
				v.Recent, _ = pgx.CollectRows(rr, func(row pgx.CollectableRow) (recentResult, error) {
					var x recentResult
					return x, row.Scan(&x.Time, &x.OK, &x.LatencyMs)
				})
			}
			if v.Recent == nil {
				v.Recent = []recentResult{}
			}
		}

		api.RespondJSON(w, http.StatusOK, map[string]any{"monitors": list})
	}
}

type monitorInput struct {
	Name             *string `json:"name"`
	URL              *string `json:"url"`
	IntervalSeconds  *int    `json:"interval_seconds"`
	TimeoutSeconds   *int    `json:"timeout_seconds"`
	ExpectedStatus   *int    `json:"expected_status"`
	FailureThreshold *int    `json:"failure_threshold"`
	CertWarnDays     *int    `json:"cert_warn_days"`
	Enabled          *bool   `json:"enabled"`
}

func (in *monitorInput) validate(creating bool) error {
	if creating && (in.URL == nil || strings.TrimSpace(*in.URL) == "") {
		return errors.New("url is required")
	}
	if in.URL != nil {
		u, err := ValidateURL(*in.URL)
		if err != nil {
			return err
		}
		s := u.String()
		in.URL = &s
	}
	if in.Name != nil {
		n := strings.TrimSpace(*in.Name)
		if len(n) > 120 {
			return errors.New("name is too long")
		}
		in.Name = &n
	}
	between := func(p *int, lo, hi int, field string) error {
		if p != nil && (*p < lo || *p > hi) {
			return errors.New(field + " is out of range")
		}
		return nil
	}
	for _, e := range []error{
		between(in.IntervalSeconds, 30, 3600, "interval_seconds"),
		between(in.TimeoutSeconds, 1, 60, "timeout_seconds"),
		between(in.FailureThreshold, 1, 10, "failure_threshold"),
		between(in.CertWarnDays, 1, 90, "cert_warn_days"),
	} {
		if e != nil {
			return e
		}
	}
	if in.ExpectedStatus != nil && *in.ExpectedStatus != 0 && (*in.ExpectedStatus < 100 || *in.ExpectedStatus > 599) {
		return errors.New("expected_status must be 0 (any 2xx/3xx) or a valid HTTP code")
	}
	return nil
}

// POST /api/v1/uptime/monitors
func HandleCreateMonitor(pool *pgxpool.Pool, probe ProbeFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var in monitorInput
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10)).Decode(&in); err != nil {
			api.RespondError(w, r, http.StatusBadRequest, "INVALID_JSON", "invalid JSON")
			return
		}
		if err := in.validate(true); err != nil {
			api.RespondError(w, r, http.StatusBadRequest, "INVALID_MONITOR", err.Error())
			return
		}
		name := ""
		if in.Name != nil {
			name = *in.Name
		}
		if name == "" {
			u, _ := ValidateURL(*in.URL)
			name = u.Host
		}
		def := func(p *int, d int) int {
			if p == nil {
				return d
			}
			return *p
		}
		var createdBy *string
		if u := auth.GetUser(r); u != nil {
			createdBy = &u.ID
		}

		var id string
		err := pool.QueryRow(r.Context(), `
			INSERT INTO uptime_monitors (name, url, interval_seconds, timeout_seconds, expected_status,
			                             failure_threshold, cert_warn_days, created_by)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
			RETURNING id::text
		`, name, *in.URL, def(in.IntervalSeconds, 60), def(in.TimeoutSeconds, 10), def(in.ExpectedStatus, 0),
			def(in.FailureThreshold, 2), def(in.CertWarnDays, 14), createdBy).Scan(&id)
		if err != nil {
			api.RespondError(w, r, http.StatusInternalServerError, "DB_ERROR", "failed to create monitor")
			return
		}

		// First check right away so the page isn't empty.
		if m, err := loadMonitor(r.Context(), pool, id); err == nil {
			if _, err := runOne(r.Context(), pool, m, probe); err != nil && !errors.Is(err, errProbeSuperseded) {
				slog.Error("failed to apply initial uptime probe", "monitor", m.Name, "error", err)
			}
		}
		api.RespondJSON(w, http.StatusCreated, map[string]any{"id": id})
	}
}

// PATCH /api/v1/uptime/monitors/{monitorID}
func HandleUpdateMonitor(pool *pgxpool.Pool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id := chi.URLParam(r, "monitorID")
		var in monitorInput
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10)).Decode(&in); err != nil {
			api.RespondError(w, r, http.StatusBadRequest, "INVALID_JSON", "invalid JSON")
			return
		}
		if err := in.validate(false); err != nil {
			api.RespondError(w, r, http.StatusBadRequest, "INVALID_MONITOR", err.Error())
			return
		}
		tag, err := pool.Exec(r.Context(), `
			UPDATE uptime_monitors SET
				name = COALESCE(NULLIF($2, ''), name),
				url = COALESCE($3, url),
				interval_seconds = COALESCE($4, interval_seconds),
				timeout_seconds = COALESCE($5, timeout_seconds),
				expected_status = COALESCE($6, expected_status),
				failure_threshold = COALESCE($7, failure_threshold),
				cert_warn_days = COALESCE($8, cert_warn_days),
				enabled = COALESCE($9, enabled),
				-- A paused or re-pointed monitor starts fresh.
				state = CASE WHEN $9 = false OR ($3::text IS NOT NULL AND $3::text <> url) THEN 'PENDING' ELSE state END,
				consecutive_failures = CASE WHEN $9 = false OR ($3::text IS NOT NULL AND $3::text <> url) THEN 0 ELSE consecutive_failures END,
				last_checked_at = CASE WHEN $9 = false OR ($3::text IS NOT NULL AND $3::text <> url) THEN NULL ELSE last_checked_at END,
				state_changed_at = CASE WHEN $9 = false OR ($3::text IS NOT NULL AND $3::text <> url) THEN NULL ELSE state_changed_at END,
				cert_alerted = CASE WHEN $3::text IS NOT NULL AND $3::text <> url THEN false ELSE cert_alerted END,
				cert_expires_at = CASE WHEN $3::text IS NOT NULL AND $3::text <> url THEN NULL ELSE cert_expires_at END,
				cert_issuer = CASE WHEN $3::text IS NOT NULL AND $3::text <> url THEN NULL ELSE cert_issuer END,
				updated_at = NOW()
			WHERE id = $1
		`, id, in.Name, in.URL, in.IntervalSeconds, in.TimeoutSeconds, in.ExpectedStatus,
			in.FailureThreshold, in.CertWarnDays, in.Enabled)
		if err != nil {
			api.RespondError(w, r, http.StatusBadRequest, "UPDATE_FAILED", "failed to update monitor")
			return
		}
		if tag.RowsAffected() == 0 {
			api.RespondError(w, r, http.StatusNotFound, "NOT_FOUND", "monitor not found")
			return
		}
		api.RespondJSON(w, http.StatusOK, map[string]any{"status": "updated"})
	}
}

// DELETE /api/v1/uptime/monitors/{monitorID}
func HandleDeleteMonitor(pool *pgxpool.Pool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id := chi.URLParam(r, "monitorID")
		tag, err := pool.Exec(r.Context(), `DELETE FROM uptime_monitors WHERE id = $1`, id)
		if err != nil {
			api.RespondError(w, r, http.StatusBadRequest, "DELETE_FAILED", "failed to delete monitor")
			return
		}
		if tag.RowsAffected() == 0 {
			api.RespondError(w, r, http.StatusNotFound, "NOT_FOUND", "monitor not found")
			return
		}
		_, _ = pool.Exec(r.Context(), `DELETE FROM uptime_results WHERE monitor_id = $1`, id)
		w.WriteHeader(http.StatusNoContent)
	}
}

// POST /api/v1/uptime/monitors/{monitorID}/check — run a check now.
func HandleCheckNow(pool *pgxpool.Pool, probe ProbeFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		m, err := loadMonitor(r.Context(), pool, chi.URLParam(r, "monitorID"))
		if err != nil {
			api.RespondError(w, r, http.StatusNotFound, "NOT_FOUND", "monitor not found")
			return
		}
		res, err := runOne(r.Context(), pool, m, probe)
		if errors.Is(err, errProbeSuperseded) {
			api.RespondError(w, r, http.StatusConflict, "PROBE_SUPERSEDED", "Monitor changed during this check. Refresh the monitor and try again.")
			return
		}
		if err != nil {
			slog.Error("failed to apply manual uptime probe", "monitor", m.Name, "error", err)
			api.RespondError(w, r, http.StatusInternalServerError, "PROBE_SAVE_FAILED", "Failed to save the check result.")
			return
		}
		api.RespondJSON(w, http.StatusOK, map[string]any{
			"ok":              res.OK,
			"status_code":     res.StatusCode,
			"latency_ms":      res.LatencyMs,
			"error":           res.Error,
			"cert_expires_at": res.CertExpiry,
		})
	}
}
