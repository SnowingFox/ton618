<h1 align="center">
  <img src="apps/desktop/resources/icon.png" alt="" width="72" valign="middle" /> ton618
</h1>

<p align="center">
  <b>Run a fleet of coding agents. Review only what needs you.</b><br />
  An open-source control plane for Claude Code, Codex and OpenCode, on your laptop, your devboxes or cloud machines.
</p>

<p align="center">
  <a href="https://ton618.ai-skills.sh">Website</a> ·
  <a href="https://ton618.ai-skills.sh/features">Features</a> ·
  <a href="https://docs-ton618.ai-skills.sh">Docs</a> ·
  <a href="#quick-start">Quick start</a>
</p>

<p align="center">
  <a href="./LICENSE"><img src="https://img.shields.io/badge/license-MIT-111?style=flat" alt="License: MIT" /></a>
  <img src="https://img.shields.io/badge/Go-1.25-00ADD8?style=flat&logo=go&logoColor=white" alt="Go 1.25" />
  <img src="https://img.shields.io/badge/TypeScript-5-3178C6?style=flat&logo=typescript&logoColor=white" alt="TypeScript" />
  <img src="https://img.shields.io/badge/PostgreSQL-17-4169E1?style=flat&logo=postgresql&logoColor=white" alt="PostgreSQL 17" />
</p>

<p align="center">
  <img src="docs/images/home-light.webp" alt="The ton618 home page: the composer over a pixel starfield, with projects and threads in the sidebar" width="960" />
</p>

ton618 runs the agent CLIs you already use (Claude Code, Codex and OpenCode) and streams every turn into one workspace. Long-lived **bots** split work into **crew** threads, file it as **issues**, ship it as **stacked pull requests**, and bring you only the plans, approvals and questions that need a person. Threads run wherever the code is: a folder on your laptop, a git worktree, an SSH devbox, or a **cloud machine** that sleeps when idle. Everything in the UI is also in the `ton` CLI, so agents can coordinate each other.

## Features

<table>
<tr>
<td width="50%" valign="top">
<img src="docs/images/fleet.webp" alt="The Fleet board: threads grouped into Needs you, Working, Waiting and Idle, with the bot and background tasks" />
<h3>The fleet at a glance</h3>
Every thread grouped by state: working, waiting, idle, and the ones that need you, with background tasks such as subagents and shells. <a href="https://docs-ton618.ai-skills.sh/docs/agent/fleet">Fleet →</a>
</td>
<td width="50%" valign="top">
<img src="docs/images/captain.webp" alt="A bot thread reporting release status, with its panel showing issues, crew threads and a pull request stack" />
<h3>Bots and crew</h3>
A bot is a persistent agent with its own home: <code>SOUL.md</code>, <code>MEMORY.md</code>, <code>CREW.md</code> and <code>NOTES.md</code>. It spawns crew threads on any harness or machine, steers them and reports back. <a href="https://docs-ton618.ai-skills.sh/docs/agent/bots">Bots →</a>
</td>
</tr>
<tr>
<td width="50%" valign="top">
<img src="docs/images/issues.webp" alt="The issues board grouped by status, with linked pull requests and assignees" />
<h3>Native issues</h3>
A built-in tracker that bots and crew file into: sub-issues, priorities, labels, comments, and a <code>needs_you</code> status for decisions. Import from GitHub when you want to. <a href="https://docs-ton618.ai-skills.sh/docs/agent/issues">Issues →</a>
</td>
<td width="50%" valign="top">
<img src="docs/images/prs.webp" alt="A stack of three pull requests with checks in the bot's panel" />
<h3>Stacked pull requests</h3>
Crew open PRs straight from a thread and link them to issues. ton618 groups dependent PRs into stacks and restacks a whole chain when the bottom moves. <a href="https://docs-ton618.ai-skills.sh/docs/agent/pull-requests">Pull requests →</a>
</td>
</tr>
<tr>
<td width="50%" valign="top">
<img src="docs/images/thread.webp" alt="A thread: the agent's summary, a file changes card and the composer with model and worktree branch" />
<h3>Real harnesses, streamed live</h3>
ton618 drives the real <code>claude</code>, <code>codex</code> and <code>opencode</code> CLIs over their native protocols, so their tools, skills, MCP servers and subscriptions keep working. Steer a turn while it runs, rewind any message. <a href="https://docs-ton618.ai-skills.sh/docs/agent/threads">Threads →</a>
</td>
<td width="50%" valign="top">
<img src="docs/images/plan.webp" alt="A plan with Request changes, View plan and Build actions above the composer" />
<h3>Plan mode and gates</h3>
In <code>/plan</code> the agent explores read-only and proposes a plan you can build, edit or send back. Approvals and questions wait in a tray until a human answers. <a href="https://docs-ton618.ai-skills.sh/docs/agent/plan-mode">Plan mode →</a>
</td>
</tr>
<tr>
<td width="50%" valign="top">
<img src="docs/images/machines.webp" alt="The Machines page: a sleeping cloud machine, SSH devboxes and your devices" />
<h3>Cloud machines, devboxes and devices</h3>
Cloud machines on Docker or Cloudflare Containers sleep when idle, wake on the next message and keep portable checkpoints. SSH hosts and paired computers stay always on. <a href="https://docs-ton618.ai-skills.sh/docs/workspace/machines">Machines →</a>
</td>
<td width="50%" valign="top">
<img src="docs/images/diff-dark.webp" alt="Dark mode: the Changes view reviewing an uncommitted diff on a feature branch" />
<h3>Worktrees and diffs</h3>
Each thread can work on its own branch in its own worktree, so parallel agents never collide. Review uncommitted changes file by file. <a href="https://docs-ton618.ai-skills.sh/docs/agent/threads">Threads →</a>
</td>
</tr>
<tr>
<td width="50%" valign="top">
<img src="docs/images/connectors.webp" alt="Lark / Feishu settings: a connected bot and a GitHub issue and pull request trigger" />
<h3>Lark and GitHub</h3>
People message your bots from Lark (Feishu) chats, or mention <code>@ton618</code> on a GitHub issue or PR, and the bot answers in place. <a href="https://docs-ton618.ai-skills.sh/docs/integrations/lark">Integrations →</a>
</td>
<td width="50%" valign="top">
<img src="docs/images/browser.webp" alt="The desktop app's built-in browser showing a page an agent opened with ton browser" />
<h3>A browser agents can drive</h3>
The desktop app has a built-in browser. Agents on any machine open tabs, read pages, click, fill and take screenshots with <code>ton browser</code>. <a href="https://docs-ton618.ai-skills.sh/docs/workspace/browser">Browser →</a>
</td>
</tr>
<tr>
<td width="50%" valign="top">
<img src="docs/images/models.webp" alt="Models and Connections settings: connected accounts, gateways and the model catalog" />
<h3>Your models, your keys</h3>
One catalog across Claude Code and Codex subscriptions, OpenCode, Magpie gateways and your own API keys. Cloud machines never hold provider keys or GitHub tokens. <a href="https://docs-ton618.ai-skills.sh/docs/get-started/models">Models →</a>
</td>
<td width="50%" valign="top">
<img src="docs/images/cli.webp" alt="The ton CLI in a terminal listing a bot's crew, a pull request stack and open issues" />
<h3>Built for agents, too</h3>
<code>ton</code> covers everything in the UI, with <code>--ai</code> and <code>--json</code> output, so a bot can run its own fleet from a shell. <a href="https://docs-ton618.ai-skills.sh/docs/cli">CLI →</a>
</td>
</tr>
</table>

See every feature on the [features page](https://ton618.ai-skills.sh/features) and in the [docs](https://docs-ton618.ai-skills.sh).

## Quick start

You need at least one agent CLI (`claude`, `codex` or `opencode`) installed and signed in on the machine where agents run. The full guide is in the [docs](https://docs-ton618.ai-skills.sh/docs/get-started/install).

### Docker

```bash
docker compose up --build -d
# Sign the browser in once with a link built from the local secret (it sets an HttpOnly cookie):
open "http://127.0.0.1:8618/?ls=$(docker compose exec -T ton618 cat /var/lib/ton618/local-secret)"
# Optional: let the ton CLI on your host talk to the container
export TON618_TOKEN="$(docker compose exec -T ton618 cat /var/lib/ton618/local-secret)"
```

To run agents on your own computer (its repos, `~/.ssh/config` and agent CLIs) against a containerized or remote server, pair it:

```bash
cd server && go run ./cmd/ton618-daemon pair --server http://<host>:8618   # e.g. http://127.0.0.1:8618
```

Approve the printed code under **Machines → Your devices** (or with `ton devices approve <code>`). The node token is saved to `~/.ton618/daemon.json`; next time, start it with `go run ./cmd/ton618-daemon run`. Add `--pool` to pair a Docker host that runs cloud machines.

### From source (Bun, Go, PostgreSQL)

```bash
make db-up          # PostgreSQL 17 on :5438
make install        # bun install + go mod tidy
make machine-image  # build ton618/machine:latest, needed for cloud machines
make server         # ton618-server on :8618 (make reload hot-swaps it later)
make dev-web        # web app on :5178
make dev-desktop    # or the Electron app (with the built-in browser)
make link-cli       # build `ton` and link it to ~/.local/bin/ton
```

`make help` lists every target; `make dev-auth` runs the server with multi-user sign-in ([auth setup](docs/auth-and-product-setup.md)).

### One domain for the site, the app and the API

In production one domain serves everything: `apps/site` hosts the landing pages and mounts the app, and the Go server answers `/api`, `/ws` and `/gateway`. One origin means one session cookie and one sign-in. The docs keep their own domain.

| Path on `ton618.ai-skills.sh` | Served by |
|---|---|
| `/`, `/features` | `apps/site` landing pages |
| `/new`, `/threads/*`, `/bots/*`, `/fleet`, `/issues`, `/machines/*`, `/settings/*`, `/signin` … | the app (`packages/views`), mounted client-side by `apps/site` |
| `/api/*`, `/ws/*`, `/gateway/*` | `ton618-server` |
| `/docs/*` | 308 redirect to `docs-ton618.ai-skills.sh` (`apps/docs`) |

Run it locally the same way:

```bash
make server                       # ton618-server on :8618
cd apps/docs && bun run dev       # docs on :5191
cd apps/site && bun run dev       # site + app on :5190; proxies /api, /ws, /gateway to :8618
```

In production, route `/api`, `/ws` and `/gateway` to the server and everything else to `next start` (`apps/site`), and set `TON618_PUBLIC_URL=https://ton618.ai-skills.sh` on the server. [apps/site/ROUTING.md](apps/site/ROUTING.md) has the full route table, a `cloudflared` example and the environment variables (`DOCS_URL`, `TON618_SERVER_URL`).

<details>
<summary>The local owner and the local secret</summary>

In the default `local` auth mode, the person at this computer is the owner. Cloud machine containers can reach the host's loopback ports, so while machines are enabled (`TON618_MACHINES_ENABLED=true`, the default) loopback alone isn't trusted. The server writes a random secret to `~/.ton618/local-secret` (`0600`; override with `TON618_LOCAL_SECRET_FILE`), and only callers that present it are the owner:

- the `ton` CLI, the desktop app (and its daemon) and the Vite dev proxy read the file and send `Authorization: Bearer ton_ls_…` on their own;
- a browser on the single-port server signs in once with a login link built from that file (`http://127.0.0.1:8618/?ls=<secret>`), which sets an `HttpOnly`, `SameSite=Strict` cookie. The startup log shows the command; it never prints the secret.

`TON618_LOCAL_TRUST=loopback` trusts any loopback caller with a local `Host` again (the default when `TON618_MACHINES_ENABLED=false`); use it only on computers that run no containers. Details: [docs/machines/PLAN.md](docs/machines/PLAN.md) ("Machine listener").

</details>

## The `ton` CLI

Every thread ton618 starts gets `TON618_API_URL`, `TON618_THREAD_ID` and related variables, so an agent can find out who and where it is and coordinate with its peers.

```bash
ton fleet --attention                                   # what needs a human right now
ton bots crew <botId>                                   # a bot's crew threads
ton threads create --crew --title "Fix flaky tests" \
  --harness codex --message "Run go test ./... and fix failures"
ton threads steer <threadId> "Skip the UI tests"        # redirect a running turn
ton issues create --title "Harden auth" --priority high
ton prs create --title "Add rate limit" --stack-on 42 --issue TON-12
ton prs restack --push                                  # rebase and push open stacks
ton wt create feat/login --base main                    # isolated worktree for this thread
ton devices create --name sandbox --size small          # a cloud machine
ton browser open http://localhost:5178 && ton browser snapshot
```

`--ai` gives plain, non-interactive output and `--json` gives structured output. Full reference: [CLI docs](https://docs-ton618.ai-skills.sh/docs/cli) or `ton help --tree`.

## Architecture

```mermaid
flowchart LR
  subgraph Clients
    W[Web app]
    D["Desktop app<br/>(built-in browser)"]
    C["ton CLI<br/>(people and agents)"]
  end

  subgraph CP[Control plane]
    S["ton618-server (Go)<br/>REST · WebSocket · turns · bots<br/>issues/PRs · machines · connectors<br/>auth · billing · gateway · browser host"]
    P[(PostgreSQL)]
  end

  subgraph Nodes
    E[Embedded local node]
    R["ton618-daemon<br/>(paired device, pool host, cloud machine)"]
  end

  subgraph Targets[Where agents run]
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

One Go server holds all durable state in PostgreSQL: threads, turns, bots, issues, machines, credentials and billing. Every other computer, including each cloud machine, joins through `ton618-daemon` over `/ws/nodes`.

```text
apps/
  site/      ton618.ai-skills.sh: landing pages + the app on one domain (Next.js)
  docs/      docs-ton618.ai-skills.sh (Fumadocs)
  web/       Vite host for the same app (dev loop; ton618-server can serve its build)
  desktop/   Electron app (built-in browser host, auto-update)
  cli/       `ton`: command-line client for people and agents
packages/
  core/      Protocol types, REST + WebSocket client, stores and query hooks
  views/     Shared screens: home, threads, fleet, bots, issues, machines, projects, settings
  ui/        Design system: primitives, tokens, the logo and the starfield
deploy/
  machines/    Cloud machine image (`ton618/machine:latest`, `make machine-image`)
  cloudflare/  Cloudflare Containers worker
docs/
  images/      Shared screenshots used by this README, the docs and the site
server/
  cmd/ton618-server   Control plane (chi, pgx, gorilla/websocket)
  cmd/ton618-daemon   Edge node: `daemon`, `pair` / `run`, `machine`, `credential`
  internal/
    api/          REST and WebSocket handlers, auth middleware, machine listener
    auth/         Local secret and JWT auth, sign-in, API keys, node and turn tokens
    billing/      Plans, micro-USD usage ledger, optional Stripe
    blobstore/    Content-addressed blobs for checkpoints
    bothome/      Bot homes: SOUL.md, MEMORY.md, CREW.md, NOTES.md
    browserhost/  Bridge between the desktop browser and `ton browser`
    checkpoint/   Portable checkpoints of cloud machine workspaces
    config/       Configuration and listener addresses
    connectors/   Lark long connection and GitHub mention runners
    db/           PostgreSQL migrations and repositories
    envs/         Project environments (.ton618/setup.json) and prebuilds
    gateway/      Model gateway and relay
    ghcli/        Wrapper around the local `gh` CLI
    githubapp/    Platform GitHub App: manifest, OAuth, installation tokens
    gitwatch/     Picks up git changes made outside ton618
    grants/       Credential broker and permission grants
    harness/      Claude Code, Codex and OpenCode runners
    hotreload/    Zero-downtime server swap (`make reload`)
    jobs/         Background jobs
    kv/           In-memory or Redis key-value store
    machineexec/  Commands on connected machine nodes
    machines/     Cloud machine lifecycle, Docker and Cloudflare providers
    node/         Embedded and remote nodes, the `/ws/nodes` hub
    protocol/     Shared wire types
    provider/     Model discovery: Magpie, Claude, Codex, OpenCode, BYOK
    realtime/     WebSocket event fan-out
    target/       Local, SSH and Docker targets, git and worktrees, skills
    telemetry/    Events, traces, metrics, audit log, OTLP export
    turn/         Turn coordinator, steering, plan mode, bots and crew
```

More in the [architecture docs](https://docs-ton618.ai-skills.sh/docs/resources/architecture).

## Roadmap

ton618 is under active development. Not in `main` yet:

- Checkpoint storage on R2 / S3 (`TON618_BLOB_DRIVER=r2`), next to local blobs.
- Terminal tabs and port previews on cloud machines.
- More machine providers, such as AWS.
- More connectors: Slack, Discord, Linear.
- Scheduled automations for bots.

## Contributing

Issues and pull requests are welcome. Before you open a PR:

```bash
make test        # go test -race ./... and the Bun tests
make typecheck   # TypeScript across the workspace
```

Keep each change focused and follow [CLAUDE.md](CLAUDE.md); for example, UI that loads data shows a skeleton the same size as the final content, so nothing shifts. Screenshots live in [docs/images](docs/images/README.md); recapture them under the same names.

## License

MIT. See [LICENSE](LICENSE) and [THIRD_PARTY_NOTICES.md](THIRD_PARTY_NOTICES.md).
