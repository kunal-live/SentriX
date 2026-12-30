package notifications

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type jobRow struct {
	ID          string
	ChannelID   string
	Status      string
	Attempts    int
	MaxAttempts int
	Payload     []byte
}

func StartWorker(ctx context.Context, pool *pgxpool.Pool) {
	slog.Info("notification worker started")

	ticker := time.NewTicker(5 * time.Second)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			slog.Info("notification worker stopped")
			return
		case <-ticker.C:
			processDueJobs(ctx, pool)
		}
	}
}

func processDueJobs(ctx context.Context, pool *pgxpool.Pool) {
	if _, err := pool.Exec(ctx, `
		UPDATE notification_jobs
		SET status = 'FAILED', last_error = COALESCE(last_error, 'max attempts exhausted'), updated_at = NOW()
		WHERE status IN ('PENDING', 'RETRYING') AND attempts >= max_attempts
	`); err != nil {
		slog.Error("failed to sweep exhausted notification jobs", "error", err)
	}

	for range 20 {
		processed, err := deliverNextJob(ctx, pool)
		if err != nil {
			slog.Error("failed to process notification job", "error", err)
			return
		}
		if !processed {
			return
		}
	}
}

// The row lock is the delivery claim. Only the worker that owns the lock
// sends the request, and a disconnected worker releases the claim.
func deliverNextJob(ctx context.Context, pool *pgxpool.Pool) (bool, error) {
	tx, err := pool.Begin(ctx)
	if err != nil {
		return false, err
	}
	defer tx.Rollback(ctx)

	var job jobRow
	err = tx.QueryRow(ctx, `
		SELECT id, channel_id, status, attempts, max_attempts, payload
		FROM notification_jobs
		WHERE status IN ('PENDING', 'RETRYING')
		  AND attempts < max_attempts AND next_attempt_at <= NOW()
		ORDER BY next_attempt_at, id
		LIMIT 1 FOR UPDATE SKIP LOCKED
	`).Scan(&job.ID, &job.ChannelID, &job.Status, &job.Attempts, &job.MaxAttempts, &job.Payload)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	processJob(ctx, tx, job)
	return true, tx.Commit(ctx)
}

func processJob(ctx context.Context, tx pgx.Tx, job jobRow) {
	var channelType string
	var enabled bool
	var config []byte

	err := tx.QueryRow(ctx, `
		SELECT type, enabled, config
		FROM notification_channels
		WHERE id = $1
	`, job.ChannelID).Scan(&channelType, &enabled, &config)

	if err != nil {
		markJobFailed(ctx, tx, job, "notification channel not found", 0)
		return
	}

	if !enabled {
		markJobFailed(ctx, tx, job, "notification channel disabled", 0)
		return
	}

	if channelType != "WEBHOOK" {
		markJobFailed(ctx, tx, job, "unsupported notification channel type", 0)
		return
	}

	var cfg struct {
		URL string `json:"url"`
	}

	if err := json.Unmarshal(config, &cfg); err != nil || cfg.URL == "" {
		markJobFailed(ctx, tx, job, "invalid webhook configuration", 0)
		return
	}

	statusCode, err := sendWebhook(ctx, cfg.URL, job.Payload, job.ID)

	if err == nil {
		if !canTransitionNotificationJob(job.Status, "SENT") {
			slog.Error("notification worker rejected invalid job transition", "job_id", job.ID, "from", job.Status, "to", "SENT")
			return
		}
		tag, updateErr := tx.Exec(ctx, `
			UPDATE notification_jobs
			SET
				status = 'SENT',
				attempts = attempts + 1,
				last_error = NULL,
				updated_at = NOW()
			WHERE id = $1 AND status = $2
		`, job.ID, job.Status)

		if updateErr != nil {
			slog.Error("failed to mark notification job sent", "error", updateErr)
			return
		}
		if tag.RowsAffected() == 0 {
			return
		}

		insertDelivery(ctx, tx, job.ID, "SUCCESS", statusCode, "")
		return
	}

	job.Attempts++

	newStatus := "RETRYING"
	if job.Attempts >= job.MaxAttempts {
		newStatus = "FAILED"
	}
	if !canTransitionNotificationJob(job.Status, newStatus) {
		slog.Error("notification worker rejected invalid job transition", "job_id", job.ID, "from", job.Status, "to", newStatus)
		return
	}

	delaySeconds := 30 * (1 << (job.Attempts - 1))
	nextAttempt := time.Now().Add(time.Duration(delaySeconds) * time.Second)

	tag, updateErr := tx.Exec(ctx, `
		UPDATE notification_jobs
		SET
			status = $2,
			attempts = $3,
			last_error = $4,
			next_attempt_at = $5,
			updated_at = NOW()
		WHERE id = $1 AND status = $6
	`, job.ID, newStatus, job.Attempts, err.Error(), nextAttempt, job.Status)

	if updateErr != nil {
		slog.Error("failed to update failed notification job", "error", updateErr)
		return
	}
	if tag.RowsAffected() == 0 {
		return
	}

	insertDelivery(ctx, tx, job.ID, "FAILED", statusCode, err.Error())
}

func sendWebhook(ctx context.Context, url string, payload []byte, deliveryID string) (int, error) {
	reqCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()

	req, err := http.NewRequestWithContext(
		reqCtx,
		http.MethodPost,
		url,
		bytes.NewReader(payload),
	)

	if err != nil {
		return 0, err
	}

	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "SentriX-Notifier")
	if deliveryID != "" {
		req.Header.Set("X-SentriX-Delivery-ID", deliveryID)
	}

	dialer := &net.Dialer{Timeout: 5 * time.Second}
	transport := &http.Transport{
		DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			host, _, err := net.SplitHostPort(addr)
			if err != nil {
				return nil, err
			}
			ips, err := net.DefaultResolver.LookupIP(ctx, "ip", host)
			if err != nil {
				return nil, err
			}
			for _, ip := range ips {
				if isDisallowedIP(ip) {
					return nil, fmt.Errorf("SSRF protection blocked dial to %s (%s)", host, ip)
				}
			}
			return dialer.DialContext(ctx, network, addr)
		},
	}

	client := &http.Client{Transport: transport}

	resp, err := client.Do(req)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()

	_, _ = io.Copy(io.Discard, resp.Body)

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return resp.StatusCode, fmt.Errorf("unexpected webhook status: %d", resp.StatusCode)
	}

	return resp.StatusCode, nil
}

func markJobFailed(ctx context.Context, tx pgx.Tx, job jobRow, reason string, httpStatus int) {
	if !canTransitionNotificationJob(job.Status, "FAILED") {
		slog.Error("notification worker rejected invalid job transition", "job_id", job.ID, "from", job.Status, "to", "FAILED")
		return
	}
	tag, err := tx.Exec(ctx, `
		UPDATE notification_jobs
		SET
			status = 'FAILED',
			attempts = max_attempts,
			last_error = $2,
			updated_at = NOW()
		WHERE id = $1 AND status IN ('PENDING', 'RETRYING')
	`, job.ID, reason)

	if err != nil {
		slog.Error("failed to mark notification job failed", "error", err)
		return
	}
	if tag.RowsAffected() == 0 {
		return
	}

	insertDelivery(ctx, tx, job.ID, "FAILED", httpStatus, reason)
}

func insertDelivery(ctx context.Context, tx pgx.Tx, jobID string, status string, httpStatus int, errMsg string) {
	var httpStatusValue interface{}
	if httpStatus != 0 {
		httpStatusValue = httpStatus
	}

	_, err := tx.Exec(ctx, `
		INSERT INTO notification_deliveries (
			job_id,
			status,
			http_status,
			error
		) VALUES (
			$1, $2, $3, $4
		)
	`, jobID, status, httpStatusValue, errMsg)

	if err != nil {
		slog.Error("failed to insert notification delivery", "error", err)
	}
}
