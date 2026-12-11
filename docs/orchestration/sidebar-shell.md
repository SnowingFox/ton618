# Sidebar shell

The main left navigation surface: primary links, pinned threads, project/branch groups, the
Captains and Jobs sections, and the account footer. It reads shell, composer and query state
directly and renders the same component inside the desktop rail and the mobile drawer.

## What it owns

`MainSidebar` owns the composition of every sidebar section and the client-side grouping of
threads into pinned, project, and branch lists (via `sidebar-grouping.ts`). It also owns the
per-device collapsed/expanded state for groups, persisted in `localStorage`. It does not own
routing, query fetching, or thread mutation — those come from `@ton618/core` hooks and the
`NavigationProvider` adapter.

## Entry points

- `packages/views/shell/sidebar.tsx:928` — `MainSidebar`, the only exported component; takes `onCloseMobile` for the drawer.
- `packages/views/shell/sidebar.tsx:111` — `NAV_ITEMS` (Machines, Fleet, Projects) and their active matching.
- `packages/views/shell/sidebar.tsx:140` — `SidebarThreadRow`: one thread row plus its pin/delete menu.
- `packages/views/shell/sidebar.tsx:313` — `SidebarBranchSection`: collapsible branch/worktree sub-header and its threads.
- `packages/views/shell/sidebar.tsx:466` — `SidebarProjectGroupSection`: project header, pin, move up/down, group collapse.
- `packages/views/shell/sidebar.tsx:270` — `useCollapsedProjectGroups`: localStorage-backed explicit collapse state.
- `packages/views/shell/sidebar-grouping.ts:186` — `groupSidebarThreads`: pinned split, project buckets, status counts, stable project order.
- `packages/views/shell/sidebar-grouping.ts:318` — `isSidebarGroupCollapsed`: the 48h idle-collapse rule.
- `packages/views/navigation/index.tsx:22` — `NavigationProvider` / `:52` `AppLink`, which every sidebar link routes through.

## Invariants

- Project and branch order never depends on thread activity: `compareProjectsStable` sorts by `sortOrder`, then creation time, then name (`sidebar-grouping.ts:76`), and branches by default-branch rank then first-created (`sidebar-grouping.ts:153`). Only threads within a group sort by recency.
- An explicit collapse choice always wins; the idle rule may only hide groups with no running/waiting thread and no thread that is currently open (`sidebar-grouping.ts:325-333`).
- Collapse keys are project-scoped: project groups use `group.key`, branches use `${group.key}::${branch.key}` (`sidebar.tsx:1274`), so two projects with a `main` branch collapse independently.
- Captains and their crew never appear in project groups; they render in the Captains section (`sidebar-grouping.ts:208-209`).
- The desktop rail and the mobile drawer render the same `MainSidebar`; mobile only adds an `onCloseMobile` that closes the sheet (`app-shell.tsx:119`, `app-shell.tsx:150`).

## Sharp edges

- **No loading skeleton.** `threads` falls back to `[]` (`sidebar.tsx:981`) and an empty result renders "No threads yet" (`sidebar.tsx:1245`), so the sidebar briefly claims to be empty while the query is in flight — a layout shift the repo convention forbids. Add a skeleton of the same footprint, not a text placeholder.
- **Captain filtering is page-local.** `captainIds` is derived from the same 60-thread page (`sidebar-grouping.ts:191`, limit at `sidebar.tsx:945`). A crew thread whose captain falls outside that page is not skipped and shows up as a normal project thread.
- **Unvalidated localStorage.** `readCollapsedProjectGroups` casts parsed JSON straight to `Record<string, boolean>` (`sidebar.tsx:258`), so any non-boolean truthy value forces a group collapsed, and keys for deleted projects or renamed branches are never pruned.
- **Collapse state can go stale under the user.** The fallback is recomputed every 5 minutes (`sidebar.tsx:275`) while a group is open; a group can collapse under the cursor mid-session if its explicit entry is absent and the idle boundary is crossed.
- **Positional project moves tie.** `computeProjectMove` returns `next + 1` as `sortOrder` (`sidebar-grouping.ts:296-307`), so moving a project whose neighbour shares that order can report success while the stable sort keeps the old visual order (no id tiebreak in `compareProjectsStable`).
