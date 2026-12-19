import type { BranchList, Thread, WorktreeInfo } from "@galaxia/core";

export interface BranchWorktreeItem {
  /** Branch name (e.g. `feat/worktree-ux`). */
  branch: string;
  /** Linked worktree for this branch, if one already exists. */
  worktree?: WorktreeInfo;
  /** True when this is the repository's primary checkout. */
  isMain: boolean;
  /** True when the branch only exists on a remote (`origin/...`). */
  remoteOnly: boolean;
  /** True when this matches the currently active branch/worktree. */
  isCurrent: boolean;
  /** Number of non-archived threads currently on this branch/worktree. */
  threadCount: number;
  /** True when any thread in this worktree is actively running. */
  hasRunningThread: boolean;
}

export interface BranchPickerModel {
  worktrees: BranchWorktreeItem[];
  localBranches: BranchWorktreeItem[];
  remoteBranches: BranchWorktreeItem[];
  /** Suggested sanitized branch name to create when `query` doesn't match an existing branch. */
  canCreateBranch: string | null;
}

/** Normalize user input into a safe git branch name (or empty string if invalid). */
export function sanitizeBranchName(raw: string): string {
  const trimmed = raw.trim().replace(/\s+/g, "-");
  if (!trimmed) return "";
  // Disallow git-illegal sequences (`..`, leading/trailing `/`, `.lock`, control chars)
  if (
    trimmed.startsWith("-") ||
    trimmed.startsWith("/") ||
    trimmed.endsWith("/") ||
    trimmed.endsWith(".") ||
    trimmed.endsWith(".lock") ||
    trimmed.includes("..") ||
    trimmed.includes("//") ||
    /[~^:?*[\]\\@{}\x00-\x1f\x7f]/.test(trimmed)
  ) {
    return "";
  }
  return trimmed;
}

function normalizePath(p: string | undefined): string {
  return (p ?? "").trim().replace(/\/+$/, "");
}

/**
 * Pure projection combining local/remote branches, worktrees, and threads into
 * filtered picker sections (`worktrees`, `localBranches`, `remoteBranches`) plus
 * a "Create branch in new worktree" suggestion when the query is new.
 */
export function buildBranchPickerModel(input: {
  branches?: BranchList;
  worktrees?: readonly WorktreeInfo[];
  threads?: readonly Thread[];
  currentBranch?: string;
  currentWorktreePath?: string;
  query: string;
}): BranchPickerModel {
  const query = input.query.trim();
  const qLower = query.toLowerCase();
  const currentBranch = (input.currentBranch ?? input.branches?.current ?? "").trim();
  const currentWtPath = normalizePath(input.currentWorktreePath);
  const worktrees = input.worktrees ?? [];
  const threads = input.threads ?? [];

  const wtByBranch = new Map<string, WorktreeInfo>();
  for (const wt of worktrees) {
    if (wt.branch) {
      wtByBranch.set(wt.branch, wt);
    }
  }

  const threadStatsFor = (
    branch: string,
    wtPath?: string,
  ): { count: number; running: boolean } => {
    const normWt = normalizePath(wtPath);
    let count = 0;
    let running = false;
    for (const t of threads) {
      if (t.archived) continue;
      const matches = normWt
        ? normalizePath(t.worktreePath || t.cwd) === normWt
        : t.branch === branch && !t.worktreePath;
      if (!matches) continue;
      count += 1;
      if (t.status === "running") running = true;
    }
    return { count, running };
  };

  const matchesQuery = (text: string): boolean =>
    !qLower || text.toLowerCase().includes(qLower);

  const seenBranches = new Set<string>();
  const wtItems: BranchWorktreeItem[] = [];

  // 1. Existing worktrees (main first, then linked worktrees in git order)
  const orderedWorktrees = [...worktrees].sort((a, b) => {
    if (Boolean(a.isMain) !== Boolean(b.isMain)) return a.isMain ? -1 : 1;
    return 0;
  });
  for (const wt of orderedWorktrees) {
    if (wt.bare) continue;
    const branch = wt.branch || (wt.detached ? `(detached ${wt.head?.slice(0, 7) ?? ""})`.trim() : "");
    if (!branch) continue;
    if (wt.branch) seenBranches.add(wt.branch);
    const isCurrent =
      (currentWtPath !== "" && normalizePath(wt.path) === currentWtPath) ||
      (currentWtPath === "" && Boolean(wt.isMain) && wt.branch === currentBranch);
    if (!matchesQuery(branch) && !matchesQuery(wt.path)) continue;
    const stats = threadStatsFor(branch, wt.path);
    wtItems.push({
      branch,
      worktree: wt,
      isMain: Boolean(wt.isMain),
      remoteOnly: false,
      isCurrent,
      threadCount: stats.count,
      hasRunningThread: stats.running,
    });
  }

  // 2. Local branches without an active worktree
  const localItems: BranchWorktreeItem[] = [];
  for (const raw of input.branches?.branches ?? []) {
    const branch = raw.trim();
    if (!branch || seenBranches.has(branch)) continue;
    seenBranches.add(branch);
    if (!matchesQuery(branch)) continue;
    const stats = threadStatsFor(branch);
    localItems.push({
      branch,
      worktree: wtByBranch.get(branch),
      isMain: false,
      remoteOnly: false,
      isCurrent: currentWtPath === "" && branch === currentBranch,
      threadCount: stats.count,
      hasRunningThread: stats.running,
    });
  }

  // 3. Origin-only remote branches
  const remoteItems: BranchWorktreeItem[] = [];
  for (const raw of input.branches?.remoteBranches ?? []) {
    const branch = raw.trim();
    if (!branch || seenBranches.has(branch)) continue;
    seenBranches.add(branch);
    if (!matchesQuery(branch)) continue;
    remoteItems.push({
      branch,
      isMain: false,
      remoteOnly: true,
      isCurrent: false,
      threadCount: 0,
      hasRunningThread: false,
    });
  }

  const sanitized = sanitizeBranchName(query);
  const exactExists =
    sanitized !== "" &&
    ((input.branches?.branches ?? []).includes(sanitized) ||
      (input.branches?.remoteBranches ?? []).includes(sanitized) ||
      wtByBranch.has(sanitized));

  return {
    worktrees: wtItems,
    localBranches: localItems,
    remoteBranches: remoteItems,
    canCreateBranch: sanitized && !exactExists ? sanitized : null,
  };
}
