package workflow

import (
	"context"
	"database/sql"
	"errors"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/prasenjit-net/orchestra/internal/config"
	appdb "github.com/prasenjit-net/orchestra/internal/database"
	"github.com/prasenjit-net/orchestra/internal/egress"
	"github.com/prasenjit-net/orchestra/internal/livebus"
)

// Live event types emitted from several places in the engine.
const (
	liveEventTaskUpdated     = "task.updated"
	liveEventTaskFailed      = "task.failed"
	liveEventWorkflowUpdated = "workflow.updated"
	liveEventWorkflowFailed  = "workflow.failed"
)

var (
	ErrNotFound            = errors.New("workflow resource not found")
	ErrVersionNotPublished = errors.New("workflow definition version is not published")
)

type Service struct {
	db         *sql.DB
	dialect    Dialect
	logger     *slog.Logger
	cfg        config.WorkflowConfig
	aiCfg      config.AIConfig
	ai         *aiProviderClient
	activities map[string]Activity
	workerID   string
	live       *livebus.Bus
	wakeCh     chan struct{}
	ownsDB     bool

	// Worker pool state, set by Start and used by Shutdown.
	workerMu       sync.Mutex
	abortRuns      context.CancelFunc
	dispatcherDone chan struct{}
	callbacksDone  chan struct{}
	runningTasks   sync.WaitGroup

	// Callback outbox delivery (see callbacks.go).
	callbackWakeCh      chan struct{}
	callbackClient      *http.Client
	callbackPolicy      func(callbackURL string) bool
	callbackRetryDelays []time.Duration

	// egressTransport carries every workflow-controlled outbound HTTP request
	// (HTTP steps, MCP, callbacks) and enforces workflow.egress.
	egressTransport http.RoundTripper

	// forwardLive, when set, also sends each live event to other nodes.
	forwardLive func(livebus.Event)
}

// rebind rewrites ? placeholders to $N for PostgreSQL; identity for SQLite.
func (s *Service) rebind(query string) string { return s.dialect.Rebind(query) }

// These helpers accept only internal SQL templates; values stay in driver parameters.
func (s *Service) execDBQuery(ctx context.Context, query string, args ...any) (sql.Result, error) {
	return s.db.ExecContext(ctx, s.rebind(query), args...) // NOSONAR -- rebind changes placeholders, never query structure.
}

func (s *Service) queryDB(ctx context.Context, query string, args ...any) (*sql.Rows, error) {
	return s.db.QueryContext(ctx, s.rebind(query), args...) // NOSONAR -- rebind changes placeholders, never query structure.
}

func (s *Service) queryRowDB(ctx context.Context, query string, args ...any) *sql.Row {
	return s.db.QueryRowContext(ctx, s.rebind(query), args...) // NOSONAR -- rebind changes placeholders, never query structure.
}

func (s *Service) execTxQuery(ctx context.Context, tx *sql.Tx, query string, args ...any) (sql.Result, error) {
	return tx.ExecContext(ctx, s.rebind(query), args...) // NOSONAR -- rebind changes placeholders, never query structure.
}

func (s *Service) queryTx(ctx context.Context, tx *sql.Tx, query string, args ...any) (*sql.Rows, error) {
	return tx.QueryContext(ctx, s.rebind(query), args...) // NOSONAR -- rebind changes placeholders, never query structure.
}

func (s *Service) queryRowTx(ctx context.Context, tx *sql.Tx, query string, args ...any) *sql.Row {
	return tx.QueryRowContext(ctx, s.rebind(query), args...) // NOSONAR -- rebind changes placeholders, never query structure.
}

// notifyWorker pings the worker goroutine to run a pass immediately.
// Non-blocking: if a ping is already pending the new one is dropped (one is enough).
func (s *Service) notifyWorker() {
	if s == nil {
		return
	}
	select {
	case s.wakeCh <- struct{}{}:
	default:
	}
}

func NewService(cfg config.WorkflowConfig, aiCfg config.AIConfig, logger *slog.Logger, buses ...*livebus.Bus) (*Service, error) {
	if !cfg.Enabled {
		return nil, nil
	}

	db, dialect, err := appdb.Open(context.Background(), cfg)
	if err != nil {
		return nil, err
	}
	svc, err := NewServiceWithDB(cfg, aiCfg, logger, db, dialect, buses...)
	if err != nil {
		_ = db.Close()
		return nil, err
	}
	svc.ownsDB = true
	return svc, nil
}

func NewServiceWithDB(cfg config.WorkflowConfig, aiCfg config.AIConfig, logger *slog.Logger, db *sql.DB, dbDialect appdb.Dialect, buses ...*livebus.Bus) (*Service, error) {
	if !cfg.Enabled {
		return nil, nil
	}
	dialect := Dialect(dbDialect)
	egressPolicy, err := egress.New(cfg.Egress)
	if err != nil {
		return nil, err
	}
	egressTransport := egressPolicy.Transport()

	live := livebus.New()
	if len(buses) > 0 && buses[0] != nil {
		live = buses[0]
	}

	svc := &Service{
		db:         db,
		dialect:    dialect,
		logger:     logger.With("component", "workflow"),
		cfg:        cfg,
		aiCfg:      aiCfg,
		ai:         newAIProviderClient(aiCfg),
		activities: make(map[string]Activity),
		workerID:   generateID("worker"),
		live:       live,
		wakeCh:     make(chan struct{}, 1),

		callbackWakeCh:      make(chan struct{}, 1),
		callbackClient:      newCallbackHTTPClient(egressTransport),
		egressTransport:     egressTransport,
		callbackRetryDelays: defaultCallbackRetryDelays,
	}

	for _, activity := range builtInActivities(cfg, svc.logger) {
		svc.activities[activity.Descriptor().Name] = activity
	}
	// The script activity runs sandboxed Starlark (no filesystem, network or
	// process access; bounded by workflow.script* limits) and resolves saved
	// scripts from the database.
	svc.activities["script"] = newScriptActivity(cfg, svc.lookupScriptSource)
	svc.activities["agent"] = newAgentActivity(svc.ai, svc.lookupAgent, svc.GetAgentMCPServers, egressTransport)

	// For PostgreSQL the schema must be created manually via `orchestra schema --create`.
	if !dialect.IsPostgres() {
		if err := svc.initSchema(context.Background()); err != nil {
			return nil, err
		}
	} else if err := svc.ensureCallbackOutbox(context.Background()); err != nil {
		return nil, err
	}

	return svc, nil
}

func (s *Service) Close() error {
	if s == nil || s.db == nil || !s.ownsDB {
		return nil
	}
	return s.db.Close()
}

func (s *Service) SubscribeLiveEvents() (<-chan livebus.Event, func()) {
	if s == nil || s.live == nil {
		ch := make(chan livebus.Event)
		close(ch)
		return ch, func() {}
	}
	return s.live.Subscribe()
}

// SetLiveEventForwarder installs a function that receives every live event
// this service emits, in addition to the local bus. Multi-node PostgreSQL
// deployments use it to relay events to other nodes. Call it before Start.
func (s *Service) SetLiveEventForwarder(forward func(livebus.Event)) {
	if s == nil {
		return
	}
	s.forwardLive = forward
}

func (s *Service) emitLiveEvent(eventType, entity, entityID string, payload any) {
	if s == nil || s.live == nil {
		return
	}
	event := livebus.NewEvent(eventType, entity, entityID, payload)
	s.live.Publish(event)
	if s.forwardLive != nil {
		s.forwardLive(event)
	}
}

func (s *Service) emitOperationEvent(workflowID, eventType string, payload any) {
	s.emitLiveEvent("operation.event", "operation", workflowID, map[string]any{
		"workflowId": workflowID,
		"eventType":  eventType,
		"payload":    payload,
	})
}

// Start launches the task dispatcher. It claims due tasks one at a time and
// runs up to concurrency of them in parallel (values below 1 mean 1).
//
// Canceling ctx stops new claims. Tasks already running keep going; call
// Shutdown to wait for them and to abort any that outlive its deadline.
func (s *Service) Start(ctx context.Context, concurrency int) {
	if s == nil {
		return
	}
	if concurrency < 1 {
		concurrency = 1
	}

	runCtx, abort := context.WithCancel(context.WithoutCancel(ctx))
	s.workerMu.Lock()
	s.abortRuns = abort
	s.workerMu.Unlock()

	s.callbacksDone = make(chan struct{})
	go func() {
		defer close(s.callbacksDone)
		s.runCallbackDeliverer(ctx, runCtx)
	}()

	slots := make(chan struct{}, concurrency)
	s.dispatcherDone = make(chan struct{})
	go func() {
		defer close(s.dispatcherDone)
		ticker := time.NewTicker(s.cfg.PollInterval)
		defer ticker.Stop()

		s.requeueExpired(ctx)
		s.dispatch(ctx, runCtx, slots)

		for {
			select {
			case <-ctx.Done():
				return
			case <-s.wakeCh:
				s.dispatch(ctx, runCtx, slots)
			case <-ticker.C:
				s.requeueExpired(ctx)
				s.dispatch(ctx, runCtx, slots)
			}
		}
	}()
}

// dispatch claims due tasks while there is a free slot and runs each claimed
// task on its own goroutine. Finished tasks free their slot and wake the
// dispatcher so the next due task is picked up immediately.
func (s *Service) dispatch(ctx, runCtx context.Context, slots chan struct{}) {
	for ctx.Err() == nil {
		select {
		case slots <- struct{}{}:
		default:
			return
		}
		task, claimed, err := s.claimNextTask(ctx)
		if err != nil || !claimed {
			<-slots
			if err != nil && ctx.Err() == nil {
				s.logger.Error("claim workflow task", "error", err)
			}
			return
		}
		s.runningTasks.Add(1)
		go func() {
			defer func() {
				<-slots
				s.runningTasks.Done()
				s.notifyWorker()
			}()
			s.runClaimedTask(runCtx, task)
		}()
	}
}

func (s *Service) requeueExpired(ctx context.Context) {
	if err := s.requeueExpiredTasks(ctx); err != nil && ctx.Err() == nil {
		s.logger.Error("requeue expired tasks", "error", err)
	}
}

// Shutdown waits for the dispatcher and callback deliverer to stop (after the
// context passed to Start is canceled) and for running tasks and callback
// requests to finish. If ctx ends first, running activities and callback
// requests are canceled; interrupted tasks are released back to pending so
// another worker can pick them up without waiting for the lease, and
// interrupted callbacks are retried later.
func (s *Service) Shutdown(ctx context.Context) error {
	if s == nil || s.dispatcherDone == nil {
		return nil
	}

	drained := make(chan struct{})
	go func() {
		<-s.dispatcherDone
		<-s.callbacksDone
		s.runningTasks.Wait()
		close(drained)
	}()

	select {
	case <-drained:
		return nil
	case <-ctx.Done():
	}

	s.workerMu.Lock()
	abort := s.abortRuns
	s.workerMu.Unlock()
	if abort != nil {
		abort()
	}
	s.logger.Warn("shutdown deadline reached; canceled running tasks")
	<-drained
	return ctx.Err()
}

func (s *Service) ListActivities() []ActivityDescriptor {
	if s == nil {
		return nil
	}

	descriptors := make([]ActivityDescriptor, 0, len(s.activities))
	for _, activity := range s.activities {
		descriptors = append(descriptors, activity.Descriptor())
	}
	slices.SortFunc(descriptors, func(a, b ActivityDescriptor) int {
		return strings.Compare(a.Name, b.Name)
	})
	return descriptors
}
