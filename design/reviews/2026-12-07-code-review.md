# Code Review — 2026-12-07

| | |
|---|---|
| Baseline commit | `b40a9c4` (main) |
| Scope | Go backend in depth (`internal/workflow`, `internal/api`, `internal/server`, `internal/livebus`, `cmd/app`); UI skimmed |
| Checks at baseline | `go vet ./...` clean; `go test ./...` passes |
| Status | Complete — every item is fixed or implemented (see the summary below) |

This document records defects and improvement work found during a review of the
codebase. Unlike the numbered design documents, it describes **known gaps, not
implemented behavior**. When a task is fixed, tick its checkbox, add the PR or commit
reference, and update any affected design document in the same change.

## How to use this document

- Each item has a stable ID (`R-01` …) to reference from branches, commits and PRs
  (for example `fix(workflow): R-01 claim timed-out signal waits`).
- `- [ ]` means open, `- [x]` means done. Sub-tasks can be ticked independently.
- **Verified** means the behavior was reproduced with a test during the review.
  **Suspected** means it was found by reading the code but not reproduced.
- Each defect has a "Done when" line. Ship a regression test with every fix.

## Progress summary

| ID | Title | Severity | Evidence | Status |
|---|---|---|---|---|
| R-01 | Timed-out signal wait stalls the whole task queue | Critical | Verified | Fixed (#11) |
| R-02 | Cancel during step execution is overwritten | High | Verified | Fixed (#12) |
| R-03 | Leases are never renewed; long steps can run twice | High | Code reading | Fixed (#13) |
| R-04 | `node.maxConcurrentTasks` is ignored; worker is serial | High | Code reading | Fixed (#14) |
| R-05 | Callback delivery is not durable | Medium | Code reading | Fixed (#15) |
| R-06 | PostgreSQL event-sequence race | Medium | Verified | Fixed (#17) |
| R-07 | WebSocket dropped every 30 s by API timeout middleware | Medium | Verified | Fixed (#18) |
| R-08 | Slow AI endpoints exceed server `WriteTimeout` | Medium | Verified | Fixed (#19) |
| R-09 | Live events do not cross nodes; UI shows stale data | Medium | Verified | Fixed (#20) |
| R-10 | `http-request` activity allows requests to internal networks | Medium | Code reading | Fixed (#21) |
| R-11 | `workflow.scriptEnabled` has no effect | Low | Code reading | Fixed (#22) |
| R-12 | Timestamps stored as non-sortable text | Low | Code reading | Fixed (#23) |
| R-13 | `mustParseTime` hides parse errors | Low | Code reading | Fixed (#24) |
| I-01 | Share task state-transition code | Improvement | — | Done (#27) |
| I-02 | Exponential backoff with jitter for retries | Improvement | — | Done (#28) |
| I-03 | Race detector and Postgres in CI; concurrency tests | Improvement | — | Done (#17, #29) |
| I-04 | Frontend unit tests | Improvement | — | Done (#25; extended in #31) |
| I-05 | Split oversized UI pages | Improvement | — | Done (#31) |
| I-06 | Bring CLAUDE.md up to date | Improvement | — | Done (#32) |
| I-07 | Document delivery semantics | Improvement | — | Done (#32) |

---

## Defects

### R-01 — Timed-out signal wait stalls the whole task queue

- [x] **R-01** · Critical · Verified · Fixed in #11

**Where:** `internal/workflow/service_tasks.go`, `claimNextTask`.

**Problem.** The claim `SELECT` returns tasks that are `pending` *or* `waiting` with
`run_at <= now`. A `waiting` task's `run_at` is its signal timeout. The following
`UPDATE ... WHERE id = ? AND status = 'pending'` never matches a `waiting` row, so it
affects 0 rows and the claim returns "no work". Because the query orders by `run_at`,
the same expired waiting task is selected first on every poll.

**Impact.** As soon as one `wait-signal`, `approval`, `manual-task` or `human-wait`
step with `timeoutSeconds` expires, the node processes no more tasks. The timed-out
run never fails, and every other run stays `running`. During review, an unrelated
`noop` workflow never completed.

**Fix.**
- [x] Allow both statuses in the claim update: `WHERE id = ? AND status IN ('pending','waiting')`
      (or sweep expired waiting tasks back to `pending` before claiming).
- [x] Add a regression test: wait-signal with a 1 s timeout, let it expire, start an
      unrelated workflow, and assert that both reach a terminal state (`failed` / `completed`).

**Done when:** an expired signal wait fails its own run and no longer blocks other runs.

---

### R-02 — Cancel during step execution is overwritten

- [x] **R-02** · High · Verified · Fixed in #12

**Where:** `internal/workflow/service_tasks.go`: `completeTask`, `handleTaskFailure`,
`delayTask`, `waitTaskForSignal`, `failTaskNow`.

**Problem.** After an activity returns, these functions update the task with
`WHERE id = ?` only, and then overwrite the instance status. They never check that the
task is still `running` and still leased by this worker.

**Impact.** A run cancelled (or a task paused) while its step is executing goes back to
`running`, and the next step is scheduled. Reproduced in review: the workflow was
`running` and step 2 was `pending` after a mid-step cancel.

**Fix.**
- [x] Inside each transaction, re-read the task and require `status = 'running' AND lease_owner = <workerID>`
      (or add those conditions to the `UPDATE` and check `RowsAffected`).
- [x] If ownership was lost, roll back, log, and discard the activity result.
- [x] Do not move an instance out of `canceled` / `completed` / `paused` from a stale worker.
- [x] Regression test: an activity that calls `CancelWorkflow` while it runs; assert the
      run stays `canceled` and no next task is inserted.

**Done when:** operator actions taken during a step always win over the late result.

---

### R-03 — Leases are never renewed; long steps can run twice

- [x] **R-03** · High · Code reading · Fixed in #13

**Where:** `claimNextTask` (`workflow.leaseDuration`, default 30 s); `requeueExpiredTasks`.

**Problem.** A lease is set once at claim time and never extended. `agent`, MCP and
`http-request` activities can take up to 120 s. On a multi-node deployment, another
worker requeues the task after 30 s and runs it again. Without R-02's ownership check,
both executions then complete, and the next step is scheduled twice.

**Fix.**
- [x] Renew the lease periodically (for example every `leaseDuration/3`) while the activity runs.
- [x] Cancel the activity context if a renewal finds the lease was lost.
- [x] Keep the activity HTTP timeouts below the lease duration, or document the relationship.
      (Not needed once renewal exists: the lease no longer bounds activity duration.)
- [x] Test: with a short lease and a slow activity, assert that the task runs exactly once.

**Depends on:** R-02.

---

### R-04 — `node.maxConcurrentTasks` is ignored; worker is serial

- [x] **R-04** · High · Code reading · Fixed in #14

**Where:** `internal/workflow/service.go` (`Start`, `runWorkerPass`); `cmd/app/serve.go`.

**Problem.** The worker loop runs `RunOnce` sequentially, up to 16 tasks per pass.
`node.maxConcurrentTasks` is only recorded in node registration and logs. One slow AI
step blocks every other workflow on the node. Expired leases are also not requeued while
a long step is running.

**Fix.**
- [x] Run a bounded pool (semaphore) of `maxConcurrentTasks` workers, each claiming independently.
- [x] Run `requeueExpiredTasks` on its own ticker, not only at the start of a pass.
- [x] Wait for in-flight tasks during graceful shutdown, up to `server.shutdownTimeout`.
- [x] SQLite note: `SetMaxOpenConns(1)` serializes database access. Keep transactions short
      and never hold one across `activity.Execute`, which the current code already avoids.

**Depends on:** R-02, R-03 (concurrency makes both races more likely).

---

### R-05 — Callback delivery is not durable

- [x] **R-05** · Medium · Code reading · Fixed in #15

**Where:** `completeTask` (goroutine) → `deliverCallback` in `service_instances.go`.

**Problem.** Callbacks are sent from an untracked goroutine that sleeps 5/15/45 s
between retries. A restart or shutdown loses the delivery, and `callback_status` stays
empty. Failed and cancelled runs never trigger a callback, and `deliverCallback` uses
`http.DefaultClient`.

**Fix.**
- [x] Add a `workflow_callbacks` outbox row in the same transaction that reaches a terminal state.
- [x] Have the worker deliver pending callbacks with backoff and record attempts and the last error.
- [x] Decide and document whether `failed` / `canceled` runs send callbacks.
      (Decision: yes, all terminal states send one, distinguished by `X-Orchestra-Event`.)
- [x] Use a dedicated `http.Client`; re-check the callback allowlist at delivery time.
- [x] Test: a callback pending across a service restart is still delivered.

---

### R-06 — PostgreSQL event-sequence race

- [x] **R-06** · Medium · Fixed in #17 · Verified (reproduced on PostgreSQL 16: 54 of 60 concurrent signals failed
      with a duplicate sequence; a cancel racing a completion deadlocked)

**Where:** `getWorkflowTx` + `appendEventTx`; `claimNextTask` (Postgres path).

**Problem.** Each transaction reads `last_event_sequence` and inserts `sequence+1`
without locking the instance row. Under PostgreSQL's default READ COMMITTED, a
concurrent signal and step completion should collide on `UNIQUE(workflow_id, sequence)`.
A failed completion leaves the task `running` until its lease expires, and it then runs
again. On SQLite, the single connection serializes access, which hides this.

**Fix.**
- [x] Lock the instance row in `getWorkflowTx` on Postgres (`SELECT ... FOR UPDATE`).
      Result writers lock the run row before the task row, the same order as signal, cancel
      and task actions.
- [x] Claim tasks with `FOR UPDATE SKIP LOCKED` on Postgres to cut contention between workers.
- [x] Add a Postgres integration test (CI service container) that signals while a step completes.

---

### R-07 — WebSocket dropped every 30 s by API timeout middleware

- [x] **R-07** · Medium · Fixed in #18 · Verified

**Where:** `internal/api/router.go` (`middleware.Timeout(30 * time.Second)` on the whole
router); `internal/api/handler_stream.go` uses `r.Context()`.

**Problem.** The 30 s deadline also applies to `/api/ws`, so the stream closes and the
browser reconnects roughly every 30 s. Events published during each reconnect are lost.

**Fix.**
- [x] Apply the timeout middleware to REST routes only; mount `/ws` outside it.
      (Done by exempting WebSocket upgrades inside the middleware.)
- [x] Check that the `http.Server` `WriteTimeout` does not affect the hijacked connection either.
      (Checked: current net/http clears deadlines on hijack; the handler also clears them
      explicitly, since the `http.Hijacker` contract leaves that to the caller.)

---

### R-08 — Slow AI endpoints exceed server `WriteTimeout`

- [x] **R-08** · Medium · Fixed in #19 · Verified (a slow provider got 502 `context deadline exceeded` from the
      request timeout; with only that fixed, the server write timeout cut the response with EOF)

**Where:** `cmd/app/serve.go` (`WriteTimeout` = `server.writeTimeout`, default 15 s);
`/api/ai/enhance-prompt`, `/api/ai/script-assist`, `/api/mcp-servers/{id}/explore`.

**Problem.** The AI client allows 120 s, but the server stops writing the response after
15 s (and the router middleware after 30 s). Slow model responses should fail with a
connection reset.

**Fix.**
- [x] Give long-running endpoints their own timeout via `http.ResponseController.SetWriteDeadline`,
      or run them as async jobs. (Own route group: 3-minute timeout plus extended write deadline.)
- [x] Align the documented timeouts.

---

### R-09 — Live events do not cross nodes; UI shows stale data

- [x] **R-09** · Medium · Fixed in #20 · Verified

**Where:** `internal/livebus/bus.go` (in-process only);
`ui/src/live/WorkflowLiveProvider.tsx` (5-minute `staleTime` while connected).

**Problem.** Events published on worker-only nodes never reach the controller's
WebSocket clients. The UI assumes push updates while connected and stops refetching, so
runs processed by other nodes look frozen for up to 5 minutes.

**Fix.**
- [x] Fan events out across nodes (Postgres `LISTEN/NOTIFY`, or have the controller tail `workflow_events`).
      (Chose `LISTEN/NOTIFY`: multi-node deployments already require PostgreSQL.)
- [x] Until then, use a shorter `staleTime` or a periodic refetch when the cluster has more than one node.
      (Not needed: the relay makes push work across nodes, and it sends `missed_events` after reconnecting.)

---

### R-10 — `http-request` activity allows requests to internal networks

- [x] **R-10** · Medium · Code reading · Fixed in #21

**Where:** `internal/workflow/activities.go` (`validateHTTPRequestURL`); MCP server URLs;
`http-get` / `http-post` / `webhook` aliases.

**Problem.** Only the scheme and host are validated. Anyone who can edit workflow
definitions can make the server call loopback, private ranges or cloud metadata
(`169.254.169.254`). Callbacks have an allowlist; outbound activities do not.

**Fix.**
- [x] Add an outbound egress policy (config allow/deny CIDRs and hosts). Block loopback,
      link-local and metadata addresses by default. (CIDR-based; host names are covered
      because the check runs on the resolved address.)
- [x] Enforce it in a custom `net.Dialer.Control` so DNS rebinding and redirects are covered.
- [x] Apply the same policy to MCP connections and callbacks.

---

### R-11 — `workflow.scriptEnabled` has no effect

- [x] **R-11** · Low · Code reading · Fixed in #22

**Where:** `internal/workflow/service.go` always registers `script`; `activities.go`
gates a duplicate registration on `ScriptEnabled`.

**Problem.** The flag is documented as "disabled by default", but saved scripts always run.

**Fix.**
- [x] Either honor the flag (reject `script` steps at validation and execution when disabled)
      or remove the flag and update the docs and `example.config.toml`.
      (Decision: removed. Scripts stay always available; old config keys are ignored.)

---

### R-12 — Timestamps stored as non-sortable text

- [x] **R-12** · Low · Code reading · Fixed in #23

**Where:** `internal/workflow/service_util.go` (`formatTime` uses `time.RFC3339Nano`);
`run_at` and `lease_expires_at` are `TEXT` and compared with `<=` in SQL.

**Problem.** RFC3339Nano trims trailing zeros, so text order is not time order within
the same second (`…:00.12Z` sorts after `…:00.123Z`). Claims and lease expiry can be off
by under a second, and ordering can be wrong.

**Fix.**
- [x] Use a fixed-width layout (`2006-01-02T15:04:05.000000000Z`) for all stored times,
      keeping reads backward compatible. (Applies to the auth store too, which compares
      session and audit expiry the same way.)
- [ ] Or use native timestamp columns on Postgres.

---

### R-13 — `mustParseTime` hides parse errors

- [x] **R-13** · Low · Code reading · Fixed in #24

**Where:** `internal/workflow/service_util.go`.

**Problem.** A malformed stored timestamp silently becomes `0001-01-01`, which can make
a task look immediately runnable or expired.

**Fix.**
- [x] Return or log the error; at minimum, log once per bad value with the row ID.
      (Task scheduling timestamps now fail with the task ID; display-only ones are logged once.)

---

## Improvements

### I-01 — Share task state-transition code

- [x] **I-01** (`inOwnedTaskTxn` / `ownedTaskTxn` in `internal/workflow/task_transitions.go`)

`completeTask`, `delayTask`, `waitTaskForSignal`, `handleTaskFailure` and `failTaskNow`
each repeat: begin tx → load instance → append events → update task → update instance →
commit → emit live events. Extract a helper, for example
`withOwnedTask(ctx, task, func(tx, instance) (events, error))`, so the R-02 ownership
check and future invariants live in one place.

### I-02 — Exponential backoff with jitter for retries

- [x] **I-02** (`backoffMultiplier`, `maxBackoffSeconds`, `jitter` in `RetryPolicy`; `internal/workflow/retry.go`)

`handleTaskFailure` uses a fixed `retry.backoffSeconds`. Add an optional multiplier and
max backoff with jitter; keep the existing field as the base delay.

### I-03 — Strengthen CI

- [x] **I-03a** Run `go test -race ./...` in CI.
- [x] **I-03b** Add a PostgreSQL job (service container) running the workflow tests against Postgres.
- [x] **I-03c** Add engine concurrency tests (parallel signal and completion, cancel during execution, lease expiry).
      (Added with the fixes: `TestPostgresConcurrentSignalsAndCompletionsDoNotRace`,
      `TestPostgresCancelRacingCompletionLeavesNoRunnableTask`, `TestPostgresParallelWorkersClaimEachTaskOnce`,
      `TestCancelDuringExecutionIsNotOverwritten`, `TestStaleClaimResultIsDiscardedAfterReclaim`,
      `TestLongActivityKeepsLeaseAndRunsOnce`, `TestLeaseLossCancelsRunningActivity` and the worker-pool tests.)

### I-04 — Frontend tests

- [x] **I-04** · Implemented in `68c7912`

Vitest covers graph ↔ workflow definition compilation and API client error handling.
Run `npm test --prefix ui` locally; CI runs the same command.

### I-05 — Split oversized UI pages

- [x] **I-05a** `ui/src/pages/WorkflowDesignerPage.tsx` (≈2,650 lines): extract the canvas,
      property panels, toolbar and persistence hooks. (Now ≈830 lines: modals and canvas elements
      in `components/designer/`; graph compilation and change classification in `workflowDesignerModel.ts`.)
- [x] **I-05b** `ui/src/pages/JsonSchemaEditorPage.tsx` (≈1,270 lines): extract editor sections and validation.
      (Now ≈700 lines: model, conversion, tree operations and validation in `jsonSchemaEditorModel.ts`.)

### I-06 — Bring CLAUDE.md up to date

- [x] **I-06**

CLAUDE.md still describes `/ext/*` as unauthenticated and AI enhancement as GPT-4o only,
and omits `internal/auth`, `internal/database`, clustering/nodes, import/export, JSON
schemas and the Postgres option. Point it at `design/` as the canonical reference.

### I-07 — Document delivery semantics

- [x] **I-07** ("Delivery guarantees" in `design/03-workflow-engine.md`)

Once R-02, R-03 and R-05 land, update `design/03-workflow-engine.md` and
`design/10-operations-and-reliability.md` to state the guarantees explicitly:
at-least-once activity execution, single completion per task, and durable callbacks.

---

## Suggested order

1. **R-01, R-02.** Small, verified, high impact. Ship with regression tests.
2. **R-07, R-11, R-13.** Quick fixes.
3. **R-03 → R-04,** together with **I-01**.
4. **R-05, R-06, I-03.**
5. **R-08, R-09, R-10, R-12.**
6. **I-02, I-04, I-05, I-06, I-07.**

## Changelog

| Date | Change |
|---|---|
| 2026-12-07 | Initial review at `b40a9c4`. |
| 2026-12-07 | R-01 to R-13 fixed (#11–#24); review verified R-06 to R-09 by reproduction. |
| 2026-12-07 | I-01 to I-07 implemented (#25, #27–#32). Review complete. |
