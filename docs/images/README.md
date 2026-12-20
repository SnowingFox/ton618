# Screenshots

This folder is the one shared set of product screenshots. The root `README.md` and the docs site (`apps/docs`, copied into `public/images/` by `scripts/sync-images.ts`) use these files, so a shot is captured once and stays the same everywhere.

**Names are stable.** Pages link to them by file name, so recapture a shot under the same name rather than renaming it. To add a shot, add a row below. `bun run check:links` in `apps/docs` fails when a page points at a file that isn't here.

## How they were made

- **Size:** desktop shots are 1440×900 at 2×, cropped to the subject and saved at most 1920 px wide (the `outcome-step-*` walkthrough set is cropped tight to the dialog, card or panel it shows); phone shots are 390×844 at 3× (saved 780 px wide). WebP, quality 82, under 300 KB each.
- **Theme:** light and dark variants are paired for the FL-20 shots; the existing set is light, except `diff-dark`.
- **Data:** an isolated demo stack with its own `ton618-server`, database and `HOME`, seeded through the API: a seven-person mock team, a cloud target named `cloud`, captains with crew, a Lark group binding, Drive files, outcomes and automations. There are no real personal names, accounts, hosts or keys.
- **Build:** the web app from this branch. `browser` comes from the Electron desktop app, with the agent driving the tab through `ton browser`.

## The set

| File | What it shows | Used by |
|---|---|---|
| `home-light.webp` | Home (`/new`): the composer over the pixel starfield, the sidebar with Devices / Fleet / Captains, the captains list and the bottom bar | Docs Welcome |
| `account-menu.webp` | The avatar menu at the bottom of the sidebar, next to the Threads / Issues / Projects / Automations icons | Docs Welcome |
| `captain.webp` | The Release captain: wake rows (crew update, Daily PR sweep, Standup summary) above its replies, the panel on Overview with needs you, in progress, crew, PRs and the stack | README hero, docs Captains |
| `workstreams-fl20-light.webp` | A seven-person Workstream room with avatars, Lark-origin messages, crew progress and shared Drive files | README, docs Workstreams, docs Lark |
| `workstreams-fl20-dark.webp` | The same Workstream room in dark mode | Docs Workstreams, docs Lark |
| `workstreams-new-fl20-light.webp` | The Workstreams page with the Capy-style New Workstream dialog, runtime and people rows | Docs Workstreams |
| `workstreams-new-fl20-dark.webp` | The New Workstream dialog in dark mode | Docs Workstreams |
| `workstreams-fl20-mobile-light.webp` | The Workstream chat at phone width | Capture set |
| `workstreams-fl20-mobile-dark.webp` | The Workstream chat at phone width in dark mode | Capture set |
| `drive-fl20-light.webp` | The Workstream Drive tab with shared plans and quota | README, docs Captain Drive |
| `drive-fl20-dark.webp` | The Drive tab in dark mode | Docs Captain Drive |
| `drive-fl20-mobile-light.webp` | The Drive tab at phone width | Capture set |
| `drive-fl20-mobile-dark.webp` | The Drive tab at phone width in dark mode | Capture set |
| `storage-fl20-light.webp` | Admin Overview with healthy local object storage and metrics | README, docs Storage |
| `storage-fl20-dark.webp` | Storage health in dark mode | Docs Storage |
| `storage-fl20-mobile-light.webp` | Storage health at phone width | Capture set |
| `storage-fl20-mobile-dark.webp` | Storage health at phone width in dark mode | Capture set |
| `outcomes-fl20-light.webp` | One proposed outcome approval card with tiers, machine, models and proof | README, docs Outcomes |
| `outcomes-fl20-dark.webp` | The one-card outcome proposal in dark mode | Docs Outcomes |
| `outcomes-fl20-mobile-light.webp` | The outcome card at phone width | Capture set |
| `outcomes-fl20-mobile-dark.webp` | The outcome card at phone width in dark mode | Capture set |
| `devices-fl20-light.webp` | Devices with a cloud target and hostname details | Docs Machines |
| `devices-fl20-dark.webp` | Devices with a cloud target in dark mode | Docs Machines |
| `captains.webp` | `/captains`: one card per captain with its latest line, open outcome and crew | README |
| `captain-settings.webp` | Captain settings › General: Profile, Organize, Remove | Docs Captains |
| `captain-settings-environment.webp` | Captain settings › Environment: runtime and crew defaults | Docs Captains |
| `panel-plus.webp` | The captain panel's tab strip (Overview · Flows · Outcomes · Issues · plug) with the `+` menu open | Docs Captains |
| `captain-menu.webp` | A captain's ⋯ menu: Move to a device, Captain settings, Pin, Mark as unread (U), Copy link, Archive (A) | Docs Captains |
| `outcomes.webp` | `/captains/outcomes`: four outcome cards with charts, budget left and status | README, docs Outcomes |
| `outcome-proposal.webp` | A captain's Track outcome card (Track goal / Dismiss) in its chat | Docs Outcomes |
| `outcome-detail.webp` | A running outcome's page: chips, metric chart, budget, plan, threads and issues, activity | Docs Outcomes |
| `outcome-paused.webp` | An outcome paused on budget, with the Approve row | Docs Outcomes |
| `outcome-panel.webp` | A captain thread with an Outcome check wake row and the Outcomes tab in its panel | Docs Outcomes |
| `outcome-step-empty.webp` | Captains › Outcomes with no outcomes yet: the empty state and New outcome | Docs Outcomes walkthrough |
| `outcome-step-dialog.webp` | The New outcome dialog: the goal typed in, Release captain picked | Docs Outcomes walkthrough |
| `outcome-step-kickoff.webp` | The `/outcomes new` message with its status line, the captain's reply and the Track outcome card | Docs Outcomes walkthrough |
| `outcome-step-tracked.webp` | The Track outcome card after Track goal | Docs Outcomes walkthrough |
| `outcome-step-budget.webp` | The Outcome wake row, the captain's plan reply and the pending Goal and budget card | Docs Outcomes walkthrough |
| `outcome-step-budget-approved.webp` | The Goal and budget card after Approve | Docs Outcomes walkthrough |
| `outcome-step-flow.webp` | The outcome's plan as flow FL-1 in the captain's panel, crew on each step | Docs Outcomes walkthrough |
| `outcome-step-board.webp` | The running outcome's card on the board with its spend | Docs Outcomes walkthrough |
| `outcome-step-check.webp` | An Outcome check wake row with the expanded `ton outcomes measure` call and the reply | Docs Outcomes walkthrough |
| `outcome-step-chart.webp` | The metric chart after the check | Docs Outcomes walkthrough |
| `outcome-step-range.webp` | The outcome page's metric card with Since start selected | Docs Outcomes walkthrough |
| `outcome-step-activity.webp` | The outcome page's Activity, down to Started from chat | Docs Outcomes walkthrough |
| `outcome-step-paused.webp` | The outcome header with the Paused: budget used up row (Decline / Approve $40) | Docs Outcomes walkthrough |
| `outcome-step-paused-chat.webp` | The captain's reply after the pause and the More budget card | Docs Outcomes walkthrough |
| `outcome-step-resumed.webp` | The outcome header after Approve $40: Running, $39 / $110 left | Docs Outcomes walkthrough |
| `outcome-step-complete.webp` | The Ready to complete card with the acceptance report and evidence | Docs Outcomes walkthrough |
| `outcome-step-completed.webp` | The Ready to complete card after Complete | Docs Outcomes walkthrough |
| `outcome-step-final.webp` | The board filtered to Completed with the finished outcome | Docs Outcomes walkthrough |
| `automations.webp` | `/automations`: My automations, grouped rows (outcome checks and schedules), templates | README, docs Automations |
| `automation-detail.webp` | The Daily PR sweep automation: chips, trigger, instructions, events with a skipped and a folded run, usage | Docs Automations |
| `flows.webp` | A flow in the captain's Flows tab: steps and the crew thread on each | README |
| `side-thread.webp` | A crew thread with a read-only side thread open as a panel tab | README, docs Threads |
| `thread.webp` | A crew thread: the agent's summary, the "2 files changed" card, the composer with model and worktree branch | README, docs Threads, Quickstart |
| `slash.webp` | The `/` menu in a captain's composer | Docs Slash commands |
| `issues.webp` | The Issues page with a structured Needs-you ask and answer choices | README, docs Issues |
| `prs.webp` | Pull requests in the captain's panel: a stack of three PRs (#32 → #33 → #34) with checks | README, docs Pull requests |
| `fleet.webp` | Fleet: tiles, captains, background tasks, threads | README, docs Fleet, Install |
| `machines.webp` | Devices › Your devices: this computer and an SSH host | README, docs Machines |
| `issue-detail.webp` | Issue detail beside a Workstream chat with a Needs owner question and four answer choices | Docs Issues |
| `diff-dark.webp` | The Changes view in dark mode | Docs Threads |
| `plan.webp` | Plan mode: the plan tray with Request changes, View plan and Build | Docs Plan mode |
| `subagents.webp` | Two finished Explore subagent cards with tokens and time | Docs Subagents |
| `activity.webp` | The activity panel: background shells and a subagent, with Stop buttons | Docs Background tasks |
| `approval.webp` | The approval tray for a Bash command | Docs Approvals |
| `question.webp` | The question tray: a two-question form | Docs Approvals |
| `rewind.webp` | The Rewind popover on a message | Docs Rewind |
| `model-picker.webp` | The model picker: models by route, effort, and the model details card | Docs Models |
| `models.webp` | Settings › Models & Connections | Docs Models |
| `machine-detail.webp` | A cloud machine's detail sheet | Docs Machines |
| `projects.webp` | Projects list | Docs Projects |
| `project-env.webp` | A project's Environment tab | Docs Environments |
| `github.webp` | Settings › Integrations › GitHub | Docs GitHub |
| `browser.webp` | The desktop app's built-in browser with a tab an agent opened | Docs Browser |
| `phone-fleet.webp` | The Fleet board at phone width | Docs Install |

## Recapturing

Run the stack from this branch: `ton618-server` with its own `DATABASE_URL`, `HOME` and `TON618_ADDR`, and the web app pointed at it. Put a stand-in `claude` first on the server's `PATH` so wake-ups and checks never reach a real model. Seed through the API: a project, captains with crew, issues, a flow, outcomes with readings and automations with runs. Capture at the sizes above with Playwright, crop to the subject and keep the file names.
