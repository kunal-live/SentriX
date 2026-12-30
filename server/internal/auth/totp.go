package auth

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha1"
	"crypto/subtle"
	"encoding/base32"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// RFC 6238 time-based one-time passwords (Google Authenticator, Authy,
// Microsoft Authenticator, 1Password, ...): SHA-1, 6 digits, 30-second steps.

const (
	totpPeriod = 30
	totpDigits = 6
	totpIssuer = "SentriX"
)

var b32 = base32.StdEncoding.WithPadding(base32.NoPadding)

// GenerateTOTPSecret returns a new random 160-bit base32 secret.
func GenerateTOTPSecret() (string, error) {
	buf := make([]byte, 20)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return b32.EncodeToString(buf), nil
}

// TOTPCode returns the code for a given 30-second step.
func TOTPCode(secret string, step int64) (string, error) {
	key, err := b32.DecodeString(strings.ToUpper(strings.ReplaceAll(secret, " ", "")))
	if err != nil {
		return "", err
	}
	var msg [8]byte
	binary.BigEndian.PutUint64(msg[:], uint64(step))
	mac := hmac.New(sha1.New, key)
	mac.Write(msg[:])
	sum := mac.Sum(nil)
	off := sum[len(sum)-1] & 0x0f
	bin := binary.BigEndian.Uint32(sum[off:off+4]) & 0x7fffffff
	return fmt.Sprintf("%0*d", totpDigits, bin%1000000), nil
}

// VerifyTOTP checks a code against the current step ±1 (clock drift). It
// returns the matched step, which must be newer than lastStep so a code
// can't be used twice.
func VerifyTOTP(secret, code string, lastStep int64, now time.Time) (int64, bool) {
	code = strings.ReplaceAll(strings.TrimSpace(code), " ", "")
	if len(code) != totpDigits {
		return 0, false
	}
	cur := now.Unix() / totpPeriod
	for _, step := range []int64{cur - 1, cur, cur + 1} {
		if step <= lastStep {
			continue
		}
		want, err := TOTPCode(secret, step)
		if err != nil {
			return 0, false
		}
		if subtle.ConstantTimeCompare([]byte(want), []byte(code)) == 1 {
			return step, true
		}
	}
	return 0, false
}

func otpauthURL(email, secret string) string {
	label := url.PathEscape(totpIssuer + ":" + email)
	q := url.Values{}
	q.Set("secret", secret)
	q.Set("issuer", totpIssuer)
	q.Set("algorithm", "SHA1")
	q.Set("digits", "6")
	q.Set("period", "30")
	return "otpauth://totp/" + label + "?" + q.Encode()
}

// consumeTOTPStep records the step as used. It fails if another request
// already used this (or a later) step.
func consumeTOTPStep(ctx context.Context, pool *pgxpool.Pool, userID string, step int64) bool {
	tag, err := pool.Exec(ctx, `UPDATE users SET totp_last_step = $2 WHERE id = $1 AND totp_last_step < $2`, userID, step)
	return err == nil && tag.RowsAffected() == 1
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

// GET /api/v1/auth/2fa
func HandleTOTPStatus(pool *pgxpool.Pool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		user := GetUser(r)
		if user == nil {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		var enabled bool
		if err := pool.QueryRow(r.Context(), `SELECT totp_enabled FROM users WHERE id = $1`, user.ID).Scan(&enabled); err != nil {
			http.Error(w, "database error", http.StatusInternalServerError)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"enabled": enabled})
	}
}

// POST /api/v1/auth/2fa/setup — creates a new (not yet active) secret.
func HandleTOTPSetup(pool *pgxpool.Pool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		user := GetUser(r)
		if user == nil {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		secret, err := GenerateTOTPSecret()
		if err != nil {
			http.Error(w, "failed to generate secret", http.StatusInternalServerError)
			return
		}
		err = pool.QueryRow(r.Context(), `
			UPDATE users SET totp_secret = COALESCE(NULLIF(totp_secret, ''), $2), updated_at = NOW()
			WHERE id = $1 AND totp_enabled = false
			RETURNING totp_secret
		`, user.ID, secret).Scan(&secret)
		if errors.Is(err, pgx.ErrNoRows) {
			http.Error(w, "two-factor login is already enabled; disable it first", http.StatusConflict)
			return
		}
		if err != nil {
			http.Error(w, "database error", http.StatusInternalServerError)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"secret":      secret,
			"otpauth_url": otpauthURL(user.Email, secret),
		})
	}
}

type totpCodeRequest struct {
	Code     string `json:"code"`
	Password string `json:"password"`
}

// POST /api/v1/auth/2fa/enable {code}
func HandleTOTPEnable(pool *pgxpool.Pool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		user := GetUser(r)
		if user == nil {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		var req totpCodeRequest
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&req); err != nil {
			http.Error(w, "invalid JSON", http.StatusBadRequest)
			return
		}
		var secret *string
		var enabled bool
		var lastStep int64
		err := pool.QueryRow(r.Context(), `SELECT totp_secret, totp_enabled, totp_last_step FROM users WHERE id = $1`,
			user.ID).Scan(&secret, &enabled, &lastStep)
		if err != nil {
			http.Error(w, "database error", http.StatusInternalServerError)
			return
		}
		if enabled {
			http.Error(w, "two-factor login is already enabled", http.StatusConflict)
			return
		}
		if secret == nil || *secret == "" {
			http.Error(w, "start setup first", http.StatusBadRequest)
			return
		}
		step, ok := VerifyTOTP(*secret, req.Code, lastStep, time.Now())
		if !ok {
			http.Error(w, "that code is not valid; check the time on your phone and try the next code", http.StatusBadRequest)
			return
		}
		tag, err := pool.Exec(r.Context(), `
			UPDATE users SET totp_enabled = true, totp_last_step = $2, updated_at = NOW()
			WHERE id = $1 AND NOT totp_enabled AND totp_secret = $3 AND totp_last_step < $2
		`, user.ID, step, *secret)
		if err != nil {
			http.Error(w, "database error", http.StatusInternalServerError)
			return
		}
		if tag.RowsAffected() == 0 {
			http.Error(w, "two-factor setup changed; refresh and try again", http.StatusConflict)
			return
		}
		WriteAudit(r.Context(), pool, &user.ID, "auth.2fa_enabled", "user", user.ID, ClientIP(r), map[string]any{"email": user.Email})
		writeJSON(w, http.StatusOK, map[string]any{"enabled": true})
	}
}

// POST /api/v1/auth/2fa/disable {password, code}
func HandleTOTPDisable(pool *pgxpool.Pool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		user := GetUser(r)
		if user == nil {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		var req totpCodeRequest
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&req); err != nil {
			http.Error(w, "invalid JSON", http.StatusBadRequest)
			return
		}
		var hash string
		var secret *string
		var enabled bool
		var lastStep int64
		err := pool.QueryRow(r.Context(), `
			SELECT password_hash, totp_secret, totp_enabled, totp_last_step FROM users WHERE id = $1
		`, user.ID).Scan(&hash, &secret, &enabled, &lastStep)
		if err != nil {
			http.Error(w, "database error", http.StatusInternalServerError)
			return
		}
		if !enabled || secret == nil {
			writeJSON(w, http.StatusOK, map[string]any{"enabled": false})
			return
		}
		if ok, err := VerifyPassword(req.Password, hash); err != nil || !ok {
			http.Error(w, "password is incorrect", http.StatusUnauthorized)
			return
		}
		step, ok := VerifyTOTP(*secret, req.Code, lastStep, time.Now())
		if !ok {
			http.Error(w, "two-factor code is not valid", http.StatusUnauthorized)
			return
		}
		tag, err := pool.Exec(r.Context(), `
			UPDATE users SET totp_enabled = false, totp_secret = NULL, totp_last_step = $2, updated_at = NOW()
			WHERE id = $1 AND totp_enabled AND totp_last_step < $2 AND totp_secret = $3 AND password_hash = $4
		`, user.ID, step, *secret, hash)
		if err != nil {
			http.Error(w, "database error", http.StatusInternalServerError)
			return
		}
		if tag.RowsAffected() == 0 {
			http.Error(w, "two-factor settings changed; refresh and try again", http.StatusConflict)
			return
		}
		WriteAudit(r.Context(), pool, &user.ID, "auth.2fa_disabled", "user", user.ID, ClientIP(r), map[string]any{"email": user.Email})
		writeJSON(w, http.StatusOK, map[string]any{"enabled": false})
	}
}
