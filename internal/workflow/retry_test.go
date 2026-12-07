package workflow

import (
	"context"
	"testing"
	"time"
)

func TestRetryDelay(t *testing.T) {
	fixedRandom := func(value float64) func() float64 { return func() float64 { return value } }
	cases := []struct {
		name    string
		policy  RetryPolicy
		attempt int
		random  float64
		want    time.Duration
	}{
		{"fixed backoff stays fixed", RetryPolicy{BackoffSeconds: 5}, 4, 0, 5 * time.Second},
		{"multiplier 1 stays fixed", RetryPolicy{BackoffSeconds: 5, BackoffMultiplier: 1}, 4, 0, 5 * time.Second},
		{"first retry waits the base", RetryPolicy{BackoffSeconds: 2, BackoffMultiplier: 2}, 1, 0, 2 * time.Second},
		{"grows exponentially", RetryPolicy{BackoffSeconds: 2, BackoffMultiplier: 2}, 4, 0, 16 * time.Second},
		{"capped by maxBackoffSeconds", RetryPolicy{BackoffSeconds: 2, BackoffMultiplier: 2, MaxBackoffSeconds: 10}, 6, 0, 10 * time.Second},
		{"capped at 24h without a max", RetryPolicy{BackoffSeconds: 60, BackoffMultiplier: 10}, 500, 0, 24 * time.Hour},
		{"jitter lower bound is half", RetryPolicy{BackoffSeconds: 10, Jitter: true}, 1, 0, 5 * time.Second},
		{"jitter upper end approaches full", RetryPolicy{BackoffSeconds: 10, Jitter: true}, 1, 0.999, 9995 * time.Millisecond},
		{"zero backoff stays zero with jitter", RetryPolicy{Jitter: true}, 3, 0.5, 0},
		{"attempt below 1 treated as 1", RetryPolicy{BackoffSeconds: 3, BackoffMultiplier: 3}, 0, 0, 3 * time.Second},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := retryDelay(tc.policy, tc.attempt, fixedRandom(tc.random)); got != tc.want {
				t.Fatalf("retryDelay = %s, want %s", got, tc.want)
			}
		})
	}
}

func TestValidateRetryPolicy(t *testing.T) {
	valid := []RetryPolicy{
		{MaxAttempts: 3},
		{BackoffSeconds: 5, BackoffMultiplier: 2, MaxBackoffSeconds: 300, Jitter: true},
		{BackoffSeconds: 5, BackoffMultiplier: 1},
	}
	for _, policy := range valid {
		if err := validateRetryPolicy(policy); err != nil {
			t.Errorf("expected %+v to be valid, got %v", policy, err)
		}
	}
	invalid := []RetryPolicy{
		{BackoffSeconds: -1},
		{MaxBackoffSeconds: -1},
		{BackoffMultiplier: 0.5},
		{BackoffMultiplier: 11},
	}
	for _, policy := range invalid {
		if err := validateRetryPolicy(policy); err == nil {
			t.Errorf("expected %+v to be rejected", policy)
		}
	}
}

// I-02: a failing step with exponential backoff schedules each retry further
// out, and the definition round-trips the new policy fields.
func TestRetryBackoffGrowsBetweenAttempts(t *testing.T) {
	ctx := context.Background()
	service := newRegressionTestService(t)
	definition, err := service.CreateDefinition(ctx, CreateDefinitionInput{
		Name: "Exponential retries",
		Steps: []StepDefinition{{
			Name: "flaky", Activity: "fail",
			Retry: RetryPolicy{MaxAttempts: 4, BackoffSeconds: 10, BackoffMultiplier: 3, MaxBackoffSeconds: 60},
		}},
	})
	if err != nil {
		t.Fatalf("CreateDefinition returned error: %v", err)
	}
	stored := definition.Document.Steps[0].Retry
	if stored.BackoffMultiplier != 3 || stored.MaxBackoffSeconds != 60 {
		t.Fatalf("expected the retry policy to be stored, got %+v", stored)
	}
	run, err := service.StartWorkflow(ctx, definition.ID)
	if err != nil {
		t.Fatalf("StartWorkflow returned error: %v", err)
	}

	// Expected waits after attempts 1, 2, 3: 10s, 30s, then 90s capped to 60s.
	for _, want := range []time.Duration{10 * time.Second, 30 * time.Second, 60 * time.Second} {
		failAndCheckRetryWait(t, service, run.ID, want)
	}
	if _, err := service.RunOnce(ctx); err != nil {
		t.Fatalf("RunOnce returned error: %v", err)
	}
	if status := runStatus(t, service, run.ID); status != StatusFailed {
		t.Fatalf("expected the run to fail after 4 attempts, got %q", status)
	}
}

// failAndCheckRetryWait runs the failing step once, checks that its retry is
// scheduled about want from now, then makes that retry due immediately.
func failAndCheckRetryWait(t *testing.T, service *Service, workflowID string, want time.Duration) {
	t.Helper()
	ctx := context.Background()
	before := time.Now().UTC()
	if _, err := service.RunOnce(ctx); err != nil {
		t.Fatalf("RunOnce returned error: %v", err)
	}
	task := tasksForRun(t, service, workflowID)[0]
	if task.Status != StatusPending {
		t.Fatalf("expected a retry to be scheduled, got status %q", task.Status)
	}
	if wait := task.RunAt.Sub(before); wait < want || wait > want+2*time.Second {
		t.Fatalf("expected a wait of about %s, got %s", want, wait)
	}
	if _, err := service.execDBQuery(ctx, `UPDATE workflow_tasks SET run_at = ? WHERE id = ?`, formatTime(time.Now().UTC()), task.ID); err != nil {
		t.Fatalf("make retry due: %v", err)
	}
}
