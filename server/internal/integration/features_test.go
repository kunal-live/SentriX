// Package integration runs the newer features against a real TimescaleDB.
// It is skipped unless SENTRIX_TEST_DATABASE_URL points at a database:
//
//	SENTRIX_TEST_DATABASE_URL=postgres://sentrix:sentrix@localhost:5432/sentrix_test go test ./internal/integration/
package integration

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/sentrix/server/internal/auth"
	"github.com/sentrix/server/internal/checks"
	"github.com/sentrix/server/internal/forecast"
	"github.com/sentrix/server/internal/reports"
	"github.com/sentrix/server/internal/storage"
	"github.com/sentrix/server/internal/uptime"
)

type env struct {
	ctx      context.Context
	pool     *pgxpool.Pool
	router   chi.Router
	token    string
	userID   string
	email    string
	password string
	serverID string
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func setup(t *testing.T) *env {
	t.Helper()
	dsn := os.Getenv("SENTRIX_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("SENTRIX_TEST_DATABASE_URL not set")
	}
	t.Setenv("JWT_SECRET", strings.Repeat("integration-test-secret-", 3))
	ctx := context.Background()
	pool, err := pgxpool.New(ctx, dsn)
	must(t, err)
	t.Cleanup(pool.Close)

	// Twice: the second run must be a no-op.
	for i := 0; i < 2; i++ {
		if err := storage.ApplyMigrations(ctx, pool, "../../migrations"); err != nil {
			t.Fatalf("migrations (run %d): %v", i+1, err)
		}
	}

	e := &env{ctx: ctx, pool: pool, email: "it-admin@sentrix.test", password: "integration-pass-123"}
	hash, err := auth.HashPassword(e.password)
	must(t, err)
	must(t, pool.QueryRow(ctx, `
		INSERT INTO users (email, password_hash, role, status) VALUES ($1, $2, 'ADMIN', 'ACTIVE')
		RETURNING id::text`, e.email, hash).Scan(&e.userID))
	e.token, _, err = auth.GenerateAccessToken(e.userID, e.email, "ADMIN")
	must(t, err)

	must(t, pool.QueryRow(ctx, `
		INSERT INTO servers (name, hostname, status, last_seen_at, registered_at)
		VALUES ('it-server', 'it-server', 'ONLINE', NOW(), NOW() - INTERVAL '8 days')
		RETURNING id::text`).Scan(&e.serverID))

	_, err = pool.Exec(ctx, `INSERT INTO notification_channels (type, name, config)
		VALUES ('WEBHOOK', 'it-hook', '{"url":"http://127.0.0.1:9/hook"}')`)
	must(t, err)

	r := chi.NewRouter()
	r.Post("/auth/login", auth.HandleLogin(pool))
	r.Group(func(r chi.Router) {
		r.Use(auth.RequireAuth)
		r.Get("/auth/2fa", auth.HandleTOTPStatus(pool))
		r.Post("/auth/2fa/setup", auth.HandleTOTPSetup(pool))
		r.Post("/auth/2fa/enable", auth.HandleTOTPEnable(pool))
		r.Post("/auth/2fa/disable", auth.HandleTOTPDisable(pool))
		r.Get("/forecast/disk", forecast.HandleDiskForecast(pool))
		r.Get("/uptime/monitors", uptime.HandleListMonitors(pool))
		// The uptime fixture is a local HTTP server. Production uses ProbePublic.
		r.Post("/uptime/monitors", uptime.HandleCreateMonitor(pool, uptime.Probe))
		r.Patch("/uptime/monitors/{monitorID}", uptime.HandleUpdateMonitor(pool))
		r.Delete("/uptime/monitors/{monitorID}", uptime.HandleDeleteMonitor(pool))
		r.Post("/uptime/monitors/{monitorID}/check", uptime.HandleCheckNow(pool, uptime.Probe))
		r.Get("/reports/weekly", reports.HandleWeeklyReport(pool))
		r.Post("/reports/weekly/send", reports.HandleSendWeeklyReport(pool))
		r.Get("/servers/{serverID}/services", checks.HandleServerServices(pool))
	})
	e.router = r
	return e
}

func (e *env) call(t *testing.T, method, path string, body any, authed bool) (int, map[string]any) {
	t.Helper()
	var buf bytes.Buffer
	if body != nil {
		_ = json.NewEncoder(&buf).Encode(body)
	}
	req := httptest.NewRequest(method, path, &buf)
	req.Header.Set("Content-Type", "application/json")
	if authed {
		req.Header.Set("Authorization", "Bearer "+e.token)
	}
	rr := httptest.NewRecorder()
	e.router.ServeHTTP(rr, req)
	out := map[string]any{}
	_ = json.Unmarshal(rr.Body.Bytes(), &out)
	if len(out) == 0 && rr.Body.Len() > 0 {
		out["_raw"] = rr.Body.String()
	}
	return rr.Code, out
}

func (e *env) jobs(t *testing.T, eventType string) int {
	t.Helper()
	var n int
	must(t, e.pool.QueryRow(e.ctx, `SELECT count(*) FROM notification_jobs WHERE event_type = $1`, eventType).Scan(&n))
	return n
}

func TestFeatures(t *testing.T) {
	e := setup(t)

	t.Run("disk forecast opens one incident and resolves it", func(t *testing.T) {
		// 3 days of hourly samples, 80% rising 2 points/day: full in ~7 days.
		_, err := e.pool.Exec(e.ctx, `
			INSERT INTO metric_disk (time, server_id, value)
			SELECT NOW() - make_interval(hours => h), $1::uuid, 80 + (72 - h) * 2.0 / 24
			FROM generate_series(0, 72) h`, e.serverID)
		must(t, err)

		code, body := e.call(t, "GET", "/forecast/disk", nil, true)
		if code != 200 {
			t.Fatalf("forecast: %d %v", code, body)
		}
		fc := body["forecasts"].([]any)[0].(map[string]any)
		days, _ := fc["days_until_full"].(float64)
		if fc["status"] != "WARNING" || days < 6.5 || days > 7.5 {
			t.Fatalf("unexpected forecast: %v", fc)
		}

		forecast.RunOnce(e.ctx, e.pool)
		forecast.RunOnce(e.ctx, e.pool) // must not open a second incident
		var n int
		must(t, e.pool.QueryRow(e.ctx, `
			SELECT count(*) FROM incidents
			WHERE source = 'DISK_FORECAST' AND source_key = $1 AND status = 'OPEN'`, e.serverID+":/").Scan(&n))
		if n != 1 {
			t.Fatalf("want 1 open forecast incident, got %d", n)
		}
		if j := e.jobs(t, "disk.forecast"); j != 1 {
			t.Fatalf("want 1 disk.forecast job, got %d", j)
		}

		// Usage flattens out: the incident resolves.
		_, err = e.pool.Exec(e.ctx, `DELETE FROM metric_disk WHERE server_id = $1`, e.serverID)
		must(t, err)
		_, err = e.pool.Exec(e.ctx, `
			INSERT INTO metric_disk (time, server_id, value)
			SELECT NOW() - make_interval(hours => h), $1::uuid, 50 FROM generate_series(0, 72) h`, e.serverID)
		must(t, err)
		forecast.RunOnce(e.ctx, e.pool)
		must(t, e.pool.QueryRow(e.ctx, `
			SELECT count(*) FROM incidents WHERE source = 'DISK_FORECAST' AND status = 'RESOLVED'`).Scan(&n))
		if n != 1 {
			t.Fatalf("want the forecast incident resolved, got %d resolved", n)
		}
	})

	t.Run("uptime monitor goes down, notifies, recovers", func(t *testing.T) {
		var failing atomic.Bool
		site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if failing.Load() {
				w.WriteHeader(http.StatusBadGateway)
				return
			}
			_, _ = w.Write([]byte("hello"))
		}))
		defer site.Close()

		code, body := e.call(t, "POST", "/uptime/monitors", map[string]any{"url": site.URL + "/health", "interval_seconds": 30}, true)
		if code != 201 {
			t.Fatalf("create: %d %v", code, body)
		}
		id := body["id"].(string)

		if code, body := e.call(t, "POST", "/uptime/monitors", map[string]any{"url": "ftp://nope"}, true); code != 400 {
			t.Fatalf("bad URL accepted: %d %v", code, body)
		}

		failing.Store(true)
		for i := 0; i < 2; i++ { // failure_threshold defaults to 2
			if code, body := e.call(t, "POST", "/uptime/monitors/"+id+"/check", nil, true); code != 200 || body["ok"] != false {
				t.Fatalf("check %d: %d %v", i, code, body)
			}
		}
		var state string
		must(t, e.pool.QueryRow(e.ctx, `SELECT state FROM uptime_monitors WHERE id = $1`, id).Scan(&state))
		if state != "DOWN" {
			t.Fatalf("state = %s, want DOWN", state)
		}
		if j := e.jobs(t, "monitor.down"); j != 1 {
			t.Fatalf("want 1 monitor.down job, got %d", j)
		}
		var nullServer bool
		must(t, e.pool.QueryRow(e.ctx, `SELECT server_id IS NULL FROM notification_jobs WHERE event_type = 'monitor.down'`).Scan(&nullServer))
		if !nullServer {
			t.Fatal("website notification should have no server_id")
		}

		failing.Store(false)
		if code, body := e.call(t, "POST", "/uptime/monitors/"+id+"/check", nil, true); code != 200 || body["ok"] != true {
			t.Fatalf("recovery check: %d %v", code, body)
		}
		if j := e.jobs(t, "monitor.up"); j != 1 {
			t.Fatalf("want 1 monitor.up job, got %d", j)
		}

		code, body = e.call(t, "GET", "/uptime/monitors", nil, true)
		if code != 200 {
			t.Fatalf("list: %d %v", code, body)
		}
		m := body["monitors"].([]any)[0].(map[string]any)
		recent := m["recent"].([]any)
		if m["state"] != "UP" || m["uptime_24h"] != 50.0 || len(recent) != 4 {
			t.Fatalf("unexpected monitor view: state=%v uptime=%v recent=%d", m["state"], m["uptime_24h"], len(recent))
		}

		if code, body := e.call(t, "PATCH", "/uptime/monitors/"+id, map[string]any{"enabled": false}, true); code != 200 {
			t.Fatalf("pause: %d %v", code, body)
		}
		must(t, e.pool.QueryRow(e.ctx, `SELECT state FROM uptime_monitors WHERE id = $1`, id).Scan(&state))
		if state != "PENDING" {
			t.Fatalf("paused state = %s, want PENDING", state)
		}
		if code, _ := e.call(t, "DELETE", "/uptime/monitors/"+id, nil, true); code != 204 {
			t.Fatalf("delete: %d", code)
		}
	})

	t.Run("weekly digest builds and queues", func(t *testing.T) {
		_, err := e.pool.Exec(e.ctx, `
			INSERT INTO metric_cpu (time, server_id, value)
			SELECT NOW() - make_interval(mins => m), $1::uuid, 20 + (m % 50)
			FROM generate_series(0, 60 * 24 * 7, 5) m`, e.serverID)
		must(t, err)
		_, err = e.pool.Exec(e.ctx, `
			INSERT INTO metric_memory (time, server_id, value)
			SELECT NOW() - make_interval(mins => m), $1::uuid, 40 FROM generate_series(0, 60 * 24 * 7, 5) m`, e.serverID)
		must(t, err)

		code, body := e.call(t, "GET", "/reports/weekly", nil, true)
		if code != 200 {
			t.Fatalf("report: %d %v", code, body)
		}
		srv := body["servers"].([]any)[0].(map[string]any)
		if up, _ := srv["uptime_pct"].(float64); up < 99 {
			t.Fatalf("uptime_pct = %v, want ~100 (a sample every 5 minutes)", srv["uptime_pct"])
		}
		if text, _ := body["text"].(string); !strings.Contains(text, "it-server") {
			t.Fatalf("text digest missing the server: %q", text)
		}
		if code, body := e.call(t, "POST", "/reports/weekly/send", nil, true); code != 200 {
			t.Fatalf("send: %d %v", code, body)
		}
		if j := e.jobs(t, "digest.weekly"); j != 1 {
			t.Fatalf("want 1 digest.weekly job, got %d", j)
		}
		start, end := reports.LastWeek(time.Now(), time.UTC)
		if _, err := reports.Build(e.ctx, e.pool, start, end); err != nil {
			t.Fatalf("calendar-week build: %v", err)
		}
	})

	t.Run("service list marks watched units", func(t *testing.T) {
		_, err := e.pool.Exec(e.ctx, `
			INSERT INTO server_service_snapshots (server_id, units) VALUES ($1,
			  '[{"name":"zebra.service","active":"inactive","sub":"dead"},{"name":"nginx.service","active":"active","sub":"running"}]')`,
			e.serverID)
		must(t, err)
		_, err = e.pool.Exec(e.ctx, `
			INSERT INTO checks (server_id, type, name, config) VALUES ($1, 'SERVICE', 'nginx', '{"unit":"nginx.service"}')`, e.serverID)
		must(t, err)
		code, body := e.call(t, "GET", "/servers/"+e.serverID+"/services", nil, true)
		if code != 200 {
			t.Fatalf("services: %d %v", code, body)
		}
		units := body["units"].([]any)
		first := units[0].(map[string]any)
		if len(units) != 2 || first["name"] != "nginx.service" || first["watched"] != true {
			t.Fatalf("unexpected units: %v", units)
		}
	})

	t.Run("two-factor login", func(t *testing.T) {
		login := map[string]any{"email": e.email, "password": e.password}
		if code, body := e.call(t, "POST", "/auth/login", login, false); code != 200 {
			t.Fatalf("plain login: %d %v", code, body)
		}

		code, body := e.call(t, "POST", "/auth/2fa/setup", nil, true)
		if code != 200 {
			t.Fatalf("setup: %d %v", code, body)
		}
		if u, _ := body["otpauth_url"].(string); !strings.HasPrefix(u, "otpauth://totp/SentriX:") {
			t.Fatalf("otpauth_url = %q", u)
		}
		secret := body["secret"].(string)
		now := time.Now().Unix() / 30
		codeAt := func(step int64) string { c, _ := auth.TOTPCode(secret, step); return c }

		if code, _ := e.call(t, "POST", "/auth/2fa/enable", map[string]any{"code": "000000"}, true); code != 400 {
			t.Fatalf("enable with a wrong code: %d", code)
		}
		if code, body := e.call(t, "POST", "/auth/2fa/enable", map[string]any{"code": codeAt(now - 1)}, true); code != 200 {
			t.Fatalf("enable: %d %v", code, body)
		}
		if code, body := e.call(t, "GET", "/auth/2fa", nil, true); code != 200 || body["enabled"] != true {
			t.Fatalf("status: %d %v", code, body)
		}

		code, body = e.call(t, "POST", "/auth/login", login, false)
		if code != 401 || body["error"] != "two_factor_required" {
			t.Fatalf("login without a code: %d %v", code, body)
		}
		with := map[string]any{"email": e.email, "password": e.password, "totp_code": codeAt(now)}
		if code, body := e.call(t, "POST", "/auth/login", with, false); code != 200 || body["access_token"] == nil {
			t.Fatalf("login with a code: %d %v", code, body)
		}
		if code, body := e.call(t, "POST", "/auth/login", with, false); code != 401 || body["error"] != "invalid_two_factor_code" {
			t.Fatalf("replayed code: %d %v", code, body)
		}

		dis := map[string]any{"password": "wrong-password", "code": codeAt(now + 1)}
		if code, _ := e.call(t, "POST", "/auth/2fa/disable", dis, true); code != 401 {
			t.Fatalf("disable with a wrong password: %d", code)
		}
		dis["password"] = e.password
		if code, body := e.call(t, "POST", "/auth/2fa/disable", dis, true); code != 200 || body["enabled"] != false {
			t.Fatalf("disable: %d %v", code, body)
		}
		_, _ = e.pool.Exec(e.ctx, `DELETE FROM login_attempts`)
		if code, body := e.call(t, "POST", "/auth/login", login, false); code != 200 {
			t.Fatalf("login after disabling: %d %v", code, body)
		}
	})
}
