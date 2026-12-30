<h1 align="center">
  <img src="apps/desktop/resources/icon.png" alt="" width="72" valign="middle" /> ton618
</h1>

<p align="center">
  <b>Coordinate coding agents on your own or with a team.</b><br />
  Run Claude Code, Codex and OpenCode on your computers or in Cloud sandboxes.
</p>

<p align="center">
  <a href="https://ton618.ai-skills.sh">Website</a> ·
  <a href="https://ton618.ai-skills.sh/features">Features</a> ·
  <a href="https://docs-ton618.ai-skills.sh">Docs</a> ·
  <a href="#quick-start">Quick start</a>
</p>

<p align="center">
  <a href="./LICENSE"><img src="https://img.shields.io/badge/license-MIT-111?style=flat" alt="License: MIT" /></a>
  <a href="https://github.com/universeio/ton618/releases/latest"><img src="https://img.shields.io/github/v/release/universeio/ton618?style=flat&color=111" alt="Latest release" /></a>
  <a href="https://www.npmjs.com/package/@ton618io/cli"><img src="https://img.shields.io/npm/v/@ton618io/cli?style=flat&color=111&label=ton%20cli" alt="ton CLI on npm" /></a>
  <img src="https://img.shields.io/badge/Go-1.25-00ADD8?style=flat&logo=go&logoColor=white" alt="Go 1.25" />
  <img src="https://img.shields.io/badge/PostgreSQL-17-4169E1?style=flat&logo=postgresql&logoColor=white" alt="PostgreSQL 17" />
</p>

<p align="center">
  <img src="docs/images/captain.webp" alt="A captain's chat: its plan, one message when three pull requests are ready, a scheduled PR sweep and the Needs you button, with the Overview beside it showing the flow, open questions, issues and crew threads" width="960" />
</p>

ton618 is an open-source workspace for coding agents. You give an agent a task in a **thread**, or you give a larger goal to a **captain**, an agent that splits the work, starts other agents and reports back to you. Use it in the browser or the desktop app, hosted by us or on your own server.

It doesn't replace your agents. It runs the real `claude`, `codex` and `opencode` programs, so their tools, skills and settings keep working.

## What you can do

- **Run one agent on one task.** Ask for a plan first, send messages while it works, review the diff, open a pull request.
- **Hand over a goal.** A captain files issues, starts crew threads in separate Git worktrees and asks you when a decision is yours.
- **Work as a team.** A workstream is a captain with a room that several people chat in.
- **Choose where agents run.** Your own computer, an SSH host, or a Cloud sandbox that needs nothing installed.
- **Let work repeat.** Automations run on a schedule. Outcomes measure a number against a target, within a budget you approve.

<table>
<tr>
<td width="50%" valign="top">
<img src="docs/images/thread.webp" alt="A crew thread: the agent's summary, a card with the changed file, and the composer with the model and the worktree branch" />
<h3>Threads</h3>
A thread is a conversation with one agent. <code>/plan</code> shows a plan before a file changes, <code>/side</code> asks a question without interrupting, and you can rewind to an earlier message. <a href="https://docs-ton618.ai-skills.sh/docs/agent/threads">Threads →</a>
</td>
<td width="50%" valign="top">
<img src="docs/images/captains.webp" alt="The Captains page: five captains with their computer, model and number of crew threads" />
<h3>Captains and crew</h3>
A captain keeps one conversation, its own memory and a file store across requests. The <strong>Needs you</strong> button collects the open questions of its whole crew. <a href="https://docs-ton618.ai-skills.sh/docs/agent/bots">Captains →</a>
</td>
</tr>
<tr>
<td width="50%" valign="top">
<img src="docs/images/workstreams-fl20-light.webp" alt="A Workstream room with messages from three people, one of them written in Lark, crew threads and Drive files" />
<h3>Workstreams</h3>
Give a feature or a migration its own room. Invite teammates, follow the work live, and connect one Lark or Feishu group. An issue tracks the status. <a href="https://docs-ton618.ai-skills.sh/docs/agent/workstreams">Workstreams →</a>
</td>
<td width="50%" valign="top">
<img src="docs/images/issues.webp" alt="The Issues page grouped into Needs you, In progress and In review" />
<h3>Issues</h3>
A tracker that people and agents both update, with sub-issues, linked pull requests and import from GitHub. When you answer a question, the agent that asked goes on. <a href="https://docs-ton618.ai-skills.sh/docs/agent/issues">Issues →</a>
</td>
</tr>
<tr>
<td width="50%" valign="top">
<img src="docs/images/flows.webp" alt="A flow in the captain's panel: Checkout hardening for 2.4 with its steps and the crew thread on each" />
<h3>Flows</h3>
The captain's plan as steps: what waits for what, what runs in parallel, and which crew thread works on each step. <a href="https://docs-ton618.ai-skills.sh/docs/cli/flows">Flows →</a>
</td>
<td width="50%" valign="top">
<img src="docs/images/prs.webp" alt="A stack of three pull requests with checks in the captain's panel" />
<h3>Pull requests</h3>
Agents open pull requests with your GitHub account and link them to issues. Dependent work can be stacked, and <code>ton prs restack</code> rebases the whole stack. <a href="https://docs-ton618.ai-skills.sh/docs/agent/pull-requests">Pull requests →</a>
</td>
</tr>
<tr>
<td width="50%" valign="top">
<img src="docs/images/outcomes.webp" alt="The Outcomes board: one card per goal with a chart against the target, the budget and the status" />
<h3>Outcomes</h3>
Set a goal you can measure, such as CI under five minutes. You approve the target and the budget once. Then the captain works towards it and records each reading. <a href="https://docs-ton618.ai-skills.sh/docs/agent/outcomes">Outcomes →</a>
</td>
<td width="50%" valign="top">
<img src="docs/images/automations.webp" alt="The Automations page with outcome checks and scheduled automations, and templates below" />
<h3>Automations</h3>
Prompts that run on a schedule or when you press Run now, with a history of every run. Agents can also set a reminder for themselves with <code>ton wake</code>. <a href="https://docs-ton618.ai-skills.sh/docs/agent/automations">Automations →</a>
</td>
</tr>
<tr>
<td width="50%" valign="top">
<img src="docs/images/machines.webp" alt="The Devices page with this computer, a shared SSH host and the Cloud row" />
<h3>Devices and Cloud</h3>
Add your computer with the desktop app or one command, or an SSH host with its key. A Cloud thread gets its own sandbox, which pauses when idle and wakes with the next message. <a href="https://docs-ton618.ai-skills.sh/docs/workspace/devices">Devices →</a>
</td>
<td width="50%" valign="top">
<img src="docs/images/drive-fl20-light.webp" alt="The Drive tab of a Workstream beside its chat, with four files" />
<h3>Drive</h3>
Briefs, screenshots and reports that a captain shares with its crew. Files have versions and stay when a sandbox is gone. <a href="https://docs-ton618.ai-skills.sh/docs/workspace/drive">Drive →</a>
</td>
</tr>
</table>

Also there:

- **Lark and Feishu.** Under [**Captains → Connectors**](docs/images/captains-connectors.webp) you add a bot by scanning a QR code. It gets an agent of its own that answers direct messages and @mentions. [Lark →](https://docs-ton618.ai-skills.sh/docs/integrations/lark)
- **Models.** Use the subscription you are signed in to on your own computer, your own API keys, endpoints shared by the workspace, or the Official models. On the hosted service everyone gets a small amount of Official models free each month. [Models →](https://docs-ton618.ai-skills.sh/docs/get-started/models)
- **The right panel.** Files, changes, Drive, a terminal and other threads open as [tabs beside the chat](docs/images/panel-files.webp). [The right panel →](https://docs-ton618.ai-skills.sh/docs/agent/panel)
- **A project's own setup.** `.ton618/setup.json` in the repository says how a Cloud sandbox gets ready. A [snapshot](https://docs-ton618.ai-skills.sh/docs/workspace/snapshots) of the project keeps the result, so new sandboxes don't start from scratch. [Environments →](https://docs-ton618.ai-skills.sh/docs/workspace/environments)
- **Plans and limits.** A [plan](docs/images/billing.webp) belongs to a workspace. When credits are used up, work waits and nothing is lost, and owners can set monthly limits. Paid plans can't be bought on the hosted service yet. [Plans and billing →](https://docs-ton618.ai-skills.sh/docs/account/billing)
- **Fleet.** One page with every thread, grouped into working, waiting and idle. [Fleet →](https://docs-ton618.ai-skills.sh/docs/agent/fleet)
- **Shell, desktop and previews.** Open a terminal on a device or in a sandbox, or a preview of an app that runs in one. Some Cloud services also offer a remote desktop. [Runtime tools →](https://docs-ton618.ai-skills.sh/docs/workspace/machines#ubuntu-cloud-template-and-tabs)

Threads are kept for good. On your own server you can have unused ones [deleted after some days](https://docs-ton618.ai-skills.sh/docs/agent/threads#threads-nobody-uses).

## Quick start

### Use the hosted service

1. Sign in at [ton618.ai-skills.sh](https://ton618.ai-skills.sh).
2. Create a project from a GitHub repository.
3. Start a thread. In **Cloud** it runs with an Official model or your own API key, and you install nothing.

To use your own checkout, or a Claude or ChatGPT subscription, add your computer:

- **macOS and Linux:** download the desktop app from the [latest release](https://github.com/universeio/ton618/releases/latest), sign in, and choose **Add this Mac** (on Linux, **Add this computer**). The app isn't notarized yet, so the first time on a Mac, right-click **TON 618** in Applications and choose **Open**. There is no Windows build; use the web app.
- **A computer without a desktop:** choose **Devices → Add a device → Command line** and run the command it shows. It installs `ton618-daemon`, pairs the computer and keeps it connected in the background:

  ```bash
  curl -fsSL https://ton618.ai-skills.sh/install.sh | sh -s -- \
    --server https://ton618.ai-skills.sh --key ton_dk_…
  ```

A project can also be a folder on one computer, without a Git host. One computer can be paired with several ton618 servers.

### Run your own server

With Docker:

```bash
git clone https://github.com/universeio/ton618.git && cd ton618
docker compose up --build -d
# Sign the browser in once, with a link built from the server's local secret:
open "http://127.0.0.1:8618/?ls=$(docker compose exec -T ton618 cat /var/lib/ton618/local-secret)"
```

The container has no agent programs and can't see your folders, so add your computer next: **Devices → Add a device**.

From source, with Bun, Go 1.25 and Docker for PostgreSQL:

```bash
make install        # bun install + go mod tidy
make db-up          # PostgreSQL 17 on :5438
make server         # ton618-server on :8618; agents run on this computer
make dev-web        # the web app on :5178
make dev-desktop    # or the desktop app
```

`make help` lists every target. By default the server has one owner and no sign-in. What to read next:

| Topic | Where |
|---|---|
| Requirements, every setting, production | [Self-hosting guide](https://docs-ton618.ai-skills.sh/docs/get-started/self-host) |
| Sign-in for a team: email, GitHub, Google, SSO | [Sign-in and auth](https://docs-ton618.ai-skills.sh/docs/get-started/self-host#sign-in--auth), [local setup](docs/auth-and-product-setup.md) |
| Files on S3, R2 or another compatible service | [Storage](https://docs-ton618.ai-skills.sh/docs/workspace/storage) |
| Git host: GitHub, or none (`TON618_CODE_PROVIDER`) | [Self-hosting guide](https://docs-ton618.ai-skills.sh/docs/get-started/self-host#core) |
| Who counts as the owner on your computer | [Local owner and the local secret](https://docs-ton618.ai-skills.sh/docs/account/security#local-owner-and-the-local-secret) |

### Cloud sandboxes on your own infrastructure

A self-hosted server starts Cloud sandboxes on an E2B-compatible service, or on anything that answers a small [HTTP protocol](docs/cloud/PROVIDER-PROTOCOL.md): create, pause, resume, delete, run a command. [`sandbox/docker-provider`](sandbox/docker-provider/README.md) implements it for one Docker host, and [`sandbox/bare-metal`](sandbox/bare-metal/README.md) runs microVMs with E2B's open-source runtime. You add the service at `/admin/cloud`, as the server operator. If it can start other images, each project can bring its own base image.

<a id="one-domain-for-the-site-the-app-and-the-api"></a>

<details>
<summary>One domain for the site, the app and the API</summary>

In production one domain serves everything, so there is one session cookie and one sign-in. The docs have their own domain.

| Path | Served by |
|---|---|
| `/`, `/features/*`, `/privacy`, `/terms` | `apps/site`: the public pages |
| `/api/*`, `/ws/*`, `/gateway/*`, `/sandbox-preview/*` | `ton618-server` |
| `/docs/*` | a redirect to the docs site (`apps/docs`) |
| everything else, such as `/new`, `/threads/*`, `/captains/*` | the app (`packages/views`), mounted by `apps/site` |

[apps/site/ROUTING.md](apps/site/ROUTING.md) has the full table, a `cloudflared` example, the environment variables and how to run it locally.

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
    S["ton618-server (Go)"]
    P[(PostgreSQL)]
  end

  subgraph Nodes[Where agents run]
    E["The server's computer"]
    R["ton618-daemon<br/>(paired computer,<br/>Cloud sandbox)"]
    H["SSH host"]
  end

  A["Claude Code · Codex · OpenCode"]

  W & D & C --> S
  S <--> P
  S --> E
  S <-- "/ws/nodes" --> R
  S -- ssh --> H
  E & R & H --> A
```

One Go server keeps the state in PostgreSQL, runs the turns and starts scheduled work. Paired computers and Cloud sandboxes connect out to it through `ton618-daemon`, so they need no open port. The server reaches SSH hosts with the key you add for each.

API keys stay on the server, encrypted. An agent that uses one gets a token for its turn and calls the server's model gateway. In Cloud and on shared computers, Git uses the GitHub account of the person the turn works for, with a short-lived token for that one repository. More in [Security](https://docs-ton618.ai-skills.sh/docs/account/security) and [Architecture](https://docs-ton618.ai-skills.sh/docs/resources/architecture).

```text
apps/
  site/      the public pages, and the app on the same domain (Next.js)
  docs/      the docs site (Fumadocs)
  web/       Vite host for the app, for development and self-hosting
  desktop/   Electron app
  cli/       the `ton` command
packages/
  core/      protocol types, API client, stores and queries
  views/     the app's screens
  ui/        design system
server/
  cmd/       ton618-server, ton618-daemon, ton618-gateway
  internal/  API, turns, harnesses, sandboxes, connectors, billing, database
sandbox/     Cloud sandbox providers and the Ubuntu template
deploy/      production deploy scripts
docs/        Cloud contract, provider protocol, design system, screenshots
```

## The `ton` CLI

```bash
npm install -g @ton618io/cli    # Node 20.19 or later
ton login                       # the hosted service; --server <url> for your own
ton status
```

The npm package can be older than `main`: version 0.2.1 has no `drive`, `cloud`, `wake` or `issues ask` yet. From a checkout, `make link-cli` builds the current version and links it to `~/.local/bin/ton`. On the computer that runs a local server, `ton` signs in by itself.

Agents use the same command. Every thread has `ton` on its `PATH` and knows who and where it is, so agents can start, message and check on each other.

```bash
ton fleet --attention                                   # threads that wait for you
ton threads create --message "Fix the flaky test"       # start a thread
ton threads steer <threadId> "Skip the UI tests"        # message a running turn
ton bots crew <captainId>                               # a captain's crew
ton issues ask TON-12 --question "Which host?" --option "app.example.com" --option "auth.example.com"
ton prs create --title "Add rate limit" --stack-on 42   # a stacked pull request
ton drive put ./report.webp reports/report.webp         # share a file with the crew
ton cloud show TH-12                                    # a thread's sandbox and its timeline
ton wake in 2h --message "Check the deploy"             # wake this thread later
```

`--ai` never asks a question, and `--json` prints structured output. A few decisions, such as approving a budget or switching an automation on, are for a person in the app. See the [CLI docs](https://docs-ton618.ai-skills.sh/docs/cli) or `ton help --tree`.

## Not there yet

- Automations that start from a webhook or a GitHub event.
- Chat connectors other than Lark and Feishu.
- A notarized macOS app, and a Windows build.

## Contributing

Issues and pull requests are welcome. Before you open one:

```bash
make test        # Go tests, Bun tests and the repository checks
make typecheck   # TypeScript across the workspace
```

The Go tests need `make db-up`. They create a throwaway database and drop it afterwards, and never touch your `ton618` database.

Keep a change focused, and follow [CLAUDE.md](CLAUDE.md) for conventions and [docs/design-system.md](docs/design-system.md) for UI. Screenshots are in [docs/images](docs/images/README.md).

## License

MIT. See [LICENSE](LICENSE) and [THIRD_PARTY_NOTICES.md](THIRD_PARTY_NOTICES.md).
