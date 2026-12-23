# Screenshots

This folder is the one shared set of product screenshots. The root `README.md` and the docs site (`apps/docs`, copied into `public/images/` by `scripts/sync-images.ts`) use these files, so a shot is captured once and stays the same everywhere.

**Names are stable.** Pages link to them by file name, so recapture a shot under the same name rather than renaming it. To add a shot, add a row below. `bun run check:links` in `apps/docs` fails when a page points at a file that isn't here.

## How they were made

- **Size:** desktop shots are 1440×900 at 2×, cropped to the subject and saved at most 1920 px wide; phone shots are 390×844 at 3× (saved 780 px wide). WebP, quality 82, under 300 KB each.
- **Theme:** light and dark variants are paired for the FL-20 shots; the existing set is light, except `diff-dark`.
- **Data:** an isolated demo stack with its own `ton618-server`, database and `HOME`, filled through the API and the `ton` CLI: the invented company Acme with a five-person team, captains with crew, Workstreams, issues, outcomes, automations and Drive files. GitHub is a stand-in on the same computer. Dates, the SSH host, the GitLab account details, the authors in the Workstream and the older automation runs were written into the demo database. There are no real names, accounts, hosts or keys.
- **Build:** the web app from this branch. `browser` comes from the Electron desktop app, with the agent driving the tab through `ton browser`. The page in it is a layer of its own there, so the window and the page are captured one after the other and put together at the page's place.

## The set

| File | What it shows | Used by |
|---|---|---|
| `home-light.webp` | Home (`/new`): the composer over the pixel starfield, the sidebar with Devices / Fleet / Captains, the captains list and the bottom bar | Docs Welcome |
| `account-menu.webp` | The avatar menu at the bottom of the sidebar, next to the Threads / Issues / Projects / Automations icons | Docs Welcome |
| `captain.webp` | The Release captain: its plan, one message when three PRs are ready, a scheduled PR sweep, the Needs you button, and the Overview tab | README hero, docs Captains |
| `workstreams-fl20-light.webp` | A Workstream room with messages from three people, one from Lark, and the Overview tab | README, docs Workstreams, docs Lark |
| `workstreams-fl20-dark.webp` | The same Workstream room in dark mode | Docs Workstreams, docs Lark |
| `workstreams-new-fl20-light.webp` | The Workstreams page with the Capy-style New Workstream dialog, runtime and people rows | Docs Workstreams |
| `workstreams-new-fl20-dark.webp` | The New Workstream dialog in dark mode | Docs Workstreams |
| `drive-fl20-light.webp` | The Workstream Drive tab with shared plans and quota | README, docs Captain Drive |
| `drive-fl20-dark.webp` | The Drive tab in dark mode | Docs Captain Drive |
| `storage-fl20-light.webp` | Admin Overview with local object storage and metrics | README, docs Storage |
| `storage-fl20-dark.webp` | Storage health in dark mode | Docs Storage |
| `outcomes-fl20-light.webp` | An outcome approval card with budgets, machine, models and proof | README, docs Outcomes |
| `outcomes-fl20-dark.webp` | The one-card outcome proposal in dark mode | Docs Outcomes |
| `captains.webp` | `/captains`: one card per captain with its latest line, open outcome and crew | README |
| `captain-settings.webp` | Captain settings › General: Profile, Organize, Remove | Docs Captains |
| `captain-settings-environment.webp` | Captain settings › Environment: runtime and crew defaults | Docs Captains |
| `panel-plus.webp` | The captain panel's tab strip (Overview · Flows · Outcomes · Issues · plug) with the `+` menu open | Docs Captains |
| `captain-menu.webp` | A captain's ⋯ menu: Move to a device, Captain settings, Pin, Mark as unread (U), Copy link, Archive (A) | Docs Captains |
| `outcomes.webp` | `/captains/outcomes`: four outcome cards with charts, budget left and status | README, docs Outcomes |
| `automations.webp` | `/automations`: My automations, grouped rows (outcome checks and schedules), templates | README, docs Automations |
| `automation-detail.webp` | The Daily PR sweep automation: chips, trigger, instructions, events with a skipped and a folded run, usage | Docs Automations |
| `flows.webp` | A flow in the captain's Flows tab: steps and the crew thread on each | README |
| `side-thread.webp` | A crew thread with a read-only side thread open as a panel tab | README, docs Threads |
| `thread.webp` | A crew thread: the agent's summary, the "2 files changed" card, the composer with model and worktree branch | README, docs Threads, Quickstart |
| `slash.webp` | The `/` menu in a captain's composer | Docs Slash commands |
| `issues.webp` | The Issues page grouped into Needs you, In progress and In review | README, docs Issues |
| `prs.webp` | Pull requests in the captain's panel: a stack of three PRs (#32 → #33 → #34) with checks | README, docs Pull requests |
| `fleet.webp` | Fleet: tiles, captains, background tasks, threads | README, docs Fleet, Install |
| `machines.webp` | Devices: this computer, a shared SSH host and the Cloud row | README, docs Machines |
| `issue-detail.webp` | An issue with a question and its options, beside the Issues list | Docs Issues |
| `diff-dark.webp` | The Changes view in dark mode | Docs Threads |
| `plan.webp` | Plan mode: the plan tray with Request changes, View plan and Build | Docs Plan mode |
| `subagents.webp` | Two finished Explore subagent cards with their time | Docs Subagents |
| `activity.webp` | The activity panel with two background shells that run | Docs Background tasks |
| `approval.webp` | The approval tray for a Bash command | Docs Approvals |
| `question.webp` | The question tray: a two-question form | Docs Approvals |
| `rewind.webp` | The Rewind popover on a message | Docs Rewind |
| `model-picker.webp` | The model picker: models by route, effort, and the model details card | Docs Models |
| `models.webp` | Settings › Models & Connections: the connected accounts | Docs Models |
| `projects.webp` | Projects list | Docs Projects |
| `project-env.webp` | A project's Dev environment tab with its variables | Docs Environments |
| `github.webp` | Settings › Account › Integrations › GitHub: account, connections, repositories | Docs GitHub |
| `browser.webp` | The desktop app's built-in browser with a tab an agent opened | Docs Browser |
| `phone-fleet.webp` | The Fleet board at phone width | Docs Install |
| `needs-you.webp` | The Needs you button opened: the first of two questions | Docs Issues |
| `thread-tab.webp` | A crew thread as a tab beside the captain's chat | Docs Threads |
| `paste-card.webp` | The composer with a Clipboard card | Docs Threads |
| `workstreams.webp` | The Workstreams page, grouped by status | Docs Workstreams |
| `workspace-switcher.webp` | The workspace menu at the top of Settings | Docs Teams |
| `project-github.webp` | New project: the GitHub repository list | Docs Projects |
| `gitlab.webp` | Settings › Account › Integrations › GitLab | Docs Projects |
| `git-address.webp` | A project's settings with the Git address | Docs Projects |
| `admin-updates.webp` | Admin › Updates while new turns are held | Docs Self-hosting |

## Recapturing

Run the stack from this branch: `ton618-server` with its own `DATABASE_URL`, `HOME` and `TON618_ADDR`, and the web app pointed at it. Put a stand-in `claude` first on the server's `PATH` so wake-ups and checks never reach a real model. Block connections that leave the computer, also to a local Magpie. Seed through the API: a project, captains with crew, issues, a flow, outcomes with readings and automations with runs. Capture at the sizes above with Playwright, crop to the subject and keep the file names.
