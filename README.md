<h1 align="center">
  <img src="apps/desktop/resources/icon.png" alt="" width="72" valign="middle" /> ton618
</h1>

<p align="center">
  <b>Coordinate coding agents on your own or with a team.</b><br />
  Run Claude Code, Codex and OpenCode on your devices or in Cloud.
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
  <img src="docs/images/captain.webp" alt="A captain's chat: its plan, one message when three pull requests are ready, a scheduled PR sweep and the Needs you button, with the Overview beside it showing the flow, open questions, issues and crew threads" width="960" />
</p>

ton618 is an open-source workspace for coding agents. Start a thread for a single task, or let a captain coordinate a larger effort.

- **[Captains](https://docs-ton618.ai-skills.sh/docs/agent/bots) are personal, persistent AI agents.** Your Captain turns requests into Issues, starts crew threads in separate Git worktrees and brings back pull requests and screenshots. It keeps your files in Drive, remembers preferences in Memory and runs Automations and Outcomes.
- **[Workstreams](https://docs-ton618.ai-skills.sh/docs/agent/workstreams) are issue-backed team captains.** Give a feature, migration or long-running initiative its own room. Work solo or invite teammates to reply, react and follow execution live. Each Workstream has the full capabilities of a personal Captain and runs independently with its own crew, Drive and Memory. You can bind one Lark or Feishu group to the room.

Creating a Workstream also creates a native **[Issue](https://docs-ton618.ai-skills.sh/docs/agent/issues)** labeled `workstream` to track its status. **[Flows](https://docs-ton618.ai-skills.sh/docs/cli/flows)** organize the steps, dependencies and crew. **[Outcomes](https://docs-ton618.ai-skills.sh/docs/agent/outcomes)** measure progress toward a target within a budget you approve. Bring CI time below five minutes once, or keep checking daily for regressions.

## Features

<table>
<tr>
<td width="50%" valign="top">
<img src="docs/images/captains.webp" alt="The Captains page: one card per captain with its latest line, open outcome and crew threads" />
<h3>Captains · personal agents</h3>
Keep one conversation across requests. Your Captain writes when work is done, not for every step. The <strong>Needs you</strong> button collects the questions of its whole crew. <a href="https://docs-ton618.ai-skills.sh/docs/agent/bots">Captains →</a>
</td>
<td width="50%" valign="top">
<img src="docs/images/workstreams-fl20-light.webp" alt="A Workstream room with messages from three people, one of them written in Lark, crew threads and Drive files" />
<h3>Workstreams · issue-backed team captains</h3>
Follow the tracking Issue from the Workstreams list, then open the room for decisions, live crew progress and PRs. <a href="https://docs-ton618.ai-skills.sh/docs/agent/workstreams">Workstreams →</a>
</td>
</tr>
<tr>
<td width="50%" valign="top">
<img src="docs/images/issues.webp" alt="The Issues page grouped into Needs you, In progress and In review" />
<h3>Native Issues</h3>
Track work and sub-issues, link PRs, or import from GitHub. Answering a <strong>Needs you</strong> question can wake the captain or crew thread that asked it. <a href="https://docs-ton618.ai-skills.sh/docs/agent/issues">Issues →</a>
</td>
<td width="50%" valign="top">
<img src="docs/images/flows.webp" alt="A flow in the captain's panel: Checkout hardening for 2.4 with its steps and the crew thread on each" />
<h3>Flows</h3>
See which steps can run in parallel, what each step depends on and which Issue and crew thread cover it. <a href="https://docs-ton618.ai-skills.sh/docs/cli/flows">Flows →</a>
</td>
</tr>
<tr>
<td width="50%" valign="top">
<img src="docs/images/outcomes.webp" alt="The Outcomes board: one card per goal with a chart against the target, the budget and the status" />
<h3>One-time and ongoing Outcomes</h3>
Track progress against a baseline and target, and see how much budget remains. Review proof when a one-time goal is met or keep monitoring an ongoing goal. <a href="https://docs-ton618.ai-skills.sh/docs/agent/outcomes">Outcomes →</a>
</td>
<td width="50%" valign="top">
<img src="docs/images/automations.webp" alt="The Automations page with outcome checks and scheduled automations, and templates below" />
<h3>Automations and wake-ups</h3>
Prompts that run on a schedule (cron in your timezone) or on demand, with run history and skipped runs shown. Agents set their own reminders with <code>ton wake in 2h</code> and end the turn instead of waiting. <a href="https://docs-ton618.ai-skills.sh/docs/agent/automations">Automations →</a>
</td>
</tr>
<tr>
<td width="50%" valign="top">
<img src="docs/images/prs.webp" alt="A stack of three pull requests with checks in the captain's panel" />
<h3>Stacked pull requests</h3>
Crew open PRs from their thread and link them to issues. Dependent work runs in parallel as stacked branches, and ton618 restacks the whole chain when the bottom moves. <a href="https://docs-ton618.ai-skills.sh/docs/agent/pull-requests">Pull requests →</a>
</td>
<td width="50%" valign="top">
<img src="docs/images/thread.webp" alt="A crew thread: the agent's summary, a card with the changed file, and the composer with the model and the worktree branch" />
<h3>Real harnesses, streamed live</h3>
ton618 drives the real <code>claude</code>, <code>codex</code> and <code>opencode</code> CLIs over their native protocols, so their tools, skills, MCP servers and subscriptions keep working. Steer a running turn, rewind any message, review the diff. <a href="https://docs-ton618.ai-skills.sh/docs/agent/threads">Threads →</a>
</td>
</tr>
<tr>
<td width="50%" valign="top">
<img src="docs/images/side-thread.webp" alt="A side thread open in the panel next to a crew thread, with its composer marked Read-only" />
<h3>Side threads</h3>
Ask about a running thread with <code>/side</code> without interrupting it. A side thread starts with the thread's context, has the full composer, and is read-only, enforced on the server. <a href="https://docs-ton618.ai-skills.sh/docs/agent/threads#ask-on-the-side">Side threads →</a>
</td>
<td width="50%" valign="top">
<img src="docs/images/fleet.webp" alt="The Fleet board: threads grouped into Needs you, Working, Waiting and Idle, with captains and background tasks" />
<h3>The fleet at a glance</h3>
Every thread grouped by what it needs: working, waiting, idle, and the ones that need you, with captains and background tasks such as subagents and shells. <a href="https://docs-ton618.ai-skills.sh/docs/agent/fleet">Fleet →</a>
</td>
</tr>
<tr>
<td width="50%" valign="top">
<img src="docs/images/machines.webp" alt="The Devices page with this computer, a shared SSH host and the Cloud row" />
<h3>Your devices, or Cloud</h3>
Add a computer with the desktop app, pair a headless one with <code>ton618-daemon pair</code>, or add an SSH host with its key. Cloud threads run in disposable sandboxes. Each person connects their own GitHub or GitLab account, and agents push as them. <a href="https://docs-ton618.ai-skills.sh/docs/workspace/devices">Devices →</a>
</td>
<td width="50%" valign="top">
<img src="docs/images/drive-fl20-light.webp" alt="The Drive tab of a Workstream beside its chat, with four files" />
<h3>Captain Drive</h3>
Versioned, content-addressed files survive Cloud sandbox reclaim. Owner pastes are saved automatically, and the <code>ton drive</code> CLI handles uploads, history and restore while <code>/workspace/.drive</code> syncs in Cloud. <a href="https://docs-ton618.ai-skills.sh/docs/workspace/drive">Captain Drive →</a>
</td>
</tr>
<tr>
<td width="50%" valign="top">
<img src="docs/images/outcomes-fl20-light.webp" alt="An Outcome approval card in a captain's chat with the goal, three budgets and a custom one, the machine, the models and the proof" />
<h3>Approve an Outcome</h3>
Review the proposed target, budget tiers, runtime, models and proof on one card before the crew starts work. <a href="https://docs-ton618.ai-skills.sh/docs/agent/outcomes">Outcomes →</a>
</td>
<td width="50%" valign="top">
<img src="docs/images/storage-fl20-light.webp" alt="The Admin Overview showing healthy local object storage and storage metrics" />
<h3>Self-host storage</h3>
Attachments, checkpoints and Drive share one provider. Local files are the default. Configure R2, S3 or another compatible endpoint with <code>TON618_STORAGE_*</code>. <a href="https://docs-ton618.ai-skills.sh/docs/workspace/storage">Storage →</a>
</td>
</tr>
<tr>
<td width="50%" valign="top">
<h3>Git projects</h3>
Add a Git URL from GitHub, GitLab or a self-hosted Git host before choosing a device. You can also select an existing Git repository folder on a device. <a href="https://docs-ton618.ai-skills.sh/docs/workspace/projects">Projects →</a>
</td>
<td width="50%" valign="top">
<h3>Workspace settings</h3>
In Settings, use the arrow beside the workspace name to choose Personal or a team. Each workspace has its own integrations, models, harnesses, members and billing. Account preferences follow you across workspaces. <a href="https://docs-ton618.ai-skills.sh/docs/account/teams#workspace-settings">Settings →</a>
</td>
</tr>
<tr>
<td width="50%" valign="top">
<h3>Shell and Desktop</h3>
Open <strong>Shell</strong> on supported devices and Cloud sandboxes. Cloud providers with <strong>Desktop</strong> support also offer an interactive XFCE desktop with Chrome. <a href="https://docs-ton618.ai-skills.sh/docs/workspace/machines#ubuntu-cloud-template-and-tabs">Runtime tools →</a>
</td>
<td width="50%" valign="top">
<h3>Sandbox Preview</h3>
Ask an agent to run <code>ton preview expose</code> for a live Cloud port or an HTML snapshot. Open the preview from the thread. <a href="https://docs-ton618.ai-skills.sh/docs/workspace/machines#sandbox-preview">Previews →</a>
</td>
</tr>
</table>

You can also reach agents through Lark (Feishu) and GitHub `@ton618` mentions, review plans and approvals, or let agents drive the desktop browser with `ton browser`. See the [docs](https://docs-ton618.ai-skills.sh).

## Quick start

### Use it

1. **Sign in** at [ton618.ai-skills.sh](https://ton618.ai-skills.sh), or run your own server (below).
2. **Add a project** from a Git URL and choose Cloud when you run a thread. To use a local Git checkout or CLI, add your computer first. Download the desktop app for macOS or Linux from the [latest release](https://github.com/SnowingFox/ton618/releases/latest), sign in, and choose **Add this Mac**. For a computer without a desktop, install the daemon and pair it with the command from `ton devices setup-key`:

   ```bash
   curl -fsSL https://ton618.ai-skills.sh/install.sh | sh
   ton618-daemon pair --server https://ton618.ai-skills.sh --key ton_dk_…
   ```

3. **Choose your workspace in Settings** and connect a model. Use the Official gateway or an API key in Cloud. On a device you can also use a signed-in CLI or subscription.
4. **Start a thread**, ask your Captain to coordinate the work, or create a Workstream and invite collaborators.

The desktop app isn't notarized yet: the first time, right-click **TON 618** in Applications and choose **Open**. The Linux builds (`.AppImage`, `.deb`) are less tested than macOS. There is no Windows build; use the web app.

### The `ton` CLI

```bash
npm install -g @ton618io/cli    # Node 20.19+; or `make link-cli` from a checkout
ton login --server https://ton618.ai-skills.sh
ton status
```

On the same computer as a local server, `ton` reads `~/.ton618/local-secret` to sign in. Every thread ton618 starts already has `ton` on its `PATH`. To use commands from the current checkout between npm releases, run `make link-cli`.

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

For [generic OIDC or OAuth2 SSO](https://docs-ton618.ai-skills.sh/docs/get-started/self-host#generic-sso), set the server’s `TON618_SSO_*` environment variables. The provider can sync avatars at sign-in. Set `TON618_SSO_ALLOWLIST` to limit SSO sign-in to verified addresses or email domains.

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

<a id="one-domain-for-the-site-the-app-and-the-api"></a>

<details>
<summary>One domain for the site, the app and the API</summary>

In production one domain serves everything: `apps/site` hosts the landing pages and mounts the app, and the Go server answers `/api`, `/ws` and `/gateway`. One origin means one session cookie and one sign-in. The docs keep their own domain.

| Path | Served by |
|---|---|
| `/`, `/features` | `apps/site` landing pages |
| `/new`, `/threads/*`, `/captains/*`, `/workstreams`, `/workstreams/:threadId`, `/fleet`, `/issues`, `/devices`, `/settings/*`, `/signin` … | the app (`packages/views`), mounted client-side by `apps/site` |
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
    S["ton618-server (Go)<br/>REST · WebSocket · turns · captains · workstreams<br/>issues · flows · outcomes · automations<br/>devices · gateway · auth · billing"]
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

One Go server stores threads, turns, captains, Workstreams, issues, flows, outcomes, automations, devices, credentials and billing in PostgreSQL. The server coordinates turns and schedules Automations, wake-ups and Outcome checks. Drive files use the configured storage provider. Paired devices and Cloud sandboxes join through `ton618-daemon` over `/ws/nodes`. The server connects to SSH hosts directly with the key you add.

Model provider keys stay on the server. Cloud agents call the model gateway with a turn token. For GitHub, the server checks grants and can supply `git` and `gh` with credentials at runtime. Git uses the GitHub account of the person the turn works for, through a short-lived token for the project's repository only. GitLab and other Git hosts use a token that person saved and allowed for Cloud. See [credential handling](https://docs-ton618.ai-skills.sh/docs/account/security#credential-broker-and-grants) and the [Cloud contract](docs/cloud/CONTRACT.md).

```text
apps/
  site/      ton618.ai-skills.sh: landing pages + the app on one domain (Next.js)
  docs/      docs-ton618.ai-skills.sh (Fumadocs)
  web/       Vite host for the same app (dev loop; ton618-server can serve its build)
  desktop/   Electron app (built-in browser host, auto-update)
  cli/       `ton`: command-line client for people and agents
packages/
  core/      Protocol types, REST + WebSocket client, stores and query hooks
  views/     Shared screens: threads, captains, workstreams, outcomes, automations, fleet, issues, devices, settings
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

Use the same CLI to share files, create a Workstream and propose an Outcome.

```bash
ton drive put ./report.webp reports/report.webp
ton drive link reports/report.webp --markdown
ton workstreams create --name "Release room" --goal "Ship the migration safely" --member teammate@example.test
ton workstreams create --name "Triage room"                 # goal is optional
ton workstreams bind-lark ws_123 oc_456
ton issues ask TON-12 --question "Which host should production use?" \
  --option "app.example.com" --option "auth.example.com"
ton outcomes propose --metric "PR required-CI p90" --unit min --direction lower \
  --baseline 7.9 --target 5 --kind ongoing --cadence daily \
  --budget-tiers "20:Pilot,60:Full:suggested,150:Extended" \
  --machine cloud:medium --proof "p90 over 14 days, n>=30"
# Then approve the goal and its budget on the card, in the web or the desktop app.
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
