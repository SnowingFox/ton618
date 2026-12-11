import type { PullRequestInfo, PullRequestState } from "@ton618/core";

export interface PullRequestStackGroup {
  kind: "stack";
  stackId: string;
  repo?: string;
  fullRepo?: string;
  /** Ordered layers from base (1) to top (N). */
  layers: PullRequestInfo[];
  /** Highest-priority state across the stack (open < draft < merged < closed). */
  state: PullRequestState;
  latestUpdatedAt?: string;
}

export interface StandalonePullRequestItem {
  kind: "single";
  pr: PullRequestInfo;
}

export type PullRequestDisplayEntry =
  | PullRequestStackGroup
  | StandalonePullRequestItem;

export function effectivePullRequestState(pr: PullRequestInfo): PullRequestState {
  if (pr.state === "open" && pr.isDraft) return "draft";
  return pr.state;
}

export function pullRequestStateRank(state: PullRequestState): number {
  switch (state) {
    case "open":
      return 0;
    case "draft":
      return 1;
    case "merged":
      return 2;
    case "closed":
      return 3;
    default:
      return 4;
  }
}

function canonicalPrKey(pr: PullRequestInfo): string {
  const repo = (pr.fullRepo || pr.repo || "").trim().toLowerCase();
  if (repo && pr.number > 0) return `${repo}#${pr.number}`;
  if (pr.url) return pr.url.trim().toLowerCase();
  return `#${pr.number}`;
}

function parseTimestampMs(iso: string | undefined): number {
  if (!iso) return 0;
  const ms = Date.parse(iso);
  return Number.isNaN(ms) ? 0 : ms;
}

function comparePrRecency(a: PullRequestInfo, b: PullRequestInfo): number {
  const timeDiff = parseTimestampMs(b.updatedAt) - parseTimestampMs(a.updatedAt);
  if (timeDiff !== 0) return timeDiff;
  return b.number - a.number;
}

/**
 * Order layers within a PR stack cleanly from base (1) to top (N).
 * Prefers explicit `stackPosition`; otherwise resolves `stackParentNumber` /
 * `baseBranch -> headBranch` parent pointers topologically.
 */
function orderStackLayers(prs: readonly PullRequestInfo[]): PullRequestInfo[] {
  if (prs.length <= 1) return [...prs];

  const allHavePosition = prs.every(
    (pr) => typeof pr.stackPosition === "number" && Number.isFinite(pr.stackPosition),
  );
  if (allHavePosition) {
    return [...prs].sort((a, b) => {
      const posDiff = (a.stackPosition ?? 0) - (b.stackPosition ?? 0);
      if (posDiff !== 0) return posDiff;
      return a.number - b.number;
    });
  }

  const byNumber = new Map<number, PullRequestInfo>();
  const byHeadBranch = new Map<string, PullRequestInfo>();
  for (const pr of prs) {
    byNumber.set(pr.number, pr);
    if (pr.headBranch) byHeadBranch.set(pr.headBranch, pr);
  }

  const parentOf = new Map<number, number>();
  const childrenOf = new Map<number, PullRequestInfo[]>();
  const roots: PullRequestInfo[] = [];

  for (const pr of prs) {
    let parent: PullRequestInfo | undefined;
    if (pr.stackParentNumber && pr.stackParentNumber !== pr.number) {
      parent = byNumber.get(pr.stackParentNumber);
    }
    if (!parent && pr.baseBranch) {
      const byBranch = byHeadBranch.get(pr.baseBranch);
      if (byBranch && byBranch.number !== pr.number) {
        parent = byBranch;
      }
    }
    if (parent) {
      parentOf.set(pr.number, parent.number);
      const kids = childrenOf.get(parent.number) ?? [];
      kids.push(pr);
      childrenOf.set(parent.number, kids);
    } else {
      roots.push(pr);
    }
  }

  const sortBucket = (list: PullRequestInfo[]) =>
    list.sort((a, b) => {
      const aPos = a.stackPosition ?? Number.MAX_SAFE_INTEGER;
      const bPos = b.stackPosition ?? Number.MAX_SAFE_INTEGER;
      if (aPos !== bPos) return aPos - bPos;
      return a.number - b.number;
    });

  sortBucket(roots);
  for (const kids of childrenOf.values()) sortBucket(kids);

  const ordered: PullRequestInfo[] = [];
  const visited = new Set<number>();

  const visit = (pr: PullRequestInfo) => {
    if (visited.has(pr.number)) return;
    visited.add(pr.number);
    ordered.push(pr);
    for (const child of childrenOf.get(pr.number) ?? []) {
      visit(child);
    }
  };

  for (const root of roots) visit(root);

  // Append any cycle members deterministically so nothing is dropped.
  if (ordered.length < prs.length) {
    const remaining = prs.filter((pr) => !visited.has(pr.number));
    sortBucket(remaining);
    for (const pr of remaining) visit(pr);
  }

  return ordered;
}

function entryRank(entry: PullRequestDisplayEntry): number {
  return entry.kind === "stack"
    ? pullRequestStateRank(entry.state)
    : pullRequestStateRank(effectivePullRequestState(entry.pr));
}

function entryUpdatedMs(entry: PullRequestDisplayEntry): number {
  return entry.kind === "stack"
    ? parseTimestampMs(entry.latestUpdatedAt)
    : parseTimestampMs(entry.pr.updatedAt);
}

function entryLeadNumber(entry: PullRequestDisplayEntry): number {
  if (entry.kind === "single") return entry.pr.number;
  return entry.layers.reduce((max, pr) => Math.max(max, pr.number), 0);
}

/**
 * Group PRs sharing a `stackId` into ordered stack entries alongside standalone PRs,
 * sorted open/draft first, then merged/closed, then most recently updated
 * (`sort: "recent"` skips the state ranking).
 */
export type PullRequestSort = "status" | "recent";

export function groupPullRequestsWithStacks(
  prs: readonly PullRequestInfo[],
  sort: PullRequestSort = "status",
): PullRequestDisplayEntry[] {
  if (prs.length === 0) return [];

  // Deduplicate by canonical repo#number (or url), keeping richer metadata.
  const dedupedMap = new Map<string, PullRequestInfo>();
  for (const pr of prs) {
    const key = canonicalPrKey(pr);
    const existing = dedupedMap.get(key);
    if (!existing) {
      dedupedMap.set(key, pr);
      continue;
    }
    const existingScore =
      (existing.title ? 1 : 0) +
      (existing.stackId ? 1 : 0) +
      (existing.checksState ? 1 : 0) +
      (existing.headBranch ? 1 : 0);
    const nextScore =
      (pr.title ? 1 : 0) +
      (pr.stackId ? 1 : 0) +
      (pr.checksState ? 1 : 0) +
      (pr.headBranch ? 1 : 0);
    if (nextScore >= existingScore) {
      dedupedMap.set(key, { ...existing, ...pr });
    }
  }

  const stackBuckets = new Map<string, PullRequestInfo[]>();
  const singles: PullRequestInfo[] = [];

  for (const pr of dedupedMap.values()) {
    const stackId = pr.stackId?.trim();
    if (stackId) {
      const bucket = stackBuckets.get(stackId) ?? [];
      bucket.push(pr);
      stackBuckets.set(stackId, bucket);
    } else {
      singles.push(pr);
    }
  }

  const entries: PullRequestDisplayEntry[] = [];

  for (const [stackId, members] of stackBuckets.entries()) {
    if (members.length <= 1) {
      if (members[0]) singles.push(members[0]);
      continue;
    }
    const layers = orderStackLayers(members);
    let bestState: PullRequestState = effectivePullRequestState(layers[0]!);
    let latestUpdatedAt = layers[0]?.updatedAt;
    let latestMs = parseTimestampMs(latestUpdatedAt);

    for (const layer of layers) {
      const st = effectivePullRequestState(layer);
      if (pullRequestStateRank(st) < pullRequestStateRank(bestState)) {
        bestState = st;
      }
      const ms = parseTimestampMs(layer.updatedAt);
      if (ms > latestMs) {
        latestMs = ms;
        latestUpdatedAt = layer.updatedAt;
      }
    }

    entries.push({
      kind: "stack",
      stackId,
      repo: layers.find((l) => l.repo)?.repo,
      fullRepo: layers.find((l) => l.fullRepo)?.fullRepo,
      layers,
      state: bestState,
      latestUpdatedAt,
    });
  }

  for (const pr of singles) {
    entries.push({ kind: "single", pr });
  }

  entries.sort((a, b) => {
    if (sort === "status") {
      const rankDiff = entryRank(a) - entryRank(b);
      if (rankDiff !== 0) return rankDiff;
    }
    const timeDiff = entryUpdatedMs(b) - entryUpdatedMs(a);
    if (timeDiff !== 0) return timeDiff;
    if (a.kind === "single" && b.kind === "single") {
      return comparePrRecency(a.pr, b.pr);
    }
    return entryLeadNumber(b) - entryLeadNumber(a);
  });

  return entries;
}

/** Label for a layer chip in a PR stack (e.g. `1/3`, `2/3`, `3/3`). */
export function formatStackLayerChip(
  pr: PullRequestInfo,
  index: number,
  total: number,
): string {
  const pos =
    typeof pr.stackPosition === "number" && pr.stackPosition > 0
      ? pr.stackPosition
      : index + 1;
  const size = Math.max(pr.stackSize ?? total, total, pos);
  return `${pos}/${size}`;
}

export function countPullRequests(entries: readonly PullRequestDisplayEntry[]): number {
  let total = 0;
  for (const entry of entries) {
    total += entry.kind === "stack" ? entry.layers.length : 1;
  }
  return total;
}
