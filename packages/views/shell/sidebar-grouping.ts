import type { Project, Thread } from "@ton618/core";

export const NO_PROJECT_GROUP_KEY = "__no_project__";
export const NO_PROJECT_GROUP_LABEL = "Conversations";

/** Threads of one project that share a branch (or a non-git folder). */
export interface SidebarBranchGroup {
  /** Stable key within the project: `branch:<name>` or `folder`. */
  key: string;
  /** Branch name; null for threads without a branch (plain folder / unknown). */
  branch: string | null;
  /** At least one thread runs in a linked worktree for this branch. */
  inWorktree: boolean;
  threads: Thread[];
  latestActivityMs: number;
  /** Creation time of the oldest thread on this branch (stable sort key). */
  firstCreatedMs: number;
}

export interface SidebarProjectGroup {
  key: string;
  label: string;
  project: Project | null;
  isNoProject: boolean;
  /** All threads in the project, most recent activity first. */
  threads: Thread[];
  /**
   * Threads split by branch in a stable order (see `groupThreadsByBranch`); threads without
   * a branch come first, directly under the project.
   */
  branches: SidebarBranchGroup[];
  latestActivityMs: number;
  workingCount: number;
  needsYouCount: number;
  errorCount: number;
}

export interface GroupedSidebarThreads {
  pinned: Thread[];
  groups: SidebarProjectGroup[];
  totalUnpinned: number;
}

function parseActivityMs(iso?: string): number {
  if (!iso) return 0;
  const ms = Date.parse(iso);
  return Number.isNaN(ms) ? 0 : ms;
}

function sortByRecentActivity(threads: Thread[]): Thread[] {
  return threads
    .map((thread, index) => ({
      thread,
      index,
      ms: parseActivityMs(thread.lastActivityAt),
    }))
    .sort((a, b) => {
      if (b.ms !== a.ms) return b.ms - a.ms;
      return a.index - b.index;
    })
    .map((entry) => entry.thread);
}

function isNeedsYouStatus(status: Thread["status"]): boolean {
  return (
    status === "awaiting_approval" ||
    status === "awaiting_plan" ||
    status === "awaiting_question"
  );
}

/**
 * Stable project order: explicit `sortOrder` ascending (unset / 0 last), then creation time,
 * then name. Never depends on thread activity, so projects don't jump around while agents work.
 */
export function compareProjectsStable(a: Project, b: Project): number {
  const ao = a.sortOrder && a.sortOrder > 0 ? a.sortOrder : Number.POSITIVE_INFINITY;
  const bo = b.sortOrder && b.sortOrder > 0 ? b.sortOrder : Number.POSITIVE_INFINITY;
  if (ao !== bo) return ao < bo ? -1 : 1;
  const ac = parseActivityMs(a.createdAt);
  const bc = parseActivityMs(b.createdAt);
  if (ac !== bc) return ac - bc;
  return a.name.localeCompare(b.name, undefined, { sensitivity: "base" });
}

/** Sort projects into their stable sidebar order (does not mutate the input). */
export function sortProjectsStable(projects: readonly Project[]): Project[] {
  return [...projects].sort(compareProjectsStable);
}

const FALLBACK_DEFAULT_BRANCHES = ["main", "master"];

/**
 * Threads in one project grouped by branch, in a STABLE order that never depends on activity:
 * branchless threads first, then the default branch (project's `defaultBranch`, else
 * main/master), then the other branches by when their first thread was created, then name.
 * Threads inside a branch are ordered by most recent activity.
 */
function normalizeDir(dir: string | null | undefined): string {
  return (dir ?? "").trim().replace(/\/+$/, "");
}

/**
 * True when the thread runs in a linked worktree. A worktreePath equal to the project's
 * own checkout is the main checkout (older builds stored it that way), not a worktree.
 */
export function isLinkedWorktree(
  thread: Pick<Thread, "worktreePath">,
  projectCwd?: string | null,
): boolean {
  const wt = normalizeDir(thread.worktreePath);
  if (!wt) return false;
  return wt !== normalizeDir(projectCwd);
}

export function groupThreadsByBranch(
  threads: readonly Thread[],
  defaultBranch?: string | null,
  projectCwd?: string | null,
): SidebarBranchGroup[] {
  const buckets = new Map<string, SidebarBranchGroup>();
  for (const thread of threads) {
    const branch = thread.branch?.trim() || null;
    const key = branch ? `branch:${branch}` : "folder";
    let bucket = buckets.get(key);
    if (!bucket) {
      bucket = {
        key,
        branch,
        inWorktree: false,
        threads: [],
        latestActivityMs: 0,
        firstCreatedMs: Number.POSITIVE_INFINITY,
      };
      buckets.set(key, bucket);
    }
    bucket.threads.push(thread);
    if (isLinkedWorktree(thread, projectCwd)) bucket.inWorktree = true;
    const created = parseActivityMs(thread.createdAt);
    if (created > 0 && created < bucket.firstCreatedMs) bucket.firstCreatedMs = created;
  }

  const out = [...buckets.values()].map((bucket) => {
    const sorted = sortByRecentActivity(bucket.threads);
    return {
      ...bucket,
      threads: sorted,
      latestActivityMs: sorted.reduce(
        (max, t) => Math.max(max, parseActivityMs(t.lastActivityAt)),
        0,
      ),
    };
  });

  const explicitDefault = defaultBranch?.trim() || null;
  const defaultRank = (branch: string | null): number => {
    if (!branch) return 0;
    if (explicitDefault) return branch === explicitDefault ? 1 : 3;
    const idx = FALLBACK_DEFAULT_BRANCHES.indexOf(branch);
    return idx === -1 ? 3 : 1 + idx;
  };
  out.sort((a, b) => {
    const ra = defaultRank(a.branch);
    const rb = defaultRank(b.branch);
    if (ra !== rb) return ra - rb;
    if (a.firstCreatedMs !== b.firstCreatedMs) {
      return a.firstCreatedMs < b.firstCreatedMs ? -1 : 1;
    }
    return (a.branch ?? "").localeCompare(b.branch ?? "");
  });
  return out;
}

type BotOwnershipFields = Pick<Thread, "isCaptain" | "captainId" | "crewOfCaptain" | "integrationBotId">;

/**
 * True for threads that belong to a captain (bot) rather than to the user: the captain thread
 * itself, its crew (the server marks a thread `crewOfCaptain` when its `captainId` is a
 * captain) and its integration threads (one per Lark DM / group / topic, `integrationBotId`).
 * Captains manage their own sessions, so these stay out of the user's thread lists even when
 * the captain is archived or not in the loaded page. A helper thread spawned by an ordinary
 * thread also has a `captainId` but is the user's own.
 */
export function isBotOwnedThread(thread: BotOwnershipFields): boolean {
  return (
    Boolean(thread.isCaptain) ||
    Boolean(thread.integrationBotId?.trim()) ||
    (Boolean(thread.crewOfCaptain) && Boolean(thread.captainId?.trim()))
  );
}

/** Integration threads of each captain (by `integrationBotId`), archived ones left out. */
export function integrationThreadsByCaptain<T extends Pick<Thread, "integrationBotId" | "archived">>(
  threads: readonly T[],
): Map<string, T[]> {
  const map = new Map<string, T[]>();
  for (const t of threads) {
    const botId = t.integrationBotId?.trim();
    if (!botId || t.archived) continue;
    const list = map.get(botId) ?? [];
    list.push(t);
    map.set(botId, list);
  }
  return map;
}

/** The user's own threads: drops captains and their crew (see `isBotOwnedThread`). */
export function filterUserThreads<T extends BotOwnershipFields>(threads: readonly T[]): T[] {
  return threads.filter((thread) => !isBotOwnedThread(thread));
}

/**
 * Partitions sidebar threads into pinned threads and project groups (Project -> Branch -> threads).
 *
 * - Archived threads, Captains, and Captain crew (`crewOfCaptain`) are excluded: crew render
 *   under their Captain in the Captains section, or nowhere when that Captain is archived.
 *   Only the user's own threads (including helper threads of ordinary threads) are grouped.
 * - Project groups keep a stable order: pinned projects first, then `sortOrder`, then
 *   creation time. They never reorder on thread activity.
 * - Inside a project, threads are grouped by branch in a stable order (default branch first,
 *   then by creation); threads within a branch are ordered by most recent activity.
 * - Threads without a matching active project fall into a trailing, flat "No Project" group
 *   (no branch split).
 */
export function groupSidebarThreads(
  threads: readonly Thread[],
  projects: readonly Project[],
  pinnedProjectIds?: ReadonlySet<string>,
): GroupedSidebarThreads {
  const activeProjectsById = new Map<string, Project>();
  for (const project of projects) {
    if (!project.archived) {
      activeProjectsById.set(project.id, project);
    }
  }

  const pinnedRaw: Thread[] = [];
  const buckets = new Map<string, { project: Project | null; threads: Thread[] }>();

  for (const thread of threads) {
    if (thread.archived) continue;
    // Captains live in the Captains section; their crew nests under them (or is hidden
    // when the captain is gone). Bot sessions are the bot's to manage, not the user's.
    if (isBotOwnedThread(thread)) continue;

    if (thread.pinned) {
      pinnedRaw.push(thread);
      continue;
    }

    const matchedProject = thread.projectId
      ? activeProjectsById.get(thread.projectId) ?? null
      : null;
    const key = matchedProject ? matchedProject.id : NO_PROJECT_GROUP_KEY;

    let bucket = buckets.get(key);
    if (!bucket) {
      bucket = { project: matchedProject, threads: [] };
      buckets.set(key, bucket);
    }
    bucket.threads.push(thread);
  }

  const pinned = sortByRecentActivity(pinnedRaw);

  const groups: SidebarProjectGroup[] = [];
  let totalUnpinned = 0;

  for (const [key, bucket] of buckets) {
    const sortedThreads = sortByRecentActivity(bucket.threads);
    totalUnpinned += sortedThreads.length;

    let latestActivityMs = 0;
    let workingCount = 0;
    let needsYouCount = 0;
    let errorCount = 0;

    for (const t of sortedThreads) {
      const ms = parseActivityMs(t.lastActivityAt);
      if (ms > latestActivityMs) latestActivityMs = ms;
      if (t.status === "running") workingCount += 1;
      else if (isNeedsYouStatus(t.status)) needsYouCount += 1;
      else if (t.status === "error") errorCount += 1;
    }

    groups.push({
      key,
      label: bucket.project ? bucket.project.name : NO_PROJECT_GROUP_LABEL,
      project: bucket.project,
      isNoProject: bucket.project === null,
      threads: sortedThreads,
      // "No Project" is a flat list: its threads come from unrelated folders, so a
      // branch split there only adds noise.
      branches: bucket.project
        ? groupThreadsByBranch(sortedThreads, bucket.project.defaultBranch, bucket.project.cwd)
        : [
            {
              key: "folder",
              branch: null,
              inWorktree: false,
              threads: sortedThreads,
              latestActivityMs,
              firstCreatedMs: 0,
            },
          ],
      latestActivityMs,
      workingCount,
      needsYouCount,
      errorCount,
    });
  }

  groups.sort((a, b) => {
    if (a.isNoProject !== b.isNoProject) return a.isNoProject ? 1 : -1;
    if (!a.project || !b.project) return 0;
    if (pinnedProjectIds && pinnedProjectIds.size > 0) {
      const aPinned = pinnedProjectIds.has(a.project.id);
      const bPinned = pinnedProjectIds.has(b.project.id);
      if (aPinned !== bPinned) return aPinned ? -1 : 1;
    }
    return compareProjectsStable(a.project, b.project);
  });

  return { pinned, groups, totalUnpinned };
}

/**
 * New 1-based sortOrder for moving `projectId` one step up (-1) or down (+1) within
 * `projects` in stable order. Returns null when the move is not possible.
 */
export function computeProjectMove(
  projects: readonly Project[],
  projectId: string,
  direction: -1 | 1,
): number | null {
  const ordered = sortProjectsStable(projects.filter((p) => !p.archived));
  const idx = ordered.findIndex((p) => p.id === projectId);
  if (idx === -1) return null;
  const next = idx + direction;
  if (next < 0 || next >= ordered.length) return null;
  return next + 1;
}

/** Project and branch/worktree groups with no activity for this long start collapsed. */
export const SIDEBAR_IDLE_COLLAPSE_MS = 48 * 60 * 60 * 1000;

/**
 * Whether a sidebar group starts collapsed (pure; unit-tested). A group the user toggled
 * keeps their choice. Otherwise it collapses when nothing in it moved for
 * `SIDEBAR_IDLE_COLLAPSE_MS`, unless it has a running or waiting thread, or holds the
 * thread that is open right now. A group with no activity timestamps at all stays open.
 */
export function isSidebarGroupCollapsed(params: {
  explicit: boolean | undefined;
  latestActivityMs: number;
  threads: readonly Pick<Thread, "id" | "status">[];
  activeThreadId?: string | null;
  now: number;
}): boolean {
  if (params.explicit !== undefined) return params.explicit;
  if (params.latestActivityMs <= 0) return false;
  if (params.activeThreadId && params.threads.some((t) => t.id === params.activeThreadId)) {
    return false;
  }
  if (params.threads.some((t) => t.status === "running" || isNeedsYouStatus(t.status))) {
    return false;
  }
  return params.now - params.latestActivityMs > SIDEBAR_IDLE_COLLAPSE_MS;
}

