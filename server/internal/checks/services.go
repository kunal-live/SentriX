package checks

import (
	"encoding/json"
	"log/slog"
	"net/http"
	"regexp"
	"sort"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/sentrix/server/internal/api"
	"github.com/sentrix/server/internal/metrics"
)

const maxReportedUnits = 300

var unitNameRe = regexp.MustCompile(`^[A-Za-z0-9._@:-]{1,255}$`) // same characters the agent accepts

type systemdUnit struct {
	Name   string `json:"name"`
	Active string `json:"active"`
	Sub    string `json:"sub"`
}

// POST /api/v1/agent/services (agent credential) — the agent's systemd
// service list, used by the service-watch picker.
func HandleAgentServices(pool *pgxpool.Pool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		agentID, ok := metrics.AgentIDFromContext(r.Context())
		if !ok {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		var body struct {
			Units []systemdUnit `json:"units"`
		}
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 128<<10)).Decode(&body); err != nil {
			http.Error(w, "invalid service list", http.StatusBadRequest)
			return
		}
		units := make([]systemdUnit, 0, len(body.Units))
		for _, u := range body.Units {
			if len(units) >= maxReportedUnits {
				break
			}
			if !unitNameRe.MatchString(u.Name) || len(u.Active) > 32 || len(u.Sub) > 32 {
				continue
			}
			units = append(units, u)
		}
		payload, _ := json.Marshal(units)
		tag, err := pool.Exec(r.Context(), `
			INSERT INTO server_service_snapshots (server_id, collected_at, units)
			SELECT id, NOW(), $2 FROM servers WHERE agent_id = $1
			ON CONFLICT (server_id) DO UPDATE
			SET collected_at = EXCLUDED.collected_at, units = EXCLUDED.units
		`, agentID, payload)
		if err != nil {
			slog.Error("failed to store service list", "agent_id", agentID, "error", err)
			http.Error(w, "database error", http.StatusInternalServerError)
			return
		}
		if tag.RowsAffected() == 0 {
			http.Error(w, "server not found for agent", http.StatusNotFound)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}
}

// GET /api/v1/servers/{serverID}/services — reported units, running first,
// each marked with whether a SERVICE check already watches it.
func HandleServerServices(pool *pgxpool.Pool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		serverID := chi.URLParam(r, "serverID")
		var raw []byte
		var collected *time.Time
		err := pool.QueryRow(r.Context(), `
			SELECT units, collected_at FROM server_service_snapshots WHERE server_id = $1
		`, serverID).Scan(&raw, &collected)
		if err != nil && err != pgx.ErrNoRows {
			api.RespondError(w, r, http.StatusBadRequest, "DB_ERROR", "failed to load services")
			return
		}
		units := []systemdUnit{}
		if len(raw) > 0 {
			_ = json.Unmarshal(raw, &units)
		}

		watched := map[string]bool{}
		rows, err := pool.Query(r.Context(), `
			SELECT config->>'unit' FROM checks WHERE server_id = $1 AND type = 'SERVICE' AND config ? 'unit'
		`, serverID)
		if err == nil {
			names, _ := pgx.CollectRows(rows, pgx.RowTo[string])
			for _, n := range names {
				watched[n] = true
			}
		}

		type view struct {
			systemdUnit
			Watched bool `json:"watched"`
		}
		out := make([]view, 0, len(units))
		for _, u := range units {
			out = append(out, view{u, watched[u.Name]})
		}
		sort.SliceStable(out, func(i, j int) bool {
			ai, aj := out[i].Active == "active", out[j].Active == "active"
			if ai != aj {
				return ai
			}
			return out[i].Name < out[j].Name
		})
		api.RespondJSON(w, http.StatusOK, map[string]any{"units": out, "collected_at": collected})
	}
}
