import type {
  AdminUsageDay,
  AdminUsageOverview,
  AdminUsageRange,
  AdminUsageScope,
  AdminUsageTotals,
  TelemetryEvent,
} from "@ton618/core";
import { gbText } from "../cloud/cloud-model";
import {
  formatDay,
  formatRunningTime,
  formatTokenCount,
  formatUsd,
  type UsageRangeState,
} from "../settings/usage/usage-model";
import { formatCount, formatRatio } from "./admin-format";
import type { KpiTileSpec } from "./admin-shared";

export const ADMIN_USAGE_RANGES: readonly { id: AdminUsageRange; label: string }[] = [
  { id: "24h", label: "24h" },
  { id: "7d", label: "7d" },
  { id: "30d", label: "30d" },
  { id: "all", label: "All" },
];

export const ADMIN_USAGE_SCOPES: readonly { id: AdminUsageScope; label: string }[] = [
  { id: "all", label: "All workspaces" },
  { id: "workspace", label: "This workspace" },
];

export function describeAdminUsageRange(range: AdminUsageRange): string {
  switch (range) {
    case "24h":
      return "Last 24 hours";
    case "7d":
      return "Last 7 days";
    case "30d":
      return "Last 30 days";
    case "all":
      return "All time";
  }
}

export function usageRangeStateFor(range: AdminUsageRange): UsageRangeState {
  return { range };
}

export function formatCloudMinutes(minutes: number): string {
  if (!minutes || minutes <= 0) return "—";
  return formatRunningTime(Math.round(minutes * 60));
}

export function cacheHitPercent(t: AdminUsageTotals): number {
  const prompt = t.inputTokens + t.cacheReadTokens + t.cacheWriteTokens;
  if (prompt <= 0) return 0;
  return Math.round((t.cacheReadTokens / prompt) * 100);
}

export function buildOverviewKpis(
  data: AdminUsageOverview | undefined,
  scope: AdminUsageScope,
): KpiTileSpec[] {
  const t = data?.totals;
  const usersDetail = t
    ? scope === "all"
      ? `of ${formatCount(t.totalUsers)} · ${formatCount(t.activeWorkspaces)}/${formatCount(t.totalWorkspaces)} workspaces`
      : `of ${formatCount(t.totalUsers)} in workspace`
    : undefined;

  const turnsDetail = t
    ? t.turns > 0
      ? `${formatRatio(t.successRate)} ok · ${formatCount(t.failedTurns)} failed`
      : "No turns in range"
    : undefined;

  const spendDetail = t
    ? `${formatTokenCount(t.totalTokens)} tokens · ${cacheHitPercent(t)}% cached`
    : undefined;

  const liveParts: string[] = [];
  let meteredLine: string | undefined;
  if (t) {
    if (t.pausedSandboxes > 0) liveParts.push(`${formatCount(t.pausedSandboxes)} paused`);
    if (t.liveMemoryMb > 0) liveParts.push(`${gbText(t.liveMemoryMb)} GB RAM`);
    if (t.cloudMinutes > 0) {
      meteredLine =
        t.cloudCostUsd > 0
          ? `${formatCloudMinutes(t.cloudMinutes)} · ${formatUsd(t.cloudCostUsd)}`
          : `${formatCloudMinutes(t.cloudMinutes)} in range`;
    }
  }
  const cloudDetail = t
    ? liveParts.length > 0
      ? liveParts.join(" · ")
      : meteredLine ?? "No active sandboxes"
    : undefined;
  const cloudDetail2 = t && liveParts.length > 0 ? meteredLine : undefined;

  return [
    {
      key: "users",
      label: "Active users",
      value: t ? t.activeUsers : null,
      format: formatCount,
      detail: usersDetail,
    },
    {
      key: "turns",
      label: "Turns",
      value: t ? t.turns : null,
      format: formatCount,
      detail: turnsDetail,
      tone: t && t.turns > 0 && t.successRate < 0.8 ? "danger" : "default",
    },
    {
      key: "spend",
      label: "Model spend",
      value: t ? t.modelSpendUsd : null,
      format: formatUsd,
      detail: spendDetail,
    },
    {
      key: "sandboxes",
      label: "Running sandboxes",
      value: t ? t.runningSandboxes : null,
      format: formatCount,
      detail: cloudDetail,
      detail2: cloudDetail2,
    },
  ];
}

export function describeAdminDay(pt: AdminUsageDay): string {
  const parts = [
    formatDay(pt.day),
    `${formatCount(pt.turns)} ${pt.turns === 1 ? "turn" : "turns"}`,
  ];
  if (pt.tokens > 0) parts.push(`${formatTokenCount(pt.tokens)} tokens`);
  if (pt.modelSpendUsd > 0) parts.push(formatUsd(pt.modelSpendUsd));
  if (pt.cloudMinutes > 0) parts.push(`${formatCloudMinutes(pt.cloudMinutes)} cloud`);
  if (pt.failedTurns > 0) parts.push(`${formatCount(pt.failedTurns)} failed`);
  return parts.join(" · ");
}

/** Short human message for a telemetry event (falls back to its type). */
export function eventMessage(ev: TelemetryEvent): string {
  const data = ev.data ?? {};
  for (const key of ["message", "error", "reason", "detail", "code"]) {
    const v = data[key];
    if (typeof v === "string" && v.trim()) return v;
  }
  return ev.type;
}
