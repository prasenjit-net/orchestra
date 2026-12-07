package workflow

// Regression tests for defects recorded in design/reviews/2026-12-07-code-review.md.

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"path/filepath"
	"testing"
	"time"

	"github.com/prasenjit-net/orchestra/internal/config"
)

func newRegressionTestService(t *testing.T) *Service {
	t.Helper()
	return newRegressionTestServiceWith(t, nil)
}

func newRegressionTestServiceWith(t *testing.T, configure func(*config.WorkflowConfig)) *Service {
	t.Helper()
	cfg := config.Default()
	cfg.Workflow.DatabasePath = filepath.Join(t.TempDir(), "workflows.db")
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
