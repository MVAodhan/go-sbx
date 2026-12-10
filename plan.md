# go-sbx — Sandbox Orchestrator Plan

A desktop app (Wails v3 + React/TS) that orchestrates **local Docker Sandboxes** via the
`sbx` CLI, with **SQLite** (`mattn/go-sqlite3`) for app metadata, preferences, and an
operation history. Start small: a read-only dashboard first, then lifecycle control,
then quality-of-life features.

References:
- Wails v3 first app: https://wails.io/quick-start/first-app/
- Docker Sandboxes: https://docs.docker.com/ai/sandboxes/

---

## 1. Scope

**In scope (this project):**
- Orchestration GUI only: list, inspect, create, start, stop, remove local sandboxes.
- Persist app-side metadata in SQLite: notes, tags, pins, settings, operation log,
  last-known state cache.
- Keep the UI in sync with `sandboxd` via polling + Wails events.

**Out of scope (explicitly deferred):**
- Cloud sandboxes (`sbx --cloud …`) — local only.
- In-app interactive agent sessions (chat/terminal panes). Instead, create/start
  opens the agent session in a new system terminal window by default (see M2);
  copy-to-attach-command remains available.
- MCP gateway, secrets, policy editing, kits/templates authoring, GPU passthrough.
- Running or configuring the agents themselves — we orchestrate sandboxes, not agents.
- Automated test code — verification is manual and user-driven (see section 6).

**Source-of-truth split (core design rule):**
- `sbx` / `sandboxd` owns **runtime truth** (existence, state, ports, mounts).
- SQLite owns **app truth** (notes, tags, pins, settings, history) and a *cache* of
  runtime state. Never treat the DB as authoritative for whether a sandbox exists.
- Reconcile on every poll: sandboxes seen in `sbx ls` are upserted; DB rows not seen
  are marked `missing` (kept for history/notes, flagged in UI), not silently deleted.

---

## 2. Prerequisites

### Required for everyone — app users and developers alike

Hard prerequisites. The app orchestrates *existing* local sandboxes; it does not
install or authenticate anything on the user's behalf.

1. **Docker Sandboxes installed** per the official guide:
   https://docs.docker.com/ai/sandboxes/install/ — covers OS requirements
   (macOS Sonoma 14+, Apple silicon) and installing the `sbx` CLI
   (e.g. `brew install docker/tap/sbx`). Per that guide, Docker Desktop/Engine is
   **not** required for local sandboxes.
2. **CLI verified:** `sbx version` works.
3. **Signed in:** `sbx login` completed (browser OAuth). Verify with `sbx ls`.

The app checks these at startup (Health probe) and, when any are missing, shows an
"environment not ready" banner listing the exact remediation steps above.

### Additionally required for working on the code

Verified on the dev machine (2026-12-09):

| Requirement | Version found | Notes |
| --- | --- | --- |
| Go | 1.27.3 darwin/arm64 | `go.mod` targets 1.26+ |
| Wails v3 CLI (`wails3`) | v3.1.0 | `wails` (v2.11.0) is also installed; **use `wails3`** |
| `mattn/go-sqlite3` | v1.14.53 | Already in `go.mod` (indirect via Wails; promote to direct) |
| Node / npm | v26.13.1 / 11.20.0 | Frontend toolchain (Vite 8, React 18, TS 5) |
| C compiler (clang) | macOS toolchain | `go-sqlite3` requires CGO |
| sqlite3 CLI | 3.51.0 | Optional, for inspecting the app DB |

Notes:
- `wails3 dev` / `wails3 build` drive the existing `Taskfile.yml`; a standalone `task`
  CLI is not installed and is not required for the wails3 workflow.
- Observed failure mode when not signed in / keychain inaccessible:
  `docker login service unavailable … (-50)` (seen from a sandboxed shell). The app
  must detect and surface auth/runtime problems as a first-class "environment not
  ready" state, not a generic error toast.
- Document all of this in `README.md` (M0 task), including the user prerequisites.

---

## 3. Project state

Started from a generated Wails v3 scaffold; module renamed `changeme` → `go-sbx` in M0.
Current structure:

- `main.go` — app entry; wires store + SandboxService + reconcile loop.
- `sandboxservice.go` — Wails-bound service (`Dashboard`/`GetSandbox`), typed events,
  change-detected publishing.
- `internal/sbx/` — CLI adapter (`List`/`Inspect`/`Health`) built against real
  sbx v0.55.0 output; always `--no-input`, context timeouts, classified errors.
- `internal/store/` — SQLite store, forward migrations (0001 init, 0002 not-null
  rebuild), reconcile with missing-marking, settings.
- `frontend/` — React 18 + TypeScript + Vite; read-only dashboard (M1).
- `docs/samples/` — captured `sbx ls`/`inspect` JSON reference output.

---

## 4. Architecture

```mermaid
graph TD
    UI[React UI frontend/src] -->|type-safe bindings| SVC[SandboxService Wails-bound Go]
    SVC --> STORE[internal/store SQLite go-sqlite3 WAL]
    SVC --> ADAPTER[internal/sbx CLI adapter]
    ADAPTER -->|exec.CommandContext --no-input --format json| SBX[sbx CLI]
    SBX --> DAEMON[sandboxd local sandbox runtime]
    SVC -->|poll every 5s + after mutations| ADAPTER
    SVC -->|Event.Emit sandboxes:changed / operation:updated| UI
    STORE --> DB[(go-sbx.db)]
```

Layers:
1. **`internal/sbx`** — thin, isolated adapter over the CLI. One function per verb,
   always passes `--no-input` (never hang on a prompt), `--no-progress` where supported,
   `--format json` where supported. Owns timeouts, exit-code mapping, and error
   classification (`daemon-down`, `not-logged-in`, `not-found`, `timeout`, `cli-error`).
   Defined as an interface to keep the service layer decoupled from CLI details.
2. **`internal/store`** — SQLite access. Embedded SQL migrations, WAL mode,
   single connection pool (SQLite = single writer; keep it simple). DB path:
   `os.UserConfigDir()/go-sbx/go-sbx.db` (override with `GO_SBX_DB` for dev).
3. **`SandboxService`** (root package, Wails-bound) — orchestrates adapter + store,
   runs the reconcile loop, emits events. The only surface the frontend talks to.
4. **Frontend** — React views calling generated bindings from `frontend/bindings/`
   (never hand-edit bindings; they regenerate on `wails3 dev`/`build`).

### sbx CLI mapping (flags verified against sbx v0.55.0)

| App operation | Command | Notes |
| --- | --- | --- |
| List | `sbx ls --format json --no-input` | Machine-readable; also `-q` for names |
| Inspect | `sbx inspect NAME --format json --no-input` | Mounts, ports, policy, sessions |
| Create | `sbx create AGENT [PATH] --name NAME --no-input --no-progress` | Creates without attaching; can take minutes (image pull) → async op |
| Start / restart | `sbx run --name NAME -d --no-input --no-progress` | `-d/--detach` starts without opening a session; agent read from spec |
| Stop | `sbx stop NAME --no-input` | Retains state; restart via `sbx run` |
| Remove | `sbx rm NAME --force --no-input` | Destructive; `--force` skips CLI prompt — **app must show its own confirm dialog first**. Never expose `--all` |
| Exec (M3) | `sbx exec NAME -- CMD ARGS…` | No `-it`; capture stdout/stderr; exit 125 = sbx failure, 127 = command not found |
| Prune stopped (M3) | `sbx prune --no-input` | Behind a confirm dialog |

Known agents (constant list in Go, surfaced in create dialog):
`claude, codex, copilot, cursor, devin, docker-agent, droid, kiro, opencode, shell`.

Sandbox name rules (validate client- and server-side): 2–63 chars, ASCII letters,
digits, hyphens, periods; each dot-separated part starts/ends alphanumeric;
`default` is reserved.

### SQLite schema (MVP — keep minimal, migrate forward)

```sql
-- schema_migrations(version INTEGER PRIMARY KEY, applied_at TEXT)

CREATE TABLE sandboxes (
  name            TEXT PRIMARY KEY,          -- sbx sandbox name (natural key)
  agent           TEXT,
  workspace       TEXT,                      -- host path, if any
  display_name    TEXT,                      -- app-side alias (optional)
  notes           TEXT NOT NULL DEFAULT '',
  tags            TEXT NOT NULL DEFAULT '',  -- comma-separated for MVP
  pinned          INTEGER NOT NULL DEFAULT 0,
  last_known_state TEXT,                     -- cache from sbx ls; 'missing' if absent
  first_seen_at   TEXT NOT NULL,
  last_seen_at    TEXT
);

CREATE TABLE operations (
  id            INTEGER PRIMARY KEY AUTOINCREMENT,
  sandbox_name  TEXT NOT NULL,
  op            TEXT NOT NULL,               -- create|start|stop|remove|exec|prune
  status        TEXT NOT NULL,               -- running|succeeded|failed
  detail        TEXT,                        -- error message / exit code / summary
  started_at    TEXT NOT NULL,
  finished_at   TEXT
);

CREATE TABLE settings (key TEXT PRIMARY KEY, value TEXT NOT NULL);
-- e.g. poll_interval_seconds=5, sbx_path=sbx, confirm_remove=true,
--      open_terminal_on_create=true
```

No secrets in SQLite, ever. Credentials stay with `sbx`/Docker.

### Wails service API (shape, not final)

```go
type SandboxService struct{ /* store, sbx adapter, app handle */ }

func (s *SandboxService) ListSandboxes() ([]SandboxView, error)   // merged sbx + DB
func (s *SandboxService) GetSandbox(name string) (SandboxDetail, error)
func (s *SandboxService) CreateSandbox(req CreateRequest) (Operation, error) // async
func (s *SandboxService) StartSandbox(name string) (Operation, error)
func (s *SandboxService) StopSandbox(name string) (Operation, error)
func (s *SandboxService) RemoveSandbox(name string) (Operation, error) // UI confirms first
func (s *SandboxService) UpdateMetadata(name, displayName, notes, tags string, pinned bool) error
func (s *SandboxService) Refresh() error
func (s *SandboxService) Health() DockerHealth // daemon up? logged in? sbx version
```

Long operations (create/start) return immediately with an `Operation` row; progress is
pushed via events. Registered typed events (see `application.RegisterEvent` in `main.go`):
`sandboxes:changed`, `operation:updated`, `docker:health`.

---

## 5. Milestones

### M0 — Scaffold cleanup (half a day) ✅
- [x] Rename Go module `changeme` → `go-sbx`; fix imports; regenerate bindings.
- [x] Remove `GreetService`, demo `time` event/ticker; set app name/description,
      window title ("go-sbx"), sensible default size.
- [x] Add `internal/sbx`, `internal/store` package skeletons; promote `go-sqlite3`
      to a direct dependency.
- [x] Ensure `.gitignore` covers `*.db`, `bin/`, frontend build artifacts.
- [x] Rewrite `README.md`: project purpose + prerequisites table (section 2) +
      `wails3 dev` / `wails3 build` instructions.
- **Exit:** `wails3 dev` opens a blank-but-clean app; `wails3 build` produces `bin/` artifact.
- **Verified 2026-12-10:** `wails3 dev` compiles and runs clean (user-confirmed).

### M1 — Read-only dashboard (the "start small" core) ✅
- [x] **Recon first:** capture real `sbx ls`/`inspect` JSON before defining structs.
      Executed by the agent with user approval (keychain requires unsandboxed
      runs); samples saved to `docs/samples/`.
- [x] `internal/sbx`: `List`, `Inspect`, `Health` (parse `sbx version`, detect
      daemon-down / not-logged-in from stderr + exit codes). Timeouts via
      `exec.CommandContext`.
- [x] `internal/store`: migrations runner, sandbox upsert/reconcile, settings.
- [x] `SandboxService.Dashboard/GetSandbox` + 5s reconcile loop emitting
      `sandboxes:changed` only when the merged view actually changes.
- [x] React UI: sandbox table (name, agent, state badge, workspace), detail
      panel from `inspect`, refresh button, and a persistent "environment not
      ready" banner with remediation hints (install per the guide / `sbx login` /
      check the sandbox daemon).
- **Exit:** app lists real sandboxes, survives the sandbox runtime going away and
  coming back (e.g. `sbx daemon stop` / start), and shows accurate state within one
  poll interval. No mutations yet.
- **Verified 2026-12-10:** manual checklist steps 1–5 passed (user-confirmed):
  recon sandbox appeared via polling without app interaction; detail panel
  populated from live inspect; external `sbx rm` flipped the row to missing
  within one poll; health probe and footer correct. Two bugs found and fixed
  during verification: callback-style `sql.Transaction` misuse (store) and
  nullable `display_name` (migration 0002).

### M2a — Create + open-in-terminal ✅
- [x] `internal/sbx`: `Create` — `sbx create AGENT [PATH] --name NAME --no-input
      --no-progress` with a generous per-call timeout (image pulls can take minutes).
- [x] `internal/terminal`: macOS launcher — `osascript` opens a Terminal window
      running `sbx run --name <name>`; returns an error when spawning fails
      (UI falls back to copy-command/retry). Governed by the
      `open_terminal_on_create` setting (default on).
- [x] Operations plumbing: store start/finish/read methods for the `operations`
      table; `operation:updated` typed event; activity feed in the UI; failures
      surface classified errors.
- [x] `SandboxService.CreateSandbox(req)`: synchronous validation (agent allow-list,
      name rules incl. reserved `default`, absolute existing workspace dir), then
      async create → optional terminal spawn → immediate reconcile → events.
      Name is required in the dialog (pre-filled suggestion) so the attach command
      is deterministic.
- [x] Create dialog UI: agent picker (known list, default `shell`), native directory
      picker (Wails dialog API), name field, submit → spinner → result.
- [x] Detail pane "Open terminal" button for any known sandbox.
- **Exit:** creating from the GUI yields a running sandbox AND a Terminal window
  attached to it; failures show a classified message plus an activity-feed entry;
  closing the app mid-create leaves no corrupt DB state.
- **Verified 2026-12-10:** user confirmed full flow works (create → terminal
  attach → echo inside sandbox; validation and duplicate-name failure paths;
  folder picker; Open terminal / Copy attach command).
- **UX decisions (user feedback):** removed sandboxes are hidden from the main
  list by default ("Show removed" toggle); operations are global and live on
  their own Activity tab; the workspace field and folder picker default to
  `$GOSBX_STARTDIR` when it names an existing absolute directory, otherwise
  unchanged.

### M2b — Start / Stop / Remove ✅
- [x] Start: restart a stopped sandbox and attach via terminal. Implemented as
      `sbx run --name X --detach` in-process first (tracked failures), then a
      Terminal window attaches — same track-what-can-fail philosophy as create.
- [x] Stop: `sbx stop X` (state retained).
- [x] Remove: typed-name confirmation dialog; `sbx rm X --force` only after explicit
      user confirm; never pass `--all` anywhere in the codebase.
- [x] Handle "already exists / not found" races gracefully; reconcile immediately
      after every mutation.
- **Exit:** full create → start → stop → remove loop works from the GUI against real
  sandboxes; every attempt is logged in `operations`; cancelling/closing the app
  mid-operation leaves no corrupt DB state (op marked failed/unknown on next
  reconcile).
- **Completed 2026-12-10** (user-confirmed during session).

### M3a — Metadata & filtering ✅
- [x] Notes / tags / pin / display name persisted in SQLite (`SetMetadata` +
      `UpdateSandboxMetadata`); edit form in the detail pane.
- [x] Search + filter (free-text across name/display/notes/tags, state, agent)
      in the list; "No matches" state with clear-filters.
- [x] Activity tab: filter operations by sandbox (rows already carry `sandbox_name`).
- [x] Create dialog: "New folder…" creates a workspace directory on the fly
      (parent + name, validated server-side) and uses it as the workspace.
- **Exit:** metadata survives restarts; filters compose; activity narrows per sandbox.
- **Completed 2026-12-10** (user-confirmed): build/typecheck/bindings verified at
  close-out; manual checklist handed to user.

### M3b — Power tools
- [ ] One-off command runner: `sbx exec` (no TTY), captured output + exit code,
      stored in operation detail.
- [ ] Prune stopped sandboxes (confirm dialog).
- [ ] Settings pane: poll interval, custom `sbx` path, DB location display.
- [ ] Detail pane: published ports summary once observed in real output.
- **Exit:** daily-driver usable for managing a handful of sandboxes without touching
  a terminal except to attach to agents.

### M4 — Polish & distribution (only when M1–M3 feel solid)
- [ ] Port publishing management (`sbx port …`) — read first, mutate later.
- [ ] Templates/kits: list existing (`sbx template ls`), create-from-template option.
- [ ] Packaging: `wails3 build` + darwin `.app` polish (icon, metadata), version stamping.
- [ ] Hardening: UI empty/error states, keyboard navigation, and a user-walked
      edge-case checklist (Docker quit mid-operation, duplicate names, sandboxes
      changed externally via the CLI).

---

## 6. Verification — manual, user-driven (no automated tests)

**No test code is written in this project.** All verification is manual, and the agent
drives it by instructing the user: at each milestone the agent hands the user a short
numbered checklist — what to run, what to click, what to expect — so the user understands
what the app is doing and why. The user reports what they observed; the agent fixes
issues from that feedback.

Standing rules for the agent:
- Every milestone ends with a concrete manual checklist for the user (commands +
  expected results), never "tests pass".
- Explain each step's purpose in one line (e.g. "quitting Docker Desktop should make
  the banner appear within one poll interval — this proves the health probe works").
- Build sanity only: `wails3 build` must compile, and the frontend `tsc` typecheck
  (already part of `npm run build`) must pass. These are builds, not tests.

Example M2 smoke checklist (handed to the user verbatim):
1. In the app, create a `shell` sandbox named `demo-1` on a scratch folder → expect a
   pending spinner, then a `running` row, a new Terminal window with the agent
   attached, and a succeeded `create` in the activity feed.
2. In a terminal run `sbx ls` → expect `demo-1` listed (app and CLI agree).
3. Stop `demo-1` in the app → expect the state badge to change to stopped within ~5s.
4. Start it again in the app → expect running.
5. Remove it (type the name to confirm) → expect the row flagged missing; `sbx ls` no
   longer shows it.
6. Stop the sandbox runtime (`sbx daemon stop`) → expect the "environment not ready"
   banner; start it again → expect recovery.

## 7. Risks & mitigations

| Risk | Mitigation |
| --- | --- |
| `sbx` JSON shape undocumented/unstable | Capture real sample output in M1 (user-run) before writing structs; note the verified sbx version in README; tolerate unknown fields |
| sandboxd unreachable / not logged in (observed `-50` keychain/login error) | `Health()` probe + dedicated UI banner; classify errors, never hang (`--no-input`, context timeouts) |
| `sbx create` can run for minutes (image pulls) | Async operations + events; generous per-op timeouts; UI stays responsive |
| `rm --force` is destructive | App-side typed-name confirmation; no `--all` anywhere in the codebase |
| Name collisions / external mutations (user uses CLI in parallel) | Reconcile loop treats sbx as truth; handle not-found/already-exists errors idempotently |
| CGO (`go-sqlite3`) complicates cross-compilation | macOS-first; revisit Windows/Linux builds in M4 (or evaluate a pure-Go driver then — not now) |
| SQLite concurrency | WAL + single writer through one store instance; no goroutine writes outside the store |
| Scope creep into agent tooling | Section 1 "out of scope" is the contract; orchestration only |

## 8. Target repo layout

```
go-sbx/
├── main.go                  # app wiring, service registration, events
├── sandboxservice.go        # Wails-bound SandboxService
├── internal/
│   ├── sbx/                 # CLI adapter + types
│   └── store/               # SQLite: migrations, sandboxes, operations, settings
├── frontend/                # React 18 + TS (existing)
│   ├── src/                 # views: SandboxList, SandboxDetail, CreateDialog, ActivityFeed
│   └── bindings/            # generated — never edit
├── build/  Taskfile.yml     # existing wails3 machinery
├── docs/samples/            # user-captured sbx JSON samples (reference only)
├── plan.md                  # this file
└── README.md                # prerequisites + dev workflow (rewritten in M0)
```

## 9. Current state & handoff (updated 2026-12-10)

**Done:** M0, M1, M2a, M2b, M3a (all user-confirmed). **Changed after M2a:** the
create dialog's default agent is `opencode` (`DEFAULT_AGENT` in
`frontend/src/App.tsx`).

### Next agent: pick up here
Start at M3b (section 5): `sbx exec` command runner with captured output,
prune-stopped with confirmation, settings pane (poll interval, custom `sbx`
path, DB location), published-ports detail once observed in real output.
Follow the conventions below and the manual-verification workflow in section 6.

### Conventions established this project (follow these)
- No automated tests; every milestone ends with a numbered manual checklist the
  user runs (section 6). Record verification results in section 5.
- `sbx`/sandboxd owns runtime truth; SQLite owns app metadata + cache (section 1).
- Never pass `--all` to `sbx rm`; destructive ops need typed-name confirmation.
- All `sbx` invocations go through `internal/sbx.Runner` with `--no-input`.
- Frontend styles live in `frontend/src/styles.css`, imported from `main.tsx`
  (module graph → reliable HMR; a `public/` stylesheet went stale once).
- Bindings regenerate on `wails3 dev`/`build`; never edit `frontend/bindings/`.
- Reference `sbx` JSON shapes: `docs/samples/`. App DB:
  `~/Library/Application Support/go-sbx/go-sbx.db` (override: `GO_SBX_DB`).
