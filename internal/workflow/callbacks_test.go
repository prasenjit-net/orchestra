package workflow

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/prasenjit-net/orchestra/internal/config"
)

type receivedCallback struct {
	Event   string
	Attempt string
	Body    map[string]any
}

// callbackReceiver is an HTTP endpoint that records callbacks and answers
// with a configurable status code.
type callbackReceiver struct {
	server *httptest.Server
	status atomic.Int32
	mu     sync.Mutex
	got    []receivedCallback
}

func newCallbackReceiver(t *testing.T) *callbackReceiver {
	t.Helper()
	receiver := &callbackReceiver{}
	receiver.status.Store(http.StatusOK)
	receiver.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		receiver.mu.Lock()
		receiver.got = append(receiver.got, receivedCallback{
			Event:   r.Header.Get("X-Orchestra-Event"),
			Attempt: r.Header.Get("X-Orchestra-Delivery-Attempt"),
			Body:    body,
		})
		receiver.mu.Unlock()
		w.WriteHeader(int(receiver.status.Load()))
	}))
	t.Cleanup(receiver.server.Close)
	return receiver
}

func (r *callbackReceiver) received() []receivedCallback {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]receivedCallback(nil), r.got...)
}

func startRunWithCallback(t *testing.T, service *Service, steps []StepDefinition, callbackURL string) WorkflowInstance {
	t.Helper()
	ctx := context.Background()
	definition, err := service.CreateDefinition(ctx, CreateDefinitionInput{Name: "Callback run", Steps: steps})
	if err != nil {
		t.Fatalf("CreateDefinition returned error: %v", err)
	}
	run, err := service.StartWorkflowWithInput(ctx, StartWorkflowInput{
		DefinitionID:  definition.ID,
		CallbackURL:   callbackURL,
		TriggerSource: "webhook",
	})
	if err != nil {
		t.Fatalf("StartWorkflowWithInput returned error: %v", err)
	}
	return run
}

func callbackRow(t *testing.T, service *Service, workflowID string) (status string, attempts int, lastError string) {
	t.Helper()
	if err := service.queryRowDB(context.Background(),
		`SELECT status, attempts, last_error FROM workflow_callbacks WHERE workflow_id = ?`, workflowID,
	).Scan(&status, &attempts, &lastError); err != nil {
		t.Fatalf("read workflow callback row: %v", err)
	}
	return status, attempts, lastError
}

func deliverCallbacksOnce(t *testing.T, service *Service) int {
	t.Helper()
	ctx := context.Background()
	count, err := service.deliverDueCallbacks(ctx, ctx)
	if err != nil {
		t.Fatalf("deliverDueCallbacks returned error: %v", err)
	}
	return count
}

func callbackStatusOf(t *testing.T, service *Service, workflowID string) string {
	t.Helper()
	instance, err := service.GetWorkflow(context.Background(), workflowID)
	if err != nil {
		t.Fatalf("GetWorkflow returned error: %v", err)
	}
	return instance.CallbackStatus
}

// R-05: a completed run's callback is queued in the outbox and delivered.
func TestCallbackDeliveredForCompletedRun(t *testing.T) {
	service := newRegressionTestService(t)
	receiver := newCallbackReceiver(t)
	run := startRunWithCallback(t, service, []StepDefinition{{Name: "work", Activity: "noop"}}, receiver.server.URL)
	runUntilIdle(t, service, 5)

	if status := callbackStatusOf(t, service, run.ID); status != CallbackStatusPending {
		t.Fatalf("expected callback status %q before delivery, got %q", CallbackStatusPending, status)
	}
	if count := deliverCallbacksOnce(t, service); count != 1 {
		t.Fatalf("expected one callback to be attempted, got %d", count)
	}

	got := receiver.received()
	if len(got) != 1 {
		t.Fatalf("expected one callback request, got %d", len(got))
	}
	if got[0].Event != "workflow.completed" || got[0].Body["status"] != StatusCompleted || got[0].Body["workflowId"] != run.ID {
		t.Fatalf("unexpected callback: %+v", got[0])
	}
	if status := callbackStatusOf(t, service, run.ID); status != CallbackStatusDelivered {
		t.Fatalf("expected callback status %q, got %q", CallbackStatusDelivered, status)
	}
	if count := deliverCallbacksOnce(t, service); count != 0 {
		t.Fatalf("expected nothing left to deliver, got %d", count)
	}
}

// R-05: failed and canceled runs also send a callback, so callers waiting on
// one always hear about the outcome.
func TestCallbackSentForFailedAndCanceledRuns(t *testing.T) {
	ctx := context.Background()
	service := newRegressionTestService(t)
	receiver := newCallbackReceiver(t)

	failed := startRunWithCallback(t, service, []StepDefinition{{Name: "boom", Activity: "fail"}}, receiver.server.URL)
	runUntilIdle(t, service, 5)
	canceled := startRunWithCallback(t, service, []StepDefinition{
		{Name: "wait", Activity: "wait-signal", Input: []byte(`{"signal":"go"}`)},
	}, receiver.server.URL)
	runUntilIdle(t, service, 5)
	if _, err := service.CancelWorkflow(ctx, canceled.ID); err != nil {
		t.Fatalf("CancelWorkflow returned error: %v", err)
	}

	if count := deliverCallbacksOnce(t, service); count != 2 {
		t.Fatalf("expected two callbacks to be attempted, got %d", count)
	}
	events := map[string]receivedCallback{}
	for _, callback := range receiver.received() {
		events[callback.Body["workflowId"].(string)] = callback
	}
	if got := events[failed.ID]; got.Event != "workflow.failed" || got.Body["status"] != StatusFailed || got.Body["error"] == nil {
		t.Fatalf("unexpected callback for failed run: %+v", got)
	}
	if got := events[canceled.ID]; got.Event != "workflow.canceled" || got.Body["status"] != StatusCanceled {
		t.Fatalf("unexpected callback for canceled run: %+v", got)
	}
}

// R-05: failed attempts are retried with the configured delays, then the
// callback is marked failed.
func TestCallbackRetriesThenFails(t *testing.T) {
	service := newRegressionTestService(t)
	service.callbackRetryDelays = []time.Duration{0, 0}
	receiver := newCallbackReceiver(t)
	receiver.status.Store(http.StatusInternalServerError)
	run := startRunWithCallback(t, service, []StepDefinition{{Name: "work", Activity: "noop"}}, receiver.server.URL)
	runUntilIdle(t, service, 5)

	deliverCallbacksOnce(t, service)
	status, attempts, lastError := callbackRow(t, service, run.ID)
	if status != CallbackStatusPending || attempts != 1 || lastError == "" {
		t.Fatalf("expected a retry to be scheduled after the first failure, got status=%q attempts=%d error=%q", status, attempts, lastError)
	}

	deliverCallbacksOnce(t, service)
	deliverCallbacksOnce(t, service)
	status, attempts, _ = callbackRow(t, service, run.ID)
	if status != CallbackStatusFailed || attempts != 3 {
		t.Fatalf("expected the callback to fail after 3 attempts, got status=%q attempts=%d", status, attempts)
	}
	if got := len(receiver.received()); got != 3 {
		t.Fatalf("expected 3 requests, got %d", got)
	}
	if status := callbackStatusOf(t, service, run.ID); status != CallbackStatusFailed {
		t.Fatalf("expected run callback status %q, got %q", CallbackStatusFailed, status)
	}
	if count := deliverCallbacksOnce(t, service); count != 0 {
		t.Fatalf("expected no further attempts, got %d", count)
	}
}

// R-05: a callback queued before a restart is delivered by the next process.
func TestCallbackSurvivesRestart(t *testing.T) {
	receiver := newCallbackReceiver(t)
	cfg := config.Default()
	cfg.Workflow.DatabasePath = filepath.Join(t.TempDir(), "workflows.db")
	cfg.Workflow.Egress.AllowCIDRs = loopbackCIDRs
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))

	first, err := NewService(cfg.Workflow, cfg.AI, logger)
	if err != nil {
		t.Fatalf("NewService returned error: %v", err)
	}
	run := startRunWithCallback(t, first, []StepDefinition{{Name: "work", Activity: "noop"}}, receiver.server.URL)
	runUntilIdle(t, first, 5)
	if err := first.Close(); err != nil {
		t.Fatalf("Close returned error: %v", err)
	}

	second, err := NewService(cfg.Workflow, cfg.AI, logger)
	if err != nil {
		t.Fatalf("NewService (restart) returned error: %v", err)
	}
	t.Cleanup(func() { _ = second.Close() })
	if count := deliverCallbacksOnce(t, second); count != 1 {
		t.Fatalf("expected the queued callback to be delivered after restart, got %d", count)
	}
	if status := callbackStatusOf(t, second, run.ID); status != CallbackStatusDelivered {
		t.Fatalf("expected callback status %q, got %q", CallbackStatusDelivered, status)
	}
}

// R-05: a URL rejected by the delivery-time policy fails without being contacted.
func TestCallbackPolicyRejectsURLAtDelivery(t *testing.T) {
	service := newRegressionTestService(t)
	service.SetCallbackURLPolicy(func(string) bool { return false })
	receiver := newCallbackReceiver(t)
	run := startRunWithCallback(t, service, []StepDefinition{{Name: "work", Activity: "noop"}}, receiver.server.URL)
	runUntilIdle(t, service, 5)

	deliverCallbacksOnce(t, service)
	if got := len(receiver.received()); got != 0 {
		t.Fatalf("expected no request to a rejected URL, got %d", got)
	}
	if status, _, lastError := callbackRow(t, service, run.ID); status != CallbackStatusFailed || lastError == "" {
		t.Fatalf("expected the callback to fail with a reason, got status=%q error=%q", status, lastError)
	}
}

// R-05: redirects are not followed, since they could leave the allowlist.
func TestCallbackDoesNotFollowRedirects(t *testing.T) {
	service := newRegressionTestService(t)
	service.callbackRetryDelays = nil
	target := newCallbackReceiver(t)
	redirector := httptest.NewServer(http.RedirectHandler(target.server.URL, http.StatusFound))
	t.Cleanup(redirector.Close)
	run := startRunWithCallback(t, service, []StepDefinition{{Name: "work", Activity: "noop"}}, redirector.URL)
	runUntilIdle(t, service, 5)

	deliverCallbacksOnce(t, service)
	if got := len(target.received()); got != 0 {
		t.Fatalf("expected the redirect not to be followed, got %d requests at the target", got)
	}
	if status, _, _ := callbackRow(t, service, run.ID); status != CallbackStatusFailed {
		t.Fatalf("expected the callback to fail, got %q", status)
	}
}

// R-05: the worker pool delivers callbacks without an explicit call.
func TestWorkerPoolDeliversCallbacks(t *testing.T) {
	service := newPoolTestService(t)
	receiver := newCallbackReceiver(t)
	run := startRunWithCallback(t, service, []StepDefinition{{Name: "work", Activity: "noop"}}, receiver.server.URL)

	ctx, stop := context.WithCancel(context.Background())
	service.Start(ctx, 2)
	t.Cleanup(func() {
		stop()
		_ = service.Shutdown(context.Background())
	})
	waitForCondition(t, 3*time.Second, "the callback to be delivered", func() bool {
		return callbackStatusOf(t, service, run.ID) == CallbackStatusDelivered
	})
	if got := receiver.received(); len(got) != 1 || got[0].Attempt != "1" {
		t.Fatalf("expected exactly one delivery on the first attempt, got %+v", got)
	}
}

// R-10: with the default egress policy, a callback to a loopback address is
// refused at connect time and fails permanently instead of being retried.
func TestCallbackToBlockedAddressFailsWithoutRetry(t *testing.T) {
	service := newRegressionTestServiceWith(t, func(cfg *config.WorkflowConfig) {
		cfg.Egress.AllowCIDRs = nil
	})
	receiver := newCallbackReceiver(t)
	run := startRunWithCallback(t, service, []StepDefinition{{Name: "work", Activity: "noop"}}, receiver.server.URL)
	runUntilIdle(t, service, 5)

	deliverCallbacksOnce(t, service)
	if got := len(receiver.received()); got != 0 {
		t.Fatalf("expected no request to reach a blocked address, got %d", got)
	}
	status, attempts, lastError := callbackRow(t, service, run.ID)
	if status != CallbackStatusFailed || attempts != 1 || !strings.Contains(lastError, "egress policy") {
		t.Fatalf("expected a single failed attempt citing the egress policy, got status=%q attempts=%d error=%q", status, attempts, lastError)
	}
}
