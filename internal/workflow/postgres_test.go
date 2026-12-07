package workflow

// PostgreSQL integration tests. They run only when ORCHESTRA_TEST_POSTGRES_URL
// points at a database the tests may create schemas in, for example:
//
//	ORCHESTRA_TEST_POSTGRES_URL=postgres://orchestra@127.0.0.1:55432/orchestra_test?sslmode=disable
//
// Each test gets its own schema, dropped when the test ends.

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/url"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/prasenjit-net/orchestra/internal/config"
	appdb "github.com/prasenjit-net/orchestra/internal/database"
	"github.com/prasenjit-net/orchestra/internal/livebus"
	"github.com/prasenjit-net/orchestra/internal/liverelay"
)

const postgresTestURLEnv = "ORCHESTRA_TEST_POSTGRES_URL"

func newPostgresTestService(t *testing.T, configure func(*config.WorkflowConfig)) *Service {
	t.Helper()
	baseURL := os.Getenv(postgresTestURLEnv)
	if baseURL == "" {
		t.Skipf("set %s to run PostgreSQL integration tests", postgresTestURLEnv)
	}
	ctx := context.Background()

	var suffix [6]byte
	if _, err := rand.Read(suffix[:]); err != nil {
		t.Fatalf("generate schema name: %v", err)
	}
	schema := "orchestra_test_" + hex.EncodeToString(suffix[:])

	admin, err := sql.Open("pgx", baseURL)
	if err != nil {
		t.Fatalf("open admin connection: %v", err)
	}
	t.Cleanup(func() { _ = admin.Close() })
	if _, err := admin.ExecContext(ctx, "CREATE SCHEMA "+schema); err != nil {
		t.Fatalf("create test schema: %v", err)
	}
	t.Cleanup(func() {
		_, _ = admin.ExecContext(context.Background(), "DROP SCHEMA "+schema+" CASCADE")
	})

	parsed, err := url.Parse(baseURL)
	if err != nil {
		t.Fatalf("parse %s: %v", postgresTestURLEnv, err)
	}
	query := parsed.Query()
	query.Set("search_path", schema)
	parsed.RawQuery = query.Encode()

	cfg := config.Default()
	cfg.Workflow.DatabaseDriver = "postgres"
	cfg.Workflow.DatabaseURL = parsed.String()
	cfg.Workflow.Egress.AllowCIDRs = loopbackCIDRs
	if configure != nil {
		configure(&cfg.Workflow)
	}
	db, dialect, err := appdb.Open(ctx, cfg.Workflow)
	if err != nil {
		t.Fatalf("open postgres database: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })

	// Apply the schema the same way `orchestra schema --create` does.
	statements := append(append([]string(nil), DialectPostgres.DDL()...), DialectPostgres.Migrations()...)
	for _, statement := range statements {
		if _, err := db.ExecContext(ctx, statement); err != nil {
			t.Fatalf("apply postgres schema: %v\n%s", err, statement)
		}
	}

	service, err := NewServiceWithDB(cfg.Workflow, cfg.AI, slog.New(slog.NewTextHandler(io.Discard, nil)), db, dialect)
	if err != nil {
		t.Fatalf("NewServiceWithDB returned error: %v", err)
	}
	return service
}

func startPostgresPool(t *testing.T, service *Service, concurrency int) {
	t.Helper()
	ctx, stop := context.WithCancel(context.Background())
	service.Start(ctx, concurrency)
	t.Cleanup(func() {
		stop()
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = service.Shutdown(shutdownCtx)
	})
}

func assertContiguousHistory(t *testing.T, service *Service, workflowID string) []WorkflowEvent {
	t.Helper()
	history, err := service.GetWorkflowHistory(context.Background(), workflowID, WorkflowHistoryInput{})
	if err != nil {
		t.Fatalf("GetWorkflowHistory returned error: %v", err)
	}
	for index, event := range history.Events {
		if event.Sequence != index+1 {
			t.Fatalf("history is not contiguous: event %d has sequence %d (%s)", index, event.Sequence, event.EventType)
		}
	}
	instance, err := service.GetWorkflow(context.Background(), workflowID)
	if err != nil {
		t.Fatalf("GetWorkflow returned error: %v", err)
	}
	if instance.LastEventSequence != len(history.Events) {
		t.Fatalf("instance last_event_sequence %d does not match %d events", instance.LastEventSequence, len(history.Events))
	}
	return history.Events
}

// Sanity check: a multi-step workflow runs to completion on PostgreSQL.
func TestPostgresWorkflowRunsToCompletion(t *testing.T) {
	service := newPostgresTestService(t, func(cfg *config.WorkflowConfig) { cfg.PollInterval = 20 * time.Millisecond })
	receiver := newCallbackReceiver(t)
	run := startRunWithCallback(t, service, []StepDefinition{
		{Name: "first", Activity: "noop"},
		{Name: "second", Activity: "set-context", Input: []byte(`{"values":{"done":true}}`)},
		{Name: "third", Activity: "noop"},
	}, receiver.server.URL)
	startPostgresPool(t, service, 2)

	waitForCondition(t, 5*time.Second, "the run to complete and its callback to be delivered", func() bool {
		return runStatus(t, service, run.ID) == StatusCompleted &&
			callbackStatusOf(t, service, run.ID) == CallbackStatusDelivered
	})
	assertContiguousHistory(t, service, run.ID)
}

// R-06: signals arriving while steps complete must neither fail on the
// (workflow_id, sequence) unique constraint nor be lost from the run context.
func TestPostgresConcurrentSignalsAndCompletionsDoNotRace(t *testing.T) {
	service := newPostgresTestService(t, func(cfg *config.WorkflowConfig) { cfg.PollInterval = 10 * time.Millisecond })
	service.activities["brief"] = funcActivity{name: "brief", fn: func(ctx context.Context, _ ActivityExecutionRequest) (ActivityResult, error) {
		time.Sleep(2 * time.Millisecond)
		return ActivityResult{Output: json.RawMessage(`{}`)}, nil
	}}
	steps := make([]StepDefinition, 30)
	for i := range steps {
		steps[i] = StepDefinition{Name: fmt.Sprintf("step%d", i), Activity: "brief"}
	}
	// Finish by waiting for a final signal, so every ping lands while the run is live.
	steps = append(steps, StepDefinition{Name: "finish", Activity: "wait-signal", Input: []byte(`{"signal":"finish"}`)})
	ctx := context.Background()
	definition, err := service.CreateDefinition(ctx, CreateDefinitionInput{Name: "Busy run", Steps: steps})
	if err != nil {
		t.Fatalf("CreateDefinition returned error: %v", err)
	}
	run, err := service.StartWorkflow(ctx, definition.ID)
	if err != nil {
		t.Fatalf("StartWorkflow returned error: %v", err)
	}
	startPostgresPool(t, service, 4)

	const signals = 60
	var wg sync.WaitGroup
	errs := make(chan error, signals)
	for i := 0; i < signals; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := service.SignalWorkflow(ctx, run.ID, SignalWorkflowInput{Name: "ping", Payload: json.RawMessage(`{}`)}); err != nil {
				errs <- err
			}
		}()
		time.Sleep(time.Millisecond)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Errorf("SignalWorkflow failed: %v", err)
	}

	waitForCondition(t, 10*time.Second, "the run to reach the final wait", func() bool {
		instance, err := service.GetWorkflow(ctx, run.ID)
		return err == nil && instance.CurrentStepName == "finish" && instance.NextRunAt == nil
	})
	if _, err := service.SignalWorkflow(ctx, run.ID, SignalWorkflowInput{Name: "finish"}); err != nil {
		t.Fatalf("final SignalWorkflow returned error: %v", err)
	}
	waitForCondition(t, 10*time.Second, "the run to complete", func() bool {
		return runStatus(t, service, run.ID) == StatusCompleted
	})

	events := assertContiguousHistory(t, service, run.ID)
	signaled := 0
	for _, event := range events {
		if event.EventType == "WorkflowSignaled" {
			signaled++
		}
	}
	if signaled != signals+1 {
		t.Fatalf("expected %d WorkflowSignaled events, got %d", signals+1, signaled)
	}
	instance, err := service.GetWorkflow(ctx, run.ID)
	if err != nil {
		t.Fatalf("GetWorkflow returned error: %v", err)
	}
	var runContext struct {
		Signals map[string]struct {
			Count int `json:"count"`
		} `json:"signals"`
	}
	if err := json.Unmarshal(instance.Context, &runContext); err != nil {
		t.Fatalf("decode run context: %v", err)
	}
	if got := runContext.Signals["ping"].Count; got != signals {
		t.Fatalf("expected the context to record %d pings, got %d (signal updates were lost)", signals, got)
	}
}

// R-06: a cancel racing a step completion must not leave a runnable next task
// behind a canceled run. The test holds the first task's row lock so that the
// completion and the cancel are both waiting when it is released, which makes
// the interleaving deterministic: the completion goes first, then the cancel.
func TestPostgresCancelRacingCompletionLeavesNoRunnableTask(t *testing.T) {
	ctx := context.Background()
	service := newPostgresTestService(t, func(cfg *config.WorkflowConfig) { cfg.PollInterval = 10 * time.Millisecond })
	release := make(chan struct{})
	service.activities["gated"] = funcActivity{name: "gated", fn: func(ctx context.Context, _ ActivityExecutionRequest) (ActivityResult, error) {
		<-release
		return ActivityResult{Output: json.RawMessage(`{}`)}, nil
	}}
	run := startTwoStepRun(t, service, "gated")
	startPostgresPool(t, service, 1)
	var firstTask WorkflowTask
	waitForCondition(t, 5*time.Second, "the first step to start", func() bool {
		tasks := tasksForRun(t, service, run.ID)
		if len(tasks) == 1 && tasks[0].Status == StatusRunning {
			firstTask = tasks[0]
			return true
		}
		return false
	})

	blocker, err := service.db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatalf("begin blocking transaction: %v", err)
	}
	defer blocker.Rollback()
	if _, err := blocker.ExecContext(ctx, `SELECT id FROM workflow_tasks WHERE id = $1 FOR UPDATE`, firstTask.ID); err != nil {
		t.Fatalf("lock first task: %v", err)
	}

	close(release) // the completion now waits on the task row lock
	time.Sleep(150 * time.Millisecond)
	cancelResult := make(chan error, 1)
	go func() {
		_, err := service.CancelWorkflow(ctx, run.ID)
		cancelResult <- err
	}()
	time.Sleep(150 * time.Millisecond)
	if err := blocker.Commit(); err != nil {
		t.Fatalf("release task row lock: %v", err)
	}
	if err := <-cancelResult; err != nil {
		t.Fatalf("CancelWorkflow returned error: %v", err)
	}
	time.Sleep(200 * time.Millisecond) // give the worker a chance to run any orphaned task

	if status := runStatus(t, service, run.ID); status != StatusCanceled {
		t.Fatalf("expected run to be canceled, got %q", status)
	}
	for _, task := range tasksForRun(t, service, run.ID) {
		if task.Status != StatusCompleted && task.Status != StatusCanceled {
			t.Fatalf("canceled run still has a %s task %q", task.Status, task.StepName)
		}
	}
	assertContiguousHistory(t, service, run.ID)
}

// R-06: several workers claiming from the same queue each get distinct tasks,
// and every run completes exactly once.
func TestPostgresParallelWorkersClaimEachTaskOnce(t *testing.T) {
	service := newPostgresTestService(t, func(cfg *config.WorkflowConfig) { cfg.PollInterval = 10 * time.Millisecond })
	var mu sync.Mutex
	executions := map[int64]int{}
	service.activities["counted"] = funcActivity{name: "counted", fn: func(ctx context.Context, req ActivityExecutionRequest) (ActivityResult, error) {
		mu.Lock()
		executions[req.Task.ID]++
		mu.Unlock()
		time.Sleep(5 * time.Millisecond)
		return ActivityResult{Output: json.RawMessage(`{}`)}, nil
	}}
	runIDs := startSingleStepRuns(t, service, "counted", 40)

	// A second service on the same database stands in for another worker node.
	second, err := NewServiceWithDB(service.cfg, service.aiCfg, slog.New(slog.NewTextHandler(io.Discard, nil)), service.db, appdb.Dialect(service.dialect))
	if err != nil {
		t.Fatalf("NewServiceWithDB (second worker) returned error: %v", err)
	}
	second.workerID = "second-worker"
	second.activities["counted"] = service.activities["counted"]
	startPostgresPool(t, service, 4)
	startPostgresPool(t, second, 4)

	waitForCondition(t, 10*time.Second, "all runs to complete", func() bool {
		for _, id := range runIDs {
			if runStatus(t, service, id) != StatusCompleted {
				return false
			}
		}
		return true
	})
	mu.Lock()
	defer mu.Unlock()
	for taskID, count := range executions {
		if count != 1 {
			t.Fatalf("task %d executed %d times", taskID, count)
		}
	}
	if len(executions) != len(runIDs) {
		t.Fatalf("expected %d executions, got %d", len(runIDs), len(executions))
	}
}

// R-09: a run started on a controller and executed by a separate worker node
// must reach the controller's live bus, which is what its browsers subscribe to.
func TestPostgresWorkerEventsReachControllerBus(t *testing.T) {
	controller := newPostgresTestService(t, func(cfg *config.WorkflowConfig) { cfg.PollInterval = 10 * time.Millisecond })
	workerBus := livebus.New()
	worker, err := NewServiceWithDB(controller.cfg, controller.aiCfg, slog.New(slog.NewTextHandler(io.Discard, nil)),
		controller.db, appdb.Dialect(controller.dialect), workerBus)
	if err != nil {
		t.Fatalf("NewServiceWithDB (worker) returned error: %v", err)
	}
	worker.workerID = "worker-node"

	channel := "orchestra_test_" + strings.ReplaceAll(controller.workerID, "-", "_")
	startRelay := func(service *Service, origin string, listen bool) {
		relay := liverelay.New(liverelay.Options{
			DB: controller.db, ListenURL: controller.cfg.DatabaseURL, Channel: channel,
			Origin: origin, Bus: service.live, Logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
		})
		service.SetLiveEventForwarder(relay.Forward)
		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan struct{})
		go func() {
			defer close(done)
			relay.Run(ctx, listen)
		}()
		t.Cleanup(func() {
			cancel()
			<-done
		})
	}
	startRelay(controller, "controller-node", true)
	startRelay(worker, "worker-node", false)

	events, unsubscribe := controller.SubscribeLiveEvents()
	t.Cleanup(unsubscribe)
	time.Sleep(300 * time.Millisecond) // let the controller's LISTEN connection come up

	// Only the worker runs tasks; the controller just starts the run.
	run := startTwoStepRun(t, controller, "noop")
	startPostgresPool(t, worker, 2)

	deadline := time.After(10 * time.Second)
	for {
		select {
		case event := <-events:
			if event.Type == "workflow.completed" && event.EntityID == run.ID {
				return
			}
		case <-deadline:
			t.Fatalf("the controller's live bus never saw run %s complete on the worker node", run.ID)
		}
	}
}
