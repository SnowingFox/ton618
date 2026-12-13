# Screenshots

This folder is the one shared set of product screenshots. The root `README.md`, the docs site (`apps/docs`, copied into `public/images/` by `scripts/sync-images.ts`) and the marketing site (`apps/site/components/site/shots.ts`) all use these files, so a shot is captured once and stays the same everywhere.

**Names are stable.** Pages link to them by file name, so don't rename or delete a file; recapture it under the same name. To add a shot, add a row below.

## How they were made

- **Size:** desktop shots are 1440×900 at 2× (saved 1920 px wide); phone shots are 390×844 at 3× (saved 780 px wide). WebP, quality 82.
- **Theme:** light, except `home-dark` and `diff-dark`.
- **Data:** an isolated demo stack: its own `ton618-server`, database and `HOME`, the public [joho/godotenv](https://github.com/joho/godotenv) repo as the project, and real agent turns (Claude Code and Codex). PRs are shown for a fictional fork, `ton618-demo/godotenv`. There are no personal names, accounts, hosts or keys; the device is shown as `demo-mac`.
- **Build:** the web app is a production build of this branch, so there are no dev-only overlays. `browser` comes from the Electron desktop app, with the agent driving the tab through `ton browser`. `cli` is real `ton` output from a terminal.

## The set

| File | What it shows | Used by |
|---|---|---|
| `home-light.webp` | Home (`/new`): the composer over the pixel starfield, with the Ton618 mark | README hero, site home, docs Welcome |
| `home-dark.webp` | The same home page in dark mode | Site home, docs Welcome |
| `fleet.webp` | Fleet board: Working / Needs you / Waiting / Idle tiles, the bot, background tasks, all threads | README, site, docs Fleet |
| `captain.webp` | A bot thread (Release Bot) reporting release status, with its workspace panel: needs-you issue, issues in progress, crew threads, a PR stack | README, site, docs Bots |
| `bot-setup.webp` | The bot's Setup tab: runtime and crew defaults, and its `SOUL.md` / `CREW.md` / `NOTES.md` / `MEMORY.md` files | README, docs Bots |
| `prs.webp` | Pull requests in the bot's panel: a stack of three PRs (#32 → #33 → #34) with checks, plus a merged PR | README, site, docs Pull requests |
| `issues.webp` | Issues board grouped by status (Needs you, In progress), with linked PRs, sub-issue progress and assignees | README, site, docs Issues |
| `issue-detail.webp` | Issue detail next to the board: status, priority, assignee, labels, activity and comments with live entity links | Docs Issues |
| `thread.webp` | A crew thread: the agent's summary, the per-turn "2 files changed" card, the composer with model and worktree branch | README, site, docs Threads, Quickstart |
| `diff-light.webp` | The Changes view reviewing an uncommitted diff (README and a Go test) on a feature branch | Site |
| `diff-dark.webp` | The same Changes view in dark mode | README, site, docs Threads |
| `plan.webp` | Plan mode: the agent's plan and the plan tray with Request changes, View plan and Build | README, site, docs Plan mode |
| `subagents.webp` | Two finished Explore subagent cards with tokens and time, followed by the coverage summary | README, site, docs Subagents |
| `activity.webp` | The activity panel: a running background shell, a finished subagent and a finished shell, with Stop buttons | Docs Background tasks |
| `approval.webp` | The approval tray for a Bash command: Deny, Allow for session, Allow, and Enable Skip Permissions | Docs Approvals |
| `question.webp` | The question tray: a two-question form with options, Other…, Skip and Next | Docs Approvals |
| `rewind.webp` | The Rewind popover on a message: Rewind conversation, or Rewind conversation + restore files | Docs Rewind |
| `slash.webp` | The `/` menu: built-in commands, then discovered skills | README, site, docs Slash commands |
| `model-picker.webp` | The model picker: models by route (subscription, Magpie, BYOK), effort, and the model details card | README, docs Models |
| `machines.webp` | Machines: a cloud machine (sleeping, with Wake), SSH devboxes, and Your devices | README, site, docs Machines |
| `machine-detail.webp` | A cloud machine's detail sheet: overview, resources, threads, checkpoints and the status timeline | Docs Machines |
| `projects.webp` | Projects list | Docs Projects |
| `project-env.webp` | A project's Environment tab: machine size, repositories, setup and startup tasks, commands | Docs Environments |
| `models.webp` | Settings › Models & Connections: connected accounts, gateways and relay, model catalog | README, site, docs Models |
| `settings.webp` | Settings › General: composer defaults and workspace | Docs |
| `integrations.webp` | Settings › Integrations: GitHub, Lark / Feishu and MCP servers with their status | README, docs Integrations |
| `connectors.webp` | Settings › Integrations › Lark / Feishu: a connected Feishu bot and a GitHub issue/PR trigger on `ton618-demo/godotenv` | README, site, docs Lark |
| `github.webp` | Settings › Integrations › GitHub: GitHub App status and self-hosting options | Docs GitHub |
| `browser.webp` | The desktop app's built-in browser: a tab the agent opened with `ton browser open`, next to its thread | README, site, docs Browser |
| `cli.webp` | The `ton` CLI in a terminal: `ton bots crew`, `ton prs stack`, `ton issues list` | README, site, docs CLI |
| `phone-fleet.webp` | The Fleet board at phone width | README, site, docs Install |
| `phone-thread.webp` | A thread at phone width | Site |

## Recapturing

Run the stack from this branch (`make server` with an isolated `DATABASE_URL`, `HOME` and `TON618_ADDR`, plus a production `bun run build:web` served through `TON618_WEB_DIST`). Seed a project, a bot with crew, issues and a few real turns, then capture at the sizes above with Playwright. Keep the file names.
