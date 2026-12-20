<h1 align="center">
  <img src="apps/desktop/resources/icon.png" alt="" width="72" valign="middle" /> ton618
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
  <a href="https://www.npmjs.com/package/@ton618io/cli"><img src="https://img.shields.io/npm/v/@ton618io/cli?style=flat&color=111&label=ton%20cli" alt="ton CLI on npm" /></a>
  <img src="https://img.shields.io/badge/Go-1.25-00ADD8?style=flat&logo=go&logoColor=white" alt="Go 1.25" />
  <img src="https://img.shields.io/badge/PostgreSQL-17-4169E1?style=flat&logo=postgresql&logoColor=white" alt="PostgreSQL 17" />
</p>

<p align="center">
  <img src="docs/images/captain.webp" alt="A captain thread: wake rows for crew updates, a scheduled automation and an outcome check above its replies, with its panel showing crew threads, issues and pull requests" width="960" />
</p>

ton618 runs the agent CLIs you already use, Claude Code, Codex and OpenCode, as a fleet, and streams every turn into one workspace. Long-lived **captains** own the work: they file it as **issues**, start a **crew** thread per piece, and ship it as **stacked pull requests**. A captain can own a measurable **outcome** with one approval card, run on a schedule with **automations**, and wake itself up later. **Workstreams** add a shared room for several people, while **Captain Drive** keeps their reports and screenshots available after Cloud sandboxes reclaim. You review only what needs you: plans, approvals, questions and budgets.

Threads run where your code is: on your own devices (the desktop app, a computer paired from the CLI, or an SSH host added with its key) or in Cloud: disposable sandboxes on an E2B-compatible endpoint. Everything in the UI is also in the `ton` CLI, so agents can coordinate each other.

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
Give a captain a number to move, such as CI time, flaky tests or open bugs. It researches a baseline, then proposes the target, three budget tiers, machine, models and proof on one card. Work starts only after you approve. <a href="https://docs-ton618.ai-skills.sh/docs/agent/outcomes">Outcomes →</a>
</td>
</tr>
<tr>
<td width="50%" valign="top">
<img src="docs/images/automations.webp" alt="The Automations page with scheduled automations grouped into Active and Off" />
<h3>Automations and wake-ups</h3>
Prompts that run on a schedule (cron in your timezone) or on demand, with run history and skipped runs shown. Agents set their own reminders with <code>ton wake in 2h</code> and end the turn instead of waiting. <a href="https://docs-ton618.ai-skills.sh/docs/agent/automations">Automations →</a>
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
A built-in tracker that captains and crew file into: sub-issues, priorities, labels, comments, and structured <code>Needs you</code> asks with option cards. Answers wake the assigned thread safely. Import from GitHub when you want to. <a href="https://docs-ton618.ai-skills.sh/docs/agent/issues">Issues →</a>
</td>
<td width="50%" valign="top">
<img src="docs/images/prs.webp" alt="A stack of three pull requests with checks in the captain's panel" />
<h3>Stacked pull requests</h3>
Crew open PRs from their thread and link them to issues. Dependent work runs in parallel as stacked branches, and ton618 restacks the whole chain when the bottom moves. <a href="https://docs-ton618.ai-skills.sh/docs/agent/pull-requests">Pull requests →</a>
</td>
</tr>
<tr>
<td width="50%" valign="top">
<img src="docs/images/thread.webp" alt="A crew thread: tool calls, a file changes card, the agent's summary, and the composer with model and worktree branch" />
<h3>Real harnesses, streamed live</h3>
ton618 drives the real <code>claude</code>, <code>codex</code> and <code>opencode</code> CLIs over their native protocols, so their tools, skills, MCP servers and subscriptions keep working. Steer a running turn, rewind any message, review the diff. <a href="https://docs-ton618.ai-skills.sh/docs/agent/threads">Threads →</a>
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
Add a computer with the desktop app, pair a headless one with <code>ton618-daemon pair</code>, or add an SSH host with its key. Cloud threads run in disposable sandboxes that never hold your model keys or GitHub tokens. <a href="https://docs-ton618.ai-skills.sh/docs/workspace/devices">Devices →</a>
</td>
<td width="50%" valign="top">
<img src="docs/images/fleet.webp" alt="The Fleet board: threads grouped into Needs you, Working, Waiting and Idle, with captains and background tasks" />
<h3>The fleet at a glance</h3>
Every thread grouped by what it needs: working, waiting, idle, and the ones that need you, with captains and background tasks such as subagents and shells. <a href="https://docs-ton618.ai-skills.sh/docs/agent/fleet">Fleet →</a>
</td>
</tr>
</table>

<table>
<tr>
<td width="50%" valign="top">
<h3>Workstreams for teams</h3>
Invite a team to one captain-led room from the Capy-style New Workstream dialog. Add a project, choose Cloud or a device, leave the goal optional, and keep avatars, reactions and crew progress in one room. A workspace Lark bot can serve one bound group per Workstream for @mentions. <a href="https://docs-ton618.ai-skills.sh/docs/agent/workstreams">Workstreams →</a>
</td>
<td width="50%" valign="top">
<h3>Captain Drive</h3>
Store screenshots, reports and plans in a versioned, content-addressed Drive shared by the owner, captain and crew. Owner pastes are saved automatically, show a <strong>Saved to Drive</strong> chip, and Cloud sandboxes sync <code>/workspace/.drive</code> so artifacts survive reclaim. <a href="https://docs-ton618.ai-skills.sh/docs/workspace/drive">Captain Drive →</a>
</td>
</tr>
<tr>
<td width="50%" valign="top">
<h3>Cloud Shell and Desktop</h3>
Cloud sandboxes use an Ubuntu 24.04 template with Chrome and a full toolchain. Open an authenticated PTY in **Shell** or a live XFCE desktop in **Desktop** when the provider advertises those capabilities. <a href="https://docs-ton618.ai-skills.sh/docs/workspace/machines#ubuntu-cloud-template-and-tabs">Cloud tools →</a>
</td>
<td width="50%" valign="top">
<h3>Unified storage</h3>
Attachments, checkpoints and Drive use one provider interface. Local files are the default, with Cloudflare R2, AWS S3 and other S3-compatible endpoints available through <code>TON618_STORAGE_*</code>. <a href="https://docs-ton618.ai-skills.sh/docs/workspace/storage">Storage →</a>
</td>
</tr>
</table>

<table>
<tr>
<td width="50%" valign="top">
<img src="docs/images/workstreams-fl20-light.webp" alt="A Workstream room with a seven-person team, Lark-origin messages, crew progress and shared Drive files" />
<h3>Workstreams for teams</h3>
One captain-led room gives a team shared chat, header avatars, reactions, crew progress and Drive context. A workspace Lark bot serves one bound group per Workstream, and its messages stay marked <strong>from Lark</strong>. <a href="https://docs-ton618.ai-skills.sh/docs/agent/workstreams">Workstreams →</a>
</td>
<td width="50%" valign="top">
<img src="docs/images/drive-fl20-light.webp" alt="The Workstream Drive tab with shared plans, a file list and quota" />
<h3>Captain Drive</h3>
Versioned, content-addressed files survive Cloud sandbox reclaim. Owner pastes are saved automatically, and the <code>ton drive</code> CLI handles uploads, history and restore while <code>/workspace/.drive</code> syncs in Cloud. <a href="https://docs-ton618.ai-skills.sh/docs/workspace/drive">Captain Drive →</a>
</td>
</tr>
<tr>
<td width="50%" valign="top">
<img src="docs/images/outcomes-fl20-light.webp" alt="One proposed outcome approval card with budget tiers, a Cloud machine, models and proof" />
<h3>One-card outcomes</h3>
The captain proposes the goal, tiers, machine, models and proof in one card. A person chooses the budget and approves before work starts. <a href="https://docs-ton618.ai-skills.sh/docs/agent/outcomes">Outcomes →</a>
</td>
<td width="50%" valign="top">
<img src="docs/images/storage-fl20-light.webp" alt="The Admin Overview showing healthy local object storage and storage metrics" />
<h3>Self-host storage</h3>
Attachments, checkpoints and Drive share one provider. Local files are the default. Configure R2, S3 or another compatible endpoint with <code>TON618_STORAGE_*</code>. <a href="https://docs-ton618.ai-skills.sh/docs/workspace/storage">Storage →</a>
</td>
</tr>
</table>

Also: Lark (Feishu) and GitHub `@ton618` mentions, a desktop browser agents can drive with `ton browser`, plan mode, approvals, and your own subscriptions or API keys in one model catalog. See the [docs](https://docs-ton618.ai-skills.sh).

## Quick start

### Use it

1. **Sign in** at [ton618.ai-skills.sh](https://ton618.ai-skills.sh), or run your own server (below).
2. **Add your computer.** Download the desktop app for macOS or Linux from the [latest release](https://github.com/SnowingFox/ton618/releases/latest), sign in, and choose **Add this Mac**. For a computer without a desktop, install the daemon and pair it with the command from `ton devices setup-key`:

   ```bash
   curl -fsSL https://ton618.ai-skills.sh/install.sh | sh
   ton618-daemon pair --server https://ton618.ai-skills.sh --key ton_dk_…
   ```

3. **Connect a model** in **Settings → Models**: sign in to Claude or Codex, add your own API keys, or use a CLI that is already signed in on that computer.
4. **Start a thread**, or create a captain and tell it what it's for.

The desktop app isn't notarized yet: the first time, right-click **TON 618** in Applications and choose **Open**. The Linux builds (`.AppImage`, `.deb`) are less tested than macOS. There is no Windows build; use the web app.

### The `ton` CLI

```bash
npm install -g @ton618io/cli    # Node 20.19+; or `make link-cli` from a checkout
ton login --server https://ton618.ai-skills.sh
ton status
```

On the same computer as a local server, `ton` needs no login: it reads `~/.ton618/local-secret`. Every thread ton618 starts already has `ton` on its `PATH`. The npm package follows releases; `ton outcomes`, `ton automations` and `ton wake` arrive with the next one, so build from a checkout (`make link-cli`) to use them today.

### Run your own server

With Docker:

```bash
git clone https://github.com/SnowingFox/ton618.git && cd ton618
docker compose up --build -d
# Sign the browser in once with a link built from the local secret:
open "http://127.0.0.1:8618/?ls=$(docker compose exec -T ton618 cat /var/lib/ton618/local-secret)"
```

Agents in the container can't reach your computer's repositories and CLIs. Add your computer from **Devices → Add a device**, or pair it from a checkout with `cd server && go run ./cmd/ton618-daemon pair --server http://127.0.0.1:8618` and approve the printed code.

From source (Bun, Go 1.25, Docker for PostgreSQL):

```bash
make install        # bun install + go mod tidy
make db-up          # PostgreSQL 17 on :5438
make server         # ton618-server on :8618, with the embedded local node
make dev-web        # web app on :5178
make dev-desktop    # or the Electron app (with the built-in browser)
make link-cli       # build `ton` and link it to ~/.local/bin/ton
```

`make help` lists every target. `make dev-auth` runs the server with multi-user sign-in ([auth setup](docs/auth-and-product-setup.md)). The [self-hosting guide](https://docs-ton618.ai-skills.sh/docs/get-started/self-host) covers production.

### Self-host storage

Attachments, checkpoints and Captain Drive use one content-addressed storage provider. Local files are the default. To use an S3-compatible endpoint, configure the server with `TON618_STORAGE_*` variables in a `0600` environment file:

```bash
TON618_STORAGE_DRIVER=s3
TON618_STORAGE_S3_ENDPOINT=https://s3.example.test
TON618_STORAGE_S3_REGION=auto
TON618_STORAGE_S3_BUCKET=ton618-blobs
TON618_STORAGE_S3_PREFIX=prod/
TON618_STORAGE_S3_ACCESS_KEY_ID=...
TON618_STORAGE_S3_SECRET_ACCESS_KEY=...
```

Cloudflare R2 uses the same S3 fields, with `TON618_R2_ACCOUNT_ID` available to derive its endpoint. The older `TON618_BLOB_*`, `TON618_S3_*` and `TON618_R2_*` names remain compatibility fallbacks. Check or migrate the provider with `ton618-server storage health` and `ton618-server storage migrate`. See the [Storage providers guide](https://docs-ton618.ai-skills.sh/docs/workspace/storage) for all options and caching guidance.

<details>
<summary>One domain for the site, the app and the API</summary>

In production one domain serves everything: `apps/site` hosts the landing pages and mounts the app, and the Go server answers `/api`, `/ws` and `/gateway`. One origin means one session cookie and one sign-in. The docs keep their own domain.

| Path | Served by |
|---|---|
| `/`, `/features` | `apps/site` landing pages |
| `/new`, `/threads/*`, `/captains/*`, `/fleet`, `/issues`, `/devices`, `/settings/*`, `/signin` … | the app (`packages/views`), mounted client-side by `apps/site` |
| `/api/*`, `/ws/*`, `/gateway/*` | `ton618-server` |
| `/docs/*` | 308 redirect to the docs site (`apps/docs`) |

Run it locally the same way:

```bash
make server                       # ton618-server on :8618
cd apps/docs && bun run dev       # docs on :5191
cd apps/site && bun run dev       # site + app on :5190; proxies /api, /ws, /gateway to :8618
```

[apps/site/ROUTING.md](apps/site/ROUTING.md) has the full route table, a `cloudflared` example and the environment variables.

</details>

<details>
<summary>The local owner and the local secret</summary>

In the default `local` auth mode, the person at this computer is the owner. Other local processes (containers, the desktop app's helpers, anything on the LAN through the dev proxy) can reach loopback, so loopback alone isn't trusted. The server writes a random secret to `~/.ton618/local-secret` (`0600`; override with `TON618_LOCAL_SECRET_FILE`), and only callers that present it are the owner:

- the `ton` CLI, the desktop app (and its daemon) and the Vite dev proxy read the file and send `Authorization: Bearer ton_ls_…` on their own;
- a browser on the single-port server signs in once with a login link built from that file (`http://127.0.0.1:8618/?ls=<secret>`), which sets an `HttpOnly`, `SameSite=Strict` cookie. The startup log shows the command; it never prints the secret.

`TON618_LOCAL_TRUST=loopback` trusts any loopback caller with a local `Host` again; use it only on a computer where nothing else can reach loopback.

</details>

## How it works

```mermaid
flowchart LR
  subgraph Clients
    W[Web app]
    D["Desktop app<br/>(built-in browser)"]
    C["ton CLI<br/>(people and agents)"]
  end

  subgraph CP[Control plane]
    S["ton618-server (Go)<br/>REST · WebSocket · turns · captains<br/>issues · flows · outcomes · automations<br/>devices · gateway · auth · billing"]
    P[(PostgreSQL)]
  end

  subgraph Nodes[Where agents run]
    E["Embedded local node<br/>(the server's computer)"]
    R["ton618-daemon<br/>(desktop, paired computer,<br/>cloud sandbox)"]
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

One Go server holds all durable state in PostgreSQL: threads, turns, captains, issues, flows, outcomes, automations, devices, credentials and billing. It runs the turn coordinator and a scheduler for automations, wake-ups and outcome checks. Every other computer, including each cloud sandbox, joins through `ton618-daemon` over `/ws/nodes`; SSH hosts are reached directly with the key you add. Cloud sandboxes get model calls through the server's gateway and short-lived, repository-scoped git credentials, so they never hold provider keys or GitHub tokens ([docs/cloud/CONTRACT.md](docs/cloud/CONTRACT.md)).

```text
apps/
  site/      ton618.ai-skills.sh: landing pages + the app on one domain (Next.js)
  docs/      docs-ton618.ai-skills.sh (Fumadocs)
  web/       Vite host for the same app (dev loop; ton618-server can serve its build)
  desktop/   Electron app (built-in browser host, auto-update)
  cli/       `ton`: command-line client for people and agents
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
  cmd/ton618-server    Control plane (chi, pgx, gorilla/websocket)
  cmd/ton618-daemon    Edge node: `pair`, `run`, service install, `machine`, `credential`
  cmd/ton618-gateway   Official model gateway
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

## The `ton` CLI

Every thread ton618 starts gets `TON618_API_URL`, `TON618_THREAD_ID` and related variables, so an agent can find out who and where it is and coordinate with its peers.

```bash
ton fleet --attention                                   # what needs a person right now
ton bots crew <captainId>                               # a captain's crew threads
ton threads create --crew --issue TON-12 --worktree \
  --message "Fix the flaky checkout test"               # start a crew thread
ton threads steer <threadId> "Skip the UI tests"        # redirect a running turn
ton prs create --title "Add rate limit" --stack-on 42   # open a stacked PR
ton outcomes list                                       # outcomes: value, change, budget left
ton automations create --name "Daily PR sweep" \
  --instructions "Sweep open PRs, nudge stale ones" --every weekday --at 09:00
ton wake in 2h --message "Check the deploy"             # wake this thread later
ton browser open http://localhost:5178 && ton browser snapshot
```

`--ai` gives plain, non-interactive output and `--json` gives structured output. Full reference: [CLI docs](https://docs-ton618.ai-skills.sh/docs/cli) or `ton help --tree`.

FL-20 commands include shared context and team rooms:

```bash
ton drive put ./report.webp reports/report.webp
ton drive link reports/report.webp --markdown
ton workstreams create --name "Release room" --goal "Ship the migration safely" --member teammate@example.test
ton workstreams create --name "Triage room"                 # goal is optional
ton workstreams bind-lark ws_123 oc_456
ton issues ask TON-12 --question "Which host should production use?" \
  --option "app.example.com" --option "auth.example.com"
ton outcomes propose --metric "PR required-CI p90" --unit min --direction lower \
  --baseline 7.9 --target 5 --budget-tiers "20:Pilot,60:Full:suggested,150:Extended" \
  --machine cloud:medium --proof "p90 over 14 days, n>=30"
ton outcomes approve OC-1 --tier 2
```

See [Captain Drive](https://docs-ton618.ai-skills.sh/docs/workspace/drive), [Workstreams](https://docs-ton618.ai-skills.sh/docs/agent/workstreams) and [Outcomes](https://docs-ton618.ai-skills.sh/docs/agent/outcomes) for the UI and lifecycle.

## Roadmap

ton618 is under active development. Not in `main` yet:

- Webhook and GitHub-event triggers for automations.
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
