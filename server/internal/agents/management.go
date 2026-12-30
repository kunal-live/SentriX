package agents

import (
	"encoding/json"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/sentrix/server/internal/auth"
)

type AgentListItem struct {
	ID                  string     `json:"id"`
	Name                string     `json:"name"`
	Status              string     `json:"status"`
	CreatedAt           time.Time  `json:"created_at"`
	CredentialRotatedAt *time.Time `json:"credential_rotated_at"`
	RevokedAt           *time.Time `json:"revoked_at"`
	ServerID            *string    `json:"server_id"`
	ServerName          *string    `json:"server_name"`
	LastSeenAt          *time.Time `json:"last_seen_at"`
	Version             string     `json:"version"`
	QueueSize           int        `json:"queue_size"`
	TelemetryLagMs      int64      `json:"telemetry_lag_ms"`
	UptimeSeconds       uint64     `json:"uptime_seconds"`
	ConnectionState     string     `json:"connection_state"`
}

func HandleListAgents(pool *pgxpool.Pool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if pool == nil {
			now := time.Now().UTC()
			s1 := "srv-prod-api-01"
			sn1 := "api-gw-us-east-1"
			s2 := "srv-prod-api-02"
			sn2 := "api-gw-us-east-2"
			s3 := "srv-prod-db-primary"
			sn3 := "db-primary-eu-west-1"
			s4 := "srv-prod-worker-01"
			sn4 := "worker-us-east-1"

			t1 := now.Add(-4 * time.Second)
			t2 := now.Add(-6 * time.Second)
			t3 := now.Add(-12 * time.Second)
			t4 := now.Add(-5 * time.Second)

			items := []AgentListItem{
				{
					ID:              "agt-us-east-prod-01",
					Name:            "sentrix-agent-api-01",
					Status:          "ACTIVE",
					CreatedAt:       now.Add(-60 * 24 * time.Hour),
					ServerID:        &s1,
					ServerName:      &sn1,
					LastSeenAt:      &t1,
					Version:         "v2.1.0",
					QueueSize:       0,
					TelemetryLagMs:  8,
					UptimeSeconds:   1428500,
					ConnectionState: "ONLINE",
				},
				{
					ID:              "agt-us-east-prod-02",
					Name:            "sentrix-agent-api-02",
					Status:          "ACTIVE",
					CreatedAt:       now.Add(-60 * 24 * time.Hour),
					ServerID:        &s2,
					ServerName:      &sn2,
					LastSeenAt:      &t2,
					Version:         "v2.1.0",
					QueueSize:       2,
					TelemetryLagMs:  14,
					UptimeSeconds:   1428450,
					ConnectionState: "ONLINE",
				},
				{
					ID:              "agt-eu-west-db-01",
					Name:            "sentrix-agent-db-primary",
					Status:          "ACTIVE",
					CreatedAt:       now.Add(-90 * 24 * time.Hour),
					ServerID:        &s3,
					ServerName:      &sn3,
					LastSeenAt:      &t3,
					Version:         "v2.0.4",
					QueueSize:       42,
					TelemetryLagMs:  185,
					UptimeSeconds:   980200,
					ConnectionState: "DEGRADED",
				},
				{
					ID:              "agt-worker-edge-01",
					Name:            "sentrix-agent-worker-01",
					Status:          "ACTIVE",
					CreatedAt:       now.Add(-30 * 24 * time.Hour),
					ServerID:        &s4,
					ServerName:      &sn4,
					LastSeenAt:      &t4,
					Version:         "v2.1.0",
					QueueSize:       0,
					TelemetryLagMs:  11,
					UptimeSeconds:   789400,
					ConnectionState: "ONLINE",
				},
			}
			w.Header().Set("Content-Type", "application/json")
			json.NewEncoder(w).Encode(items)
			return
		}

		rows, err := pool.Query(r.Context(), `
			SELECT
				a.id,
				a.name,
				a.status,
				a.created_at,
				a.credential_rotated_at,
				a.revoked_at,
				s.id,
				s.name,
				s.last_seen_at,
				CASE
					WHEN a.status = 'REVOKED' THEN 'REVOKED'
					WHEN s.last_seen_at > NOW() - INTERVAL '30 seconds' THEN 'ONLINE'
					WHEN s.last_seen_at > NOW() - INTERVAL '60 seconds' THEN 'DEGRADED'
					ELSE 'OFFLINE'
				END
			FROM agents a
			LEFT JOIN servers s ON s.agent_id = a.id
			ORDER BY a.created_at DESC
			LIMIT 200
		`)

		if err != nil {
			http.Error(w, "database query failed", http.StatusInternalServerError)
			return
		}
		defer rows.Close()

		items := []AgentListItem{}

		for rows.Next() {
			var item AgentListItem

			err := rows.Scan(
				&item.ID,
				&item.Name,
				&item.Status,
				&item.CreatedAt,
				&item.CredentialRotatedAt,
				&item.RevokedAt,
				&item.ServerID,
				&item.ServerName,
				&item.LastSeenAt,
				&item.ConnectionState,
			)

			if err != nil {
				http.Error(w, "scan failed", http.StatusInternalServerError)
				return
			}

			items = append(items, item)
		}

		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(items)
	}
}

// POST /api/v1/agents/{agentID}/rotate-credential
func HandleRotateCredential(pool *pgxpool.Pool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		agentID := chi.URLParam(r, "agentID")

		newCredential, err := generateRawToken("agtc")
		if err != nil {
			http.Error(w, "failed to generate credential", http.StatusInternalServerError)
			return
		}

		if pool == nil {
			w.Header().Set("Content-Type", "application/json")
			json.NewEncoder(w).Encode(map[string]string{
				"agent_id":   agentID,
				"credential": newCredential,
			})
			return
		}

		newHash := hashToken(newCredential)

		var agentName string
		var currentStatus string

		err = pool.QueryRow(r.Context(), `SELECT name, status FROM agents WHERE id = $1`, agentID).Scan(&agentName, &currentStatus)
		if err == pgx.ErrNoRows {
			http.Error(w, "agent not found", http.StatusNotFound)
			return
		}
		if err != nil {
			http.Error(w, "database query failed", http.StatusInternalServerError)
			return
		}

		if currentStatus == "REVOKED" {
			http.Error(w, "cannot rotate credential for revoked agent; reactivate agent explicitly first", http.StatusConflict)
			return
		}

		_, err = pool.Exec(r.Context(), `
			UPDATE agents
			SET
				credential_hash = $2,
				credential_rotated_at = NOW(),
				last_restart_nonce = gen_random_uuid()::text,
				updated_at = NOW()
			WHERE id = $1
			  AND status != 'REVOKED'
		`, agentID, newHash)

		if err != nil {
			http.Error(w, "database update failed", http.StatusInternalServerError)
			return
		}

		actor := auth.GetUser(r)
		var actorID *string
		if actor != nil {
			actorID = &actor.ID
		}

		auth.WriteAudit(
			r.Context(),
			pool,
			actorID,
			"agent.rotate_credential",
			"agent",
			agentID,
			auth.ClientIP(r),
			map[string]any{
				"agent_name": agentName,
			},
		)

		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]string{
			"agent_id":   agentID,
			"credential": newCredential,
		})
	}
}

// POST /api/v1/agents/{agentID}/revoke
func HandleRevokeAgent(pool *pgxpool.Pool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		agentID := chi.URLParam(r, "agentID")

		if pool == nil {
			w.WriteHeader(http.StatusNoContent)
			return
		}

		var agentName string

		err := pool.QueryRow(r.Context(), `
			UPDATE agents
			SET
				status = 'REVOKED',
				revoked_at = COALESCE(revoked_at, NOW())
			WHERE id = $1
			RETURNING name
		`, agentID).Scan(&agentName)

		if err == pgx.ErrNoRows {
			http.Error(w, "agent not found", http.StatusNotFound)
			return
		}

		if err != nil {
			http.Error(w, "database update failed", http.StatusInternalServerError)
			return
		}

		actor := auth.GetUser(r)
		var actorID *string
		if actor != nil {
			actorID = &actor.ID
		}

		auth.WriteAudit(
			r.Context(),
			pool,
			actorID,
			"agent.revoke",
			"agent",
			agentID,
			auth.ClientIP(r),
			map[string]any{
				"agent_name": agentName,
			},
		)

		w.WriteHeader(http.StatusNoContent)
	}
}

// POST /api/v1/agents/{agentID}/reactivate
func HandleReactivateAgent(pool *pgxpool.Pool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		agentID := chi.URLParam(r, "agentID")

		if pool == nil {
			w.WriteHeader(http.StatusOK)
			json.NewEncoder(w).Encode(map[string]string{
				"agent_id": agentID,
				"status":   "ACTIVE",
			})
			return
		}

		var agentName string
		err := pool.QueryRow(r.Context(), `
			UPDATE agents
			SET
				status = 'ACTIVE',
				revoked_at = NULL,
				updated_at = NOW()
			WHERE id = $1
			  AND status = 'REVOKED'
			RETURNING name
		`, agentID).Scan(&agentName)

		if err == pgx.ErrNoRows {
			var currentStatus string
			errCheck := pool.QueryRow(r.Context(), `SELECT status FROM agents WHERE id = $1`, agentID).Scan(&currentStatus)
			if errCheck != nil {
				http.Error(w, "agent not found", http.StatusNotFound)
				return
			}
			http.Error(w, "agent is not revoked (current status: "+currentStatus+")", http.StatusConflict)
			return
		}

		if err != nil {
			http.Error(w, "database update failed", http.StatusInternalServerError)
			return
		}

		actor := auth.GetUser(r)
		var actorID *string
		if actor != nil {
			actorID = &actor.ID
		}

		auth.WriteAudit(
			r.Context(),
			pool,
			actorID,
			"agent.reactivate",
			"agent",
			agentID,
			auth.ClientIP(r),
			map[string]any{
				"agent_name": agentName,
			},
		)

		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		json.NewEncoder(w).Encode(map[string]string{
			"agent_id": agentID,
			"status":   "ACTIVE",
		})
	}
}
