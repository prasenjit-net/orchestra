package workflow

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync/atomic"
	"time"
)

// ListTasksInput controls filtering and pagination for ListTasks. A zero Limit returns all rows.
type ListTasksInput struct {
	Limit            int
	Offset           int
	Status           string // empty = all statuses
	ExcludeCompleted bool   // when true, tasks with status = 'completed' are excluded
}

// ListTasksResult holds a page of tasks, the total for the current filter, and global status counts.
type ListTasksResult struct {
	Tasks  []WorkflowTask
	Total  int
	Counts map[string]int // global counts per status regardless of the Status filter
}

func (s *Service) ListTasks(ctx context.Context, input ListTasksInput) (ListTasksResult, error) {
	// Global status counts (always across all tasks, ignoring the Status filter).
	counts := make(map[string]int)
	countRows, err := s.db.QueryContext(ctx, "SELECT status, COUNT(*) FROM workflow_tasks GROUP BY status")
	if err != nil {
		return ListTasksResult{}, fmt.Errorf("count workflow tasks by status: %w", err)
	}
	defer countRows.Close()
	for countRows.Next() {
		var st string
		var n int
		if err := countRows.Scan(&st, &n); err != nil {
			return ListTasksResult{}, err
		}
		counts[st] = n
	}
	if err := countRows.Err(); err != nil {
		return ListTasksResult{}, fmt.Errorf("iterate task counts: %w", err)
	}

	// Filtered total.
	var conds []string
	var filterArgs []any
	if input.Status != "" {
		conds = append(conds, "status = ?")
		filterArgs = append(filterArgs, input.Status)
	}
	if input.ExcludeCompleted {
		conds = append(conds, "status != 'completed'")
	}
	where := ""
	if len(conds) > 0 {
		where = "WHERE " + strings.Join(conds, " AND ")
	}
	var total int
	if err := s.queryRowDB(ctx, "SELECT COUNT(*) FROM workflow_tasks "+where, filterArgs...).Scan(&total); err != nil {
		return ListTasksResult{}, fmt.Errorf("count workflow tasks: %w", err)
	}

	query := `SELECT id, workflow_id, step_index, step_name, activity_name, status, attempts, max_attempts,
		       run_at, last_error, lease_owner, lease_expires_at, state_json, executed_by, created_at, updated_at
		FROM workflow_tasks ` + where + `
		ORDER BY CASE status
			WHEN 'failed'  THEN 0
			WHEN 'paused'  THEN 1
			WHEN 'waiting' THEN 2
			WHEN 'running' THEN 3
			WHEN 'pending' THEN 4
			ELSE 5
		END, run_at ASC, id ASC`

	pageArgs := make([]any, len(filterArgs))
	copy(pageArgs, filterArgs)
	if input.Limit > 0 {
		query += " LIMIT ? OFFSET ?"
		pageArgs = append(pageArgs, input.Limit, input.Offset)
	}

	rows, err := s.queryDB(ctx, query, pageArgs...)
	if err != nil {
		return ListTasksResult{}, fmt.Errorf("query workflow tasks: %w", err)
	}
	defer rows.Close()

	tasks := make([]WorkflowTask, 0)
	for rows.Next() {
		task, err := scanWorkflowTask(rows)
		if err != nil {
			return ListTasksResult{}, err
		}
		tasks = append(tasks, task)
	}

	if err := rows.Err(); err != nil {
		return ListTasksResult{}, fmt.Errorf("iterate workflow tasks: %w", err)
	}

	return ListTasksResult{Tasks: tasks, Total: total, Counts: counts}, nil
}

func (s *Service) RetryTask(ctx context.Context, taskID int64) (WorkflowTask, error) {
	return s.applyTaskAction(ctx, taskID, "retry")
}

func (s *Service) RequeueTask(ctx context.Context, taskID int64) (WorkflowTask, error) {
	return s.applyTaskAction(ctx, taskID, "requeue")
}

func (s *Service) PauseTask(ctx context.Context, taskID int64) (WorkflowTask, error) {
	return s.applyTaskAction(ctx, taskID, "pause")
}

func (s *Service) ResumeTask(ctx context.Context, taskID int64) (WorkflowTask, error) {
	return s.applyTaskAction(ctx, taskID, "resume")
}

func (s *Service) CancelTask(ctx context.Context, taskID int64) (WorkflowTask, error) {
	return s.applyTaskAction(ctx, taskID, "cancel")
}

// errTaskOwnershipLost reports that a task changed hands while this worker was
// executing it: an operator canceled, paused or requeued it, or its lease
// expired and another claim took over. The late result must be discarded.
var errTaskOwnershipLost = errors.New("task is no longer owned by this worker")

// RunOnce claims and runs at most one due task on the calling goroutine.
// It reports whether a task was claimed. The worker pool started by Start
// uses the same execution path; RunOnce is mainly for tests and tooling.
func (s *Service) RunOnce(ctx context.Context) (bool, error) {
	task, claimed, err := s.claimNextTask(ctx)
	if err != nil || !claimed {
		return claimed, err
	}
	return true, s.processClaimedTask(ctx, task)
}

// runClaimedTask is the worker-pool entry point for a claimed task.
func (s *Service) runClaimedTask(ctx context.Context, task WorkflowTask) {
	if err := s.processClaimedTask(ctx, task); err != nil {
		s.logger.Error("process workflow task", "taskId", task.ID, "workflowId", task.WorkflowID, "error", err)
	}
}

func (s *Service) processClaimedTask(ctx context.Context, task WorkflowTask) error {
	err := s.executeClaimedTask(ctx, task)
	if errors.Is(err, errTaskOwnershipLost) {
		s.logger.Info("discarding result of task that is no longer owned by this worker",
			"taskId", task.ID, "workflowId", task.WorkflowID, "stepName", task.StepName)
		return nil
	}
	return err
}

// executeClaimedTask runs the activity for a claimed task and records the
// outcome. ctx bounds the activity itself: canceling it (forced shutdown)
// interrupts the activity and releases the task back to pending. Database
// reads and result writes use a context that ignores that cancellation, so
// an interrupted run is never recorded as a step failure.
func (s *Service) executeClaimedTask(ctx context.Context, task WorkflowTask) error {
	writeCtx := context.WithoutCancel(ctx)
	instance, err := s.GetWorkflow(writeCtx, task.WorkflowID)
	if err != nil {
		return s.failTaskNow(writeCtx, task, err)
	}
	details, err := s.GetDefinitionVersion(writeCtx, instance.DefinitionID, instance.DefinitionVersion)
	if err != nil {
		return s.failTaskNow(writeCtx, task, err)
	}
	if task.StepIndex < 0 || task.StepIndex >= len(details.Document.Steps) {
		return s.failTaskNow(writeCtx, task, fmt.Errorf("step index %d out of range", task.StepIndex))
	}

	step := details.Document.Steps[task.StepIndex]
	activity := s.activities[step.Activity]
	if activity == nil {
		return s.failTaskNow(writeCtx, task, fmt.Errorf("activity %q is not registered", step.Activity))
	}
	resolvedInput, err := resolveStepInput(step.Input, instance.Context)
	if err != nil {
		return s.failTaskNow(writeCtx, task, err)
	}
	step.Input = resolvedInput
	signalSnapshot := signalSnapshotForStep(step, instance.Context)

	execCtx, stopLeaseRenewal := s.keepTaskLease(ctx, task)
	output, execErr := activity.Execute(execCtx, ActivityExecutionRequest{
		WorkflowID:        task.WorkflowID,
		DefinitionID:      details.ID,
		DefinitionVersion: details.ActiveVersion,
		Step:              step,
		Task:              task,
		Now:               time.Now().UTC(),
		SignalSnapshot:    signalSnapshot,
		HTTPTransport:     s.egressTransport,
	})
	if stopLeaseRenewal() {
		return errTaskOwnershipLost
	}

	if execErr != nil {
		if ctx.Err() != nil {
			return s.releaseInterruptedTask(writeCtx, task, step)
		}
		return s.handleTaskFailure(writeCtx, task, step, execErr)
	}

	if output.DelayUntil != nil {
		return s.delayTask(writeCtx, task, step, *output.DelayUntil, output.State)
	}
	if output.WaitForSignal != nil {
		return s.waitTaskForSignal(writeCtx, task, step, *output.WaitForSignal)
	}

	return s.completeTask(writeCtx, task, details, step, output.Output, output.ContextUpdates)
}

// releaseInterruptedTask returns a task whose activity was interrupted by a
// forced worker shutdown to pending, without consuming a retry attempt, so
// another worker can run it immediately instead of waiting for the lease.
func (s *Service) releaseInterruptedTask(ctx context.Context, task WorkflowTask, step StepDefinition) error {
	tx, err := s.beginOwnedTaskTx(ctx, task, "task release")
	if err != nil {
		return err
	}
	defer tx.Rollback()
	now := time.Now().UTC()

	instance, err := s.getWorkflowTx(ctx, tx, task.WorkflowID)
	if err != nil {
		return err
	}
	sequence, err := s.appendEventTx(ctx, tx, instance.ID, instance.LastEventSequence, "ActivityInterrupted", map[string]any{
		"taskId":    task.ID,
		"stepIndex": task.StepIndex,
		"stepName":  step.Name,
		"activity":  step.Activity,
		"reason":    "worker shutdown",
	})
	if err != nil {
		return err
	}

	attempts := task.Attempts
	if attempts > 0 {
		attempts--
	}
	if _, err := s.execTxQuery(ctx, tx, `
		UPDATE workflow_tasks
		SET status = ?, attempts = ?, run_at = ?, lease_owner = '', lease_expires_at = NULL, updated_at = ?
		WHERE id = ?
	`, StatusPending, attempts, formatTime(now), formatTime(now), task.ID); err != nil {
		return fmt.Errorf("release interrupted workflow task: %w", err)
	}

	instance.LastEventSequence = sequence
	instance.NextRunAt = &now
	instance.UpdatedAt = now
	if err := s.updateInstanceTx(ctx, tx, instance, snapshotFromInstance(instance), nil); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit task release transaction: %w", err)
	}

	s.logger.Warn("released task interrupted by worker shutdown", "taskId", task.ID, "workflowId", task.WorkflowID)
	s.emitLiveEvent(liveEventTaskUpdated, "task", fmt.Sprintf("%d", task.ID), map[string]any{
		"taskId":     task.ID,
		"workflowId": task.WorkflowID,
		"status":     StatusPending,
	})
	s.emitOperationEvent(task.WorkflowID, "ActivityInterrupted", map[string]any{
		"taskId":    task.ID,
		"stepIndex": task.StepIndex,
		"stepName":  step.Name,
		"activity":  step.Activity,
	})
	return nil
}

// beginOwnedTaskTx starts a transaction for recording a claimed task's result
// and fences it with fenceTaskTx. On error the transaction is already rolled
// back; errTaskOwnershipLost means the result must be discarded.
func (s *Service) beginOwnedTaskTx(ctx context.Context, task WorkflowTask, purpose string) (*sql.Tx, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("begin %s transaction: %w", purpose, err)
	}
	// Lock the run before the task, matching the order used by signal, cancel
	// and task actions, so concurrent writers queue instead of deadlocking.
	if err := s.lockWorkflowTx(ctx, tx, task.WorkflowID); err != nil {
		_ = tx.Rollback()
		return nil, err
	}
	if err := s.fenceTaskTx(ctx, tx, task, time.Now().UTC()); err != nil {
		_ = tx.Rollback()
		return nil, err
	}
	return tx, nil
}

// rowLockClause returns the clause that locks selected rows until the end of
// the transaction on PostgreSQL. SQLite serializes writers on its single
// connection and does not support row locks.
func (s *Service) rowLockClause() string {
	if s.dialect.IsPostgres() {
		return " FOR UPDATE"
	}
	return ""
}

// lockWorkflowTx takes the run's row lock (PostgreSQL only) without reading it.
func (s *Service) lockWorkflowTx(ctx context.Context, tx *sql.Tx, workflowID string) error {
	if !s.dialect.IsPostgres() {
		return nil
	}
	var id string
	if err := s.queryRowTx(ctx, tx, `SELECT id FROM workflow_instances WHERE id = ? FOR UPDATE`, workflowID).Scan(&id); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		return fmt.Errorf("lock workflow instance: %w", err)
	}
	return nil
}

// keepTaskLease extends the task's lease every LeaseDuration/3 while its
// activity runs, so long activities are not requeued and executed a second
// time. If a renewal finds that the claim is gone, it cancels the returned
// context to stop the activity. The returned stop function ends renewal, waits
// for the renewal goroutine to exit, and reports whether the lease was lost.
func (s *Service) keepTaskLease(ctx context.Context, task WorkflowTask) (context.Context, func() bool) {
	execCtx, cancel := context.WithCancel(ctx)
	interval := s.cfg.LeaseDuration / 3
	if interval <= 0 {
		return execCtx, func() bool {
			cancel()
			return false
		}
	}

	var lost atomic.Bool
	done := make(chan struct{})
	go func() {
		defer close(done)
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-execCtx.Done():
				return
			case <-ticker.C:
				owned, err := s.renewTaskLease(execCtx, task)
				if err != nil {
					if execCtx.Err() == nil {
						s.logger.Warn("renew task lease", "taskId", task.ID, "workflowId", task.WorkflowID, "error", err)
					}
					continue
				}
				if !owned {
					s.logger.Warn("task lease lost during execution; canceling activity",
						"taskId", task.ID, "workflowId", task.WorkflowID, "stepName", task.StepName)
					lost.Store(true)
					cancel()
					return
				}
			}
		}
	}()

	return execCtx, func() bool {
		cancel()
		<-done
		return lost.Load()
	}
}

// renewTaskLease pushes lease_expires_at forward if this worker's claim on the
// task is still current. It reports false when the claim is gone.
func (s *Service) renewTaskLease(ctx context.Context, task WorkflowTask) (bool, error) {
	now := time.Now().UTC()
	result, err := s.execDBQuery(ctx, `
		UPDATE workflow_tasks
		SET lease_expires_at = ?, updated_at = ?
		WHERE id = ? AND status = ? AND lease_owner = ? AND attempts = ?
	`, formatTime(now.Add(s.cfg.LeaseDuration)), formatTime(now), task.ID, StatusRunning, task.LeaseOwner, task.Attempts)
	if err != nil {
		return false, fmt.Errorf("renew workflow task lease: %w", err)
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return false, fmt.Errorf("count renewed workflow task leases: %w", err)
	}
	return affected > 0, nil
}

// fenceTaskTx confirms, inside the caller's transaction, that this worker still
// holds the claim it made on task. A claim is identified by the running status,
// the lease owner and the attempt counter, which every new claim increments.
// The guarded UPDATE also takes the row lock, so on PostgreSQL a concurrent
// cancel or pause is serialized with the result being written.
// It returns errTaskOwnershipLost when the claim is gone.
func (s *Service) fenceTaskTx(ctx context.Context, tx *sql.Tx, task WorkflowTask, now time.Time) error {
	result, err := s.execTxQuery(ctx, tx, `
		UPDATE workflow_tasks
		SET updated_at = ?
		WHERE id = ? AND status = ? AND lease_owner = ? AND attempts = ?
	`, formatTime(now), task.ID, StatusRunning, task.LeaseOwner, task.Attempts)
	if err != nil {
		return fmt.Errorf("verify workflow task ownership: %w", err)
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("count workflow task ownership rows: %w", err)
	}
	if affected == 0 {
		return errTaskOwnershipLost
	}
	return nil
}

func (s *Service) applyTaskAction(ctx context.Context, taskID int64, action string) (WorkflowTask, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return WorkflowTask{}, fmt.Errorf("begin task action transaction: %w", err)
	}
	defer tx.Rollback()

	task, err := s.getTaskTx(ctx, tx, taskID)
	if err != nil {
		return WorkflowTask{}, err
	}
	instance, err := s.getWorkflowTx(ctx, tx, task.WorkflowID)
	if err != nil {
		return WorkflowTask{}, err
	}
	if s.dialect.IsPostgres() {
		// Re-read the task now that the run is locked: a result writer may
		// have changed it between the first read and taking the lock.
		if task, err = s.getTaskTx(ctx, tx, taskID); err != nil {
			return WorkflowTask{}, err
		}
	}

	now := time.Now().UTC()
	sequence := instance.LastEventSequence
	eventType := ""

	switch action {
	case "retry":
		if task.Status != StatusFailed && task.Status != StatusCanceled {
			return WorkflowTask{}, fmt.Errorf("task %d cannot be retried from status %q", taskID, task.Status)
		}
		task.Status = StatusPending
		task.Attempts = 0
		task.LastError = ""
		task.RunAt = now
		task.LeaseOwner = ""
		task.LeaseExpiresAt = nil
		task.State = nil
		eventType = "TaskRetried"
		instance.Status = StatusRunning
		instance.LastError = ""
		instance.NextRunAt = &now
	case "requeue":
		if task.Status == StatusCompleted {
			return WorkflowTask{}, fmt.Errorf("task %d cannot be requeued after completion", taskID)
		}
		task.Status = StatusPending
		task.RunAt = now
		task.LeaseOwner = ""
		task.LeaseExpiresAt = nil
		eventType = "TaskRequeued"
		if instance.Status != StatusCompleted && instance.Status != StatusCanceled {
			instance.Status = StatusRunning
			instance.LastError = ""
			instance.NextRunAt = &now
		}
	case "pause":
		if task.Status != StatusPending && task.Status != StatusRunning {
			return WorkflowTask{}, fmt.Errorf("task %d cannot be paused from status %q", taskID, task.Status)
		}
		task.Status = StatusPaused
		task.LeaseOwner = ""
		task.LeaseExpiresAt = nil
		eventType = "TaskPaused"
		if instance.Status == StatusRunning {
			instance.Status = StatusPaused
		}
		instance.NextRunAt = nil
	case "resume":
		if task.Status != StatusPaused {
			return WorkflowTask{}, fmt.Errorf("task %d cannot be resumed from status %q", taskID, task.Status)
		}
		task.Status = StatusPending
		task.RunAt = now
		task.LeaseOwner = ""
		task.LeaseExpiresAt = nil
		eventType = "TaskResumed"
		if instance.Status == StatusPaused {
			instance.Status = StatusRunning
		}
		instance.NextRunAt = &now
	case "cancel":
		if task.Status == StatusCompleted || task.Status == StatusCanceled {
			return WorkflowTask{}, fmt.Errorf("task %d cannot be canceled from status %q", taskID, task.Status)
		}
		task.Status = StatusCanceled
		task.LeaseOwner = ""
		task.LeaseExpiresAt = nil
		task.State = nil
		eventType = "TaskCanceled"
		instance.Status = StatusCanceled
		instance.LastError = ""
		instance.NextRunAt = nil
	default:
		return WorkflowTask{}, fmt.Errorf("unsupported task action %q", action)
	}

	task.UpdatedAt = now
	instance.UpdatedAt = now
	instance.CurrentStepIndex = task.StepIndex
	instance.CurrentStepName = task.StepName
	instance.CurrentActivity = task.ActivityName

	sequence, err = s.appendEventTx(ctx, tx, instance.ID, sequence, eventType, map[string]any{
		"taskId":       task.ID,
		"stepIndex":    task.StepIndex,
		"stepName":     task.StepName,
		"activityName": task.ActivityName,
		"status":       task.Status,
	})
	if err != nil {
		return WorkflowTask{}, err
	}

	if action == "cancel" {
		sequence, err = s.appendEventTx(ctx, tx, instance.ID, sequence, "WorkflowCanceled", map[string]any{
			"taskId":    task.ID,
			"stepIndex": task.StepIndex,
			"stepName":  task.StepName,
		})
		if err != nil {
			return WorkflowTask{}, err
		}
	}

	if _, err := s.execTxQuery(ctx, tx, `
		UPDATE workflow_tasks
		SET status = ?, attempts = ?, run_at = ?, last_error = ?, lease_owner = ?, lease_expires_at = ?, state_json = ?, updated_at = ?
		WHERE id = ?
	`, task.Status, task.Attempts, formatTime(task.RunAt), task.LastError, task.LeaseOwner, nullableTime(task.LeaseExpiresAt), rawJSONString(task.State), formatTime(task.UpdatedAt), task.ID); err != nil {
		return WorkflowTask{}, fmt.Errorf("update workflow task action: %w", err)
	}

	instance.LastEventSequence = sequence
	if err := s.updateInstanceTx(ctx, tx, instance, snapshotFromInstance(instance), nil); err != nil {
		return WorkflowTask{}, err
	}
	if action == "cancel" {
		if err := s.enqueueCallbackTx(ctx, tx, instance, now); err != nil {
			return WorkflowTask{}, err
		}
	}

	if err := tx.Commit(); err != nil {
		return WorkflowTask{}, fmt.Errorf("commit task action transaction: %w", err)
	}
	if action == "cancel" && instance.CallbackURL != "" {
		s.notifyCallbacks()
	}

	result, err := s.GetTask(ctx, taskID)
	if err != nil {
		return WorkflowTask{}, err
	}
	s.emitLiveEvent(liveEventTaskUpdated, "task", fmt.Sprintf("%d", result.ID), result)
	s.emitLiveEvent(liveEventWorkflowUpdated, "workflow", result.WorkflowID, map[string]any{
		"workflowId": result.WorkflowID,
		"status":     instance.Status,
	})
	s.emitOperationEvent(result.WorkflowID, eventType, map[string]any{
		"taskId":       result.ID,
		"stepIndex":    result.StepIndex,
		"stepName":     result.StepName,
		"activityName": result.ActivityName,
		"status":       result.Status,
	})
	return result, nil
}

func (s *Service) completeTask(ctx context.Context, task WorkflowTask, definition DefinitionDetails, step StepDefinition, output json.RawMessage, contextUpdates map[string]any) error {
	tx, err := s.beginOwnedTaskTx(ctx, task, "task completion")
	if err != nil {
		return err
	}
	defer tx.Rollback()

	instance, err := s.getWorkflowTx(ctx, tx, task.WorkflowID)
	if err != nil {
		return err
	}

	now := time.Now().UTC()
	sequence := instance.LastEventSequence
	updatedContext, err := applyActivityResultToContext(instance.Context, step.Name, output, contextUpdates)
	if err != nil {
		return err
	}
	instance.Context = updatedContext
	instance.LastOutput = output
	instance.NextRunAt = nil

	sequence, err = s.appendEventTx(ctx, tx, instance.ID, sequence, "ActivityCompleted", map[string]any{
		"taskId":    task.ID,
		"stepIndex": task.StepIndex,
		"stepName":  step.Name,
		"activity":  step.Activity,
		"attempt":   task.Attempts,
		"output":    decodePayloadForEvent(output),
		"context":   decodePayloadForEvent(updatedContext),
	})
	if err != nil {
		return err
	}

	if _, err := s.execTxQuery(ctx, tx, `
		UPDATE workflow_tasks
		SET status = ?, lease_owner = '', lease_expires_at = NULL, state_json = '', updated_at = ?
		WHERE id = ?
	`, StatusCompleted, formatTime(now), task.ID); err != nil {
		return fmt.Errorf("mark workflow task complete: %w", err)
	}

	nextStepIndex, selectedTransition, err := resolveNextStep(definition.Document.Steps, task.StepIndex, updatedContext)
	if err != nil {
		return err
	}
	instance.UpdatedAt = now
	instance.LastEventSequence = sequence
	instance.LastError = ""

	if nextStepIndex < 0 {
		if len(definition.Document.EndOutput) > 0 {
			mappedOutput, err := resolveEndOutput(definition.Document.EndOutput, updatedContext)
			if err != nil {
				return err
			}
			output = mappedOutput
			instance.LastOutput = mappedOutput
		}
		sequence, err = s.appendEventTx(ctx, tx, instance.ID, sequence, "WorkflowCompleted", map[string]any{
			"completedAt": formatTime(now),
			"output":      decodePayloadForEvent(output),
		})
		if err != nil {
			return err
		}
		instance.Status = StatusCompleted
		instance.CurrentStepIndex = -1
		instance.CurrentStepName = ""
		instance.CurrentActivity = ""
		instance.LastEventSequence = sequence
		if err := s.updateInstanceTx(ctx, tx, instance, snapshotFromInstance(instance), output); err != nil {
			return err
		}
		if err := s.enqueueCallbackTx(ctx, tx, instance, now); err != nil {
			return err
		}
	} else {
		nextStep := definition.Document.Steps[nextStepIndex]
		if selectedTransition != nil {
			sequence, err = s.appendEventTx(ctx, tx, instance.ID, sequence, "TransitionSelected", map[string]any{
				"fromStep": task.StepName,
				"toStep":   nextStep.Name,
				"label":    selectedTransition.Label,
			})
			if err != nil {
				return err
			}
		}
		sequence, err = s.appendEventTx(ctx, tx, instance.ID, sequence, "ActivityScheduled", map[string]any{
			"stepIndex":   nextStepIndex,
			"stepName":    nextStep.Name,
			"activity":    nextStep.Activity,
			"maxAttempts": nextStep.Retry.MaxAttempts,
		})
		if err != nil {
			return err
		}
		if err := s.insertTaskTx(ctx, tx, instance.ID, nextStepIndex, nextStep, now); err != nil {
			return err
		}
		instance.Status = StatusRunning
		instance.CurrentStepIndex = nextStepIndex
		instance.CurrentStepName = nextStep.Name
		instance.CurrentActivity = nextStep.Activity
		instance.LastEventSequence = sequence
		instance.NextRunAt = &now
		if err := s.updateInstanceTx(ctx, tx, instance, snapshotFromInstance(instance), nil); err != nil {
			return err
		}
	}

	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit task completion transaction: %w", err)
	}
	if nextStepIndex >= 0 {
		s.notifyWorker()
	}

	s.emitLiveEvent("task.completed", "task", fmt.Sprintf("%d", task.ID), map[string]any{
		"taskId":     task.ID,
		"workflowId": task.WorkflowID,
		"stepIndex":  task.StepIndex,
		"stepName":   step.Name,
		"activity":   step.Activity,
		"status":     StatusCompleted,
	})
	if nextStepIndex < 0 {
		s.emitLiveEvent("workflow.completed", "workflow", task.WorkflowID, map[string]any{
			"workflowId": task.WorkflowID,
			"status":     StatusCompleted,
		})
		s.emitOperationEvent(task.WorkflowID, "WorkflowCompleted", map[string]any{
			"stepIndex": task.StepIndex,
			"stepName":  step.Name,
		})
		if instance.CallbackURL != "" {
			s.notifyCallbacks()
		}
	} else {
		s.emitLiveEvent(liveEventWorkflowUpdated, "workflow", task.WorkflowID, map[string]any{
			"workflowId": task.WorkflowID,
			"status":     StatusRunning,
			"stepIndex":  nextStepIndex,
		})
		s.emitOperationEvent(task.WorkflowID, "ActivityCompleted", map[string]any{
			"taskId":    task.ID,
			"stepIndex": task.StepIndex,
			"stepName":  step.Name,
			"activity":  step.Activity,
		})
	}

	return nil
}

func (s *Service) delayTask(ctx context.Context, task WorkflowTask, step StepDefinition, runAt time.Time, state json.RawMessage) error {
	tx, err := s.beginOwnedTaskTx(ctx, task, "task delay")
	if err != nil {
		return err
	}
	defer tx.Rollback()

	instance, err := s.getWorkflowTx(ctx, tx, task.WorkflowID)
	if err != nil {
		return err
	}

	now := time.Now().UTC()
	sequence := instance.LastEventSequence
	sequence, err = s.appendEventTx(ctx, tx, instance.ID, sequence, "ActivityWaiting", map[string]any{
		"taskId":    task.ID,
		"stepIndex": task.StepIndex,
		"stepName":  step.Name,
		"activity":  step.Activity,
		"runAt":     formatTime(runAt),
	})
	if err != nil {
		return err
	}

	attempts := task.Attempts
	if attempts > 0 {
		attempts--
	}

	if _, err := s.execTxQuery(ctx, tx, `
		UPDATE workflow_tasks
		SET status = ?, attempts = ?, run_at = ?, last_error = '', lease_owner = '', lease_expires_at = NULL, state_json = ?, updated_at = ?
		WHERE id = ?
	`, StatusPending, attempts, formatTime(runAt), rawJSONString(state), formatTime(now), task.ID); err != nil {
		return fmt.Errorf("delay workflow task: %w", err)
	}

	instance.Status = StatusRunning
	instance.LastEventSequence = sequence
	instance.LastError = ""
	instance.NextRunAt = &runAt
	instance.UpdatedAt = now
	if err := s.updateInstanceTx(ctx, tx, instance, snapshotFromInstance(instance), nil); err != nil {
		return err
	}

	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit task delay transaction: %w", err)
	}

	s.emitLiveEvent(liveEventTaskUpdated, "task", fmt.Sprintf("%d", task.ID), map[string]any{
		"taskId":     task.ID,
		"workflowId": task.WorkflowID,
		"status":     StatusPending,
		"runAt":      formatTime(runAt),
	})
	s.emitLiveEvent(liveEventWorkflowUpdated, "workflow", task.WorkflowID, map[string]any{
		"workflowId": task.WorkflowID,
		"status":     StatusRunning,
	})
	s.emitOperationEvent(task.WorkflowID, "ActivityWaiting", map[string]any{
		"taskId":    task.ID,
		"stepIndex": task.StepIndex,
		"stepName":  step.Name,
		"activity":  step.Activity,
		"runAt":     formatTime(runAt),
	})

	return nil
}

func (s *Service) waitTaskForSignal(ctx context.Context, task WorkflowTask, step StepDefinition, wait ActivitySignalWait) error {
	tx, err := s.beginOwnedTaskTx(ctx, task, "task wait")
	if err != nil {
		return err
	}
	defer tx.Rollback()

	instance, err := s.getWorkflowTx(ctx, tx, task.WorkflowID)
	if err != nil {
		return err
	}

	now := time.Now().UTC()
	sequence := instance.LastEventSequence
	payload := map[string]any{
		"taskId":     task.ID,
		"stepIndex":  task.StepIndex,
		"stepName":   step.Name,
		"activity":   step.Activity,
		"signalName": wait.SignalName,
	}
	if wait.TimeoutAt != nil {
		payload["timeoutAt"] = formatTime(*wait.TimeoutAt)
	}
	sequence, err = s.appendEventTx(ctx, tx, instance.ID, sequence, "ActivityWaitingForSignal", payload)
	if err != nil {
		return err
	}

	attempts := task.Attempts
	if attempts > 0 {
		attempts--
	}
	waitRunAt := parkedSignalRunAt(wait.TimeoutAt)
	if _, err := s.execTxQuery(ctx, tx, `
		UPDATE workflow_tasks
		SET status = ?, attempts = ?, run_at = ?, last_error = '', lease_owner = '', lease_expires_at = NULL, state_json = ?, updated_at = ?
		WHERE id = ?
	`, StatusWaiting, attempts, formatTime(waitRunAt), rawJSONString(wait.State), formatTime(now), task.ID); err != nil {
		return fmt.Errorf("park workflow task for signal: %w", err)
	}

	instance.Status = StatusRunning
	instance.LastEventSequence = sequence
	instance.LastError = ""
	if wait.TimeoutAt != nil {
		instance.NextRunAt = wait.TimeoutAt
	} else {
		instance.NextRunAt = nil
	}
	instance.UpdatedAt = now
	if err := s.updateInstanceTx(ctx, tx, instance, snapshotFromInstance(instance), nil); err != nil {
		return err
	}

	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit task wait transaction: %w", err)
	}

	s.emitLiveEvent(liveEventTaskUpdated, "task", fmt.Sprintf("%d", task.ID), map[string]any{
		"taskId":     task.ID,
		"workflowId": task.WorkflowID,
		"status":     StatusWaiting,
		"signalName": wait.SignalName,
	})
	s.emitLiveEvent(liveEventWorkflowUpdated, "workflow", task.WorkflowID, map[string]any{
		"workflowId": task.WorkflowID,
		"status":     StatusRunning,
	})
	s.emitOperationEvent(task.WorkflowID, "ActivityWaitingForSignal", payload)
	return nil
}

func (s *Service) handleTaskFailure(ctx context.Context, task WorkflowTask, step StepDefinition, execErr error) error {
	tx, err := s.beginOwnedTaskTx(ctx, task, "task failure")
	if err != nil {
		return err
	}
	defer tx.Rollback()

	instance, err := s.getWorkflowTx(ctx, tx, task.WorkflowID)
	if err != nil {
		return err
	}

	now := time.Now().UTC()
	sequence := instance.LastEventSequence

	if task.Attempts < task.MaxAttempts {
		nextRunAt := now.Add(time.Duration(step.Retry.BackoffSeconds) * time.Second)
		sequence, err = s.appendEventTx(ctx, tx, instance.ID, sequence, "ActivityRetryScheduled", map[string]any{
			"taskId":      task.ID,
			"stepIndex":   task.StepIndex,
			"stepName":    step.Name,
			"activity":    step.Activity,
			"attempt":     task.Attempts,
			"maxAttempts": task.MaxAttempts,
			"error":       execErr.Error(),
			"runAt":       formatTime(nextRunAt),
		})
		if err != nil {
			return err
		}

		if _, err := s.execTxQuery(ctx, tx, `
			UPDATE workflow_tasks
			SET status = ?, run_at = ?, last_error = ?, lease_owner = '', lease_expires_at = NULL, state_json = '', updated_at = ?
			WHERE id = ?
		`, StatusPending, formatTime(nextRunAt), execErr.Error(), formatTime(now), task.ID); err != nil {
			return fmt.Errorf("requeue workflow task: %w", err)
		}

		instance.Status = StatusRunning
		instance.LastEventSequence = sequence
		instance.LastError = execErr.Error()
		instance.NextRunAt = &nextRunAt
		instance.UpdatedAt = now
		if err := s.updateInstanceTx(ctx, tx, instance, snapshotFromInstance(instance), nil); err != nil {
			return err
		}
	} else {
		sequence, err = s.appendEventTx(ctx, tx, instance.ID, sequence, "ActivityFailed", map[string]any{
			"taskId":      task.ID,
			"stepIndex":   task.StepIndex,
			"stepName":    step.Name,
			"activity":    step.Activity,
			"attempt":     task.Attempts,
			"maxAttempts": task.MaxAttempts,
			"error":       execErr.Error(),
		})
		if err != nil {
			return err
		}
		sequence, err = s.appendEventTx(ctx, tx, instance.ID, sequence, "WorkflowFailed", map[string]any{
			"stepIndex": task.StepIndex,
			"stepName":  step.Name,
			"error":     execErr.Error(),
		})
		if err != nil {
			return err
		}

		if _, err := s.execTxQuery(ctx, tx, `
			UPDATE workflow_tasks
			SET status = ?, last_error = ?, lease_owner = '', lease_expires_at = NULL, state_json = '', updated_at = ?
			WHERE id = ?
		`, StatusFailed, execErr.Error(), formatTime(now), task.ID); err != nil {
			return fmt.Errorf("mark workflow task failed: %w", err)
		}

		instance.Status = StatusFailed
		instance.LastEventSequence = sequence
		instance.LastError = execErr.Error()
		instance.NextRunAt = nil
		instance.UpdatedAt = now
		if err := s.updateInstanceTx(ctx, tx, instance, snapshotFromInstance(instance), nil); err != nil {
			return err
		}
		if err := s.enqueueCallbackTx(ctx, tx, instance, now); err != nil {
			return err
		}
	}

	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit task failure transaction: %w", err)
	}
	if task.Attempts >= task.MaxAttempts && instance.CallbackURL != "" {
		s.notifyCallbacks()
	}

	if task.Attempts < task.MaxAttempts {
		s.emitLiveEvent(liveEventTaskUpdated, "task", fmt.Sprintf("%d", task.ID), map[string]any{
			"taskId":     task.ID,
			"workflowId": task.WorkflowID,
			"status":     StatusPending,
			"error":      execErr.Error(),
		})
		s.emitLiveEvent(liveEventWorkflowUpdated, "workflow", task.WorkflowID, map[string]any{
			"workflowId": task.WorkflowID,
			"status":     StatusRunning,
			"error":      execErr.Error(),
		})
		s.emitOperationEvent(task.WorkflowID, "ActivityRetryScheduled", map[string]any{
			"taskId":    task.ID,
			"stepIndex": task.StepIndex,
			"stepName":  step.Name,
			"activity":  step.Activity,
			"error":     execErr.Error(),
		})
	} else {
		s.emitLiveEvent(liveEventTaskFailed, "task", fmt.Sprintf("%d", task.ID), map[string]any{
			"taskId":     task.ID,
			"workflowId": task.WorkflowID,
			"status":     StatusFailed,
			"error":      execErr.Error(),
		})
		s.emitLiveEvent(liveEventWorkflowFailed, "workflow", task.WorkflowID, map[string]any{
			"workflowId": task.WorkflowID,
			"status":     StatusFailed,
			"error":      execErr.Error(),
		})
		s.emitOperationEvent(task.WorkflowID, "WorkflowFailed", map[string]any{
			"taskId":    task.ID,
			"stepIndex": task.StepIndex,
			"stepName":  step.Name,
			"activity":  step.Activity,
			"error":     execErr.Error(),
		})
	}

	return nil
}

func (s *Service) failTaskNow(ctx context.Context, task WorkflowTask, cause error) error {
	tx, err := s.beginOwnedTaskTx(ctx, task, "terminal failure")
	if err != nil {
		return err
	}
	defer tx.Rollback()

	instance, err := s.getWorkflowTx(ctx, tx, task.WorkflowID)
	if err != nil {
		return err
	}

	now := time.Now().UTC()
	sequence := instance.LastEventSequence
	sequence, err = s.appendEventTx(ctx, tx, instance.ID, sequence, "WorkflowFailed", map[string]any{
		"stepIndex": task.StepIndex,
		"stepName":  task.StepName,
		"error":     cause.Error(),
	})
	if err != nil {
		return err
	}

	if _, err := s.execTxQuery(ctx, tx, `
		UPDATE workflow_tasks
		SET status = ?, last_error = ?, lease_owner = '', lease_expires_at = NULL, state_json = '', updated_at = ?
		WHERE id = ?
	`, StatusFailed, cause.Error(), formatTime(now), task.ID); err != nil {
		return fmt.Errorf("mark task failed immediately: %w", err)
	}

	instance.Status = StatusFailed
	instance.LastEventSequence = sequence
	instance.LastError = cause.Error()
	instance.NextRunAt = nil
	instance.UpdatedAt = now
	if err := s.updateInstanceTx(ctx, tx, instance, snapshotFromInstance(instance), nil); err != nil {
		return err
	}
	if err := s.enqueueCallbackTx(ctx, tx, instance, now); err != nil {
		return err
	}

	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit terminal failure transaction: %w", err)
	}
	if instance.CallbackURL != "" {
		s.notifyCallbacks()
	}
	s.emitLiveEvent(liveEventTaskFailed, "task", fmt.Sprintf("%d", task.ID), map[string]any{
		"taskId":     task.ID,
		"workflowId": task.WorkflowID,
		"status":     StatusFailed,
		"error":      cause.Error(),
	})
	s.emitLiveEvent(liveEventWorkflowFailed, "workflow", task.WorkflowID, map[string]any{
		"workflowId": task.WorkflowID,
		"status":     StatusFailed,
		"error":      cause.Error(),
	})
	s.emitOperationEvent(task.WorkflowID, "WorkflowFailed", map[string]any{
		"taskId":    task.ID,
		"stepIndex": task.StepIndex,
		"stepName":  task.StepName,
		"error":     cause.Error(),
	})
	return nil
}

func (s *Service) claimNextTask(ctx context.Context) (WorkflowTask, bool, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return WorkflowTask{}, false, fmt.Errorf("begin task claim transaction: %w", err)
	}
	defer tx.Rollback()

	now := time.Now().UTC()
	rows, err := s.queryTx(ctx, tx, `
		SELECT id, workflow_id, step_index, step_name, activity_name, status, attempts, max_attempts,
		       run_at, last_error, lease_owner, lease_expires_at, state_json, executed_by, created_at, updated_at
		FROM workflow_tasks
		WHERE (status = ? AND run_at <= ?) OR (status = ? AND run_at <= ?)
		ORDER BY run_at ASC, id ASC
		LIMIT 1`+s.claimLockClause(), StatusPending, formatTime(now), StatusWaiting, formatTime(now))
	if err != nil {
		return WorkflowTask{}, false, fmt.Errorf("select runnable workflow task: %w", err)
	}

	if !rows.Next() {
		rows.Close()
		return WorkflowTask{}, false, nil
	}
	task, err := scanWorkflowTask(rows)
	// Close the cursor before executing any DML on the same connection.
	// pgx streams rows lazily; the connection is busy until rows.Close(),
	// so calling ExecContext with an open cursor returns a "conn busy" error.
	if closeErr := rows.Close(); closeErr != nil && err == nil {
		err = closeErr
	}
	if err != nil {
		return WorkflowTask{}, false, err
	}

	leaseExpiresAt := now.Add(s.cfg.LeaseDuration)
	// The claim must accept every status the SELECT above can return. A waiting
	// task becomes runnable when its signal timeout passes; if the claim only
	// matched pending rows it would be selected first on every poll and never
	// claimed, which would stop the queue (review item R-01).
	result, err := s.execTxQuery(ctx, tx, `
		UPDATE workflow_tasks
		SET status = ?, attempts = attempts + 1, lease_owner = ?, lease_expires_at = ?, executed_by = ?, updated_at = ?
		WHERE id = ? AND status IN (?, ?)
	`, StatusRunning, s.workerID, formatTime(leaseExpiresAt), s.workerID, formatTime(now), task.ID, StatusPending, StatusWaiting)
	if err != nil {
		return WorkflowTask{}, false, fmt.Errorf("claim workflow task: %w", err)
	}

	rowsAffected, err := result.RowsAffected()
	if err != nil {
		return WorkflowTask{}, false, fmt.Errorf("count task claim rows: %w", err)
	}
	if rowsAffected == 0 {
		return WorkflowTask{}, false, nil
	}

	if err := tx.Commit(); err != nil {
		return WorkflowTask{}, false, fmt.Errorf("commit task claim transaction: %w", err)
	}

	task.Status = StatusRunning
	task.Attempts++
	task.LeaseOwner = s.workerID
	task.LeaseExpiresAt = &leaseExpiresAt
	task.UpdatedAt = now
	return task, true, nil
}

// claimLockClause makes concurrent claimers on PostgreSQL skip a row another
// worker is claiming instead of selecting it and losing the conditional update.
func (s *Service) claimLockClause() string {
	if s.dialect.IsPostgres() {
		return " FOR UPDATE SKIP LOCKED"
	}
	return ""
}

func (s *Service) GetTask(ctx context.Context, taskID int64) (WorkflowTask, error) {
	row := s.queryRowDB(ctx, `
		SELECT id, workflow_id, step_index, step_name, activity_name, status, attempts, max_attempts,
		       run_at, last_error, lease_owner, lease_expires_at, state_json, executed_by, created_at, updated_at
		FROM workflow_tasks
		WHERE id = ?
	`, taskID)
	task, err := scanWorkflowTask(row)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return WorkflowTask{}, ErrNotFound
		}
		return WorkflowTask{}, err
	}
	return task, nil
}

func (s *Service) requeueExpiredTasks(ctx context.Context) error {
	now := time.Now().UTC()
	result, err := s.execDBQuery(ctx, `
		UPDATE workflow_tasks
		SET status = ?, lease_owner = '', lease_expires_at = NULL, updated_at = ?
		WHERE status = ? AND lease_expires_at IS NOT NULL AND lease_expires_at <= ?
	`, StatusPending, formatTime(now), StatusRunning, formatTime(now))
	if err != nil {
		return fmt.Errorf("requeue expired workflow tasks: %w", err)
	}

	count, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("count expired workflow tasks: %w", err)
	}

	if count > 0 {
		s.logger.Warn("requeued expired workflow tasks", "count", count)
		s.emitLiveEvent("queue.snapshot", "queue", "tasks", map[string]any{
			"queue":         "tasks",
			"requeuedCount": count,
		})
	}

	return nil
}

func (s *Service) getTaskTx(ctx context.Context, tx *sql.Tx, taskID int64) (WorkflowTask, error) {
	row := s.queryRowTx(ctx, tx, `
		SELECT id, workflow_id, step_index, step_name, activity_name, status, attempts, max_attempts,
		       run_at, last_error, lease_owner, lease_expires_at, state_json, executed_by, created_at, updated_at
		FROM workflow_tasks
		WHERE id = ?
	`, taskID)
	task, err := scanWorkflowTask(row)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return WorkflowTask{}, ErrNotFound
		}
		return WorkflowTask{}, err
	}
	return task, nil
}

func (s *Service) insertTaskTx(ctx context.Context, tx *sql.Tx, workflowID string, stepIndex int, step StepDefinition, now time.Time) error {
	_, err := s.execTxQuery(ctx, tx, `
		INSERT INTO workflow_tasks (
			workflow_id, step_index, step_name, activity_name, status, attempts, max_attempts,
			run_at, lease_owner, lease_expires_at, last_error, state_json, executed_by, created_at, updated_at
		) VALUES (?, ?, ?, ?, ?, 0, ?, ?, '', NULL, '', '', '', ?, ?)
	`, workflowID, stepIndex, step.Name, step.Activity, StatusPending, step.Retry.MaxAttempts, formatTime(now), formatTime(now), formatTime(now))
	if err != nil {
		return fmt.Errorf("insert workflow task: %w", err)
	}
	return nil
}

func (s *Service) appendEventTx(ctx context.Context, tx *sql.Tx, workflowID string, sequence int, eventType string, payload any) (int, error) {
	nextSequence := sequence + 1
	payloadJSON, err := json.Marshal(payload)
	if err != nil {
		return sequence, fmt.Errorf("encode workflow event %s: %w", eventType, err)
	}

	if _, err := s.execTxQuery(ctx, tx, `
		INSERT INTO workflow_events (workflow_id, sequence, event_type, payload, created_at)
		VALUES (?, ?, ?, ?, ?)
	`, workflowID, nextSequence, eventType, string(payloadJSON), formatTime(time.Now().UTC())); err != nil {
		return sequence, fmt.Errorf("insert workflow event %s: %w", eventType, err)
	}

	return nextSequence, nil
}

func decodePayloadForEvent(raw json.RawMessage) any {
	if len(raw) == 0 {
		return nil
	}

	var payload any
	if err := json.Unmarshal(raw, &payload); err != nil {
		return string(raw)
	}
	return payload
}

func scanWorkflowTask(scanner interface{ Scan(...any) error }) (WorkflowTask, error) {
	var (
		task         WorkflowTask
		runAt        string
		lastError    sql.NullString
		leaseOwner   sql.NullString
		leaseExpires sql.NullString
		state        sql.NullString
		executedBy   sql.NullString
		createdAt    string
		updatedAt    string
	)
	if err := scanner.Scan(
		&task.ID,
		&task.WorkflowID,
		&task.StepIndex,
		&task.StepName,
		&task.ActivityName,
		&task.Status,
		&task.Attempts,
		&task.MaxAttempts,
		&runAt,
		&lastError,
		&leaseOwner,
		&leaseExpires,
		&state,
		&executedBy,
		&createdAt,
		&updatedAt,
	); err != nil {
		return WorkflowTask{}, fmt.Errorf("scan workflow task: %w", err)
	}
	// Task timestamps drive scheduling and are written back by task actions,
	// so an unparseable value is an error: silently using the zero time would
	// make the task immediately due or rewrite run_at as year 1.
	var err error
	if task.RunAt, err = parseStoredTime(runAt); err != nil {
		return WorkflowTask{}, fmt.Errorf("scan workflow task %d run_at: %w", task.ID, err)
	}
	task.LastError = lastError.String
	task.LeaseOwner = leaseOwner.String
	if leaseExpires.Valid && leaseExpires.String != "" {
		parsed, err := parseStoredTime(leaseExpires.String)
		if err != nil {
			return WorkflowTask{}, fmt.Errorf("scan workflow task %d lease_expires_at: %w", task.ID, err)
		}
		task.LeaseExpiresAt = &parsed
	}
	task.State = json.RawMessage(state.String)
	task.ExecutedBy = executedBy.String
	task.CreatedAt = mustParseTime(createdAt)
	task.UpdatedAt = mustParseTime(updatedAt)
	return task, nil
}
