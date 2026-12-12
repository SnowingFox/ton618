<h1 align="center">
  <img src="apps/desktop/resources/icon.png" alt="" width="72" valign="middle" /> ton618
</h1>

<p align="center">
  <b>An open-source, cloud-first agent platform.</b><br />
  Run and supervise fleets of Claude Code, Codex, and OpenCode agents on cloud machines, SSH devboxes, or your laptop.
</p>

<p align="center">
  <a href="./LICENSE"><img src="https://img.shields.io/badge/license-MIT-111?style=flat" alt="License: MIT" /></a>
  <img src="https://img.shields.io/badge/Go-1.25-00ADD8?style=flat&logo=go&logoColor=white" alt="Go 1.25" />
  <img src="https://img.shields.io/badge/TypeScript-5-3178C6?style=flat&logo=typescript&logoColor=white" alt="TypeScript" />
  <img src="https://img.shields.io/badge/PostgreSQL-17-4169E1?style=flat&logo=postgresql&logoColor=white" alt="PostgreSQL 17" />
  <img src="https://img.shields.io/badge/status-early%20development-orange?style=flat" alt="Status: early development" />
</p>

<p align="center">
  <img src="docs/images/fleet.webp" alt="The Fleet board showing threads grouped by state (Needs you, Working, Waiting, Idle), Bots with their crew threads, and each thread's harness, machine, and branch" width="960" />
</p>

ton618 is a control plane for coding agents. You keep using the agent CLIs you already trust (Claude Code, Codex, OpenCode) and ton618 runs them for you — on your laptop, on an SSH devbox, or on a managed **Cloud Machine**. Every turn streams into one workspace, where long-lived **Bots** coordinate crew threads, track native issues and stacked PRs, answer external chats and GitHub mentions, and surface only what needs you. A single Go server holds durable state in PostgreSQL; a small edge daemon (`ton618-daemon`) connects any other computer or cloud machine to it.

## Why ton618

- **Bring your own agents.** ton618 doesn't reimplement the agent loop. It drives the real `claude`, `codex`, and `opencode` CLIs over their native streaming protocols, so you keep their tools, skills, MCP servers, and subscriptions unchanged.
- **Agents run where the code is.** A thread can run locally, in a git worktree, on an SSH devbox, on a paired workstation, or on a managed Cloud Machine (Docker or Cloudflare Containers). The UI and CLI work the same way for all of them.
- **Bots coordinate the fleet.** Bots are persistent agents with their own persona, memory, crew rules, and connectors. They spawn crew threads, steer them, track issues and PRs, and escalate only what needs a human.
- **Built to be driven by agents, too.** Everything in the UI is also in the `ton` CLI, with `--ai` and `--json` output modes, so agents can coordinate each other without a human in the loop.
- **Credentials stay on the control plane.** Cloud Machines never hold provider keys or GitHub tokens. Model calls go through the gateway with turn-scoped tokens (`ton_tt_…`), and `git` / `gh` request short-lived, repo-scoped credentials on demand.

## Features

### Bots, crew, and the fleet

A **Bot** (also aliased as *Captain* in the CLI) is a persistent coordinating thread backed by its own home directory (`~/.ton618/bots/…` on its target):

- **`SOUL.md`** — who the bot is, how it communicates, and its boundaries.
- **`MEMORY.md`** and `memory/<topic>.md` — durable facts loaded across sessions.
- **`CREW.md`** — shared guidelines injected into every crew thread the bot spawns.
- **`NOTES.md`**, `reports/`, and `renders/` — scratchpad and artifacts.

Bots spawn and supervise **crew** threads on any harness or machine, steer them mid-turn, watch their progress, and escalate gates when human input is needed. The **Fleet** board groups every thread by state (*needs you*, *working*, *waiting*, *idle*) and tracks background tasks (subagents, shells, and monitors). Manage bot files from the workspace panel or with `ton bots` / `ton bot`.

<p align="center">
  <img src="docs/images/captain.webp" alt="A Bot thread reporting status with its workspace panel showing crew threads, bot files (SOUL, MEMORY, CREW, NOTES), and issues" width="960" />
</p>

### Native issues and stacked PRs

- **Native issue tracker** (`ton issues`): workspace- and project-scoped issues (`TON-1`, `PRJ-42`, etc., separate from GitHub Issues) with sub-issues, priorities, due dates, labels, comments, an activity timeline, thread/PR links, and `needs_you` escalation. Import existing GitHub issues with `ton issues import-github`.
- **Stacked pull requests** (`ton prs`): create PRs directly from a thread (`ton prs create --stack-on <pr|branch> --issue <code|id>`), automatically linking the PR and moving the issue to `in_review`, visualize PR stacks in the workspace panel, and rebase + push open stacks with `ton prs restack --push`.

### Pluggable harnesses with live streaming

Each harness has a protocol-level runner, not a terminal scrape:

| Harness | How ton618 drives it |
|---|---|
| **Claude Code** (default) | `claude` with `stream-json` input and output, stdio permission prompts, `--resume` |
| **Codex** | `codex app-server` JSON-RPC (`thread/resume`), with `codex exec --json` as fallback |
| **OpenCode** | `opencode acp`, with `opencode run --format json` as fallback |

On every harness you get live token streaming, tool steps, and file-change summaries. You can **steer mid-turn** on all three primary protocols (not in the `exec`/`run` fallbacks): a message sent while a turn is running is delivered to that turn instead of cancelling it. Sessions resume across turns, and you can edit or rewind a turn. Cancelling kills the whole process group.

<p align="center">
  <img src="docs/images/thread.webp" alt="A thread transcript showing an agent's summary, per-turn file change cards, and the composer with model and worktree branch" width="960" />
</p>

### Plan mode, `/btw`, skills and subagents

- **Plan mode** (`/plan`): the agent explores read-only and returns a structured plan card. You can *Build*, *Request changes*, or edit the plan before anything is written.
- **`/btw` side questions**: ask something on the side while a turn is running, without interrupting it.
- **Skills**: ton618 discovers `SKILL.md` skills and command files in project and user directories for each harness (`.claude/skills`, `.codex/skills`, `.agents/skills`, `.opencode/skills`, `.claude/commands`) and surfaces them in the `/` menu.
- **Subagents**: Claude Code `Task` subagents appear as cards with their own token counts and duration, and open in a side panel.
- **Context usage**: a per-thread breakdown of the context window, plus `/compact`.

<table>
<tr>
<td width="50%"><img src="docs/images/plan.webp" alt="A plan card with Request changes, View plan and Build actions under an agent's proposed plan" /></td>
<td width="50%"><img src="docs/images/slash.webp" alt="The slash menu listing /plan, /btw, /compact, /fast and /clear, followed by discovered skills" /></td>
</tr>
<tr>
<td width="50%"><img src="docs/images/subagents.webp" alt="Completed Explore subagent cards with token counts and durations, followed by the combined summary" /></td>
<td width="50%"><img src="docs/images/diff-dark.webp" alt="Dark mode: the Changes tab reviewing an uncommitted diff on a feature branch" /></td>
</tr>
</table>

### Git branches and worktrees per thread

Each thread can run on its own branch in its own linked worktree, so parallel agents don't collide. ton618 watches git and picks up changes made outside it, by agents running `git` or by you in a terminal. The Changes tab reviews uncommitted diffs file by file. Agents can manage their own checkout with `ton wt create | switch | rm`.

### Cloud Machines, SSH devboxes, and paired devices

The **Machines** page manages three kinds of execution environment under one `ExecutionTarget` interface:

- **Cloud Machines**: managed Linux containers built from `deploy/machines` (`ton618/machine:latest`, via `make machine-image`) running on **Docker** (on the embedded node or paired `--pool` hosts) or **Cloudflare Containers**. Machines sleep when idle, wake automatically on the next message, hibernate/reclaim on a policy schedule, and take **portable checkpoints** of git commits, diffs, and session history. Project environments (`.ton618/setup.json`) support versioned setup scripts and prebuilds (`ton env`). No provider keys or GitHub tokens live inside machines — model traffic uses turn-scoped tokens (`ton_tt_…`) through the gateway, and `git` / `gh` obtain short-lived, repo-scoped tokens from the control plane.
- **SSH devboxes**: always-on remote hosts from `~/.ssh/config`, with `ssh -G` resolution, a shared ControlMaster, and Kerberos/GSSAPI.
- **Your devices**: the embedded local node on this computer plus any other laptop, workstation, or Docker pool host paired with `ton618-daemon pair --server …` over `/ws/nodes`.

<p align="center">
  <img src="docs/images/machines.webp" alt="The Machines page showing Cloud machines with sleep/wake status, SSH devboxes, and Your devices with pairing controls" width="960" />
</p>

### Connectors (Lark & GitHub)

Connectors route external conversations directly into Bot threads and send replies back with `ton connectors reply`:

- **Lark (Feishu)**: maintains a persistent WebSocket long connection to deliver direct messages and group/thread replies into a bot thread.
- **GitHub**: polls configured repositories for `@ton618` mentions on issues and pull requests, backed by the platform GitHub App (`ton github-app create`, including `/api/webhooks/github` support) or the local `gh` login.

### Teams, auth, and permissions

- **Local or multi-tenant auth**: runs zero-friction in `local` mode by default, or in full multi-tenant `jwt` mode (`make dev-auth`) with Email OTP, GitHub (platform GitHub App or OAuth), and Google sign-in. See [docs/auth-and-product-setup.md](docs/auth-and-product-setup.md).
- **Roles, tokens, and pairing**: workspace roles (`owner` / `admin` / `member`), scoped API keys (`ton_sk_…` via `ton api-keys`), approval-code device pairing that issues node tokens (`ton_nt_…` via `ton devices approve`), per-connector permission grants (`ton grants`), ledger-based usage billing (with optional Stripe), and admin observability (`ton admin`).

### Embedded browser (desktop app)

The Electron desktop app embeds a Chromium browser bridged to `ton618-server` over `/ws/browser-host`. Any thread — whether running locally, over SSH, or on a Cloud Machine — can open tabs, inspect accessibility snapshots, click, fill forms, read text, evaluate JS, inspect console logs, and take screenshots with `ton browser`.

### Models & Connections

ton618 merges models from several sources into one catalog: signed-in Claude Code and Codex subscriptions, OpenCode, Magpie gateways (both the personal local desktop relay and an optional platform-managed Magpie service), and BYOK endpoints (Anthropic, OpenAI, OpenRouter, and OpenAI-compatible APIs). Each model is tagged with compatible harnesses, quota windows (5h / 7d) appear in the model picker, and the gateway relay routes model calls from any target back to the configured provider.

<p align="center">
  <img src="docs/images/models.webp" alt="Models and Connections settings: connected accounts, BYOK providers, gateway relay status, and the model catalog" width="960" />
</p>

### Web, desktop, and phone

The same views ship as a Vite web app (served by `ton618-server` in production) and as an Electron desktop app with multi-tab windows, embedded browser, and auto-update. The layout adapts down to phone width.

<p align="center">
  <img src="docs/images/phone-fleet.webp" alt="The Fleet board at phone width" width="300" />
</p>

## Architecture

```mermaid
flowchart LR
  subgraph Clients
    W[Web app]
    D["Electron desktop<br/>(embedded browser)"]
    C["ton CLI<br/>(humans and agents)"]
  end

  subgraph CP[Control plane]
    S["ton618-server (Go)<br/>REST · WebSocket · turns · bots<br/>issues/PRs · machines · connectors<br/>auth · billing · gateway · browser host"]
    P[(PostgreSQL)]
  end

  subgraph Nodes
    E[Embedded local node]
    R["ton618-daemon<br/>(paired device, pool host, cloud machine)"]
  end

  subgraph Targets[Execution targets]
    L[Local folder / worktree]
    H[SSH devbox]
    M["Cloud machine<br/>(Docker · Cloudflare)"]
  end

  A["Harnesses<br/>Claude Code · Codex · OpenCode"]

  W & D & C --> S
  S <--> P
  S --> E
  S <-- "/ws/nodes" --> R
  E & R --> L & H & M
  L & H & M --> A
```

```text
apps/
  web/       Vite + React SPA (served by ton618-server in production)
  desktop/   Electron app (electron-vite, embedded browser host, auto-update)
  cli/       `ton`: command-line client for humans and agents
  site/      Next.js marketing and product site
packages/
  core/      Protocol types, REST + replaying WebSocket client, stores and query hooks
  views/     Shared screens: home, threads, fleet, bots, issues/PRs, machines, projects, settings, admin
  ui/        Design system primitives and tokens (light and dark)
deploy/
  machines/    Cloud machine base image (`ton618/machine:latest`, built with `make machine-image`)
  cloudflare/  Cloudflare Containers worker (`machines-worker`)
server/
  cmd/ton618-server   Control plane (chi, pgx, gorilla/websocket)
  cmd/ton618-daemon   Edge node (`daemon`, `pair`/`run`, `machine`, `credential`/`gh`)
  internal/
    api/          REST & WebSocket handlers, auth middleware, machine listener
    auth/         Local-secret & JWT auth, Email OTP, Google/GitHub sign-in, API keys, node/turn tokens
    billing/      Workspace plans, micro-USD usage ledger, optional Stripe integration
    blobstore/    Content-addressed blob storage for checkpoints and artifacts
    bothome/      Bot home directories (SOUL.md, MEMORY.md, CREW.md, NOTES.md, reports, renders)
    browserhost/  WebSocket bridge between the desktop app's embedded browser and `ton browser`
    checkpoint/   Portable git + session checkpoint capture and restore for Cloud Machines
    config/       Environment configuration and dual-listener address management
    connectors/   Lark (Feishu) long-connection and GitHub mention runners
    db/           PostgreSQL migrations and repositories
    envs/         Project machine environments (.ton618/setup.json), versions, and prebuilds
    gateway/      Model gateway relay and metered official/route proxying
    ghcli/        Local `gh` CLI wrapper for GitHub discovery and repo queries
    githubapp/    Platform GitHub App manifest setup, OAuth, and installation tokens
    gitwatch/     Detects git changes made outside ton618
    grants/       Per-connector credential broker and permission grants
    harness/      Claude Code, Codex, and OpenCode runners, warm session pool
    hotreload/    Zero-downtime server rebuild and listener handoff (`make reload`)
    jobs/         Background jobs (harness installs, async provisioning)
    kv/           In-memory or Redis key-value store (rate limits, OAuth state, caches)
    machineexec/  Remote command execution over connected machine nodes
    machines/     Cloud machine lifecycle controller, Docker & Cloudflare providers
    node/         Embedded and remote nodes, `/ws/nodes` hub
    protocol/     Shared Go wire types
    provider/     Model discovery: Magpie, Claude, Codex, OpenCode, BYOK
    realtime/     WebSocket event fan-out
    target/       Local, SSH, and Docker execution targets, git/worktree ops, skill discovery
    telemetry/    Events, turn traces, metrics, audit logs, optional OTLP export
    turn/         Turn coordinator, steering, plan mode, bots/crew, agent env
```

## Quick start

You need at least one agent CLI (`claude`, `codex`, or `opencode`) installed and signed in on the machine where agents will run.

### Docker (PostgreSQL + server + web UI)

```bash
docker compose up --build -d
# Sign in once with the login link the server prints (sets an HttpOnly cookie):
docker compose logs ton618 | grep -o 'http://[^ ]*?ls=[^ ]*'
# Optional: export the container's local secret so the host `ton` CLI can talk to it:
export TON618_TOKEN="$(docker compose exec -T ton618 cat /var/lib/ton618/local-secret)"
```

To connect your own computer (local repos, `~/.ssh/config`, local agent CLIs, and gateway) to a containerized or remote server, pair `ton618-daemon` using an approval code:

```bash
cd server && go run ./cmd/ton618-daemon pair --server http://<host>:8618  # e.g. http://127.0.0.1:8618
```

Approve the printed code in **Machines → Your devices** (or run `ton devices approve <code>`). The pairing and node token are saved to `~/.ton618/daemon.json`; on later runs start it with `go run ./cmd/ton618-daemon run`. Pass `--pool` to `pair` to register a Docker host that runs Cloud Machines. (Against a local Docker Compose server in `local` auth mode, you can also pass the container secret directly with `--server ws://127.0.0.1:8618/ws/nodes --token "$TON618_TOKEN"`.)

### From source (Bun + Go + PostgreSQL)

```bash
make db-up          # PostgreSQL 17 on :5438
make install        # bun install + go mod tidy
make machine-image  # build ton618/machine:latest (required for Cloud Machines)
make server         # ton618-server on :8618 (use `make reload` to hot-reload live)
make dev-web        # web app on :5178
make dev-desktop    # or the Electron app
make link-cli       # build `ton` and link it to ~/.local/bin/ton
```

Run `make dev-auth` instead of `make server` to test multi-tenant JWT auth locally (see [docs/auth-and-product-setup.md](docs/auth-and-product-setup.md)). `make help` lists every target, including `make test` (Go with `-race`, plus Bun tests) and `make typecheck`.

### Local owner and the local secret

In the default `local` auth mode, the person at this computer is the owner. Because Docker containers (Cloud Machines) can reach the host's loopback ports, loopback alone is not trusted when machines are enabled (`TON618_MACHINES_ENABLED=true`, the default). The server writes a random secret to `~/.ton618/local-secret` (`0600`; override with `TON618_LOCAL_SECRET_FILE`), and only callers presenting it are the local owner:

- the `ton` CLI, the desktop app (and its daemon), and the Vite dev proxy (`make dev-web`) read the file automatically and send `Authorization: Bearer ton_ls_…`;
- a browser on the single-port server signs in once with the login link printed at startup (`http://127.0.0.1:8618/?ls=…`), setting an `HttpOnly`, `SameSite=Strict` cookie.

`TON618_LOCAL_TRUST=loopback` restores trusting any loopback caller with a local `Host` (default when `TON618_MACHINES_ENABLED=false`). Use it only on computers that run no containers. See [docs/machines/PLAN.md](docs/machines/PLAN.md) ("Machine listener") for details.

## The `ton` CLI

`ton` talks to the same API as the UI. Every thread ton618 starts receives `TON618_API_URL`, `TON618_THREAD_ID`, and related variables, so an agent can inspect its own context and coordinate with peers.

```bash
ton fleet --attention                                         # what needs a human right now
ton bots list && ton bot memory                               # bots and their workspace files
ton threads create --crew --title "Fix flaky tests" \
  --harness codex --message "Run go test ./... and fix failures"
ton threads steer abe88bb5 "Skip the UI tests"
ton threads plan abe88bb5 <planId> approve
ton threads watch abe88bb5 --wait-timeout 300
ton issues create --title "Harden auth" --priority high       # native issue tracker
ton prs create --title "Add rate limit" --stack-on 42 --issue TON-12
ton prs restack --push                                        # rebase and push open PR stacks
ton wt create feat/login --base main                          # isolated worktree; thread moves into it
ton machines create --name sandbox --size small               # provision a Cloud Machine
ton browser open http://localhost:5178 && ton browser snapshot
ton targets list && ton models && ton usage --range 7d
```

Use `--ai` for plain, non-interactive output and `--json` for structured output. Run `ton help --tree` or see [apps/cli/README.md](apps/cli/README.md) for the command reference.

## Roadmap

ton618 is under active development. The items below are **planned or not yet in `main`**:

- **Remote checkpoint storage (R2 / S3):** pluggable object storage behind `server/internal/blobstore` (`TON618_BLOB_DRIVER=r2`) in addition to local filesystem blobs.
- **Interactive machine terminals and port previews:** live shell tabs and forwarded preview URLs on Cloud Machines (reserved `terminal` / `preview` leases).
- **Additional cloud machine providers:** AWS and other VM/container backends alongside Docker and Cloudflare Containers.
- **More connectors:** Slack, Discord, and Linear alongside Lark and GitHub.
- **Scheduled automations:** recurring cron and event-driven triggers for Bots.

## Contributing

Issues and pull requests are welcome. Before you open a PR:

```bash
make test        # go test -race ./... and bun tests
make typecheck   # TypeScript across the workspace
```

Keep each change focused and follow the conventions in [CLAUDE.md](CLAUDE.md). In particular, UI that loads data asynchronously renders a skeleton with the same footprint as the final content, so nothing shifts on load.

## License

MIT. See [LICENSE](LICENSE) and [THIRD_PARTY_NOTICES.md](THIRD_PARTY_NOTICES.md).
