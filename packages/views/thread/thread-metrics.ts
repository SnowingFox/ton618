import type {
  DiffFileSummary,
  GitStatusAndDiff,
  TurnRecord,
  TurnUsage,
} from "@ton618/core";
import { parseUnifiedDiff } from "@ton618/ui";

export interface ThreadUsageTotals {
  totalTokens: number;
  inputTokens: number;
  outputTokens: number;
  cacheReadTokens: number;
  cacheWriteTokens: number;
  reasoningTokens: number;
  totalCostUsd: number;
  turnCount: number;
}

function usageTotalTokens(usage: TurnUsage): number {
  if (typeof usage.totalTokens === "number" && usage.totalTokens > 0) {
    return usage.totalTokens;
  }
  return (
    (usage.inputTokens ?? 0) +
    (usage.outputTokens ?? 0) +
    (usage.cacheReadTokens ?? 0) +
    (usage.cacheWriteTokens ?? 0)
  );
}

/**
 * Aggregate token and USD cost totals for a thread across its turns, falling
 * back to `thread.lastUsage` / `thread.totalCostUsd` when per-turn records are
 * not yet populated.
 */
export function computeThreadUsageTotals(
  turns: readonly TurnRecord[],
  fallbackLastUsage?: TurnUsage,
  fallbackTotalCostUsd?: number,
): ThreadUsageTotals {
  let inputTokens = 0;
  let outputTokens = 0;
  let cacheReadTokens = 0;
  let cacheWriteTokens = 0;
  let reasoningTokens = 0;
  let totalTokens = 0;
  let summedCost = 0;
  let turnsWithUsage = 0;

  for (const turn of turns) {
    const u = turn.usage;
    if (!u) continue;
    turnsWithUsage += 1;
    inputTokens += u.inputTokens ?? 0;
    outputTokens += u.outputTokens ?? 0;
    cacheReadTokens += u.cacheReadTokens ?? 0;
    cacheWriteTokens += u.cacheWriteTokens ?? 0;
    reasoningTokens += u.reasoningTokens ?? 0;
    totalTokens += usageTotalTokens(u);
    summedCost += u.costUsd ?? 0;
  }

  if (turnsWithUsage === 0 && fallbackLastUsage) {
    inputTokens = fallbackLastUsage.inputTokens ?? 0;
    outputTokens = fallbackLastUsage.outputTokens ?? 0;
    cacheReadTokens = fallbackLastUsage.cacheReadTokens ?? 0;
    cacheWriteTokens = fallbackLastUsage.cacheWriteTokens ?? 0;
    reasoningTokens = fallbackLastUsage.reasoningTokens ?? 0;
    totalTokens = usageTotalTokens(fallbackLastUsage);
    summedCost = fallbackLastUsage.costUsd ?? 0;
  }

  const totalCostUsd = Math.max(summedCost, fallbackTotalCostUsd ?? 0);

  return {
    totalTokens,
    inputTokens,
    outputTokens,
    cacheReadTokens,
    cacheWriteTokens,
    reasoningTokens,
    totalCostUsd,
    turnCount: turns.length,
  };
}

/**
 * Compact header cost formatting (`$0`, `<$0.01`, `$0.39`, `$12.43`, `$125`).
 */
export function formatCompactCost(costUsd?: number): string {
  if (!costUsd || !Number.isFinite(costUsd) || costUsd <= 0) return "$0";
  if (costUsd < 0.01) return "<$0.01";
  if (costUsd >= 100) return `$${Math.round(costUsd)}`;
  return `$${costUsd.toFixed(2)}`;
}

/**
 * Count paired modified lines in a unified diff patch: for each contiguous
 * deletion block immediately followed by an addition block, `min(dels, adds)`
 * lines represent in-place edits (`~N` modified line count).
 */
export function countPairedModifiedLines(patch: string | undefined): number {
  if (!patch) return 0;
  const lines = parseUnifiedDiff(patch);
  let modified = 0;
  let i = 0;
  while (i < lines.length) {
    if (lines[i]?.type !== "del") {
      i += 1;
      continue;
    }
    let delRun = 0;
    while (i < lines.length && lines[i]?.type === "del") {
      delRun += 1;
      i += 1;
    }
    let addRun = 0;
    while (i < lines.length && lines[i]?.type === "add") {
      addRun += 1;
      i += 1;
    }
    if (addRun > 0) {
      modified += Math.min(delRun, addRun);
    }
  }
  return modified;
}

export interface DiffChangeStats {
  additions: number;
  deletions: number;
  modified: number;
  fileCount: number;
  hasChanges: boolean;
}

export function computeFileDiffStats(diff: DiffFileSummary): {
  additions: number;
  deletions: number;
  modified: number;
} {
  return {
    additions: diff.additions ?? 0,
    deletions: diff.deletions ?? 0,
    modified: countPairedModifiedLines(diff.patch),
  };
}

export function computeGitChangeStats(
  git: GitStatusAndDiff | undefined,
): DiffChangeStats {
  if (!git) {
    return {
      additions: 0,
      deletions: 0,
      modified: 0,
      fileCount: 0,
      hasChanges: false,
    };
  }
  const additions = git.totalAdditions ?? 0;
  const deletions = git.totalDeletions ?? 0;
  let modified = 0;
  for (const diff of git.diffs ?? []) {
    modified += countPairedModifiedLines(diff.patch);
  }
  const fileCount = Math.max(git.files?.length ?? 0, git.diffs?.length ?? 0);
  return {
    additions,
    deletions,
    modified,
    fileCount,
    hasChanges: additions > 0 || deletions > 0 || fileCount > 0,
  };
}
