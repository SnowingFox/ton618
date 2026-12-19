<h1 align="center">
  <img src="apps/desktop/resources/icon.png" alt="" width="72" valign="middle" /> galaxia
</h1>

<p align="center">
  <b>Run a fleet of coding agents. Review only what needs you.</b><br />
  An open-source control plane for Claude Code, Codex and OpenCode, on your own devices or in the cloud.
</p>

<p align="center">
  <a href="https://ton618.ai-skills.sh">Website</a> ·
  <a href="https://ton618.ai-skills.sh/features">Features</a> ·
  <a href="https://docs-ton618.ai-skills.sh">Docs</a> ·
  <a href="#quick-start">Quick start</a>
</p>

<p align="center">
  <a href="./LICENSE"><img src="https://img.shields.io/badge/license-MIT-111?style=flat" alt="License: MIT" /></a>
  <a href="https://github.com/SnowingFox/ton618/releases/latest"><img src="https://img.shields.io/github/v/release/SnowingFox/ton618?style=flat&color=111" alt="Latest release" /></a>
  <a href="https://www.npmjs.com/package/@galaxiaio/cli"><img src="https://img.shields.io/npm/v/@galaxiaio/cli?style=flat&color=111&label=ton%20cli" alt="galaxia CLI on npm" /></a>
  <img src="https://img.shields.io/badge/Go-1.25-00ADD8?style=flat&logo=go&logoColor=white" alt="Go 1.25" />
  <img src="https://img.shields.io/badge/PostgreSQL-17-4169E1?style=flat&logo=postgresql&logoColor=white" alt="PostgreSQL 17" />
</p>

<p align="center">
  <img src="docs/images/captain.webp" alt="A captain thread: wake rows for crew updates, a scheduled automation and an outcome check above its replies, with its panel showing crew threads, issues and pull requests" width="960" />
</p>

galaxia runs the agent CLIs you already use, Claude Code, Codex and OpenCode, as a fleet, and streams every turn into one workspace. Long-lived **captains** own the work: they file it as **issues**, start a **crew** thread per piece, and ship it as **stacked pull requests**. A captain can own a measurable **outcome** with a budget you approve, run on a schedule with **automations**, and wake itself up later. You review only what needs you: plans, approvals, questions and budgets.

Threads run where your code is: on your own devices (the desktop app, a computer paired from the CLI, or an SSH host added with its key) or in Cloud: disposable sandboxes on an E2B-compatible endpoint. Everything in the UI is also in the `galaxia` CLI, so agents can coordinate each other.

## Features

<table>
<tr>
<td width="50%" valign="top">
<img src="docs/images/captains.webp" alt="The Captains page: one card per captain with its latest line, open outcome and crew threads" />
<h3>Captains and crew</h3>
A captain is a long-lived agent with its own home (<code>SOUL.md</code>, <code>MEMORY.md</code>, <code>CREW.md</code>). It starts crew threads on any harness and device, steers them, and wakes when they finish. <a href="https://docs-ton618.ai-skills.sh/docs/agent/bots">Captains →</a>
</td>
<td width="50%" valign="top">
<img src="docs/images/outcomes.webp" alt="The Outcomes board: four outcome cards with a chart against the target, budget left and status" />
<h3>Outcomes</h3>
Give a captain a number to move, such as CI time, flaky tests or open bugs. It measures a baseline, proposes a target, a plan and a budget, and starts work only after you approve. It keeps checking after the target is met. <a href="https://docs-ton618.ai-skills.sh/docs/agent/outcomes">Outcomes →</a>
</td>
</tr>
<tr>
<td width="50%" valign="top">
<img src="docs/images/automations.webp" alt="The Automations page with scheduled automations grouped into Active and Off" />
<h3>Automations and wake-ups</h3>
Prompts that run on a schedule (cron in your timezone) or on demand, with run history and skipped runs shown. Agents set their own reminders with <code>galaxia wake in 2h</code> and end the turn instead of waiting. <a href="https://docs-ton618.ai-skills.sh/docs/agent/automations">Automations →</a>
</td>
<td width="50%" valign="top">
<img src="docs/images/flows.webp" alt="A flow in the captain's panel: Checkout hardening for 2.4 with its steps and the crew thread on each" />
<h3>A plan per request</h3>
Each request you give a captain becomes a flow: its steps, what waits on what, and the crew thread and issue on each. You see how far along every piece is without reading the chat. <a href="https://docs-ton618.ai-skills.sh/docs/cli/flows">Flows →</a>
</td>
</tr>
<tr>
<td width="50%" valign="top">
<img src="docs/images/issues.webp" alt="The issues board grouped by status, with linked pull requests and assignees" />
<h3>Native issues</h3>
A built-in tracker that captains and crew file into: sub-issues, priorities, labels, comments, and a <code>needs_you</code> status for decisions. Import from GitHub when you want to. <a href="https://docs-ton618.ai-skills.sh/docs/agent/issues">Issues →</a>
</td>
<td width="50%" valign="top">
<img src="docs/images/prs.webp" alt="A stack of three pull requests with checks in the captain's panel" />
<h3>Stacked pull requests</h3>
Crew open PRs from their thread and link them to issues. Dependent work runs in parallel as stacked branches, and galaxia restacks the whole chain when the bottom moves. <a href="https://docs-ton618.ai-skills.sh/docs/agent/pull-requests">Pull requests →</a>
</td>
</tr>
<tr>
<td width="50%" valign="top">
<img src="docs/images/thread.webp" alt="A crew thread: tool calls, a file changes card, the agent's summary, and the composer with model and worktree branch" />
<h3>Real harnesses, streamed live</h3>
galaxia drives the real <code>claude</code>, <code>codex</code> and <code>opencode</code> CLIs over their native protocols, so their tools, skills, MCP servers and subscriptions keep working. Steer a running turn, rewind any message, review the diff. <a href="https://docs-ton618.ai-skills.sh/docs/agent/threads">Threads →</a>
</td>
<td width="50%" valign="top">
<img src="docs/images/side-thread.webp" alt="A side thread open in the panel next to a crew thread, with its composer marked Read-only" />
<h3>Side threads</h3>
Ask about a running thread with <code>/side</code> without interrupting it. A side thread starts with the thread's context, has the full composer, and is read-only, enforced on the server. <a href="https://docs-ton618.ai-skills.sh/docs/agent/threads#ask-on-the-side">Side threads →</a>
</td>
</tr>
<tr>
<td width="50%" valign="top">
<img src="docs/images/machines.webp" alt="The Devices page: this computer and an SSH host under Your devices" />
<h3>Your devices, or Cloud</h3>
Add a computer with the desktop app, pair a headless one with <code>galaxia-daemon pair</code>, or add an SSH host with its key. Cloud threads run in disposable sandboxes that never hold your model keys or GitHub tokens. <a href="https://docs-ton618.ai-skills.sh/docs/workspace/devices">Devices →</a>
</td>
<td width="50%" valign="top">
<img src="docs/images/fleet.webp" alt="The Fleet board: threads grouped into Needs you, Working, Waiting and Idle, with captains and background tasks" />
<h3>The fleet at a glance</h3>
Every thread grouped by what it needs: working, waiting, idle, and the ones that need you, with captains and background tasks such as subagents and shells. <a href="https://docs-ton618.ai-skills.sh/docs/agent/fleet">Fleet →</a>
</td>
</tr>
</table>

Also: Lark (Feishu) and GitHub `@galaxia` mentions, a desktop browser agents can drive with `galaxia browser`, plan mode, approvals, and your own subscriptions or API keys in one model catalog. See the [docs](https://docs-ton618.ai-skills.sh).

## Quick start

### Use it

1. **Sign in** at [ton618.ai-skills.sh](https://ton618.ai-skills.sh), or run your own server (below).
2. **Add your computer.** Download the desktop app for macOS or Linux from the [latest release](https://github.com/SnowingFox/ton618/releases/latest), sign in, and choose **Add this Mac**. For a computer without a desktop, install the daemon and pair it with the command from `galaxia devices setup-key`:

   ```bash
   curl -fsSL https://ton618.ai-skills.sh/install.sh | sh
   galaxia-daemon pair --server https://ton618.ai-skills.sh --key ton_dk_…
   ```

3. **Connect a model** in **Settings → Models**: sign in to Claude or Codex, add your own API keys, or use a CLI that is already signed in on that computer.
4. **Start a thread**, or create a captain and tell it what it's for.

The desktop app isn't notarized yet: the first time, right-click **Galaxia** in Applications and choose **Open**. The Linux builds (`.AppImage`, `.deb`) are less tested than macOS. There is no Windows build; use the web app.

### The `galaxia` CLI

```bash
npm install -g @galaxiaio/cli    # Node 20.19+; or `make link-cli` from a checkout
galaxia login --server https://ton618.ai-skills.sh
galaxia status
```

On the same computer as a local server, `galaxia` needs no login: it reads `~/.galaxia/local-secret`. Every thread galaxia starts already has `galaxia` on its `PATH`.

### Run your own server

With Docker:

```bash
git clone https://github.com/SnowingFox/ton618.git && cd galaxia
docker compose up --build -d
# Sign the browser in once with a link built from the local secret:
open "http://127.0.0.1:8618/?ls=$(docker compose exec -T galaxia cat /var/lib/ton618/local-secret)"
```

Agents in the container can't reach your computer's repositories and CLIs. Add your computer from **Devices → Add a device**, or pair it from a checkout with `cd server && go run ./cmd/galaxia-daemon pair --server http://127.0.0.1:8618` and approve the printed code.

From source (Bun, Go 1.25, Docker for PostgreSQL):

```bash
make install        # bun install + go mod tidy
make db-up          # PostgreSQL 17 on :5438
make server         # galaxia-server on :8618, with the embedded local node
make dev-web        # web app on :5178
make dev-desktop    # or the Electron app (with the built-in browser)
make link-cli       # build `galaxia` and link it to ~/.local/bin/galaxia
```

`make help` lists every target. `make dev-auth` runs the server with multi-user sign-in ([auth setup](docs/auth-and-product-setup.md)). The [self-hosting guide](https://docs-ton618.ai-skills.sh/docs/get-started/self-host) covers production.

<details>
<summary>One domain for the site, the app and the API</summary>

In production one domain serves everything: `apps/site` hosts the landing pages and mounts the app, and the Go server answers `/api`, `/ws` and `/gateway`. One origin means one session cookie and one sign-in. The docs keep their own domain.

| Path | Served by |
|---|---|
| `/`, `/features` | `apps/site` landing pages |
| `/new`, `/threads/*`, `/captains/*`, `/fleet`, `/issues`, `/devices`, `/settings/*`, `/signin` … | the app (`packages/views`), mounted client-side by `apps/site` |
| `/api/*`, `/ws/*`, `/gateway/*` | `galaxia-server` |
| `/docs/*` | 308 redirect to the docs site (`apps/docs`) |

Run it locally the same way:

```bash
make server                       # galaxia-server on :8618
cd apps/docs && bun run dev       # docs on :5191
cd apps/site && bun run dev       # site + app on :5190; proxies /api, /ws, /gateway to :8618
```

[apps/site/ROUTING.md](apps/site/ROUTING.md) has the full route table, a `cloudflared` example and the environment variables.

</details>

<details>
<summary>The local owner and the local secret</summary>

In the default `local` auth mode, the person at this computer is the owner. Other local processes (containers, the desktop app's helpers, anything on the LAN through the dev proxy) can reach loopback, so loopback alone isn't trusted. The server writes a random secret to `~/.galaxia/local-secret` (`0600`; override with `GALAXIA_LOCAL_SECRET_FILE`), and only callers that present it are the owner:

- the `galaxia` CLI, the desktop app (and its daemon) and the Vite dev proxy read the file and send `Authorization: Bearer galaxia_ls_…` on their own;
- a browser on the single-port server signs in once with a login link built from that file (`http://127.0.0.1:8618/?ls=<secret>`), which sets an `HttpOnly`, `SameSite=Strict` cookie. The startup log shows the command; it never prints the secret.

`GALAXIA_LOCAL_TRUST=loopback` trusts any loopback caller with a local `Host` again; use it only on a computer where nothing else can reach loopback.

</details>

## How it works

```mermaid
flowchart LR
  subgraph Clients
    W[Web app]
    D["Desktop app<br/>(built-in browser)"]
    C["galaxia CLI<br/>(people and agents)"]
  end

  subgraph CP[Control plane]
    S["galaxia-server (Go)<br/>REST · WebSocket · turns · captains<br/>issues · flows · outcomes · automations<br/>devices · gateway · auth · billing"]
    P[(PostgreSQL)]
  end

  subgraph Nodes[Where agents run]
    E["Embedded local node<br/>(the server's computer)"]
    R["galaxia-daemon<br/>(desktop, paired computer,<br/>cloud sandbox)"]
    H["SSH host<br/>(the server's key)"]
  end

  A["Harnesses<br/>Claude Code · Codex · OpenCode"]

  W & D & C --> S
  S <--> P
  S --> E
  S <-- "/ws/nodes" --> R
  S -- ssh --> H
  E & R & H --> A
```

One Go server holds all durable state in PostgreSQL: threads, turns, captains, issues, flows, outcomes, automations, devices, credentials and billing. It runs the turn coordinator and a scheduler for automations, wake-ups and outcome checks. Every other computer, including each cloud sandbox, joins through `galaxia-daemon` over `/ws/nodes`; SSH hosts are reached directly with the key you add. Cloud sandboxes get model calls through the server's gateway and short-lived, repository-scoped git credentials, so they never hold provider keys or GitHub tokens ([docs/cloud/CONTRACT.md](docs/cloud/CONTRACT.md)).

```text
apps/
  site/      ton618.ai-skills.sh: landing pages + the app on one domain (Next.js)
  docs/      docs-ton618.ai-skills.sh (Fumadocs)
  web/       Vite host for the same app (dev loop; galaxia-server can serve its build)
  desktop/   Electron app (built-in browser host, auto-update)
  cli/       `galaxia`: command-line client for people and agents
packages/
  core/      Protocol types, REST + WebSocket client, stores and query hooks
  views/     Shared screens: threads, captains, outcomes, automations, fleet, issues, devices, settings
  ui/        Design system: primitives, tokens, the logo and the starfield
deploy/
  cloudflare/  Cloudflare Containers worker (frozen with the operator-only machines)
  lighthouse/  Single-host production deploy
docs/
  images/      Shared screenshots used by this README, the docs and the site
server/
  cmd/galaxia-server    Control plane (chi, pgx, gorilla/websocket)
  cmd/galaxia-daemon    Edge node: `pair`, `run`, service install, `machine`, `credential`
  cmd/galaxia-gateway   Official model gateway
  internal/
    api/           REST and WebSocket handlers, auth middleware, outcomes and budgets
    automations/   Scheduled runs, one-time runs, wake-ups and outcome checks
    turn/          Turn coordinator, steering, plan mode, captains, crew and side threads
    harness/       Claude Code, Codex and OpenCode runners
    target/        Local, SSH and Docker targets, git and worktrees, skills
    node/          Embedded and remote nodes, the `/ws/nodes` hub
    sandbox/       Cloud sandboxes: provider interface, E2B and a local fake, lifecycle, snapshots
    machines/      Retired cloud machines (frozen, operator-only; Cloudflare provider)
    db/            PostgreSQL migrations and repositories
    …              auth, billing, gateway, connectors, grants, telemetry and more
```

More in the [architecture docs](https://docs-ton618.ai-skills.sh/docs/resources/architecture).

## The `galaxia` CLI

Every thread galaxia starts gets `GALAXIA_API_URL`, `GALAXIA_THREAD_ID` and related variables, so an agent can find out who and where it is and coordinate with its peers.

```bash
galaxia fleet --attention                                   # what needs a person right now
galaxia bots crew <captainId>                               # a captain's crew threads
galaxia threads create --crew --issue TON-12 --worktree \
  --message "Fix the flaky checkout test"               # start a crew thread
galaxia threads steer <threadId> "Skip the UI tests"        # redirect a running turn
galaxia prs create --title "Add rate limit" --stack-on 42   # open a stacked PR
galaxia outcomes list                                       # outcomes: value, change, budget left
galaxia automations create --name "Daily PR sweep" \
  --instructions "Sweep open PRs, nudge stale ones" --every weekday --at 09:00
galaxia wake in 2h --message "Check the deploy"             # wake this thread later
galaxia browser open http://localhost:5178 && galaxia browser snapshot
```

`--ai` gives plain, non-interactive output and `--json` gives structured output. Full reference: [CLI docs](https://docs-ton618.ai-skills.sh/docs/cli) or `galaxia help --tree`.

## Roadmap

galaxia is under active development. Not in `main` yet:

- Webhook and GitHub-event triggers for automations.
- Terminal tabs and port previews on cloud sandboxes.
- More connectors: Slack, Discord, Linear.
- A signed and notarized macOS app, and a Windows build.

## Contributing

Issues and pull requests are welcome. Before you open a PR:

```bash
make test        # go test -race ./... on a throwaway ton618_test_* database, and the Bun tests
make typecheck   # TypeScript across the workspace
```

Go tests read only `TON618_TEST_DATABASE_URL` and never touch your `ton618` database; `make test` creates and drops a throwaway database for them (needs `make db-up`).

Keep each change focused and follow [CLAUDE.md](CLAUDE.md); for example, UI that loads data shows a skeleton the same size as the final content, so nothing shifts. Screenshots live in [docs/images](docs/images/README.md).

## License

MIT. See [LICENSE](LICENSE) and [THIRD_PARTY_NOTICES.md](THIRD_PARTY_NOTICES.md).
