-- 00022_forecast_uptime_digest_2fa.sql
-- Disk-full forecast incidents, website/SSL uptime monitors, weekly digest
-- bookkeeping and TOTP two-factor login.

-- ── Generic incident key ────────────────────────────────────────────
-- `source` says which subsystem opened an incident; `source_key` identifies
-- the thing inside it (e.g. "<server_id>:/" for a disk forecast), so the
-- subsystem can find and auto-resolve its own incidents.
ALTER TABLE incidents ADD COLUMN IF NOT EXISTS source_key TEXT;

CREATE UNIQUE INDEX IF NOT EXISTS uniq_open_incident_source_key
ON incidents(source, source_key)
WHERE source_key IS NOT NULL
  AND status IN ('OPEN', 'ACKNOWLEDGED', 'INVESTIGATING');

-- ── Website & SSL uptime monitors (run by the SentriX server) ───────
CREATE TABLE IF NOT EXISTS uptime_monitors (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    name TEXT NOT NULL,
    url TEXT NOT NULL,
    interval_seconds INT NOT NULL DEFAULT 60 CHECK (interval_seconds BETWEEN 30 AND 3600),
    timeout_seconds INT NOT NULL DEFAULT 10 CHECK (timeout_seconds BETWEEN 1 AND 60),
    expected_status INT NOT NULL DEFAULT 0,          -- 0 = any 2xx/3xx
    failure_threshold INT NOT NULL DEFAULT 2 CHECK (failure_threshold BETWEEN 1 AND 10),
    cert_warn_days INT NOT NULL DEFAULT 14 CHECK (cert_warn_days BETWEEN 1 AND 90),
    enabled BOOLEAN NOT NULL DEFAULT TRUE,

    state TEXT NOT NULL DEFAULT 'PENDING' CHECK (state IN ('PENDING', 'UP', 'DOWN')),
    consecutive_failures INT NOT NULL DEFAULT 0,
    last_checked_at TIMESTAMPTZ,
    last_status_code INT,
    last_latency_ms INT,
    last_error TEXT,
    state_changed_at TIMESTAMPTZ,

    cert_expires_at TIMESTAMPTZ,
    cert_issuer TEXT,
    cert_alerted BOOLEAN NOT NULL DEFAULT FALSE,

    created_by UUID REFERENCES users(id) ON DELETE SET NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE TABLE IF NOT EXISTS uptime_results (
    time TIMESTAMPTZ NOT NULL,
    monitor_id UUID NOT NULL,
    ok BOOLEAN NOT NULL,
    status_code INT,
    latency_ms INT,
    error TEXT
);

DO $$
BEGIN
    PERFORM create_hypertable('uptime_results', 'time', if_not_exists => true);
    PERFORM add_retention_policy('uptime_results', INTERVAL '30 days', if_not_exists => true);
EXCEPTION
    WHEN undefined_function THEN NULL;
END $$;

CREATE INDEX IF NOT EXISTS idx_uptime_results_monitor_time ON uptime_results(monitor_id, time DESC);

-- ── Weekly digest: one row per sent week, so restarts never double-send ──
CREATE TABLE IF NOT EXISTS digest_runs (
    period_start DATE PRIMARY KEY,
    sent_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

-- ── TOTP two-factor login ───────────────────────────────────────────
ALTER TABLE users ADD COLUMN IF NOT EXISTS totp_secret TEXT;
ALTER TABLE users ADD COLUMN IF NOT EXISTS totp_enabled BOOLEAN NOT NULL DEFAULT FALSE;
-- Last accepted 30-second step, so a code can't be replayed.
ALTER TABLE users ADD COLUMN IF NOT EXISTS totp_last_step BIGINT NOT NULL DEFAULT 0;

-- ── Service watch: latest systemd service list reported by each agent ──
CREATE TABLE IF NOT EXISTS server_service_snapshots (
    server_id UUID PRIMARY KEY REFERENCES servers(id) ON DELETE CASCADE,
    collected_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    units JSONB NOT NULL DEFAULT '[]'
);
