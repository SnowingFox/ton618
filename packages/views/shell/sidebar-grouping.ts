import type { Project, Thread } from "@ton618/core";

export const NO_PROJECT_GROUP_KEY = "__no_project__";
export const NO_PROJECT_GROUP_LABEL = "No Project";

export interface SidebarProjectGroup {
  key: string;
  label: string;
  project: Project | null;
  isNoProject: boolean;
  threads: Thread[];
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
 * Partitions sidebar threads into pinned threads and project-grouped recent threads.
 *
 * - Archived threads, Captains, and crew belonging to known Captains are excluded
 *   (Captains and their crew render in the Captains section).
 * - Named project groups are ordered by most recent thread activity (descending),
 *   with case-insensitive alphabetical tie-breaking.
 * - Threads without a matching active project fall into a trailing "No Project" group.
 */
export function groupSidebarThreads(
  threads: readonly Thread[],
  projects: readonly Project[],
  pinnedProjectIds?: ReadonlySet<string>,
): GroupedSidebarThreads {
  const captainIds = new Set(
    threads.filter((t) => t.isCaptain).map((t) => t.id),
  );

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
    // Captains live in the Captains section; their crew nests under them.
    if (thread.isCaptain) continue;
    if (thread.captainId && captainIds.has(thread.captainId)) continue;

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
      latestActivityMs,
      workingCount,
      needsYouCount,
      errorCount,
    });
  }

  groups.sort((a, b) => {
    if (a.isNoProject !== b.isNoProject) return a.isNoProject ? 1 : -1;
    if (pinnedProjectIds && pinnedProjectIds.size > 0) {
      const aPinned = a.project !== null && pinnedProjectIds.has(a.project.id);
      const bPinned = b.project !== null && pinnedProjectIds.has(b.project.id);
      if (aPinned !== bPinned) return aPinned ? -1 : 1;
    }
    if (b.latestActivityMs !== a.latestActivityMs) {
      return b.latestActivityMs - a.latestActivityMs;
    }
    return a.label.localeCompare(b.label, undefined, { sensitivity: "base" });
  });

  return { pinned, groups, totalUnpinned };
}
