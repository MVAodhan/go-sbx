# go-sbx

A desktop app for orchestrating [Docker Sandboxes](https://docs.docker.com/ai/sandboxes/)
— list, create, start, stop, and remove local sandboxes from a native GUI, with notes,
tags, and an operation history persisted in SQLite.

Built with [Wails v3](https://wails.io/) (Go backend + React/TypeScript frontend).
The roadmap lives in [plan.md](plan.md); this project is orchestration-only — attach to
agents from your own terminal (`sbx run --name <sandbox>`).

## Features

- **Dashboard:** live sandbox list (state badges, workspace, last seen), free-text
  search plus state/agent filters, removed-sandboxes toggle.
- **Lifecycle:** create (workspace defaults to `$GOSBX_STARTDIR`, with on-the-fly
  "New folder…" creation), start, stop, remove behind typed-name confirmation.
- **Open in terminal:** creating or starting opens a Terminal window attached via
  `sbx run --name …`; copy-command fallback included.
- **Metadata:** per-sandbox display name, notes, tags, and pin persisted in SQLite;
  pinned rows sort first.
- **Activity log:** every create/start/stop/remove attempt recorded with classified
  errors; filterable per sandbox.
- **Environment health:** startup probe reports a missing `sbx`, daemon, or login
  with remediation hints instead of failing silently.

## Prerequisites (required to use the app)

The app orchestrates *existing* local sandboxes; it does not install or authenticate
anything on your behalf. Before running it:

1. **Install Docker Sandboxes** following the official guide:
   <https://docs.docker.com/ai/sandboxes/install/> — it covers OS requirements
   (macOS Sonoma 14+ on Apple silicon) and how to install the `sbx` CLI
   (e.g. `brew install docker/tap/sbx`). Docker Desktop/Engine is **not** required
   for local sandboxes.
2. **Verify the CLI:** `sbx version`.
3. **Sign in:** run `sbx login` (opens browser OAuth). Verify: `sbx ls`.

The app checks these at startup and shows an "environment not ready" banner with the
remediation steps when any are missing.

## Development prerequisites

| Requirement | Notes |
| --- | --- |
| Go 1.26+ | Developed against Go 1.27 (darwin/arm64) |
| Wails v3 CLI (`wails3`) | Developed against v3.1.0; note the bare `wails` command may be v2 |
| Node + npm | Frontend toolchain (Vite, TypeScript, React) |
| C compiler (clang) | `mattn/go-sqlite3` requires CGO |

## Getting started

```sh
# Development (hot reload)
wails3 dev

# Production build → bin/
wails3 build
```

## Project layout

```
main.go                  # app wiring, service registration
internal/sbx/            # adapter over the sbx CLI
internal/store/          # SQLite persistence (metadata, settings, history)
frontend/                # React 18 + TypeScript UI
build/, Taskfile.yml     # wails3 build machinery
plan.md                  # milestone plan
```

## Configuration (optional)

| Variable | Effect |
| --- | --- |
| `GO_SBX_DB` | Override the SQLite database location (default: `~/Library/Application Support/go-sbx/go-sbx.db`) |
| `GOSBX_STARTDIR` | Default workspace for the create dialog and folder picker; ignored unless it names an existing absolute directory |

Variables exported from `.zshrc` reach the app when it is launched from a shell
(e.g. `wails3 dev`); a packaged app launched from Finder will not see them and
simply falls back to the defaults above. In practice, launching from the
default terminal (Terminal.app) is the reliable path — the Zed integrated
terminal was observed not to inherit these exports. Editor integrated terminals
sometimes launch non-interactive or non-zsh shells that skip `.zshrc` — in that
case put the export in `~/.zshenv`, which every zsh invocation reads. When
`GOSBX_STARTDIR` is set but unusable, the app logs why at startup and shows the
reason in the create dialog.

## Verification

This project uses **manual, user-driven verification — no automated tests**. Each
milestone ends with a numbered checklist of things to run and click, what to expect,
and why, so you can see exactly what the app is doing. See plan.md section 6.
