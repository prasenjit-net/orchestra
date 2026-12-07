package workflow

// Regression tests for defects recorded in design/reviews/2026-12-07-code-review.md.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/prasenjit-net/orchestra/internal/config"
)

// loopbackCIDRs lets tests reach httptest servers through the egress policy.
var loopbackCIDRs = []string{"127.0.0.0/8", "::1/128"}

func newRegressionTestService(t *testing.T) *Service {
	t.Helper()
	return newRegressionTestServiceWith(t, nil)
}

func newRegressionTestServiceWith(t *testing.T, configure func(*config.WorkflowConfig)) *Service {
	t.Helper()
	cfg := config.Default()
	cfg.Workflow.DatabasePath = filepath.Join(t.TempDir(), "workflows.db")
	// Test HTTP servers (callbacks, HTTP steps) listen on loopback, which the
	// default egress policy blocks.
	cfg.Workflow.Egress.AllowCIDRs = loopbackCIDRs
	if configure != nil {
		configure(&cfg.Workflow)
	}
	service, err := NewService(cfg.Workflow, cfg.AI, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatalf("NewService returned error: %v", err)
	}
	t.Cleanup(func() { _ = service.Close() })
	return service
}

func runUntilIdle(t *testing.T, service *Service, maxPasses int) {
	t.Helper()
	for i := 0; i < maxPasses; i++ {
		processed, err := service.RunOnce(context.Background())
		if err != nil {
			t.Fatalf("RunOnce returned error: %v", err)
		}
		if !processed {
			return
		}
	}
	t.Fatalf("worker still had work after %d passes", maxPasses)
}

// interferingActivity runs an operator action against its own run while it is
// executing, then returns the configured result, simulating a late result.
type interferingActivity struct {
	name      string
	interfere func(ctx context.Context, req ActivityExecutionRequest) error
	fail      bool
}

func (a interferingActivity) Descriptor() ActivityDescriptor {
	return ActivityDescriptor{Name: a.name}
}

func (a interferingActivity) Execute(ctx context.Context, req ActivityExecutionRequest) (ActivityResult, error) {
	if err := a.interfere(ctx, req); err != nil {
		return ActivityResult{}, err
	}
	if a.fail {
		return ActivityResult{}, errors.New("late failure")
	}
	return ActivityResult{Output: json.RawMessage(`{"late":true}`)}, nil
}

func startTwoStepRun(t *testing.T, service *Service, firstActivity string) WorkflowInstance {
	t.Helper()
	ctx := context.Background()
	definition, err := service.CreateDefinition(ctx, CreateDefinitionInput{
		Name: "Two steps",
		Steps: []StepDefinition{
			{Name: "first", Activity: firstActivity},
			{Name: "second", Activity: "noop"},
		},
	})
	if err != nil {
		t.Fatalf("CreateDefinition returned error: %v", err)
	}
	run, err := service.StartWorkflow(ctx, definition.ID)
	if err != nil {
		t.Fatalf("StartWorkflow returned error: %v", err)
	}
	return run
}

func tasksForRun(t *testing.T, service *Service, workflowID string) []WorkflowTask {
	t.Helper()
	result, err := service.ListTasks(context.Background(), ListTasksInput{})
	if err != nil {
		t.Fatalf("ListTasks returned error: %v", err)
	}
	var tasks []WorkflowTask
	for _, task := range result.Tasks {
		if task.WorkflowID == workflowID {
			tasks = append(tasks, task)
		}
	}
	return tasks
}

// R-02: a cancel that lands while a step is executing must not be overwritten
// by the step's late result, for either success or failure.
func TestCancelDuringExecutionIsNotOverwritten(t *testing.T) {
	for _, fail := range []bool{false, true} {
		name := "late success"
		if fail {
			name = "late failure"
		}
		t.Run(name, func(t *testing.T) {
			ctx := context.Background()
			service := newRegressionTestService(t)
			service.activities["cancel-mid-step"] = interferingActivity{
				name: "cancel-mid-step",
				fail: fail,
				interfere: func(ctx context.Context, req ActivityExecutionRequest) error {
					_, err := service.CancelWorkflow(ctx, req.WorkflowID)
					return err
				},
			}
			run := startTwoStepRun(t, service, "cancel-mid-step")
			runUntilIdle(t, service, 5)

			instance, err := service.GetWorkflow(ctx, run.ID)
			if err != nil {
				t.Fatalf("GetWorkflow returned error: %v", err)
			}
			if instance.Status != StatusCanceled {
				t.Fatalf("expected run to stay %q, got %q", StatusCanceled, instance.Status)
			}
			tasks := tasksForRun(t, service, run.ID)
			if len(tasks) != 1 {
				t.Fatalf("expected no next step to be scheduled, got %d tasks", len(tasks))
			}
			if tasks[0].Status != StatusCanceled {
				t.Fatalf("expected task to stay %q, got %q", StatusCanceled, tasks[0].Status)
			}
		})
	}
}

// R-02: pausing a running task discards its late result; resuming runs the step again.
func TestPauseDuringExecutionDiscardsResultAndResumeReruns(t *testing.T) {
	ctx := context.Background()
	service := newRegressionTestService(t)
	executions := 0
	service.activities["pause-mid-step"] = interferingActivity{
		name: "pause-mid-step",
		interfere: func(ctx context.Context, req ActivityExecutionRequest) error {
			executions++
			if executions == 1 {
				_, err := service.PauseTask(ctx, req.Task.ID)
				return err
			}
			return nil
		},
	}
	run := startTwoStepRun(t, service, "pause-mid-step")
	runUntilIdle(t, service, 5)

	tasks := tasksForRun(t, service, run.ID)
	if len(tasks) != 1 || tasks[0].Status != StatusPaused {
		t.Fatalf("expected a single paused task, got %+v", tasks)
	}
	if _, err := service.ResumeTask(ctx, tasks[0].ID); err != nil {
		t.Fatalf("ResumeTask returned error: %v", err)
	}
	runUntilIdle(t, service, 5)

	instance, err := service.GetWorkflow(ctx, run.ID)
	if err != nil {
		t.Fatalf("GetWorkflow returned error: %v", err)
	}
	if instance.Status != StatusCompleted {
		t.Fatalf("expected run to complete after resume, got %q", instance.Status)
	}
	if executions != 2 {
		t.Fatalf("expected the paused step to execute twice, got %d", executions)
	}
}

// R-02: if the lease expires and the task is claimed again, the first
// execution's result must be discarded so the next step is scheduled once.
func TestStaleClaimResultIsDiscardedAfterReclaim(t *testing.T) {
	service := newRegressionTestService(t)
	reclaimed := false
	service.activities["reclaimed-mid-step"] = interferingActivity{
		name: "reclaimed-mid-step",
		interfere: func(ctx context.Context, req ActivityExecutionRequest) error {
			if reclaimed {
				return nil
			}
			reclaimed = true
			// Simulate lease expiry followed by another worker's claim.
			if _, err := service.execDBQuery(ctx, `UPDATE workflow_tasks SET lease_expires_at = ? WHERE id = ?`,
				formatTime(time.Now().UTC().Add(-time.Second)), req.Task.ID); err != nil {
				return err
			}
			if err := service.requeueExpiredTasks(ctx); err != nil {
				return err
			}
			_, claimed, err := service.claimNextTask(ctx)
			if err != nil {
				return err
			}
			if !claimed {
				return errors.New("expected to reclaim the expired task")
			}
			return nil
		},
	}
	run := startTwoStepRun(t, service, "reclaimed-mid-step")
	runUntilIdle(t, service, 5)

	tasks := tasksForRun(t, service, run.ID)
	if len(tasks) != 1 {
		t.Fatalf("expected the stale result not to schedule the next step, got %d tasks", len(tasks))
	}
	if tasks[0].Status != StatusRunning || tasks[0].Attempts != 2 {
		t.Fatalf("expected the second claim to still own the task, got status=%q attempts=%d", tasks[0].Status, tasks[0].Attempts)
	}
}

// R-01: a signal wait whose timeout has passed must fail its own run and must
// not block other runs from being claimed.
func TestTimedOutSignalWaitFailsWithoutStallingQueue(t *testing.T) {
	ctx := context.Background()
	service := newRegressionTestService(t)

	waitDefinition, err := service.CreateDefinition(ctx, CreateDefinitionInput{
		Name: "Timed wait",
		Steps: []StepDefinition{
			{Name: "wait", Activity: "wait-signal", Input: []byte(`{"signal":"go","timeoutSeconds":1}`)},
		},
	})
	if err != nil {
		t.Fatalf("CreateDefinition returned error: %v", err)
	}
	waitRun, err := service.StartWorkflow(ctx, waitDefinition.ID)
	if err != nil {
		t.Fatalf("StartWorkflow returned error: %v", err)
	}
	runUntilIdle(t, service, 5)

	time.Sleep(1100 * time.Millisecond)

	noopDefinition, err := service.CreateDefinition(ctx, CreateDefinitionInput{
		Name:  "Unrelated",
		Steps: []StepDefinition{{Name: "work", Activity: "noop"}},
	})
	if err != nil {
		t.Fatalf("CreateDefinition returned error: %v", err)
	}
	noopRun, err := service.StartWorkflow(ctx, noopDefinition.ID)
	if err != nil {
		t.Fatalf("StartWorkflow returned error: %v", err)
	}
	runUntilIdle(t, service, 10)

	timedOut, err := service.GetWorkflow(ctx, waitRun.ID)
	if err != nil {
		t.Fatalf("GetWorkflow returned error: %v", err)
	}
	if timedOut.Status != StatusFailed {
		t.Fatalf("expected timed-out wait run to be %q, got %q", StatusFailed, timedOut.Status)
	}
	unrelated, err := service.GetWorkflow(ctx, noopRun.ID)
	if err != nil {
		t.Fatalf("GetWorkflow returned error: %v", err)
	}
	if unrelated.Status != StatusCompleted {
		t.Fatalf("expected unrelated run to be %q, got %q", StatusCompleted, unrelated.Status)
	}
}

// R-03: an activity that runs longer than the lease keeps its lease, so an
// expired-lease sweep does not requeue it and it executes exactly once.
func TestLongActivityKeepsLeaseAndRunsOnce(t *testing.T) {
	ctx := context.Background()
	service := newRegressionTestServiceWith(t, func(cfg *config.WorkflowConfig) {
		cfg.LeaseDuration = 150 * time.Millisecond
	})
	executions := 0
	service.activities["slow-step"] = interferingActivity{
		name: "slow-step",
		interfere: func(ctx context.Context, req ActivityExecutionRequest) error {
			executions++
			// Run for four lease durations while another node sweeps for expired leases.
			deadline := time.Now().Add(600 * time.Millisecond)
			for time.Now().Before(deadline) {
				if err := service.requeueExpiredTasks(ctx); err != nil {
					return err
				}
				time.Sleep(25 * time.Millisecond)
			}
			return nil
		},
	}
	run := startTwoStepRun(t, service, "slow-step")
	runUntilIdle(t, service, 5)

	instance, err := service.GetWorkflow(ctx, run.ID)
	if err != nil {
		t.Fatalf("GetWorkflow returned error: %v", err)
	}
	if instance.Status != StatusCompleted {
		t.Fatalf("expected run to complete, got %q", instance.Status)
	}
	if executions != 1 {
		t.Fatalf("expected the slow step to execute once, got %d", executions)
	}
}

// R-03: when a renewal finds the claim gone, the running activity's context is
// canceled and its result is discarded.
func TestLeaseLossCancelsRunningActivity(t *testing.T) {
	service := newRegressionTestServiceWith(t, func(cfg *config.WorkflowConfig) {
		cfg.LeaseDuration = 150 * time.Millisecond
	})
	canceled := false
	service.activities["stolen-step"] = interferingActivity{
		name: "stolen-step",
		interfere: func(ctx context.Context, req ActivityExecutionRequest) error {
			// Another worker takes over the task.
			if _, err := service.execDBQuery(context.Background(),
				`UPDATE workflow_tasks SET lease_owner = 'other-node' WHERE id = ?`, req.Task.ID); err != nil {
				return err
			}
			select {
			case <-ctx.Done():
				canceled = true
				return ctx.Err()
			case <-time.After(2 * time.Second):
				return errors.New("activity context was not canceled after the lease was lost")
			}
		},
	}
	run := startTwoStepRun(t, service, "stolen-step")
	runUntilIdle(t, service, 5)

	if !canceled {
		t.Fatal("expected the activity context to be canceled")
	}
	tasks := tasksForRun(t, service, run.ID)
	if len(tasks) != 1 || tasks[0].Status != StatusRunning || tasks[0].LeaseOwner != "other-node" || tasks[0].LastError != "" {
		t.Fatalf("expected the new owner's claim to be untouched, got %+v", tasks)
	}
}

// funcActivity adapts a function to the Activity interface for tests that run
// on the worker pool, where executions happen on several goroutines.
type funcActivity struct {
	name string
	fn   func(ctx context.Context, req ActivityExecutionRequest) (ActivityResult, error)
}

func (a funcActivity) Descriptor() ActivityDescriptor { return ActivityDescriptor{Name: a.name} }

func (a funcActivity) Execute(ctx context.Context, req ActivityExecutionRequest) (ActivityResult, error) {
	return a.fn(ctx, req)
}

func waitForCondition(t *testing.T, timeout time.Duration, what string, condition func() bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if condition() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("timed out after %s waiting for %s", timeout, what)
}

func newPoolTestService(t *testing.T) *Service {
	t.Helper()
	return newRegressionTestServiceWith(t, func(cfg *config.WorkflowConfig) {
		cfg.PollInterval = 20 * time.Millisecond
	})
}

func startSingleStepRuns(t *testing.T, service *Service, activity string, count int) []string {
	t.Helper()
	ctx := context.Background()
	definition, err := service.CreateDefinition(ctx, CreateDefinitionInput{
		Name:  "Single step",
		Steps: []StepDefinition{{Name: "work", Activity: activity}},
	})
	if err != nil {
		t.Fatalf("CreateDefinition returned error: %v", err)
	}
	ids := make([]string, 0, count)
	for i := 0; i < count; i++ {
		run, err := service.StartWorkflow(ctx, definition.ID)
		if err != nil {
			t.Fatalf("StartWorkflow returned error: %v", err)
		}
		ids = append(ids, run.ID)
	}
	return ids
}

func runStatus(t *testing.T, service *Service, workflowID string) string {
	t.Helper()
	instance, err := service.GetWorkflow(context.Background(), workflowID)
	if err != nil {
		t.Fatalf("GetWorkflow returned error: %v", err)
	}
	return instance.Status
}

// R-04: the worker pool runs up to the configured number of tasks at once,
// and never more.
func TestWorkerPoolRunsTasksConcurrentlyUpToLimit(t *testing.T) {
	const limit = 3
	service := newPoolTestService(t)
	var inFlight, peak atomic.Int32
	release := make(chan struct{})
	service.activities["held"] = funcActivity{name: "held", fn: func(ctx context.Context, _ ActivityExecutionRequest) (ActivityResult, error) {
		current := inFlight.Add(1)
		defer inFlight.Add(-1)
		for {
			observed := peak.Load()
			if current <= observed || peak.CompareAndSwap(observed, current) {
				break
			}
		}
		select {
		case <-release:
		case <-ctx.Done():
			return ActivityResult{}, ctx.Err()
		}
		return ActivityResult{Output: json.RawMessage(`{}`)}, nil
	}}
	runIDs := startSingleStepRuns(t, service, "held", limit+2)

	ctx, stop := context.WithCancel(context.Background())
	service.Start(ctx, limit)
	t.Cleanup(func() {
		stop()
		_ = service.Shutdown(context.Background())
	})

	waitForCondition(t, 2*time.Second, "the pool to fill", func() bool { return inFlight.Load() == limit })
	time.Sleep(100 * time.Millisecond) // give an over-eager dispatcher time to exceed the limit
	if got := peak.Load(); got != limit {
		t.Fatalf("expected at most %d concurrent tasks, observed %d", limit, got)
	}
	close(release)

	waitForCondition(t, 3*time.Second, "all runs to complete", func() bool {
		for _, id := range runIDs {
			if runStatus(t, service, id) != StatusCompleted {
				return false
			}
		}
		return true
	})
}

// R-04: Shutdown stops new claims and waits for running tasks to finish.
func TestShutdownWaitsForRunningTasks(t *testing.T) {
	service := newPoolTestService(t)
	started := make(chan struct{}, 1)
	service.activities["slow"] = funcActivity{name: "slow", fn: func(ctx context.Context, _ ActivityExecutionRequest) (ActivityResult, error) {
		started <- struct{}{}
		select {
		case <-time.After(200 * time.Millisecond):
		case <-ctx.Done():
			return ActivityResult{}, ctx.Err()
		}
		return ActivityResult{Output: json.RawMessage(`{}`)}, nil
	}}
	runIDs := startSingleStepRuns(t, service, "slow", 1)

	ctx, stop := context.WithCancel(context.Background())
	service.Start(ctx, 2)
	<-started
	stop()

	shutdownCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := service.Shutdown(shutdownCtx); err != nil {
		t.Fatalf("Shutdown returned error: %v", err)
	}
	if status := runStatus(t, service, runIDs[0]); status != StatusCompleted {
		t.Fatalf("expected the running task to finish during shutdown, got %q", status)
	}
}

// R-04: a task still running at the shutdown deadline is interrupted and
// released back to pending without consuming an attempt or failing the run.
func TestShutdownDeadlineReleasesRunningTask(t *testing.T) {
	service := newPoolTestService(t)
	started := make(chan struct{}, 1)
	service.activities["stuck"] = funcActivity{name: "stuck", fn: func(ctx context.Context, _ ActivityExecutionRequest) (ActivityResult, error) {
		started <- struct{}{}
		<-ctx.Done()
		return ActivityResult{}, ctx.Err()
	}}
	runIDs := startSingleStepRuns(t, service, "stuck", 1)

	ctx, stop := context.WithCancel(context.Background())
	service.Start(ctx, 1)
	<-started
	stop()

	shutdownCtx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	if err := service.Shutdown(shutdownCtx); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("expected Shutdown to report the deadline, got %v", err)
	}

	if status := runStatus(t, service, runIDs[0]); status != StatusRunning {
		t.Fatalf("expected the run to stay %q, got %q", StatusRunning, status)
	}
	tasks := tasksForRun(t, service, runIDs[0])
	if len(tasks) != 1 || tasks[0].Status != StatusPending || tasks[0].Attempts != 0 || tasks[0].LeaseOwner != "" {
		t.Fatalf("expected the task to be released to pending with no attempt used, got %+v", tasks)
	}
	history, err := service.GetWorkflowHistory(context.Background(), runIDs[0], WorkflowHistoryInput{})
	if err != nil {
		t.Fatalf("GetWorkflowHistory returned error: %v", err)
	}
	last := history.Events[len(history.Events)-1]
	if last.EventType != "ActivityInterrupted" {
		t.Fatalf("expected the last event to be ActivityInterrupted, got %q", last.EventType)
	}
}

// R-10: with the default egress policy, HTTP steps cannot reach loopback or
// cloud metadata addresses, directly or through a host name.
func TestHTTPStepCannotReachBlockedAddresses(t *testing.T) {
	ctx := context.Background()
	reached := make(chan struct{}, 4)
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		reached <- struct{}{}
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(target.Close)
	port := target.URL[strings.LastIndex(target.URL, ":")+1:]

	service := newRegressionTestServiceWith(t, func(cfg *config.WorkflowConfig) {
		cfg.Egress.AllowCIDRs = nil
	})
	for _, url := range []string{
		target.URL,
		"http://localhost:" + port + "/",
		"http://169.254.169.254/latest/meta-data/",
	} {
		definition, err := service.CreateDefinition(ctx, CreateDefinitionInput{
			Name: "Egress probe",
			Steps: []StepDefinition{{
				Name: "call", Activity: "http-request",
				Input: json.RawMessage(`{"url":"` + url + `","timeoutSeconds":2}`),
			}},
		})
		if err != nil {
			t.Fatalf("CreateDefinition returned error: %v", err)
		}
		run, err := service.StartWorkflow(ctx, definition.ID)
		if err != nil {
			t.Fatalf("StartWorkflow returned error: %v", err)
		}
		runUntilIdle(t, service, 5)

		instance, err := service.GetWorkflow(ctx, run.ID)
		if err != nil {
			t.Fatalf("GetWorkflow returned error: %v", err)
		}
		if instance.Status != StatusFailed || !strings.Contains(instance.LastError, "egress policy") {
			t.Fatalf("%s: expected the step to fail on the egress policy, got status=%q error=%q", url, instance.Status, instance.LastError)
		}
	}
	select {
	case <-reached:
		t.Fatal("a blocked request reached the loopback server")
	default:
	}
}

// R-13: a task whose stored run_at cannot be parsed is reported as an error,
// and a task action does not rewrite it as the zero time.
func TestCorruptTaskTimestampIsReportedNotRewritten(t *testing.T) {
	ctx := context.Background()
	service := newRegressionTestService(t)
	run := startTwoStepRun(t, service, "wait-signal")
	runUntilIdle(t, service, 5) // the first step now waits for a signal
	taskID := tasksForRun(t, service, run.ID)[0].ID

	if _, err := service.execDBQuery(ctx, `UPDATE workflow_tasks SET run_at = 'not-a-time' WHERE id = ?`, taskID); err != nil {
		t.Fatalf("corrupt run_at: %v", err)
	}

	if _, err := service.GetTask(ctx, taskID); err == nil || !strings.Contains(err.Error(), fmt.Sprintf("task %d run_at", taskID)) {
		t.Fatalf("expected GetTask to report the bad run_at for task %d, got %v", taskID, err)
	}
	if _, err := service.CancelTask(ctx, taskID); err == nil {
		t.Fatal("expected CancelTask to refuse a task with an unreadable run_at")
	}
	var stored string
	if err := service.queryRowDB(ctx, `SELECT run_at FROM workflow_tasks WHERE id = ?`, taskID).Scan(&stored); err != nil {
		t.Fatalf("read run_at: %v", err)
	}
	if stored != "not-a-time" {
		t.Fatalf("expected run_at to be left untouched, got %q", stored)
	}
}

// R-13: display-only timestamps that cannot be parsed are logged once per
// value instead of silently becoming the zero time; empty values stay quiet.
func TestMustParseTimeLogsBadValuesOnce(t *testing.T) {
	var logged strings.Builder
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logged, nil)))
	t.Cleanup(func() { slog.SetDefault(previous) })

	bad := "garbage-" + t.Name()
	for i := 0; i < 3; i++ {
		if got := mustParseTime(bad); !got.IsZero() {
			t.Fatalf("expected the zero time for an unparseable value, got %v", got)
		}
	}
	if got := mustParseTime(""); !got.IsZero() {
		t.Fatalf("expected the zero time for an empty value, got %v", got)
	}
	if count := strings.Count(logged.String(), "unparseable timestamp"); count != 1 {
		t.Fatalf("expected exactly one warning, got %d:\n%s", count, logged.String())
	}
	if !strings.Contains(logged.String(), bad) {
		t.Fatalf("expected the warning to include the bad value, got:\n%s", logged.String())
	}
}
