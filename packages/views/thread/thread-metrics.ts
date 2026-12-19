import type {
  DiffFileSummary,
  GitStatusAndDiff,
  ThreadUsageSummary,
  TurnRecord,
  TurnUsage,
} from "@galaxia/core";
import { parseUnifiedDiff } from "@galaxia/ui";

export interface ModelUsageBreakdown {
  modelKey: string;
  routeId?: string;
  totalTokens: number;
  costUsd: number;
  turnCount: number;
}

export interface ThreadUsageTotals {
  totalTokens: number;
  inputTokens: number;
  outputTokens: number;
  cacheReadTokens: number;
  cacheWriteTokens: number;
  reasoningTokens: number;
  totalCostUsd: number;
  turnCount: number;
  cacheHitPercent?: number;
  byModel: ModelUsageBreakdown[];
}

export function usageTotalTokens(usage: TurnUsage | undefined): number {
  if (!usage) return 0;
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
 * Aggregate token and USD cost totals for a thread across its turns, preferring
 * server-provided full-thread `serverUsageTotals` when paginated, and falling
 * back to `thread.lastUsage` / `thread.totalCostUsd` when per-turn records are
 * not yet populated.
 */
export function computeThreadUsageTotals(
  turns: readonly TurnRecord[],
  fallbackLastUsage?: TurnUsage,
  fallbackTotalCostUsd?: number,
  fallbackModelKey?: string,
  fallbackRouteId?: string,
  serverUsageTotals?: ThreadUsageSummary,
): ThreadUsageTotals {
  let inputTokens = 0;
  let outputTokens = 0;
  let cacheReadTokens = 0;
  let cacheWriteTokens = 0;
  let reasoningTokens = 0;
  let totalTokens = 0;
  let summedCost = 0;
  let turnsWithUsage = 0;

  const modelMap = new Map<string, ModelUsageBreakdown>();

  for (const turn of turns) {
    const u = turn.usage;
    if (!u) continue;
    turnsWithUsage += 1;
    const turnTokens = usageTotalTokens(u);
    const turnCost = u.costUsd ?? 0;

    inputTokens += u.inputTokens ?? 0;
    outputTokens += u.outputTokens ?? 0;
    cacheReadTokens += u.cacheReadTokens ?? 0;
    cacheWriteTokens += u.cacheWriteTokens ?? 0;
    reasoningTokens += u.reasoningTokens ?? 0;
    totalTokens += turnTokens;
    summedCost += turnCost;

    const modelKey = turn.modelKey?.trim() || fallbackModelKey?.trim();
    if (modelKey) {
      const existing = modelMap.get(modelKey);
      if (existing) {
        existing.totalTokens += turnTokens;
        existing.costUsd += turnCost;
        existing.turnCount += 1;
        if (!existing.routeId && turn.routeId) {
          existing.routeId = turn.routeId;
        }
      } else {
        modelMap.set(modelKey, {
          modelKey,
          ...(turn.routeId ? { routeId: turn.routeId } : {}),
          totalTokens: turnTokens,
          costUsd: turnCost,
          turnCount: 1,
        });
      }
    }
  }

  // Prefer server-computed full-thread usage totals when available and at least as
  // complete as the currently-loaded client turn window (e.g. paginated threads).
  // Also fold in any newer turns that completed over WebSocket after the server snapshot
  // (identified by turnIndex > serverUsageTotals.turnCount) so live totals never freeze.
  if (
    serverUsageTotals &&
    (serverUsageTotals.totalTokens >= totalTokens ||
      serverUsageTotals.turnCount > turns.length)
  ) {
    let sInput = serverUsageTotals.inputTokens ?? 0;
    let sOutput = serverUsageTotals.outputTokens ?? 0;
    let sCacheRead = serverUsageTotals.cacheReadTokens ?? 0;
    let sCacheWrite = serverUsageTotals.cacheWriteTokens ?? 0;
    let sReasoning = serverUsageTotals.reasoningTokens ?? 0;
    let sTotal = serverUsageTotals.totalTokens ?? 0;
    let sCost = serverUsageTotals.totalCostUsd ?? 0;
    let sTurnCount = serverUsageTotals.turnCount ?? 0;

    const mergedModels = new Map<string, ModelUsageBreakdown>();
    for (const m of serverUsageTotals.byModel ?? []) {
      mergedModels.set(m.modelKey, {
        modelKey: m.modelKey,
        ...(m.routeId ? { routeId: m.routeId } : {}),
        totalTokens: m.totalTokens,
        costUsd: m.costUsd,
        turnCount: m.turnCount,
      });
    }

    const snapshotTurnCap = serverUsageTotals.turnCount ?? 0;
    if (snapshotTurnCap > 0) {
      for (const turn of turns) {
        if (
          !turn.usage ||
          typeof turn.turnIndex !== "number" ||
          turn.turnIndex <= snapshotTurnCap
        ) {
          continue;
        }
        const u = turn.usage;
        const turnTokens = usageTotalTokens(u);
        const turnCost = u.costUsd ?? 0;
        sInput += u.inputTokens ?? 0;
        sOutput += u.outputTokens ?? 0;
        sCacheRead += u.cacheReadTokens ?? 0;
        sCacheWrite += u.cacheWriteTokens ?? 0;
        sReasoning += u.reasoningTokens ?? 0;
        sTotal += turnTokens;
        sCost += turnCost;
        sTurnCount += 1;
        const modelKey = turn.modelKey?.trim() || fallbackModelKey?.trim();
        if (modelKey) {
          const existing = mergedModels.get(modelKey);
          if (existing) {
            existing.totalTokens += turnTokens;
            existing.costUsd += turnCost;
            existing.turnCount += 1;
          } else {
            mergedModels.set(modelKey, {
              modelKey,
              ...(turn.routeId ? { routeId: turn.routeId } : {}),
              totalTokens: turnTokens,
              costUsd: turnCost,
              turnCount: 1,
            });
          }
        }
      }
    }

    const finalCost = Math.max(sCost, summedCost, fallbackTotalCostUsd ?? 0);
    const promptTokens = sCacheRead + sInput + sCacheWrite;
    const cacheHitPercent =
      promptTokens > 0
        ? Math.round((sCacheRead / promptTokens) * 100)
        : undefined;
    const byModel: ModelUsageBreakdown[] = Array.from(mergedModels.values()).sort(
      (a, b) =>
        b.totalTokens - a.totalTokens ||
        b.costUsd - a.costUsd ||
        a.modelKey.localeCompare(b.modelKey),
    );
    return {
      totalTokens: sTotal,
      inputTokens: sInput,
      outputTokens: sOutput,
      cacheReadTokens: sCacheRead,
      cacheWriteTokens: sCacheWrite,
      reasoningTokens: sReasoning,
      totalCostUsd: finalCost,
      turnCount: Math.max(sTurnCount, turns.length),
      ...(cacheHitPercent !== undefined ? { cacheHitPercent } : {}),
      byModel,
    };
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

  let byModel: ModelUsageBreakdown[];
  if (modelMap.size > 0) {
    byModel = Array.from(modelMap.values()).sort(
      (a, b) =>
        b.totalTokens - a.totalTokens ||
        b.costUsd - a.costUsd ||
        a.modelKey.localeCompare(b.modelKey),
    );
  } else if (
    turnsWithUsage === 0 &&
    fallbackLastUsage &&
    (totalTokens > 0 || totalCostUsd > 0)
  ) {
    const lastTurnWithModel = [...turns]
      .reverse()
      .find((t) => Boolean(t.modelKey?.trim()));
    const modelKey =
      fallbackModelKey?.trim() || lastTurnWithModel?.modelKey?.trim();
    const routeId =
      fallbackRouteId?.trim() || lastTurnWithModel?.routeId?.trim() || undefined;
    byModel = modelKey
      ? [
          {
            modelKey,
            ...(routeId ? { routeId } : {}),
            totalTokens,
            costUsd: totalCostUsd,
            turnCount: turns.length > 0 ? turns.length : 1,
          },
        ]
      : [];
  } else {
    byModel = [];
  }

  const promptTokens = cacheReadTokens + inputTokens + cacheWriteTokens;
  const cacheHitPercent =
    promptTokens > 0
      ? Math.round((cacheReadTokens / promptTokens) * 100)
      : undefined;

  return {
    totalTokens,
    inputTokens,
    outputTokens,
    cacheReadTokens,
    cacheWriteTokens,
    reasoningTokens,
    totalCostUsd,
    turnCount: turns.length,
    ...(cacheHitPercent !== undefined ? { cacheHitPercent } : {}),
    byModel,
  };
}

/**
 * Captain team usage: the captain's own usage plus every crew thread's all-turn summary
 * (archived crew included, and an optional in-flight crew turn the summaries don't hold yet).
 * Models are merged across the team so the Breakdown tab matches the team total.
 */
export function combineCaptainUsage(
  own: ThreadUsageTotals,
  crew: readonly { id?: string; usageSummary?: ThreadUsageSummary }[],
): ThreadUsageTotals {
  let inputTokens = own.inputTokens;
  let outputTokens = own.outputTokens;
  let cacheReadTokens = own.cacheReadTokens;
  let cacheWriteTokens = own.cacheWriteTokens;
  let reasoningTokens = own.reasoningTokens;
  let totalTokens = own.totalTokens;
  let totalCostUsd = own.totalCostUsd;
  let turnCount = own.turnCount;
  const models = new Map<string, ModelUsageBreakdown>();
  for (const m of own.byModel) {
    models.set(m.modelKey, { ...m });
  }
  for (const member of crew) {
    const s = member.usageSummary;
    if (!s) continue;
    inputTokens += s.inputTokens ?? 0;
    outputTokens += s.outputTokens ?? 0;
    cacheReadTokens += s.cacheReadTokens ?? 0;
    cacheWriteTokens += s.cacheWriteTokens ?? 0;
    reasoningTokens += s.reasoningTokens ?? 0;
    totalTokens += s.totalTokens ?? 0;
    totalCostUsd += s.totalCostUsd ?? 0;
    turnCount += s.turnCount ?? 0;
    for (const m of s.byModel ?? []) {
      const existing = models.get(m.modelKey);
      if (existing) {
        existing.totalTokens += m.totalTokens ?? 0;
        existing.costUsd += m.costUsd ?? 0;
        existing.turnCount += m.turnCount ?? 0;
        if (!existing.routeId && m.routeId) existing.routeId = m.routeId;
      } else {
        models.set(m.modelKey, {
          modelKey: m.modelKey,
          ...(m.routeId ? { routeId: m.routeId } : {}),
          totalTokens: m.totalTokens ?? 0,
          costUsd: m.costUsd ?? 0,
          turnCount: m.turnCount ?? 0,
        });
      }
    }
  }
  const promptTokens = cacheReadTokens + inputTokens + cacheWriteTokens;
  const cacheHitPercent =
    promptTokens > 0 ? Math.round((cacheReadTokens / promptTokens) * 100) : undefined;
  const byModel = Array.from(models.values()).sort(
    (a, b) =>
      b.totalTokens - a.totalTokens ||
      b.costUsd - a.costUsd ||
      a.modelKey.localeCompare(b.modelKey),
  );
  return {
    inputTokens,
    outputTokens,
    cacheReadTokens,
    cacheWriteTokens,
    reasoningTokens,
    totalTokens,
    totalCostUsd,
    turnCount,
    ...(cacheHitPercent !== undefined ? { cacheHitPercent } : {}),
    byModel,
  };
}

const MODEL_TOKEN_OVERRIDES: Record<string, string> = {
  gpt: "GPT",
  glm: "GLM",
  claude: "Claude",
  opus: "Opus",
  sonnet: "Sonnet",
  haiku: "Haiku",
  gemini: "Gemini",
  deepseek: "DeepSeek",
  qwen: "Qwen",
  kimi: "Kimi",
  grok: "Grok",
  minimax: "MiniMax",
  mistral: "Mistral",
  codex: "Codex",
  pro: "Pro",
  flash: "Flash",
  mini: "Mini",
  nano: "Nano",
  max: "Max",
  turbo: "Turbo",
  thinking: "Thinking",
  preview: "Preview",
  coder: "Coder",
  composer: "Composer",
};

/**
 * Format a raw model key (`claude-2/claude-opus-4-6`, `cursor/gpt-5.2-codex`)
 * into a clean display label (`Claude Opus 4.6`, `GPT-5.2 Codex`).
 */
export function formatModelDisplayName(modelKey: string): string {
  const trimmed = modelKey.trim();
  if (!trimmed) return "Unknown";

  const rawBase = trimmed.includes("/")
    ? trimmed.slice(trimmed.lastIndexOf("/") + 1)
    : trimmed;

  const withoutDate = rawBase.replace(/[-@]\d{8}$/, "");
  if (!withoutDate) return rawBase;

  const tagMatch = /^(.+?)(\[[^\]]+\])$/.exec(withoutDate);
  const core = tagMatch ? tagMatch[1]! : withoutDate;
  const tag = tagMatch ? tagMatch[2]! : "";

  const normalized = core.replace(/(^|-)(\d+)-(\d+)(?=-|$)/g, "$1$2.$3");
  const parts = normalized.split("-").filter(Boolean);
  if (parts.length === 0) return withoutDate;

  const formatted: string[] = [];
  for (let i = 0; i < parts.length; i += 1) {
    const part = parts[i]!;
    const lower = part.toLowerCase();

    if (lower === "gpt" && i + 1 < parts.length) {
      formatted.push(`GPT-${parts[i + 1]}`);
      i += 1;
      continue;
    }

    if (/^o\d+$/.test(lower)) {
      formatted.push(lower);
      continue;
    }

    if (/^[rvk]\d+(?:\.\d+)?$/.test(lower)) {
      formatted.push(lower.toUpperCase());
      continue;
    }

    const override = MODEL_TOKEN_OVERRIDES[lower];
    if (override) {
      formatted.push(override);
      continue;
    }

    if (/^\d/.test(part)) {
      formatted.push(part);
    } else {
      formatted.push(part.charAt(0).toUpperCase() + part.slice(1));
    }
  }

  const label = formatted.join(" ");
  return tag ? `${label} ${tag}` : label;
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
