package workflow

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"sync"
	"time"

	"github.com/prasenjit-net/orchestra/internal/egress"
)

// Callback delivery uses a transactional outbox. When a run that has a
// callback URL reaches a terminal state, a row is written to
// workflow_callbacks in the same transaction. Worker nodes deliver due rows
// with retries, so a delivery survives restarts and crashes.

const (
	CallbackStatusPending   = "pending"
	CallbackStatusDelivered = "delivered"
	CallbackStatusFailed    = "failed"

	// callbackClaimDuration is how long a claimed delivery is hidden from other
	// workers. It must exceed callbackRequestTimeout; if a worker dies mid
	// delivery the row becomes due again after this long.
	callbackClaimDuration  = 2 * time.Minute
	callbackRequestTimeout = 30 * time.Second
	callbackBatchSize      = 10
)

// defaultCallbackRetryDelays are the waits after each failed attempt. The
// number of attempts is len(delays)+1.
var defaultCallbackRetryDelays = []time.Duration{5 * time.Second, 15 * time.Second, 45 * time.Second}

type callbackDelivery struct {
	ID          int64
	WorkflowID  string
	CallbackURL string
	EventType   string
	Payload     []byte
	Attempts    int
	MaxAttempts int
}

// SetCallbackURLPolicy installs a check applied to each callback URL at
// delivery time, in addition to the check made when the run was started. A
// URL the policy rejects is marked failed without being contacted. A nil
// policy allows every URL.
func (s *Service) SetCallbackURLPolicy(allows func(callbackURL string) bool) {
	if s == nil {
		return
	}
	s.callbackPolicy = allows
}

func callbackEventType(status string) string {
	return "workflow." + status
}

// enqueueCallbackTx records a callback for a run that has just reached a
// terminal state. It must be called inside the transaction that commits the
// terminal state, after the instance fields have been updated.
func (s *Service) enqueueCallbackTx(ctx context.Context, tx *sql.Tx, instance WorkflowInstance, now time.Time) error {
	if instance.CallbackURL == "" {
		return nil
	}
	body := map[string]any{
		"workflowId":   instance.ID,
		"definitionId": instance.DefinitionID,
		"status":       instance.Status,
		"output":       decodeJSONObject(instance.LastOutput),
		"context":      decodeJSONObject(instance.Context),
		"completedAt":  formatTime(now),
	}
	if instance.LastError != "" {
		body["error"] = instance.LastError
	}
	payload, err := json.Marshal(body)
	if err != nil {
		return fmt.Errorf("encode callback payload: %w", err)
	}

	if _, err := s.execTxQuery(ctx, tx, `
		INSERT INTO workflow_callbacks (
			workflow_id, callback_url, event_type, payload, status, attempts, max_attempts,
			next_attempt_at, last_error, created_at, updated_at, delivered_at
		) VALUES (?, ?, ?, ?, ?, 0, ?, ?, '', ?, ?, NULL)
	`, instance.ID, instance.CallbackURL, callbackEventType(instance.Status), string(payload), CallbackStatusPending,
		len(s.callbackRetryDelays)+1, formatTime(now), formatTime(now), formatTime(now)); err != nil {
		return fmt.Errorf("enqueue workflow callback: %w", err)
	}
	if _, err := s.execTxQuery(ctx, tx,
		`UPDATE workflow_instances SET callback_status = ? WHERE id = ?`,
		CallbackStatusPending, instance.ID); err != nil {
		return fmt.Errorf("mark workflow callback pending: %w", err)
	}
	return nil
}

// notifyCallbacks wakes the callback deliverer. Non-blocking.
func (s *Service) notifyCallbacks() {
	if s == nil {
		return
	}
	select {
	case s.callbackWakeCh <- struct{}{}:
	default:
	}
}

// runCallbackDeliverer delivers due callbacks on every poll tick and whenever
// a new callback is enqueued, until ctx is canceled. HTTP requests run on
// requestCtx so that a forced shutdown can interrupt them.
func (s *Service) runCallbackDeliverer(ctx, requestCtx context.Context) {
	ticker := time.NewTicker(s.cfg.PollInterval)
	defer ticker.Stop()
	for {
		if _, err := s.deliverDueCallbacks(ctx, requestCtx); err != nil && ctx.Err() == nil {
			s.logger.Error("deliver workflow callbacks", "error", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-s.callbackWakeCh:
		case <-ticker.C:
		}
	}
}

// deliverDueCallbacks claims up to callbackBatchSize due callbacks, delivers
// them concurrently, and records each outcome. It returns how many were
// attempted.
func (s *Service) deliverDueCallbacks(ctx, requestCtx context.Context) (int, error) {
	due, err := s.claimDueCallbacks(ctx)
	if err != nil {
		return 0, err
	}
	var wg sync.WaitGroup
	for _, delivery := range due {
		wg.Add(1)
		go func() {
			defer wg.Done()
			deliveryErr := s.attemptCallback(requestCtx, delivery)
			if err := s.recordCallbackResult(context.WithoutCancel(ctx), delivery, deliveryErr); err != nil {
				s.logger.Error("record callback result", "callbackId", delivery.ID, "workflowId", delivery.WorkflowID, "error", err)
			}
		}()
	}
	wg.Wait()
	return len(due), nil
}

func (s *Service) claimDueCallbacks(ctx context.Context) ([]callbackDelivery, error) {
	now := time.Now().UTC()
	rows, err := s.queryDB(ctx, `
		SELECT id, workflow_id, callback_url, event_type, payload, attempts, max_attempts
		FROM workflow_callbacks
		WHERE status = ? AND next_attempt_at <= ?
		ORDER BY next_attempt_at ASC, id ASC
		LIMIT ?
	`, CallbackStatusPending, formatTime(now), callbackBatchSize)
	if err != nil {
		return nil, fmt.Errorf("select due workflow callbacks: %w", err)
	}
	var candidates []callbackDelivery
	for rows.Next() {
		var (
			delivery callbackDelivery
			payload  string
		)
		if err := rows.Scan(&delivery.ID, &delivery.WorkflowID, &delivery.CallbackURL, &delivery.EventType,
			&payload, &delivery.Attempts, &delivery.MaxAttempts); err != nil {
			rows.Close()
			return nil, fmt.Errorf("scan workflow callback: %w", err)
		}
		delivery.Payload = []byte(payload)
		candidates = append(candidates, delivery)
	}
	if err := rows.Close(); err != nil {
		return nil, fmt.Errorf("close workflow callback cursor: %w", err)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate workflow callbacks: %w", err)
	}

	// Claim each row by pushing next_attempt_at past the delivery window. A
	// competing worker that selected the same row matches no rows here.
	claimed := make([]callbackDelivery, 0, len(candidates))
	for _, delivery := range candidates {
		result, err := s.execDBQuery(ctx, `
			UPDATE workflow_callbacks
			SET attempts = attempts + 1, next_attempt_at = ?, updated_at = ?
			WHERE id = ? AND status = ? AND attempts = ?
		`, formatTime(now.Add(callbackClaimDuration)), formatTime(now), delivery.ID, CallbackStatusPending, delivery.Attempts)
		if err != nil {
			return claimed, fmt.Errorf("claim workflow callback %d: %w", delivery.ID, err)
		}
		if affected, err := result.RowsAffected(); err != nil || affected == 0 {
			continue
		}
		delivery.Attempts++
		claimed = append(claimed, delivery)
	}
	return claimed, nil
}

var errCallbackURLRejected = errors.New("callback URL is not allowed by the callback allowlist")

func (s *Service) attemptCallback(ctx context.Context, delivery callbackDelivery) error {
	if s.callbackPolicy != nil && !s.callbackPolicy(delivery.CallbackURL) {
		return errCallbackURLRejected
	}
	ctx, cancel := context.WithTimeout(ctx, callbackRequestTimeout)
	defer cancel()

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, delivery.CallbackURL, bytes.NewReader(delivery.Payload))
	if err != nil {
		return fmt.Errorf("build callback request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Orchestra-Workflow-ID", delivery.WorkflowID)
	req.Header.Set("X-Orchestra-Event", delivery.EventType)
	req.Header.Set("X-Orchestra-Delivery-ID", fmt.Sprintf("%d", delivery.ID))
	req.Header.Set("X-Orchestra-Delivery-Attempt", fmt.Sprintf("%d", delivery.Attempts))

	resp, err := s.callbackClient.Do(req)
	if err != nil {
		return fmt.Errorf("callback request: %w", err)
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10))
	_ = resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("callback returned HTTP %d", resp.StatusCode)
	}
	return nil
}

func (s *Service) recordCallbackResult(ctx context.Context, delivery callbackDelivery, deliveryErr error) error {
	now := time.Now().UTC()
	status := CallbackStatusPending
	nextAttemptAt := now
	lastError := ""
	var deliveredAt any

	switch {
	case deliveryErr == nil:
		status = CallbackStatusDelivered
		deliveredAt = formatTime(now)
	case errors.Is(deliveryErr, errCallbackURLRejected) || errors.Is(deliveryErr, egress.ErrBlocked) ||
		delivery.Attempts >= delivery.MaxAttempts:
		status = CallbackStatusFailed
		lastError = deliveryErr.Error()
	default:
		lastError = deliveryErr.Error()
		if index := delivery.Attempts - 1; index >= 0 && index < len(s.callbackRetryDelays) {
			nextAttemptAt = now.Add(s.callbackRetryDelays[index])
		}
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin callback result transaction: %w", err)
	}
	defer tx.Rollback()
	if _, err := s.execTxQuery(ctx, tx, `
		UPDATE workflow_callbacks
		SET status = ?, next_attempt_at = ?, last_error = ?, delivered_at = ?, updated_at = ?
		WHERE id = ?
	`, status, formatTime(nextAttemptAt), lastError, deliveredAt, formatTime(now), delivery.ID); err != nil {
		return fmt.Errorf("update workflow callback: %w", err)
	}
	if status != CallbackStatusPending {
		if _, err := s.execTxQuery(ctx, tx,
			`UPDATE workflow_instances SET callback_status = ? WHERE id = ?`,
			status, delivery.WorkflowID); err != nil {
			return fmt.Errorf("update workflow callback status: %w", err)
		}
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit callback result transaction: %w", err)
	}

	switch status {
	case CallbackStatusDelivered:
		s.logger.Info("callback delivered", "workflowId", delivery.WorkflowID, "attempt", delivery.Attempts)
	case CallbackStatusFailed:
		s.logger.Error("callback delivery failed permanently", "workflowId", delivery.WorkflowID,
			"attempt", delivery.Attempts, "error", lastError)
	default:
		s.logger.Warn("callback attempt failed; retry scheduled", "workflowId", delivery.WorkflowID,
			"attempt", delivery.Attempts, "nextAttemptAt", formatTime(nextAttemptAt), "error", lastError)
	}
	if status != CallbackStatusPending {
		s.emitLiveEvent(liveEventWorkflowUpdated, "workflow", delivery.WorkflowID, map[string]any{
			"workflowId":     delivery.WorkflowID,
			"callbackStatus": status,
		})
	}
	return nil
}

func newCallbackHTTPClient(transport http.RoundTripper) *http.Client {
	return &http.Client{
		Timeout:   callbackRequestTimeout,
		Transport: transport,
		// Do not follow redirects: a redirect could lead outside the callback
		// allowlist. A 3xx response counts as a failed attempt.
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
}

// ensureCallbackOutbox verifies that the callback outbox table exists. SQLite
// creates it in initSchema; PostgreSQL schemas are applied by
// `orchestra schema --create`, so an upgraded deployment that has not run it
// fails fast with a clear message instead of failing terminal transitions.
func (s *Service) ensureCallbackOutbox(ctx context.Context) error {
	var count int
	if err := s.queryRowDB(ctx, `SELECT COUNT(*) FROM workflow_callbacks WHERE 1 = 0`).Scan(&count); err != nil {
		return fmt.Errorf("workflow_callbacks table is missing; run `orchestra schema --create` to apply schema migrations: %w", err)
	}
	return nil
}
