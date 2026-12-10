# ton618

A local-first AI coding workbench for **Claude Code**, **Codex**, and **OpenCode** — built for both **Electron Desktop** and **Web**, backed by a decoupled **Go + PostgreSQL** control plane supporting **Local**, **SSH Devbox**, and **Docker Sandbox** execution targets.

## Highlights

- **Pluggable Agent Harnesses** — First-class protocol runners for **Claude Code** (default), **Codex** (`app-server` JSON-RPC + `exec --json`), and **OpenCode** (`acp` + `run`), each with live streaming, session resume, mid-turn steering, process-group cancellation, and dedicated logos.
- **Minimal Transcript & Tool Call UI** — Pure-CSS text shimmer, streaming `ThinkingLine` that auto-collapses into `Thought Ns`, `StepGrouping` with `144px` live top-faded preview, `NumberRoll` diff odometer, `TextRoll` status ticker, `ApprovalStack`, and collapsible Git Diff sidecar.
- **Restrained Workbench Shell & 12 OKLCH Themes** — Floating panel shell over a collapsible project-grouped sidebar, 12 built-in light/dark color themes (`default`, `slate`, `terracotta`, `cobalt`, `emerald`, `crimson`, `amber`, `violet`, `oled`, `catppuccin`, `everforest`, `gruvbox`), and a side-by-side **Model Picker Detail Card** with Bayer 4×4 pixel dithering, stepped Reasoning slider, and 7-segment `5h`/`7d` quota meters.
- **Basic Plan Mode** — Toggle `/plan` in the composer across any harness to explore read-only, review a structured `PlanCard` (`Approve & Implement` / `Request Changes` / `Edit`), and seamlessly resume into execution mode.
- **Decoupled Local & Remote Execution** — Unified `ExecutionTarget` interface across Local directories/worktrees, SSH Devboxes (`~/.ssh/config` + `ssh -G` + `ControlMaster` + Kerberos GSSAPI), and Docker containers.
- **Local Discovery & Edge Daemon** — Auto-discovers local subscriptions (`claude`, `codex`, `opencode`), BYOK endpoints, and local **Magpie** gateways (`~/.config/magpie` / `127.0.0.1:3425`). Run natively as a single server, or run `ton618-server` in Docker / remotely and bridge your laptop with `ton618-daemon`.

## Quick Start

### One-Click Docker (PostgreSQL + Go Server + Web UI)

```bash
docker compose up --build -d
# Open http://localhost:8618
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

## Architecture

```text
packages/
  ui/       # @base-ui/react primitives, OKLCH themes, pure-CSS motion, Bayer/Effort/Quota widgets, TON 618 pixel mark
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
