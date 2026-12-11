# ton618

A local-first AI coding workbench for **Claude Code**, **Codex**, and **OpenCode** — built for both **Electron Desktop** and **Web**, backed by a decoupled **Go + PostgreSQL** control plane supporting **Local**, **SSH Devbox**, and **Docker Sandbox** execution targets.

## Highlights

- **Pluggable Agent Harnesses** — First-class protocol runners for **Claude Code** (default), **Codex** (`app-server` JSON-RPC + `exec --json`), and **OpenCode** (`acp` + `run`), each with live streaming, session resume, mid-turn steering, process-group cancellation, and dedicated logos.
- **Minimal Transcript & Tool Call UI** — Pure-CSS text shimmer, streaming `ThinkingLine` that auto-collapses into `Thought Ns`, `StepGrouping` with `144px` live top-faded preview, `NumberRoll` diff odometer, `TextRoll` status ticker, `ApprovalStack`, and collapsible Git Diff sidecar.
- **Restrained Workbench Shell & Monochrome Light/Dark Appearance** — Floating panel shell over a collapsible project-grouped sidebar, a focused OKLCH monochrome palette with Light / Dark / System mode switching, and a side-by-side **Model Picker Detail Card** with Bayer 4×4 pixel dithering, stepped Reasoning slider, and 7-segment `5h`/`7d` quota meters.
- **Basic Plan Mode** — Toggle `/plan` in the composer across any harness to explore read-only, review a structured `PlanCard` (`Approve & Implement` / `Request Changes` / `Edit`), and seamlessly resume into execution mode.
- **Decoupled Local & Remote Execution** — Unified `ExecutionTarget` interface across Local directories/worktrees, SSH Devboxes (`~/.ssh/config` + `ssh -G` + `ControlMaster` + Kerberos GSSAPI), and Docker containers.
- **Local Discovery & Edge Daemon** — Auto-discovers local subscriptions (`claude`, `codex`, `opencode`), BYOK endpoints, and local **Magpie** gateways (`~/.config/magpie` / `127.0.0.1:3425`). Run natively as a single server, or run `ton618-server` in Docker / remotely and bridge your laptop with `ton618-daemon`.

## Quick Start

### One-Click Docker (PostgreSQL + Go Server + Web UI)

```bash
docker compose up --build -d
# Sign in once with the login link the server prints (sets an HttpOnly cookie):
docker compose logs ton618 | grep -o 'http://[^ ]*?ls=[^ ]*'
```

To bridge your local Mac/Linux machine (local repos, `~/.ssh/config`, Magpie gateway, and local agent CLIs) into a containerized or remote server:

```bash
cd server && go run ./cmd/ton618-daemon --server ws://127.0.0.1:8618/ws/nodes
```

### Local Development (Bun + Go + PostgreSQL)

```bash
# 1. Start PostgreSQL 17 (exposed on :5438)
make db-up

# 2. Install JS/TS workspace & Go dependencies
make install

# 3. Start Go backend (:8618)
make server

# 4. Start Web SPA (:5178) or Electron Desktop
make dev-web
make dev-desktop
```

### Local owner and the local secret

In the default local auth mode, the person at this computer is the owner. Docker containers (cloud machines, docker targets) reach the host's loopback ports, so with machines enabled (the default) a loopback connection alone is not trusted. The server writes a random secret to `~/.ton618/local-secret` (0600; override with `TON618_LOCAL_SECRET_FILE`), and only callers that present it are the local owner:

- the `ton` CLI, the desktop app (and its daemon) and the Vite dev proxy (`make dev-web`) read the file and send `Authorization: Bearer ton_ls_…`. No setup is needed;
- a browser on the single-port server signs in once with the login link printed at startup (`http://127.0.0.1:8618/?ls=…`). It sets an HttpOnly, SameSite=Strict cookie.

`TON618_LOCAL_TRUST=loopback` restores the old behaviour, where any loopback caller with a local `Host` is the owner. It is the default when `TON618_MACHINES_ENABLED=false`. Use it only on computers that run no containers. See `docs/machines/PLAN.md` ("Machine listener") for the details.

## Architecture

```text
packages/
  ui/       # @base-ui/react primitives, monochrome OKLCH light/dark tokens, pure-CSS motion, Bayer/Effort/Quota widgets, TON 618 pixel mark
  core/     # Platform-agnostic protocol contracts, REST + replaying WS client, Zustand stores, TanStack Query hooks
  views/    # Shared AppShell, Home (/new), ModelPicker, ThreadView, Devboxes, Settings
apps/
  web/      # Vite React SPA (also served statically by ton618-server)
  desktop/  # Electron + electron-vite (sandboxed preload, multi-tab MemoryRouter, macOS traffic lights)
server/
  cmd/ton618-server/   # Go + PostgreSQL control plane (chi/v5, pgx/v5, gorilla/websocket)
  cmd/ton618-daemon/   # Optional edge daemon bridging local targets & Magpie over /ws/nodes
  internal/
    target/            # Decoupled ExecutionTarget: local, ssh, docker
    node/              # EmbeddedLocalNode & RemoteDaemonNode tunnel
    provider/          # Pluggable sources: magpie, claude, codex, opencode, byok
    harness/           # Protocol-first runners: claude-code, codex, opencode + WarmSessionPool
    turn/              # Turn coordinator, Plan Mode state machine, interaction broker
```

## License

MIT — see [LICENSE](./LICENSE) and [THIRD_PARTY_NOTICES.md](./THIRD_PARTY_NOTICES.md).
