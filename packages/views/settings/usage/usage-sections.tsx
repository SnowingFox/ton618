import * as React from "react";
import type { UsageBreakdownRow, UsageDailyPoint, UsageTotals } from "@ton618/core";
import { HarnessLogo, ModelLogo } from "@ton618/ui";
import {
  cacheHitRate,
  fillDailySeries,
  formatDay,
  formatTokenCount,
  formatUsd,
  tokenMix,
  type MixSegment,
  type UsageRangeState,
} from "./usage-model";
import { DailyCard, MixCard, ShareCard } from "./usage-parts";

const MIX_SHADE: Record<MixSegment["key"], string> = {
  input: "bg-foreground/90",
  output: "bg-foreground/60",
  cacheWrite: "bg-foreground/40",
  cacheRead: "bg-foreground/20",
  reasoning: "bg-foreground/10",
};

export const TokenMixCard = React.memo(function TokenMixCard({
  totals,
}: {
  totals: UsageTotals | undefined;
}): React.JSX.Element {
  const segments = React.useMemo(() => (totals ? tokenMix(totals) : []), [totals]);
  const parts = (["input", "output", "cacheRead", "cacheWrite", "reasoning"] as const)
    .map((key) => segments.find((s) => s.key === key))
    .filter((s): s is MixSegment => Boolean(s))
    .map((s) => ({
      key: s.key,
      label: s.label,
      share: s.value > 0 ? s.share : 0,
      text: formatTokenCount(s.value),
      title: `${s.label}: ${s.value.toLocaleString()} tokens`,
      shade: MIX_SHADE[s.key],
    }));
  return (
    <MixCard
      title="Token mix"
      aside={totals ? `${Math.round(cacheHitRate(totals) * 100)}% cache hit` : undefined}
      parts={parts}
    />
  );
});

export const DailyActivityCard = React.memo(function DailyActivityCard({
  daily,
  rangeState,
  rangeLabel,
}: {
  daily: readonly UsageDailyPoint[];
  rangeState: UsageRangeState;
  rangeLabel: string;
}): React.JSX.Element {
  const series = React.useMemo(() => fillDailySeries(daily, rangeState), [daily, rangeState]);
  const days = React.useMemo(
    () => series.map((p) => ({ day: p.day, value: p.totalTokens, intensity: p.intensity })),
    [series],
  );
  return (
    <DailyCard
      days={days}
      heatLabel="Daily token heatmap"
      empty="No activity in this range."
      rangeLabel={rangeLabel}
      describe={(day) => {
        const p = series.find((x) => x.day === day)!;
        return `${formatDay(day)} · ${formatTokenCount(p.totalTokens)} tokens · ${formatUsd(p.costUsd)} · ${p.turns} turns`;
      }}
    />
  );
});

export const BreakdownCard = React.memo(function BreakdownCard({
  title,
  rows,
  kind,
  labelFor,
}: {
  title: string;
  rows: readonly UsageBreakdownRow[];
  kind: "harness" | "model";
  labelFor?: (row: UsageBreakdownRow) => string;
}): React.JSX.Element {
  const total = rows.reduce((acc, r) => acc + r.tokens, 0);
  return (
    <ShareCard
      title={title}
      empty="No usage yet."
      first={6}
      rows={rows.map((row) => {
        const label = labelFor ? labelFor(row) : row.label;
        return {
          key: row.key,
          icon:
            kind === "harness" ? (
              <HarnessLogo harness={row.key as never} size={13} className="shrink-0" />
            ) : (
              <ModelLogo model={`${row.key} ${label}`} size={13} mono className="shrink-0" />
            ),
          label: (
            <span className="min-w-0 truncate text-foreground" title={row.key}>
              {label}
            </span>
          ),
          values: (
            <>
              <span className="ml-auto shrink-0 text-muted-foreground-2 tabular-nums">{formatTokenCount(row.tokens)}</span>
              <span className="w-14 shrink-0 text-right text-foreground tabular-nums">{formatUsd(row.costUsd)}</span>
            </>
          ),
          share: total > 0 ? row.tokens / total : 0,
          sub: `${row.turns} turns · ${row.sessions} ${row.sessions === 1 ? "session" : "sessions"}`,
        };
      })}
    />
  );
});
