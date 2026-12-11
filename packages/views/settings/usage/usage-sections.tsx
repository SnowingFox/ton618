import * as React from "react";
import { ArrowRight, Cloud } from "lucide-react";
import type {
  BillingAccount,
  BillingUsageBucket,
  UsageBreakdownRow,
  UsageDailyPoint,
  UsageTotals,
} from "@ton618/core";
import {
  HarnessLogo,
  ProviderLogo,
  Skeleton,
  cn,
  formatDuration,
} from "@ton618/ui";
import {
  formatCount,
  formatDate,
  formatMicros,
} from "../../admin/admin-format";
import { AppLink } from "../../navigation";
import {
  buildHeatmapWeeks,
  cacheHitRate,
  fillDailySeries,
  formatDay,
  formatTokenCount,
  formatUsd,
  tokenMix,
  type HeatCell,
  type MixSegment,
  type UsageRangeState,
} from "./usage-model";

function formatAwakeSeconds(seconds: number | undefined | null): string {
  const s = Math.max(0, Math.round(seconds ?? 0));
  if (s === 0) return "0s";
  return formatDuration(s * 1000);
}

// ---------------------------------------------------------------------------
// Frame
// ---------------------------------------------------------------------------

export function UsageCard({
  title,
  aside,
  className,
  children,
}: {
  title: React.ReactNode;
  aside?: React.ReactNode;
  className?: string;
  children: React.ReactNode;
}): React.JSX.Element {
  return (
    <section
      className={cn(
        "flex min-w-0 flex-col gap-3 rounded-[var(--radius-card)] border-[0.5px] border-card-hairline bg-card p-4 shadow-card",
        className,
      )}
    >
      <div className="flex min-h-5 items-center justify-between gap-3">
        <h3 className="text-label font-medium text-foreground">{title}</h3>
        {aside && (
          <div className="min-w-0 truncate text-caption text-muted-foreground-2 tabular-nums">
            {aside}
          </div>
        )}
      </div>
      {children}
    </section>
  );
}

// ---------------------------------------------------------------------------
// Stat cards
// ---------------------------------------------------------------------------

export const UsageStatGrid = React.memo(function UsageStatGrid({
  totals,
  loading,
  machineTotals,
  machineLoading = false,
}: {
  totals: UsageTotals | undefined;
  loading: boolean;
  machineTotals?: BillingUsageBucket;
  machineLoading?: boolean;
}): React.JSX.Element {
  const hit = totals ? cacheHitRate(totals) : 0;
  const awakeSecs = machineTotals?.awakeSeconds ?? 0;
  const overageMicros = machineTotals?.machineMicros ?? 0;
  const machineSub = machineTotals
    ? `${formatAwakeSeconds(awakeSecs)} awake${
        overageMicros > 0 ? ` · ${formatMicros(overageMicros)} overage` : ""
      }`
    : undefined;

  const stats: {
    label: string;
    value: string;
    sub?: string;
    tileLoading: boolean;
  }[] = [
    {
      label: "Tokens",
      value: formatTokenCount(totals?.totalTokens),
      sub: totals ? `${formatTokenCount(totals.outputTokens)} output` : undefined,
      tileLoading: loading,
    },
    {
      label: "Cost",
      value: formatUsd(totals?.totalCostUsd),
      sub:
        totals && totals.turnCount > 0
          ? `${formatUsd(totals.totalCostUsd / totals.turnCount)} / turn`
          : undefined,
      tileLoading: loading,
    },
    {
      label: "Turns",
      value: String(totals?.turnCount ?? 0),
      tileLoading: loading,
    },
    {
      label: "Sessions",
      value: String(totals?.threadCount ?? 0),
      tileLoading: loading,
    },
    {
      label: "Cache hit",
      value: `${Math.round(hit * 100)}%`,
      sub: totals ? `${formatTokenCount(totals.cacheReadTokens)} cached` : undefined,
      tileLoading: loading,
    },
    {
      label: "Cloud machine time",
      value: `${formatCount(machineTotals?.machineMinutes ?? 0)} m-min`,
      sub: machineSub,
      tileLoading: machineLoading,
    },
  ];
  return (
    <div className="grid grid-cols-1 gap-px overflow-hidden rounded-[var(--radius-card)] border-[0.5px] border-card-hairline bg-border-1 shadow-card @2xs:grid-cols-2 @2xl:grid-cols-3 @4xl:grid-cols-6">
      {stats.map((stat) => (
        <div key={stat.label} className="flex min-w-0 flex-col gap-1 bg-card px-4 py-3">
          <span className="text-micro text-muted-foreground-2">{stat.label}</span>
          {stat.tileLoading ? (
            <Skeleton className="h-6 w-20" />
          ) : (
            <span className="truncate text-title font-semibold tracking-[-0.02em] text-foreground tabular-nums">
              {stat.value}
            </span>
          )}
          <span className="h-4 truncate text-micro text-muted-foreground-3 tabular-nums">
            {stat.tileLoading ? "" : (stat.sub ?? "")}
          </span>
        </div>
      ))}
    </div>
  );
});

// ---------------------------------------------------------------------------
// Cloud machine allowance (current billing period)
// ---------------------------------------------------------------------------

export const CloudMachineAllowanceCard = React.memo(
  function CloudMachineAllowanceCard({
    account,
    loading,
  }: {
    account: BillingAccount | undefined;
    loading: boolean;
  }): React.JSX.Element {
    const included = account?.machineMinutesIncluded ?? 0;
    const used = account?.machineMinutesUsed ?? 0;
    const share = included > 0 ? Math.min(1, Math.max(0, used / included)) : 0;
    const remaining = Math.max(0, included - used);
    const memoryCapGb =
      account?.plan.memoryCapGb && account.plan.memoryCapGb > 0
        ? account.plan.memoryCapGb
        : account && account.balanceMicros > 0
          ? 128
          : 0;
    const awakeMemoryGb = account?.awakeMemoryGb ?? 0;
    const memoryShare =
      memoryCapGb > 0 ? Math.min(1, Math.max(0, awakeMemoryGb / memoryCapGb)) : 0;

    const barTone =
      share >= 0.9
        ? "bg-destructive"
        : share >= 0.75
          ? "bg-warning"
          : "bg-foreground/75";

    return (
      <UsageCard
        title="Cloud machine allowance"
        aside={
          <AppLink
            to="/settings/billing"
            className="inline-flex shrink-0 items-center gap-1 whitespace-nowrap text-caption text-muted-foreground-2 transition-colors hover:text-foreground"
          >
            <span>Billing</span>
            <ArrowRight className="size-3 shrink-0" />
          </AppLink>
        }
      >
        <div className="flex flex-col gap-2.5">
          <div className="flex items-baseline gap-1.5 tabular-nums">
            {loading ? (
              <Skeleton className="h-6 w-28" />
            ) : (
              <span className="text-title font-semibold tracking-[-0.02em] text-foreground">
                {formatCount(used)}
              </span>
            )}
            <span className="truncate text-caption text-muted-foreground-2">
              {loading
                ? ""
                : included > 0
                  ? `of ${formatCount(included)} m-min used`
                  : "m-min · pay-as-you-go balance"}
            </span>
            {!loading && included > 0 && (
              <span
                className={cn(
                  "ml-auto shrink-0 text-caption tabular-nums",
                  share >= 0.9 ? "text-destructive" : "text-muted-foreground-1",
                )}
              >
                {Math.round(share * 100)}%
              </span>
            )}
          </div>

          <div className="h-1.5 w-full overflow-hidden rounded-full bg-secondary">
            <div
              className={cn(
                "h-full rounded-full transition-[width] duration-700 ease-out",
                loading ? "bg-transparent" : barTone,
              )}
              style={{ width: `${included > 0 ? Math.min(100, share * 100) : 0}%` }}
            />
          </div>

          <div className="flex flex-wrap items-center justify-between gap-2 text-micro text-muted-foreground-2 tabular-nums">
            {loading ? (
              <Skeleton className="h-3.5 w-44" />
            ) : (
              <>
                <span>
                  {included > 0
                    ? `${formatCount(remaining)} m-min left · resets ${formatDate(account?.periodEnd)}`
                    : account
                      ? `${account.plan.name} plan · balance ${formatMicros(account.balanceMicros)}`
                      : "Billing data unavailable"}
                </span>
                <span className="inline-flex items-center gap-1.5">
                  <span className="h-1 w-10 overflow-hidden rounded-full bg-secondary">
                    <span
                      className={cn(
                        "block h-full rounded-full",
                        memoryShare >= 0.9
                          ? "bg-destructive"
                          : "bg-foreground/65",
                      )}
                      style={{ width: `${memoryShare * 100}%` }}
                    />
                  </span>
                  <span>
                    {formatCount(awakeMemoryGb)} / {formatCount(memoryCapGb)} GB awake
                  </span>
                </span>
              </>
            )}
          </div>
        </div>
      </UsageCard>
    );
  },
);

// ---------------------------------------------------------------------------
// Token mix
// ---------------------------------------------------------------------------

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
  const hasData = segments.some((s) => s.value > 0);
  const ordered = (["input", "output", "cacheRead", "cacheWrite", "reasoning"] as const)
    .map((key) => segments.find((s) => s.key === key))
    .filter((s): s is MixSegment => Boolean(s));

  return (
    <UsageCard
      title="Token mix"
      aside={totals ? `${Math.round(cacheHitRate(totals) * 100)}% cache hit` : undefined}
    >
      {hasData ? (
        <div className="flex h-2 w-full overflow-hidden rounded-full bg-secondary">
          {ordered.map((s) =>
            s.value > 0 ? (
              <div
                key={s.key}
                title={`${s.label}: ${s.value.toLocaleString()} tokens`}
                className={cn("h-full transition-[width] duration-500 ease-out", MIX_SHADE[s.key])}
                style={{ width: `${s.share * 100}%` }}
              />
            ) : null,
          )}
        </div>
      ) : (
        <div className="h-2 w-full rounded-full border border-dashed border-border-2" />
      )}
      <div className="grid grid-cols-1 gap-x-6 gap-y-1.5 @2xs:grid-cols-2">
        {ordered.map((s) => (
          <div key={s.key} className="flex items-center gap-2 text-caption">
            <span className={cn("size-2 shrink-0 rounded-full", MIX_SHADE[s.key])} />
            <span className="text-muted-foreground-1">{s.label}</span>
            <span className="ml-auto text-foreground tabular-nums">{formatTokenCount(s.value)}</span>
          </div>
        ))}
      </div>
    </UsageCard>
  );
});

// ---------------------------------------------------------------------------
// Daily activity: heatmap + bars share one hover readout
// ---------------------------------------------------------------------------

const HEAT_SHADE: Record<HeatCell["intensity"], string> = {
  0: "bg-secondary",
  1: "bg-foreground/20",
  2: "bg-foreground/40",
  3: "bg-foreground/60",
  4: "bg-foreground/85",
};

/** At or below this many days the bars get a fixed width and their own date labels. */
const SHORT_SERIES_DAYS = 14;

type DailyActivityMode = "tokens" | "machines";

export const DailyActivityCard = React.memo(function DailyActivityCard({
  daily,
  machineDaily = [],
  rangeState,
  rangeLabel,
}: {
  daily: readonly UsageDailyPoint[];
  machineDaily?: readonly BillingUsageBucket[];
  rangeState: UsageRangeState;
  rangeLabel: string;
}): React.JSX.Element {
  const [mode, setMode] = React.useState<DailyActivityMode>("tokens");
  const [hovered, setHovered] = React.useState<string | null>(null);

  const machineByDay = React.useMemo(() => {
    const map = new Map<string, BillingUsageBucket>();
    for (const b of machineDaily) {
      map.set(b.key, b);
    }
    return map;
  }, [machineDaily]);

  const machineSeriesInput = React.useMemo<UsageDailyPoint[]>(() => {
    const maxMin = machineDaily.reduce(
      (m, b) => Math.max(m, b.machineMinutes),
      0,
    );
    return machineDaily.map((b) => ({
      day: b.key,
      totalTokens: b.machineMinutes,
      inputTokens: 0,
      outputTokens: 0,
      cacheTokens: 0,
      costUsd: b.machineMicros / 1_000_000,
      turns: b.awakeSeconds ?? 0,
      intensity:
        b.machineMinutes <= 0 || maxMin <= 0
          ? 0
          : Math.min(4, Math.max(1, Math.ceil((b.machineMinutes / maxMin) * 4))),
    }));
  }, [machineDaily]);

  const sorted = React.useMemo(
    () =>
      fillDailySeries(
        mode === "machines" ? machineSeriesInput : daily,
        rangeState,
      ),
    [daily, machineSeriesInput, mode, rangeState],
  );
  const weeks = React.useMemo(() => buildHeatmapWeeks(sorted), [sorted]);
  const heatRef = React.useRef<HTMLDivElement>(null);
  // Narrow screens scroll the heatmap; start at the most recent week.
  React.useLayoutEffect(() => {
    const el = heatRef.current;
    if (el) el.scrollLeft = el.scrollWidth;
  }, [weeks]);
  const max = React.useMemo(
    () => sorted.reduce((m, p) => Math.max(m, p.totalTokens), 0),
    [sorted],
  );
  const best = React.useMemo(
    () =>
      sorted.reduce<UsageDailyPoint | null>(
        (b, p) => (!b || p.totalTokens > b.totalTokens ? p : b),
        null,
      ),
    [sorted],
  );
  const activeDays = sorted.filter((p) => p.totalTokens > 0).length;
  const bars = sorted.slice(-90);
  const short = bars.length <= SHORT_SERIES_DAYS;
  const focus = hovered ? sorted.find((p) => p.day === hovered) : null;

  const readout = React.useMemo(() => {
    if (mode === "machines") {
      if (focus) {
        const bucket = machineByDay.get(focus.day);
        const mins = bucket?.machineMinutes ?? focus.totalTokens;
        const awake = formatAwakeSeconds(bucket?.awakeSeconds ?? focus.turns);
        const micros = bucket?.machineMicros ?? 0;
        return `${formatDay(focus.day)} · ${formatCount(mins)} m-min · ${awake} awake${
          micros > 0 ? ` · ${formatMicros(micros)}` : ""
        }`;
      }
      if (best && best.totalTokens > 0) {
        return `${activeDays} active ${activeDays === 1 ? "day" : "days"} · best ${formatDay(best.day)} (${formatCount(best.totalTokens)} m-min)`;
      }
      return rangeLabel;
    }
    if (focus) {
      return `${formatDay(focus.day)} · ${formatTokenCount(focus.totalTokens)} tokens · ${formatUsd(focus.costUsd)} · ${focus.turns} turns`;
    }
    if (best && best.totalTokens > 0) {
      return `${activeDays} active ${activeDays === 1 ? "day" : "days"} · best ${formatDay(best.day)}`;
    }
    return rangeLabel;
  }, [activeDays, best, focus, machineByDay, mode, rangeLabel]);

  return (
    <UsageCard
      title={
        <div className="flex flex-wrap items-center gap-2.5">
          <span>Daily activity</span>
          <div
            role="tablist"
            aria-label="Daily activity metric"
            className="inline-flex items-center gap-0.5 rounded-md bg-secondary p-0.5"
          >
            {(
              [
                { id: "tokens", label: "Tokens" },
                { id: "machines", label: "Cloud machines" },
              ] as const
            ).map((tab) => (
              <button
                key={tab.id}
                type="button"
                role="tab"
                aria-selected={mode === tab.id}
                onClick={() => {
                  setMode(tab.id);
                  setHovered(null);
                }}
                className={cn(
                  "h-6 cursor-pointer rounded-[5px] px-2 text-micro font-medium transition-colors",
                  mode === tab.id
                    ? "bg-card text-foreground shadow-plate"
                    : "text-muted-foreground-1 hover:text-foreground",
                )}
              >
                {tab.label}
              </button>
            ))}
          </div>
        </div>
      }
      aside={readout}
    >
      {activeDays === 0 ? (
        <div className="py-8 text-center text-caption text-muted-foreground-2">
          {mode === "machines"
            ? "No cloud machine activity in this range."
            : "No activity in this range."}
        </div>
      ) : (
        <div className="flex min-w-0 flex-col gap-4 @2xl:flex-row @2xl:items-end">
          <div className="flex max-w-full min-w-0 shrink-0 flex-col gap-2">
            <div
              ref={heatRef}
              className="no-scrollbar flex gap-[3px] overflow-x-auto overscroll-x-contain"
              aria-label={
                mode === "machines"
                  ? "Daily cloud machine heatmap"
                  : "Daily token heatmap"
              }
              onMouseLeave={() => setHovered(null)}
            >
              {weeks.slice(-26).map((week, wi) => (
                <div key={wi} className="flex shrink-0 flex-col gap-[3px]">
                  {week.map((cell, di) =>
                    cell ? (
                      <span
                        key={cell.day}
                        onMouseEnter={() => setHovered(cell.day)}
                        onClick={() => setHovered(cell.day)}
                        className={cn(
                          "size-[11px] rounded-[2px] transition-shadow",
                          HEAT_SHADE[cell.intensity],
                          hovered === cell.day && "ring-1 ring-foreground/60",
                        )}
                      />
                    ) : (
                      <span key={`pad-${di}`} className="size-[11px]" />
                    ),
                  )}
                </div>
              ))}
            </div>
            <div className="flex items-center gap-1 text-micro text-muted-foreground-3">
              <span>Less</span>
              {([0, 1, 2, 3, 4] as const).map((i) => (
                <span key={i} className={cn("size-[9px] rounded-[2px]", HEAT_SHADE[i])} />
              ))}
              <span>More</span>
            </div>
          </div>

          <div className="flex min-w-0 flex-1 flex-col gap-1.5">
            <div
              className={cn(
                "flex h-24 items-end",
                short ? "justify-around gap-2" : "gap-px",
              )}
              onMouseLeave={() => setHovered(null)}
            >
              {bars.map((p) => {
                const h = max > 0 ? (p.totalTokens / max) * 100 : 0;
                return (
                  <div
                    key={p.day}
                    onMouseEnter={() => setHovered(p.day)}
                    onClick={() => setHovered(p.day)}
                    className={cn(
                      "flex h-full items-end",
                      short ? "w-full max-w-7" : "min-w-[2px] flex-1",
                    )}
                  >
                    <div
                      className={cn(
                        "w-full rounded-t-[2px] transition-[height,background-color] duration-300 ease-out",
                        p.totalTokens > 0
                          ? hovered === p.day
                            ? "bg-foreground"
                            : "bg-foreground/55"
                          : "bg-secondary",
                      )}
                      style={{ height: p.totalTokens > 0 ? `${Math.max(4, h)}%` : "2px" }}
                    />
                  </div>
                );
              })}
            </div>
            {short ? (
              <div className="flex justify-around gap-2 text-micro text-muted-foreground-3 tabular-nums">
                {bars.map((p, i) => (
                  <span key={p.day} className="w-full max-w-7 text-center whitespace-nowrap">
                    {bars.length <= 7 || (bars.length - 1 - i) % 2 === 0 ? formatDay(p.day) : ""}
                  </span>
                ))}
              </div>
            ) : (
              <div className="flex justify-between text-micro text-muted-foreground-3 tabular-nums">
                <span>{formatDay(bars[0]!.day)}</span>
                <span>{formatDay(bars[bars.length - 1]!.day)}</span>
              </div>
            )}
          </div>
        </div>
      )}
    </UsageCard>
  );
});

// ---------------------------------------------------------------------------
// Breakdown (by harness / by model)
// ---------------------------------------------------------------------------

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
  const [showAll, setShowAll] = React.useState(false);
  const visible = showAll ? rows : rows.slice(0, 6);
  return (
    <UsageCard title={title} aside={rows.length > 0 ? `${rows.length}` : undefined}>
      {rows.length === 0 ? (
        <div className="py-6 text-center text-caption text-muted-foreground-2">No usage yet.</div>
      ) : (
        <div className="flex flex-col gap-3">
          {visible.map((row) => {
            const share = total > 0 ? row.tokens / total : 0;
            return (
              <div key={row.key} className="flex flex-col gap-1.5">
                <div className="flex min-w-0 items-center gap-2 text-caption">
                  {kind === "harness" ? (
                    <HarnessLogo harness={row.key as never} size={13} className="shrink-0" />
                  ) : (
                    <ProviderLogo provider={guessModelLogo(row.key)} size={13} mono className="shrink-0" />
                  )}
                  <span className="min-w-0 truncate text-foreground" title={row.key}>
                    {labelFor ? labelFor(row) : row.label}
                  </span>
                  <span className="ml-auto shrink-0 text-muted-foreground-2 tabular-nums">
                    {formatTokenCount(row.tokens)}
                  </span>
                  <span className="w-14 shrink-0 text-right text-foreground tabular-nums">
                    {formatUsd(row.costUsd)}
                  </span>
                </div>
                <div className="h-1 w-full overflow-hidden rounded-full bg-secondary">
                  <div
                    className="h-full rounded-full bg-foreground/70 transition-[width] duration-500 ease-out"
                    style={{ width: `${Math.max(1, share * 100)}%` }}
                  />
                </div>
                <span className="text-micro text-muted-foreground-3 tabular-nums">
                  {Math.round(share * 100)}% · {row.turns} turns · {row.sessions}{" "}
                  {row.sessions === 1 ? "session" : "sessions"}
                </span>
              </div>
            );
          })}
          {rows.length > 6 && (
            <button
              type="button"
              onClick={() => setShowAll((v) => !v)}
              className="w-fit cursor-pointer text-caption text-muted-foreground-2 hover:text-foreground"
            >
              {showAll ? "Show less" : `Show ${rows.length - 6} more`}
            </button>
          )}
        </div>
      )}
    </UsageCard>
  );
});

// ---------------------------------------------------------------------------
// Breakdown by cloud machine
// ---------------------------------------------------------------------------

export const MachineBreakdownCard = React.memo(function MachineBreakdownCard({
  buckets,
  loading = false,
}: {
  buckets: readonly BillingUsageBucket[];
  loading?: boolean;
}): React.JSX.Element {
  const [showAll, setShowAll] = React.useState(false);

  const rows = React.useMemo(
    () =>
      buckets
        .filter(
          (b) =>
            Boolean(b.key) &&
            (b.machineMinutes > 0 ||
              b.machineMicros > 0 ||
              (b.awakeSeconds ?? 0) > 0),
        )
        .slice()
        .sort(
          (a, b) =>
            b.machineMinutes - a.machineMinutes ||
            b.machineMicros - a.machineMicros ||
            a.key.localeCompare(b.key),
        ),
    [buckets],
  );

  const totalMinutes = rows.reduce((sum, r) => sum + r.machineMinutes, 0);
  const visible = showAll ? rows : rows.slice(0, 6);

  return (
    <UsageCard
      title="By cloud machine"
      aside={rows.length > 0 ? `${rows.length}` : undefined}
    >
      {loading ? (
        <div className="flex flex-col gap-3">
          {Array.from({ length: 3 }, (_, i) => (
            <div key={i} className="flex flex-col gap-1.5">
              <div className="flex items-center justify-between gap-2">
                <Skeleton className="h-3.5 w-32" />
                <Skeleton className="h-3.5 w-20" />
              </div>
              <Skeleton className="h-1 w-full rounded-full" />
              <Skeleton className="h-3 w-28" />
            </div>
          ))}
        </div>
      ) : rows.length === 0 ? (
        <div className="py-6 text-center text-caption text-muted-foreground-2">
          No cloud machine usage in this range.
        </div>
      ) : (
        <div className="flex flex-col gap-3">
          {visible.map((row) => {
            const share =
              totalMinutes > 0 ? row.machineMinutes / totalMinutes : 0;
            const name = row.label || row.key;
            return (
              <div key={row.key} className="flex flex-col gap-1.5">
                <div className="flex min-w-0 items-center gap-2 text-caption">
                  <Cloud className="size-3.5 shrink-0 text-muted-foreground-2" />
                  <span className="min-w-0 truncate text-foreground" title={row.key}>
                    {name}
                  </span>
                  <span className="ml-auto shrink-0 text-muted-foreground-2 tabular-nums">
                    {formatCount(row.machineMinutes)} m-min
                  </span>
                  <span className="w-16 shrink-0 text-right text-foreground tabular-nums">
                    {formatMicros(row.machineMicros)}
                  </span>
                </div>
                <div className="h-1 w-full overflow-hidden rounded-full bg-secondary">
                  <div
                    className="h-full rounded-full bg-foreground/70 transition-[width] duration-500 ease-out"
                    style={{ width: `${Math.max(1, share * 100)}%` }}
                  />
                </div>
                <span className="text-micro text-muted-foreground-3 tabular-nums">
                  {Math.round(share * 100)}% · {formatAwakeSeconds(row.awakeSeconds)} awake
                </span>
              </div>
            );
          })}
          {rows.length > 6 && (
            <button
              type="button"
              onClick={() => setShowAll((v) => !v)}
              className="w-fit cursor-pointer text-caption text-muted-foreground-2 hover:text-foreground"
            >
              {showAll ? "Show less" : `Show ${rows.length - 6} more`}
            </button>
          )}
        </div>
      )}
    </UsageCard>
  );
});

export function guessModelLogo(model: string): string {
  const m = model.toLowerCase();
  if (m.includes("claude") || m.includes("anthropic") || m.includes("opus") || m.includes("sonnet") || m.includes("haiku")) return "anthropic";
  if (m.includes("gpt") || m.includes("openai") || m.includes("codex") || /\bo[1-9]/.test(m)) return "openai";
  if (m.includes("deepseek")) return "deepseek";
  if (m.includes("gemini") || m.includes("google")) return "google";
  if (m.includes("glm") || m.includes("zai")) return "zai";
  if (m.includes("qwen")) return "qwen";
  if (m.includes("kimi")) return "kimi";
  if (m.includes("grok")) return "xai";
  if (m.startsWith("cursor/")) return "cursor";
  return "custom";
}
