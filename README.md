<h1 align="center">
  <img src="apps/desktop/resources/icon.png" alt="" width="72" valign="middle" /> ton618
</h1>

<p align="center">
  <b>An open-source, cloud-first agent platform.</b><br />
  Run and supervise fleets of Claude Code, Codex, and OpenCode agents on cloud machines, devboxes, or your laptop.
</p>

<p align="center">
  <a href="./LICENSE"><img src="https://img.shields.io/badge/license-MIT-111?style=flat" alt="License: MIT" /></a>
  <img src="https://img.shields.io/badge/Go-1.25-00ADD8?style=flat&logo=go&logoColor=white" alt="Go 1.25" />
  <img src="https://img.shields.io/badge/TypeScript-5-3178C6?style=flat&logo=typescript&logoColor=white" alt="TypeScript" />
  <img src="https://img.shields.io/badge/PostgreSQL-17-4169E1?style=flat&logo=postgresql&logoColor=white" alt="PostgreSQL 17" />
  <img src="https://img.shields.io/badge/status-early%20development-orange?style=flat" alt="Status: early development" />
</p>

<p align="center">
  <img src="docs/images/fleet.webp" alt="The Fleet board: a thread waiting on plan review under Needs you, a Captain with three crew threads, and every thread with its harness, machine and branch" width="960" />
</p>

ton618 is a control plane for coding agents. You keep using the agent CLIs you already trust (Claude Code, Codex, OpenCode) and ton618 runs them for you: on your laptop, on an SSH devbox, or in a sandboxed container. It streams every turn into one workspace and lets long-lived **Captain** agents start, steer, and supervise the rest of the fleet. A single Go server holds the state in PostgreSQL. A small edge daemon connects any other machine to it.

## Why ton618

- **Bring your own agents.** ton618 doesn't reimplement the agent loop. It drives the real `claude`, `codex`, and `opencode` CLIs over their native streaming protocols, so you get their tools, skills, MCP servers and subscriptions unchanged.
- **Agents run where the code is.** A thread can run in a folder on your laptop, in a git worktree, on an SSH host, or in a Docker sandbox. The UI and the CLI work the same way for all of them.
- **One agent can manage the others.** Captains are long-running agents that start crew threads, watch them, answer their gates, and tell you only what needs you.
- **Built to be driven by agents, too.** Everything in the UI is also in the `ton` CLI, with `--ai` and `--json` output modes, so agents can coordinate each other without a human in the loop.
- **Your keys stay where they are.** Model traffic goes through a gateway relay to the provider on your own machine, or to a BYOK endpoint you configure. Nothing is resold.

## Features

### Captains and the fleet

A Captain is a thread whose job is coordination. It gets a live snapshot of the fleet and the `ton` CLI in its shell. It can spawn crew threads on any harness, send and steer messages, approve or answer pending gates, and report back. The Fleet board groups every thread by state (working, needs you, waiting, idle) and shows background tasks such as subagents, shells and monitors.

<p align="center">
  <img src="docs/images/captain.webp" alt="A Captain thread reporting the status of a release, with its crew panel listing three crew threads on Claude Code and Codex" width="960" />
</p>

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

### Plan mode, /btw, skills and subagents

- **Plan mode** (`/plan`): the agent explores read-only and returns a structured plan card. You can *Build*, *Request changes*, or edit the plan before anything is written.
- **`/btw` side questions**: ask something on the side while a turn is running, without interrupting it.
- **Skills**: ton618 finds `SKILL.md` skills and command files in the project and the user directories for each harness (`.claude/skills`, `.codex/skills`, `.agents/skills`, `.opencode/skills`, `.claude/commands`). They show up next to the built-in commands in the `/` menu.
- **Subagents**: Claude Code `Task` subagents appear as cards with their own token counts and duration, and open in a side panel.
- **Context usage**: a per-thread breakdown of the context window, plus `/compact`.

<table>
<tr>
<td width="50%"><img src="docs/images/plan.webp" alt="A plan card with Request changes, View plan and Build actions under an agent's proposed plan" /></td>
<td width="50%"><img src="docs/images/slash.webp" alt="The slash menu listing /plan, /btw, /compact, /fast and /clear, followed by three discovered skills" /></td>
</tr>
<tr>
<td width="50%"><img src="docs/images/subagents.webp" alt="Two completed Explore subagent cards with token counts and durations, followed by the combined summary" /></td>
<td width="50%"><img src="docs/images/diff-dark.webp" alt="Dark mode: the Changes tab reviewing an uncommitted diff of README.md and a Go test file on a feature branch" /></td>
</tr>
</table>

### Git branches and worktrees per thread

Each thread can run on its own branch in its own linked worktree, so parallel agents don't collide. ton618 watches git and picks up changes made outside it, by agents running `git` or by you in a terminal. The Changes tab reviews uncommitted diffs file by file. Agents can manage their own checkout with `ton wt create | switch | rm`.

### Machines: local, SSH, and Docker sandboxes

One `ExecutionTarget` interface covers three kinds of target:

- **Local**: a folder or worktree on the machine running the node.
- **SSH devbox**: any host from `~/.ssh/config`, with `ssh -G` resolution, a shared ControlMaster and Kerberos/GSSAPI.
- **Docker / Cloud Devbox**: one click provisions a sandbox container from an image (default `node:22-bookworm`). It can clone a repo and install the `ton` CLI, then probe which harnesses are available.

Targets belong to **nodes**. The server has an embedded local node. Any other machine joins by running `ton618-daemon`, which tunnels exec, file and HTTP calls over `/ws/nodes`. Your laptop, a devbox and a cloud VM are all just nodes.

<p align="center">
  <img src="docs/images/machines.webp" alt="The Machines page listing a local machine, a Docker cloud sandbox and an SSH devbox with per-harness install state, plus the connected nodes" width="960" />
</p>

### Models & Connections

ton618 merges models from several sources into one catalog: signed-in Claude Code and Codex subscriptions, OpenCode, a local Magpie gateway (an OpenAI/Anthropic-compatible proxy for the subscriptions on your machine), and BYOK endpoints (Anthropic, OpenAI, OpenRouter and OpenAI-compatible APIs). Each model is tagged with the harnesses it works with. Quota windows (5h / 7d) appear in the model picker. The gateway relay sends model calls from any target back to the provider on your own machine.

<p align="center">
  <img src="docs/images/models.webp" alt="Models and Connections settings: connected accounts, a BYOK OpenRouter key, the gateway relay status and the model catalog" width="960" />
</p>

### Web, desktop, and phone

The same views ship as a Vite web app, served by `ton618-server` in production, and as an Electron desktop app with multi-tab windows and auto-update. The layout adapts down to phone width.

<p align="center">
  <img src="docs/images/phone-fleet.webp" alt="The Fleet board at phone width" width="300" />
</p>

## Architecture

```mermaid
flowchart LR
  subgraph Clients
    W[Web app]
    D[Electron desktop]
    C["ton CLI<br/>(humans and agents)"]
  end

  subgraph CP[Control plane]
    S["ton618-server (Go)<br/>REST · WebSocket · turn coordinator<br/>captains · jobs · gateway relay"]
    P[(PostgreSQL)]
  end

  subgraph Nodes
    E[Embedded local node]
    R["ton618-daemon<br/>(laptop, devbox, VM)"]
  end

  subgraph Targets[Execution targets]
    L[Local folder / worktree]
    H[SSH host]
    K[Docker sandbox]
  end

  A["Harnesses<br/>Claude Code · Codex · OpenCode"]

  W & D & C --> S
  S <--> P
  S --> E
  S <-- "/ws/nodes" --> R
  E & R --> L & H & K
  L & H & K --> A
```

```text
apps/
  web/       Vite + React SPA (served by ton618-server in production)
  desktop/   Electron app (electron-vite, auto-update)
  cli/       `ton`: command-line client for humans and agents
packages/
  core/      Protocol types, REST + replaying WebSocket client, stores and query hooks
  views/     Shared screens: threads, fleet, captains, machines, projects, settings
  ui/        Design system primitives and tokens (light and dark)
server/
  cmd/ton618-server   Control plane (chi, pgx, gorilla/websocket)
  cmd/ton618-daemon   Edge node that connects a machine over /ws/nodes
  internal/
    harness/    Claude Code, Codex and OpenCode runners, warm session pool
    turn/       Turn coordinator, steering, plan mode, captains, agent env
    target/     Local, SSH and Docker targets, git/worktree ops, skill discovery
    node/       Embedded and remote nodes, node hub
    provider/   Model discovery: Magpie, Claude, Codex, OpenCode, BYOK
    gateway/    Model gateway relay
    gitwatch/   Detects git changes made outside ton618
    jobs/       Background jobs (sandbox provisioning, harness installs)
    realtime/   WebSocket fan-out
    db/         PostgreSQL migrations and repositories
```

## Quick start

You need at least one agent CLI (`claude`, `codex` or `opencode`) installed and signed in on the machine where agents will run.

### Docker (PostgreSQL + server + web UI)

```bash
docker compose up --build -d
# Sign in once with the login link the server prints (sets an HttpOnly cookie):
docker compose logs ton618 | grep -o 'http://[^ ]*?ls=[^ ]*'
```

To connect your own machine (local repos, `~/.ssh/config`, local agent CLIs and gateway) to a containerized or remote server:

```bash
cd server && go run ./cmd/ton618-daemon --server ws://127.0.0.1:8618/ws/nodes
```

### From source (Bun + Go + PostgreSQL)

```bash
make db-up        # PostgreSQL 17 on :5438
make install      # bun install + go mod tidy
make server       # ton618-server on :8618
make dev-web      # web app on :5178
make dev-desktop  # or the Electron app
make link-cli     # build `ton` and link it to ~/.local/bin/ton
```

`make help` lists every target, including `make test` (Go with `-race`, plus Bun tests) and `make typecheck`.

### Local owner and the local secret

In the default local auth mode, the person at this computer is the owner. Docker containers (cloud machines, docker targets) reach the host's loopback ports, so with machines enabled (the default) a loopback connection alone is not trusted. The server writes a random secret to `~/.ton618/local-secret` (0600; override with `TON618_LOCAL_SECRET_FILE`), and only callers that present it are the local owner:

- the `ton` CLI, the desktop app (and its daemon) and the Vite dev proxy (`make dev-web`) read the file and send `Authorization: Bearer ton_ls_…`. No setup is needed;
- a browser on the single-port server signs in once with the login link printed at startup (`http://127.0.0.1:8618/?ls=…`). It sets an HttpOnly, SameSite=Strict cookie.

`TON618_LOCAL_TRUST=loopback` restores the old behaviour, where any loopback caller with a local `Host` is the owner. It is the default when `TON618_MACHINES_ENABLED=false`. Use it only on computers that run no containers. See `docs/machines/PLAN.md` ("Machine listener") for the details.


## The `ton` CLI

`ton` talks to the same API as the UI. Every thread ton618 starts gets `TON618_API_URL`, `TON618_THREAD_ID` and related variables, so an agent can run `ton` to find out who and where it is and to coordinate with its peers.

```bash
ton fleet --attention                     # what needs a human right now
ton threads create --crew --title "Fix flaky tests" \
  --harness codex --message "Run go test ./... and fix failures"
ton threads steer abe88bb5 "Skip the UI tests"
ton threads plan abe88bb5 <planId> approve
ton threads watch abe88bb5 --wait-timeout 300
ton wt create feat/login --base main      # isolated worktree; the thread moves into it
ton targets list && ton models && ton usage --range 7d
```

Use `--ai` for plain, non-interactive output and `--json` for structured output. See [apps/cli/README.md](apps/cli/README.md) for the full reference.

### Tracking work with `ton issues`

ton618 includes a native issue tracker (separate from GitHub Issues) for organizing work across projects, bots, and threads. Issues accept their short code (e.g. `TON-12`), full UUID, or unique ID prefix, and `--project` / `--captain` default from the thread environment when omitted.

```bash
# Create an issue and a sub-issue under it
ton issues create --title "Add OAuth PKCE" --priority high --labels auth,backend
ton issues create --title "Write token tests" --parent TON-12

# List, inspect, and comment
ton issues list --status open --root      # top-level open issues (or --parent TON-12 for sub-issues)
ton issues show TON-12                    # details, sub-issues, links, and comments
ton issues comment TON-12 "Auth flow verified on staging"

# Link a thread or pull request
ton issues link TON-12 --thread me        # or pass a thread code / UUID prefix
ton issues link TON-12 --pr https://github.com/org/repo/pull/42  # or --repo org/repo --pr-number 42
```

To pull existing issues from a project's GitHub repository, use `ton issues import-github --project <id>` (with optional `--state open|closed|all` and `--numbers 14,15` filters).

## Roadmap

ton618 is under active development. The items below are **planned or in progress**. They are not in `main` yet.

- **Cloud machines.** Provision managed VMs with the agent CLIs and a base environment preinstalled. The control plane keeps durable state and credentials, and model calls use turn-scoped tokens, so no provider keys live on machines. Portable checkpoints of sessions and workspaces, plus pluggable providers, starting with self-hosted and Cloudflare.
- **Bots.** Captains grow into bots with a persona, memory, a home folder and connectors.
- **Connectors.** Lark (Feishu) and GitHub first: start work from a chat or an issue, and get a reviewed pull request back.
- **Teams.** API keys, machine tokens, device pairing, and owner/admin/member roles.
- **Embedded browser** in the desktop app, which agents can drive through the `ton` CLI.

## Contributing

Issues and pull requests are welcome. Before you open a PR:

```bash
make test        # go test -race ./... and bun tests
make typecheck   # TypeScript across the workspace
```

Keep each change focused and follow the conventions in [CLAUDE.md](CLAUDE.md). In particular, UI that loads data asynchronously renders a skeleton with the same footprint as the final content, so nothing shifts on load.

## License

MIT. See [LICENSE](LICENSE) and [THIRD_PARTY_NOTICES.md](THIRD_PARTY_NOTICES.md).
