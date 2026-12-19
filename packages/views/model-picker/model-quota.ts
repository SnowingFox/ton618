import type { ModelCatalogEntry, QuotaStatus, QuotaWindow } from "@galaxia/core";

/**
 * Which account/quota a catalog entry draws from:
 * - subscription routes (`subscription:claude`) → the CLI-probed subscription
 * - Magpie routes → the upstream channel in the key prefix (`codex/…`, `cursor/…`)
 * - anything else → the model provider
 */
function quotaSelector(model: ModelCatalogEntry): {
  provider: string;
  sources?: readonly string[];
} | null {
  if (model.routeKind === "subscription") {
    const service = model.routeId.split(":")[1] ?? model.provider;
    return { provider: service.toLowerCase(), sources: ["cli", "live"] };
  }
  if (model.routeKind === "magpie") {
    const slash = model.key.indexOf("/");
    if (slash <= 0) return null;
    return { provider: model.key.slice(0, slash).toLowerCase(), sources: ["magpie"] };
  }
  return { provider: model.provider.toLowerCase() };
}

export function matchQuotaForModel(
  model: ModelCatalogEntry,
  quotas: readonly QuotaStatus[],
  targetId?: string | null,
): QuotaStatus | undefined {
  const selector = quotaSelector(model);
  if (!selector) return undefined;
  const candidates = quotas.filter(
    (q) =>
      q.provider.toLowerCase() === selector.provider &&
      (!selector.sources || selector.sources.includes(q.source)),
  );
  if (candidates.length === 0) return undefined;
  const onTarget = targetId
    ? candidates.filter((q) => q.targetId === targetId)
    : [];
  const pool = onTarget.length > 0 ? onTarget : candidates;
  return pool.find((q) => q.windows.length > 0) ?? pool[0];
}

export interface ResolvedQuotaRows {
  rows: { id: string; label: string; leftPercent: number }[];
  earliestReset?: string;
}

/** Order 5h / 7d windows first, then any other windows (max 2). */
export function resolveQuotaRows(quota?: QuotaStatus): ResolvedQuotaRows {
  if (!quota || quota.windows.length === 0) return { rows: [] };
  const is5h = (w: QuotaWindow) =>
    w.windowMinutes === 300 || /(^|\b)5h\b/i.test(w.id) || /(^|\b)5h\b/i.test(w.label);
  const is7d = (w: QuotaWindow) =>
    w.windowMinutes === 10080 ||
    /(^|\b)7d\b/i.test(w.id) ||
    /(^|\b)7d\b|week/i.test(w.label);
  const fiveHour = quota.windows.find(is5h);
  const sevenDay = quota.windows.find(is7d);
  const ordered: QuotaWindow[] = [];
  if (fiveHour) ordered.push(fiveHour);
  if (sevenDay) ordered.push(sevenDay);
  for (const w of quota.windows) {
    if (ordered.length >= 3) break;
    if (w !== fiveHour && w !== sevenDay) ordered.push(w);
  }

  let earliestReset: string | undefined;
  let earliestMs = Number.POSITIVE_INFINITY;
  for (const w of ordered) {
    if (!w.resetsAt) continue;
    const ms = Date.parse(w.resetsAt);
    if (!Number.isNaN(ms) && ms < earliestMs) {
      earliestMs = ms;
      earliestReset = w.resetsAt;
    }
  }

  return {
    rows: ordered.map((w) => ({
      id: w.id,
      label: w.label,
      leftPercent: Math.round(Math.max(0, Math.min(100, w.leftPercent))),
    })),
    earliestReset,
  };
}
