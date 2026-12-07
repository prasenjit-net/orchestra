package workflow

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

// ownedTaskTxn is one transaction that records the outcome of a claimed task:
// completion, delay, signal wait, retry, failure, or release. It is created by
// inOwnedTaskTxn, which owns the transaction lifecycle, so every outcome
// follows the same invariants:
//
//   - the transaction is fenced (see beginOwnedTaskTx), so a task that changed
//     hands is never written;
//   - durable events get consecutive sequence numbers (appendEvent);
//   - every task update clears the lease (updateTask);
//   - live events, worker wake-ups and callback notifications run only after
//     the transaction commits (afterCommit and the emit helpers).
type ownedTaskTxn struct {
	s        *Service
	tx       *sql.Tx
	task     WorkflowTask
	instance WorkflowInstance
	now      time.Time

	afterCommit []func()
}

// inOwnedTaskTxn runs body inside a fenced transaction for task. purpose names
// the transaction in errors ("task completion", "task delay", …).
func (s *Service) inOwnedTaskTxn(ctx context.Context, task WorkflowTask, purpose string, body func(ctx context.Context, t *ownedTaskTxn) error) error {
	tx, err := s.beginOwnedTaskTx(ctx, task, purpose)
	if err != nil {
		return err
	}
	defer tx.Rollback()

	instance, err := s.getWorkflowTx(ctx, tx, task.WorkflowID)
	if err != nil {
		return err
	}
	t := &ownedTaskTxn{s: s, tx: tx, task: task, instance: instance, now: time.Now().UTC()}
	if err := body(ctx, t); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit %s transaction: %w", purpose, err)
	}
	for _, run := range t.afterCommit {
		run()
	}
	return nil
}

// appendEvent appends a durable workflow event with the next sequence number.
func (t *ownedTaskTxn) appendEvent(ctx context.Context, eventType string, payload map[string]any) error {
	sequence, err := t.s.appendEventTx(ctx, t.tx, t.instance.ID, t.instance.LastEventSequence, eventType, payload)
	if err != nil {
		return err
	}
	t.instance.LastEventSequence = sequence
	return nil
}

// taskUpdate describes the new state of the task row. Nil fields are left
// unchanged. The lease is always cleared and updated_at always set.
type taskUpdate struct {
	Status    string
	Attempts  *int
	RunAt     *time.Time
	LastError *string
	// State replaces state_json; a non-nil empty value clears it.
	State *json.RawMessage
}

func (t *ownedTaskTxn) updateTask(ctx context.Context, update taskUpdate) error {
	set := []string{"status = ?"}
	args := []any{update.Status}
	if update.Attempts != nil {
		set = append(set, "attempts = ?")
		args = append(args, *update.Attempts)
	}
	if update.RunAt != nil {
		set = append(set, "run_at = ?")
		args = append(args, formatTime(*update.RunAt))
	}
	if update.LastError != nil {
		set = append(set, "last_error = ?")
		args = append(args, *update.LastError)
	}
	if update.State != nil {
		set = append(set, "state_json = ?")
		args = append(args, rawJSONString(*update.State))
	}
	set = append(set, "lease_owner = ''", "lease_expires_at = NULL", "updated_at = ?")
	args = append(args, formatTime(t.now), t.task.ID)

	if _, err := t.s.execTxQuery(ctx, t.tx, `UPDATE workflow_tasks SET `+strings.Join(set, ", ")+` WHERE id = ?`, args...); err != nil {
		return fmt.Errorf("update workflow task %d to %s: %w", t.task.ID, update.Status, err)
	}
	return nil
}

// saveInstance writes the run's snapshot. lastOutput, when set, is stored as
// the run's final output.
func (t *ownedTaskTxn) saveInstance(ctx context.Context, lastOutput json.RawMessage) error {
	t.instance.UpdatedAt = t.now
	return t.s.updateInstanceTx(ctx, t.tx, t.instance, snapshotFromInstance(t.instance), lastOutput)
}

// finishRun saves a run that has reached a terminal state and queues its
// callback, if it has one.
func (t *ownedTaskTxn) finishRun(ctx context.Context, lastOutput json.RawMessage) error {
	if err := t.saveInstance(ctx, lastOutput); err != nil {
		return err
	}
	if err := t.s.enqueueCallbackTx(ctx, t.tx, t.instance, t.now); err != nil {
		return err
	}
	if t.instance.CallbackURL != "" {
		t.afterCommit = append(t.afterCommit, t.s.notifyCallbacks)
	}
	return nil
}

// emitTask queues a live task event carrying taskId, workflowId and status.
func (t *ownedTaskTxn) emitTask(eventType, status string, extra map[string]any) {
	payload := map[string]any{"taskId": t.task.ID, "workflowId": t.task.WorkflowID, "status": status}
	for key, value := range extra {
		payload[key] = value
	}
	t.afterCommit = append(t.afterCommit, func() {
		t.s.emitLiveEvent(eventType, "task", fmt.Sprintf("%d", t.task.ID), payload)
	})
}

// emitWorkflow queues a live workflow event carrying workflowId and status.
func (t *ownedTaskTxn) emitWorkflow(eventType, status string, extra map[string]any) {
	payload := map[string]any{"workflowId": t.task.WorkflowID, "status": status}
	for key, value := range extra {
		payload[key] = value
	}
	t.afterCommit = append(t.afterCommit, func() {
		t.s.emitLiveEvent(eventType, "workflow", t.task.WorkflowID, payload)
	})
}

// emitOperation queues an entry for the live operations log.
func (t *ownedTaskTxn) emitOperation(eventType string, payload map[string]any) {
	t.afterCommit = append(t.afterCommit, func() {
		t.s.emitOperationEvent(t.task.WorkflowID, eventType, payload)
	})
}

// stepPayload is the identity of the task's step that most events carry,
// plus any extra fields.
func stepPayload(task WorkflowTask, step StepDefinition, extra map[string]any) map[string]any {
	payload := map[string]any{
		"taskId":    task.ID,
		"stepIndex": task.StepIndex,
		"stepName":  step.Name,
		"activity":  step.Activity,
	}
	for key, value := range extra {
		payload[key] = value
	}
	return payload
}

// attemptNotConsumed is the attempt count to store when a run of the task did
// not use up an attempt (delays, signal waits, interrupted runs): the claim
// incremented it, so take that back.
func attemptNotConsumed(task WorkflowTask) *int {
	attempts := task.Attempts
	if attempts > 0 {
		attempts--
	}
	return &attempts
}

func ptr[T any](value T) *T { return &value }
