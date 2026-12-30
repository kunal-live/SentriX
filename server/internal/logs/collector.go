package logs

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
)

// JournalEntry represents a JSON object emitted by `journalctl -o json`
type JournalEntry struct {
	RealtimeTimestamp string `json:"__REALTIME_TIMESTAMP"`
	Unit              string `json:"_SYSTEMD_UNIT"`
	Hostname          string `json:"_HOSTNAME"`
	Message           string `json:"MESSAGE"`
	Priority          string `json:"PRIORITY"`
	SyslogIdentifier  string `json:"SYSLOG_IDENTIFIER"`
	Cursor            string `json:"__CURSOR"`
}

// StartLiveCollectors starts journald harvesting where available and logs observed server status changes.
func StartLiveCollectors(ctx context.Context, pool *pgxpool.Pool) {
	if pool != nil {
		go startJournalHarvester(ctx, pool)
		go startPlatformStatusLogger(ctx, pool)
	}
}

// startJournalHarvester harvests real Linux systemd journal logs when available
func startJournalHarvester(ctx context.Context, pool *pgxpool.Pool) {
	if runtime.GOOS != "linux" {
		return
	}

	// Check if journalctl binary is available
	if _, err := exec.LookPath("journalctl"); err != nil {
		return
	}

	ticker := time.NewTicker(10 * time.Second)
	defer ticker.Stop()

	lastCursor := ""

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			args := []string{"-u", "sentrix-server", "-u", "sentrix-agent", "-u", "ping-timescaledb", "-n", "30", "--output=json"}
			if lastCursor != "" {
				args = append(args, fmt.Sprintf("--after-cursor=%s", lastCursor))
			} else {
				args = append(args, "--since", "-20s")
			}

			cmd := exec.CommandContext(ctx, "journalctl", args...)
			out, err := cmd.StdoutPipe()
			if err != nil {
				continue
			}

			if err := cmd.Start(); err != nil {
				continue
			}

			scanner := bufio.NewScanner(out)
			for scanner.Scan() {
				line := scanner.Bytes()
				if len(line) == 0 {
					continue
				}

				var j JournalEntry
				if err := json.Unmarshal(line, &j); err != nil {
					continue
				}

				if j.Cursor != "" {
					lastCursor = j.Cursor
				}

				// Clean message and unit
				msg := strings.TrimSpace(j.Message)
				if msg == "" {
					continue
				}

				// Map priority
				lvl := "INFO"
				switch j.Priority {
				case "0", "1", "2", "3":
					lvl = "ERROR"
				case "4":
					lvl = "WARN"
				case "5", "6":
					lvl = "INFO"
				case "7":
					lvl = "DEBUG"
				}

				// Clean service unit
				svc := "systemd"
				if j.Unit != "" {
					svc = strings.TrimSuffix(j.Unit, ".service")
				} else if j.SyslogIdentifier != "" {
					svc = j.SyslogIdentifier
				}

				srv := j.Hostname
				if srv == "" {
					srv = "sentrix-core"
				}

				// Parse microseconds timestamp
				ts := time.Now().UTC()
				if j.RealtimeTimestamp != "" {
					if usec, err := strconv.ParseInt(j.RealtimeTimestamp, 10, 64); err == nil && usec > 0 {
						ts = time.Unix(usec/1000000, (usec%1000000)*1000).UTC()
					}
				}

				RecordLog(ctx, pool, StructuredLogEntry{
					ID:        uuid.New().String(),
					Timestamp: ts,
					Level:     lvl,
					Service:   svc,
					Server:    srv,
					Message:   msg,
				})
			}

			_ = cmd.Wait()
		}
	}
}

// startPlatformStatusLogger periodically emits operational status logs
func startPlatformStatusLogger(ctx context.Context, pool *pgxpool.Pool) {
	ticker := time.NewTicker(20 * time.Second)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			// Inspect server statuses
			rows, err := pool.Query(ctx, `
				SELECT id::text, name, hostname, last_seen_at,
					CASE 
						WHEN last_seen_at > NOW() - INTERVAL '30 seconds' THEN 'ONLINE'
						WHEN last_seen_at > NOW() - INTERVAL '60 seconds' THEN 'SUSPECT'
						ELSE 'OFFLINE'
					END as status
				FROM servers
			`)
			if err != nil {
				continue
			}

			type nodeStatus struct {
				id       string
				name     string
				host     string
				lastSeen time.Time
				status   string
			}
			var nodes []nodeStatus
			for rows.Next() {
				var n nodeStatus
				if err := rows.Scan(&n.id, &n.name, &n.host, &n.lastSeen, &n.status); err == nil {
					nodes = append(nodes, n)
				}
			}
			rows.Close()

			now := time.Now().UTC()
			for _, n := range nodes {
				disp := n.name
				if disp == "" {
					disp = n.host
				}

				if n.status == "OFFLINE" {
					RecordLog(ctx, pool, StructuredLogEntry{
						ID:        uuid.New().String(),
						Timestamp: now,
						Level:     "WARN",
						Service:   "node-monitor",
						Server:    disp,
						ServerID:  n.id,
						Message:   fmt.Sprintf("Node heartbeat lost for %s. Last seen at %s. Marking node OFFLINE.", disp, n.lastSeen.Format(time.RFC3339)),
					})
				} else if n.status == "SUSPECT" {
					RecordLog(ctx, pool, StructuredLogEntry{
						ID:        uuid.New().String(),
						Timestamp: now,
						Level:     "WARN",
						Service:   "node-monitor",
						Server:    disp,
						ServerID:  n.id,
						Message:   fmt.Sprintf("Telemetry heartbeat delayed for %s (>30s elapsed). Degrading to SUSPECT status.", disp),
					})
				}
			}
		}
	}
}
