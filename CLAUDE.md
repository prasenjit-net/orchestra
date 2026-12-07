# CLAUDE.md

This file provides guidance to Claude Code (claude.ai/code) when working with code in this repository.

The canonical, detailed design lives in [`design/`](design/README.md). This file is a quick
orientation. When they disagree, the code wins, then `design/`; update both in the same change.
Open review findings and their fix status are tracked in `design/reviews/`.

## Commands

```bash
# Install all dependencies (Go + UI)
make install-deps

# Initialise a project directory (writes config.toml, .env, data/)
make init

# Full production build (UI then Go binary)
make build

# Build and run the binary; or develop with hot reload (Go server proxies the UI to Vite)
make run
make dev-all            # backend + Vite together; open http://localhost:8080

# Go tests (CI runs them with the race detector)
make test
make test GO_TEST_FLAGS=-race
go test ./internal/workflow/ -run TestServiceName

# PostgreSQL integration tests (skipped unless the URL is set; each test uses its own schema)
docker run -d --name orchestra-pg-test -p 127.0.0.1:55432:5432 \
  -e POSTGRES_USER=orchestra -e POSTGRES_DB=orchestra_test -e POSTGRES_HOST_AUTH_METHOD=trust postgres:16-alpine
ORCHESTRA_TEST_POSTGRES_URL='postgres://orchestra@127.0.0.1:55432/orchestra_test?sslmode=disable' \
  go test -run '^TestPostgres' ./internal/workflow/ ./internal/liverelay/

# UI unit tests (Vitest), lint and type check
make test-ui
make lint-ui
cd ui && npm run build  # tsc -b + vite build

# Backend lint / format
make lint               # go vet
make fmt
```

> **Important**: `ui/dist` must be populated before Go can compile (the binary embeds it via
> `//go:embed`). Run `make build-ui` before `make build-go` or `go test` on a fresh clone.

CLI (`go run .` or `./build/orchestra`): `serve [--dev] [--controller] [--worker]`, `init`,
`schema [--driver postgres] [--create]` (print or apply DDL; PostgreSQL tables are never
created automatically), `users reset-password USERNAME --password-file -`, `version`.

On first start an `admin` user is created; its temporary password is written to
`data/bootstrap-admin.txt` (or set `APP_AUTH_INITIAL_ADMIN_PASSWORD[_FILE]` beforehand).

## Architecture

Orchestra is a **single-binary durable workflow engine**: a Go HTTP server with a React control
plane embedded at compile time. One process can be a controller (API + UI), a worker (task
executor), or both. Multi-node deployments share a PostgreSQL database; SQLite is for
all-in-one use.

### Request flow

```
HTTP request
  └─ chi router (internal/server) — request ID, real IP, security headers, 4 MiB body limit, /livez
       ├─ /api/*  → api.NewRouter    session cookie + CSRF + role permissions; audit of unsafe calls
       ├─ /ext/*  → api.NewExtRouter Bearer API key (webhook.authenticationMode = required | audit)
       └─ /*      → embedded SPA (ui/dist) or Vite dev proxy (--dev)
```

### Backend packages

| Package | Role |
|---|---|
| `cmd/app` | Cobra CLI. `serve` wires config → services → HTTP server, worker pool, live relay, graceful shutdown/restart. |
| `internal/config` | Viper config: defaults → `config.toml`/`config.yaml` → `.env` → `APP_*` env vars. Validation. |
| `internal/server` | Top-level router and middleware; mounts `/api`, `/ext`, and the SPA/Vite proxy. |
| `internal/api` | `/api` and `/ext` handlers. `router.go` wires routes (standard 30 s group, 3 min group for AI/MCP); `v1handler.go` is the `/ext` API. |
| `internal/auth` | Users, roles, entitlements, sessions, CSRF, API keys and grants, rate limits, audit log. |
| `internal/database` | Opens SQLite/PostgreSQL, placeholder rebinding, the stored timestamp layout. |
| `internal/workflow` | Engine: definitions/versions, runs, tasks, worker pool, leases, signals, activities, agents, MCP, callbacks outbox, AI providers. |
| `internal/egress` | Outbound address policy for workflow HTTP steps, MCP and callbacks (blocks loopback/metadata by default). |
| `internal/webhooks` | Regex allowlist for callback URLs. |
| `internal/livebus` | In-process pub/sub; `/api/ws` streams it to browsers. |
| `internal/liverelay` | PostgreSQL `LISTEN/NOTIFY` relay that carries live events between nodes. |
| `internal/logging`, `internal/version` | `slog` logger; build info injected via `-ldflags`. |

### API surface

**Internal API** (`/api/*`, browser session + CSRF; each route requires a permission). Main groups:

| Area | Routes |
|---|---|
| Auth & account | `POST /auth/login`, `/auth/logout`, `/auth/change-password`; `GET /auth/session`; `/auth/sessions` |
| Access control | `/users`, `/roles`, `/permissions`, `/users/{id}/entitlements`, `/api-keys` (create/rotate/revoke), `/audit-events` |
| Settings & ops | `/meta`, `/config/raw` (all-in-one only), `POST /admin/restart`, `GET /ws`, `/nodes` |
| Resources | `/scripts`, `/json-schemas`, `/agents` (+ `/{id}/mcp-servers`), `/mcp-servers` (+ `/{id}/explore`), each with `/export`; `POST /import/analyze`, `/import/apply` |
| AI | `GET /ai/models`; `POST /ai/enhance-prompt`, `/ai/script-assist`, `/ai/validate-script` |
| Definitions | `/workflow-definitions` CRUD; `/{id}/versions` (create, get, `/layout`, `/publish`, `/activate`); `POST /{id}/start` (`{ input, callbackUrl }`) |
| Runs & tasks | `GET /workflows[/{id}]`, `/{id}/history`; `POST /{id}/cancel`, `/{id}/signals`; `GET /workflows/events`, `/workflows/tasks`; `POST /workflows/tasks/{id}/{retry,requeue,pause,resume,cancel}` |

**External API** (`/ext/*`, `Authorization: Bearer <api key>`; keys are scoped by workflow grants):

| Method | Path | Description |
|---|---|---|
| POST | `/ext/webhook/{definitionId}/start` | Start a run; JSON body is the input; optional `X-Callback-URL` (must match `webhook.callbackAllowlist`) |
| POST | `/ext/webhook/{workflowId}/signal` | Send a named signal |
| GET | `/ext/signal/{workflowId}` | Current step/activity and pending signals |
| GET | `/ext/result/{workflowId}` | Final result; `202` while running |

Full details: `design/05-api-and-events.md`, `design/06-security.md`.

### Workflow engine internals

- A **definition** is a versioned JSON `DefinitionDocument` of named steps; each step names an
  `activity`, an `input` (with `{{input.x}}` / `{{steps.name.field}}` templates), a `retry`
  policy, and optional conditional `transitions`. Runs pin a published version.
- A **run** advances by executing **tasks**. Each worker process runs a dispatcher that claims due
  tasks (`FOR UPDATE SKIP LOCKED` on PostgreSQL) and runs up to `node.maxConcurrentTasks` at once.
  Task lifecycle: `pending → running → completed | failed | waiting | paused | canceled`.
- **Leases** are renewed while an activity runs. Every outcome is written through
  `inOwnedTaskTxn` (`task_transitions.go`), which fences on the claim (status, lease owner,
  attempts), locks the run row before task rows, appends events, and emits live events only
  after commit. A result from a task that changed hands is discarded.
- **Retries** wait `backoffSeconds × backoffMultiplier^(n−1)`, capped by `maxBackoffSeconds`
  (and 24 h), optionally with jitter (`retry.go`).
- **Signals** wake tasks parked by `wait-signal`/`approval`-style activities; a wait with a
  timeout fails when it expires.
- **Callbacks** are queued in the `workflow_callbacks` outbox in the transaction that ends the
  run (completed, failed or canceled) and delivered by workers with retries; see `callbacks.go`.
- **Activities** implement `Activity` (`Descriptor()` + `Execute()`); built-ins are in
  `activities.go` and `catalog_activities.go`. Outbound HTTP must use
  `ActivityExecutionRequest.HTTPTransport` so the egress policy applies. The `script` activity
  runs sandboxed Starlark bounded by the `workflow.script*` limits. The `agent` activity calls
  OpenAI, Claude or GitHub Copilot and can use tools from MCP servers.

Delivery guarantees (at-least-once execution, single recorded outcome per claim, durable
callbacks, best-effort live events) are spelled out in `design/03-workflow-engine.md`.

### Server restart

`POST /api/admin/restart` signals a channel threaded from `serve.go` → `server.Options` → the API
handler. `runServe` then shuts down HTTP, drains the worker pool (`Service.Shutdown`, bounded by
`server.shutdownTimeout`) and re-executes itself with `syscall.Exec`.

### Frontend

React SPA in `ui/src/` (Vite, TypeScript, Tailwind, `@xyflow/react`, TanStack Query, React Router).
A shared WebSocket to `/api/ws` invalidates queries on live events.

- The workflow designer is split into `pages/WorkflowDesignerPage.tsx` (canvas and page),
  `pages/workflowDesignerGraph.ts` (document ↔ graph compilation), `pages/workflowDesignerModel.ts`
  (types and helpers) and `components/designer/` (canvas elements and modals).
- The JSON schema editor keeps its model in `pages/jsonSchemaEditorModel.ts`.
- Pure logic has Vitest tests next to it (`*.test.ts`).

Main routes: `/dashboard`, `/workflows` (+ `/:id/designer`, `/:id/versions`), `/runs[/:id]`,
`/signals`, `/queues`, `/operations`, `/scripts`, `/json-schemas`, `/agents`, `/connectors`,
`/cluster`, `/security`, `/settings`, `/login`, `/change-password`.

### Configuration

Resolution order: `config.Default()` → `config.toml` (or `config.yaml`; `--config` overrides the
path) → `.env` / `.env.local` → `APP_*` env vars. `make init` writes a commented template; see also
`example.config.toml` and `design/09-configuration-and-deployment.md`.

```toml
[ai]                          # at least one provider for agents and AI features
# openaiAPIKey = ""           # APP_AI_OPENAI_API_KEY; also claudeAPIKey, copilotOAuthToken

[workflow]
databaseDriver = "sqlite"     # or "postgres" with databaseURL (run `orchestra schema --create`)
databasePath   = "data/workflows.db"
leaseDuration  = "30s"

[workflow.egress]
allowCIDRs = []               # e.g. ["127.0.0.1/32"] to let workflows call a local service

[webhook]
authenticationMode = "required"
# callbackAllowlist = ["^https://hooks\\.example\\.com/"]

[node]
maxConcurrentTasks = 4
```

`Config.ConfigFilePath` is a runtime-only field (`mapstructure:"-"`) set in `serve.go` from
`viper.ConfigFileUsed()`; it backs `GET`/`PUT /api/config/raw`.
