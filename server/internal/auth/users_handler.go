package auth

import (
	"encoding/json"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
)

type createUserRequest struct {
	Email    string `json:"email"`
	Password string `json:"password"`
	Role     string `json:"role"`
}

type userListItem struct {
	ID          string     `json:"id"`
	Email       string     `json:"email"`
	Role        string     `json:"role"`
	Status      string     `json:"status"`
	CreatedAt   time.Time  `json:"created_at"`
	LastLoginAt *time.Time `json:"last_login_at"`
}

// GET /api/v1/users
func HandleListUsers(pool *pgxpool.Pool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		rows, err := pool.Query(r.Context(), `
			SELECT
				id,
				email,
				role,
				status,
				created_at,
				last_login_at
			FROM users
			WHERE status = 'ACTIVE'
			ORDER BY created_at DESC
		`)

		if err != nil {
			http.Error(w, "database query failed", http.StatusInternalServerError)
			return
		}
		defer rows.Close()

		users := []userListItem{}

		for rows.Next() {
			var user userListItem

			err := rows.Scan(
				&user.ID,
				&user.Email,
				&user.Role,
				&user.Status,
				&user.CreatedAt,
				&user.LastLoginAt,
			)

			if err != nil {
				http.Error(w, "scan failed", http.StatusInternalServerError)
				return
			}

			users = append(users, user)
		}

		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(users)
	}
}

// DELETE /api/v1/users/{userID}
// Disable a member instead of hard-deleting it so historical foreign keys and
// audit records remain valid. Active refresh tokens are revoked immediately.
func HandleDeleteUser(pool *pgxpool.Pool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		actor := GetUser(r)
		if actor == nil {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		if actor.Role != "ADMIN" {
			http.Error(w, "forbidden: only administrators can remove users", http.StatusForbidden)
			return
		}

		userID := chi.URLParam(r, "userID")
		if _, err := uuid.Parse(userID); err != nil {
			http.Error(w, "invalid user ID", http.StatusBadRequest)
			return
		}
		if userID == actor.ID {
			http.Error(w, "you cannot remove your own account", http.StatusConflict)
			return
		}

		ctx := r.Context()
		tx, err := pool.Begin(ctx)
		if err != nil {
			http.Error(w, "database error", http.StatusInternalServerError)
			return
		}
		defer tx.Rollback(ctx)

		// Lock active administrators in a stable order so concurrent removals
		// cannot both pass the last-admin check.
		adminRows, err := tx.Query(ctx, `
			SELECT id FROM users
			WHERE role = 'ADMIN' AND status = 'ACTIVE'
			ORDER BY id FOR UPDATE
		`)
		if err != nil {
			http.Error(w, "database error", http.StatusInternalServerError)
			return
		}
		activeAdminCount := 0
		for adminRows.Next() {
			var id string
			if err := adminRows.Scan(&id); err != nil {
				adminRows.Close()
				http.Error(w, "database error", http.StatusInternalServerError)
				return
			}
			activeAdminCount++
		}
		if err := adminRows.Err(); err != nil {
			adminRows.Close()
			http.Error(w, "database error", http.StatusInternalServerError)
			return
		}
		adminRows.Close()

		var targetRole, targetStatus string
		err = tx.QueryRow(ctx, `
			SELECT role, status FROM users WHERE id = $1 FOR UPDATE
		`, userID).Scan(&targetRole, &targetStatus)
		if err != nil {
			http.Error(w, "user not found", http.StatusNotFound)
			return
		}
		if targetStatus != "ACTIVE" {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		if targetRole == "ADMIN" && activeAdminCount <= 1 {
			http.Error(w, "cannot remove the last active administrator", http.StatusConflict)
			return
		}

		if _, err := tx.Exec(ctx, `
			UPDATE users SET status = 'DISABLED', updated_at = NOW()
			WHERE id = $1 AND status = 'ACTIVE'
		`, userID); err != nil {
			http.Error(w, "failed to remove user", http.StatusInternalServerError)
			return
		}
		if _, err := tx.Exec(ctx, `
			UPDATE refresh_tokens SET revoked_at = NOW()
			WHERE user_id = $1 AND revoked_at IS NULL
		`, userID); err != nil {
			http.Error(w, "failed to revoke user sessions", http.StatusInternalServerError)
			return
		}
		if err := tx.Commit(ctx); err != nil {
			http.Error(w, "failed to remove user", http.StatusInternalServerError)
			return
		}

		WriteAudit(ctx, pool, &actor.ID, "user.disable", "user", userID, ClientIP(r), map[string]any{
			"role": targetRole,
		})
		w.WriteHeader(http.StatusNoContent)
	}
}

// POST /api/v1/users
func HandleCreateUser(pool *pgxpool.Pool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		actor := GetUser(r)
		if actor == nil {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}

		if actor.Role != "ADMIN" {
			http.Error(w, "forbidden: only administrators can invite or create users", http.StatusForbidden)
			return
		}

		var req createUserRequest

		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, "invalid JSON", http.StatusBadRequest)
			return
		}

		if req.Email == "" || req.Password == "" {
			http.Error(w, "email and password are required", http.StatusBadRequest)
			return
		}

		if len(req.Password) < 8 {
			http.Error(w, "password must be at least 8 characters", http.StatusBadRequest)
			return
		}

		if req.Role == "" {
			req.Role = "VIEWER"
		}

		if req.Role != "ADMIN" && req.Role != "OPERATOR" && req.Role != "VIEWER" {
			http.Error(w, "invalid role", http.StatusBadRequest)
			return
		}

		if req.Role == "ADMIN" && actor.Role != "ADMIN" {
			http.Error(w, "forbidden: non-administrators cannot grant or invite ADMIN role", http.StatusForbidden)
			return
		}

		passwordHash, err := HashPassword(req.Password)
		if err != nil {
			http.Error(w, "failed to hash password", http.StatusInternalServerError)
			return
		}

		id := uuid.New()

		_, err = pool.Exec(r.Context(), `
			INSERT INTO users (
				id,
				email,
				password_hash,
				role,
				status
			) VALUES (
				$1, lower($2), $3, $4, 'ACTIVE'
			)
		`, id, req.Email, passwordHash, req.Role)

		if err != nil {
			http.Error(w, "failed to create user", http.StatusInternalServerError)
			return
		}

		var actorID *string
		if actor != nil {
			actorID = &actor.ID
		}

		WriteAudit(
			r.Context(),
			pool,
			actorID,
			"user.create",
			"user",
			id.String(),
			ClientIP(r),
			map[string]any{
				"email": req.Email,
				"role":  req.Role,
			},
		)

		w.WriteHeader(http.StatusCreated)
		json.NewEncoder(w).Encode(map[string]string{
			"id": id.String(),
		})
	}
}
