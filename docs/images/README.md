# Screenshots

This folder is the one shared set of product screenshots. The root `README.md` and the docs site (`apps/docs`, copied into `public/images/` by `scripts/sync-images.ts`) use these files, so a shot is captured once and stays the same everywhere.

**Names are stable.** Pages link to them by file name, so recapture a shot under the same name rather than renaming it. To add a shot, add a row below. `bun run check:links` in `apps/docs` fails when a page points at a file that isn't here.

## How they were made

- **Size:** desktop shots are 1440×900 at 2×, cropped to the subject and saved at most 1920 px wide; phone shots are 390×844 at 3× (saved 780 px wide). WebP, quality 82, under 300 KB each.
- **Theme:** light and dark variants are paired for the FL-20 shots; the existing set is light, except `diff-dark`. `device-keep-awake` has both, side by side.
- **Data:** an isolated demo stack with its own `ton618-server`, database and `HOME`, filled through the API and the `ton` CLI: the invented company Acme with a five-person team, captains with crew, Workstreams, issues, outcomes, automations and Drive files. GitHub, the Cloud provider and the model endpoint are stand-ins on the same computer. The SSH host, the two Lark connectors, a member's project, the authors in the Workstream, the older automation runs, the finished Cloud snapshot, what each person has spent and all times were written into the demo database. While a picture is taken, the browser shows invented addresses (`https://sandboxes.example.com`) and `/Users/alex` in place of the demo's own, and the switch in `device-keep-awake` is shown as on. Home, the model picker, New Workstream and Add connector leave out the example endpoint. There are no real names, accounts, hosts or keys.
- **Build:** the web app from `main` on 2026-12-29 (2c5d9df7), except `billing` and `billing-limits`: these show the page of 2026-12-30 (60316b4f). The demo server has billing on, no payments and the Free plan, and one sandbox size of 2 vCPU and 4 GB, the one that Free includes on the hosted service. `browser` comes from the Electron desktop app, with the agent driving the tab through `ton browser`. The page in it is a layer of its own there, so the window and the page are captured one after the other and put together at the page's place.

## The set

| File | What it shows | Used by |
|---|---|---|
| `home-light.webp` | Home (`/new`): the composer over the pixel starfield with a project and a computer chosen, the sidebar with Devices / Fleet / Captains / Workstreams, the captains and the bottom bar | Docs Welcome |
| `account-menu.webp` | The avatar menu at the bottom of the sidebar, next to the Threads / Issues / Projects / Automations icons | Docs Welcome |
| `captain.webp` | The Release captain: its plan, one message when three PRs are ready, a scheduled PR sweep, the Needs you button, and the Overview tab | README hero, docs Captains |
| `workstreams-fl20-light.webp` | A Workstream room with messages from three people, one from Lark, and the Overview tab | README, docs Workstreams, docs Lark |
| `workstreams-fl20-dark.webp` | The same Workstream room in dark mode | Docs Workstreams, docs Lark |
| `workstreams-new-fl20-light.webp` | The Workstreams page with the Capy-style New Workstream dialog, runtime and people rows | Docs Workstreams |
| `workstreams-new-fl20-dark.webp` | The New Workstream dialog in dark mode | Docs Workstreams |
| `drive-fl20-light.webp` | The Drive tab of a Workstream beside its chat: a flat list with a folder and four files | README, docs Captain Drive |
| `drive-fl20-dark.webp` | The Drive tab in dark mode | Docs Captain Drive |
| `storage-fl20-light.webp` | Settings › Diagnostics: the server, the event stream and healthy local object storage | Docs Storage |
| `storage-fl20-dark.webp` | The same Diagnostics page in dark mode | Docs Storage |
| `outcomes-fl20-light.webp` | An outcome approval card with budgets, machine, models and proof | Docs Outcomes |
| `outcomes-fl20-dark.webp` | The one-card outcome proposal in dark mode | Docs Outcomes |
| `captains.webp` | `/captains`: the list of captains with last activity, computer, model and crew | README |
| `captains-connectors.webp` | `/captains/connectors`: two Lark connectors, each with its own managed agent | README, docs Captains, docs Lark |
| `connector-add.webp` | The Add connector dialog with a new managed agent | Docs Captains |
| `captain-settings.webp` | Captain settings › General: Profile, Organize, Drive | Docs Captains |
| `captain-settings-environment.webp` | Captain settings › Environment: runtime and crew defaults | Docs Captains |
| `new-tab.webp` | The New tab page beside a captain's chat: the tools, Recent, an open outcome and More | Docs The right panel |
| `panel-files.webp` | A crew thread with a wide panel: the file tree and `session.go` in a tab of its own | README, docs The right panel |
| `captain-menu.webp` | A captain's ⋯ menu: Move to a device, Captain settings, Pin, Mark as unread (U), Share, Copy link, Archive (A), Delete captain | Docs Captains |
| `outcomes.webp` | `/captains/outcomes`: three outcome cards with charts against the target, spend and status | README |
| `automations.webp` | `/automations`: My automations, grouped rows (outcome checks and schedules), templates | README, docs Automations |
| `automation-detail.webp` | The Daily PR sweep automation: chips, trigger, instructions, events with a skipped run, usage | Docs Automations |
| `flows.webp` | A flow in the captain's Flows tab: steps and the crew thread on each | README |
| `side-thread.webp` | A crew thread with a read-only side thread open as a panel tab | Docs Threads |
| `thread.webp` | A crew thread: the agent's summary, the "1 file changed" card, the composer with model and worktree branch | README, docs Threads, Quickstart |
| `sidebar-show-more.webp` | The sidebar: a project with five of its eight branches and "Show 3 more" | Docs Threads |
| `slash.webp` | The `/` menu in a captain's composer | Docs Slash commands |
| `issues.webp` | The Issues page grouped into Needs you, In progress and In review | README, docs Issues |
| `prs.webp` | Pull requests in the captain's panel: a stack of three PRs (#32 → #33 → #34) with checks | README, docs Pull requests |
| `fleet.webp` | Fleet: Working / Waiting / Idle tiles, captains, background tasks, threads | Docs Fleet, Install |
| `machines.webp` | Devices: this computer, a shared SSH host with its owner's avatar, and the Cloud row | README, docs Machines |
| `device-keep-awake.webp` | A Mac's drawer with the switch "Keep awake while agents work", light and dark | Docs Devices |
| `cloud-providers.webp` | `/admin/cloud`, the operator's page for Cloud providers, with one custom provider, the default template and the sizes | Docs Machines |
| `issue-detail.webp` | An issue with a question and its options, beside the Issues list | Docs Issues |
| `diff-dark.webp` | The Changes view in dark mode | Docs Threads |
| `plan.webp` | Plan mode: the plan tray with Request changes, View plan and Build | Docs Plan mode |
| `subagents.webp` | Two finished Explore subagent cards with their time | Docs Subagents |
| `activity.webp` | The activity panel with two background shells that run | Docs Background tasks |
| `approval.webp` | The approval tray for a Bash command | Docs Approvals |
| `question.webp` | The question tray: a two-question form | Docs Approvals |
| `rewind.webp` | The Rewind popover on a message | Docs Rewind |
| `model-picker.webp` | The model picker: models by route, effort, and the model details card | Docs Models |
| `models.webp` | Settings › Models: Your models with three accounts, and Workspace models with one endpoint | Docs Models |
| `projects.webp` | Projects: your own, those of the workspace and a member's | Docs Projects |
| `project-env.webp` | A project's Dev environment tab: Cloud size, base image, repositories, startup tasks, commands, variables, snapshots and version history | Docs Environments |
| `project-snapshot.webp` | The Cloud snapshot section of a project's Dev environment tab, with a finished snapshot | Docs Cloud snapshots |
| `billing.webp` | Settings › Billing on a server with billing on and no payments: Plan & allowances on the Free plan, and the four plans | README, docs Plans & billing |
| `billing-limits.webp` | The Monthly limits of the same page: the organization, each person, and one member with a limit of their own | Docs Plans & billing |
| `github.webp` | Settings › Integrations › GitHub: account, connections, repositories | Docs GitHub, Projects |
| `browser.webp` | The desktop app's built-in browser with a tab an agent opened | Docs Browser |
| `phone-fleet.webp` | The Fleet board at phone width | Docs Install |
| `needs-you.webp` | The Needs you button opened: the first of two questions | Docs Issues |
| `thread-tab.webp` | A crew thread as a tab beside the captain's chat | Docs Threads |
| `paste-card.webp` | The composer with a question and a long paste as a Clipboard chip in the text | Docs Threads |
| `workstreams.webp` | The Workstreams page, grouped by status | Docs Workstreams |
| `workspace-switcher.webp` | The workspace menu at the bottom of the list in Settings | Docs Teams |
| `project-github.webp` | New project for the workspace: the GitHub repository list | Docs Projects |
| `git-address.webp` | A project's settings with the Git address | Docs Projects |
| `admin-updates.webp` | `/admin/updates`, the operator's page for updates, while new turns are held | Docs Self-hosting |

## Recapturing

Run the stack from the branch that you want to show: `ton618-server` with its own `DATABASE_URL`, `HOME` and `TON618_ADDR`, and the web app pointed at it. Put a stand-in `claude` first on the server's `PATH` so wake-ups and checks never reach a real model. Allow connections only to the ports of the demo itself, so it reaches neither the internet nor a local Magpie. Approve automations and outcomes with an `Origin` header: only a person in the app may do that. Seed through the API: a project, captains with crew, issues, a flow, outcomes with readings and automations with runs. Set the times right before you capture, because running tasks and "x ago" go on counting. Capture at the sizes above with Playwright, one browser context for each picture, crop to the subject and keep the file names. Look at every picture afterwards.
