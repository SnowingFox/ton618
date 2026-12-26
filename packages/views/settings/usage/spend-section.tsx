import * as React from "react";
import { ChevronDown, Cloud } from "lucide-react";
import { useBillingAccount, type UsageSummary, type UsageSummarySource } from "@ton618/core";
import {
  Button,
  CARD_CLASS,
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuRadioGroup,
  DropdownMenuRadioItem,
  DropdownMenuTrigger,
  ModelLogo,
  Pressable,
  SegmentedControl,
  SegmentedControlItem,
  SettingsSection,
  Skeleton,
  cn,
} from "@ton618/ui";
import { ChartLegend, StackedColumns } from "../../admin/charts";
import { useRangeSummary } from "./use-usage-page";
import { formatTokenCount, type UsageRangeState } from "./usage-model";
import {
  SPEND_SOURCES,
  SPEND_SPLITS,
  buildSpendChart,
  chartCaption,
  emptySplitLabel,
  formatMicrosAxis,
  formatMicrosCompact,
  type SpendMetric,
  type SpendSplit,
} from "./usage-summary-model";

const CHART_HEIGHT = 168;
/** Server key for machine time in the Models split (billing.SplitMachines). */
const MACHINES_SPLIT_KEY = "machines";

function FilterMenu<T extends string>({
  value,
  options,
  onChange,
  label,
}: {
  value: T;
  options: readonly { id: T; label: string }[];
  onChange: (value: T) => void;
  label: string;
}): React.JSX.Element {
  const current = options.find((o) => o.id === value)?.label ?? value;
  return (
    <DropdownMenu>
      <DropdownMenuTrigger
        render={
          <Button
            type="button"
            variant="ghost"
            size="xs"
            aria-label={label}
            className="text-muted-foreground-1 hover:text-foreground"
          />
        }
      >
        <span>{current}</span>
        <ChevronDown className="size-3 text-muted-foreground-3" />
      </DropdownMenuTrigger>
      <DropdownMenuContent align="end" className="w-44">
        <DropdownMenuRadioGroup value={value} onValueChange={(v) => onChange(v as T)}>
          {options.map((o) => (
            <DropdownMenuRadioItem key={o.id} value={o.id}>
              {o.label}
            </DropdownMenuRadioItem>
          ))}
        </DropdownMenuRadioGroup>
      </DropdownMenuContent>
    </DropdownMenu>
  );
}

interface StatSpec {
  id: SpendMetric;
  label: string;
  value: string;
  caption: string;
  title?: string;
}

function statSpecs(summary: UsageSummary | undefined, official: boolean): StatSpec[] {
  const t = summary?.totals;
  const unpriced =
    t && t.unpricedTokens > 0
      ? `${formatTokenCount(t.unpricedTokens)} tokens on models without a list price are left out (${t.unpricedModels.join(", ")}).`
      : undefined;
  return [
    {
      id: "billed",
      label: "Billed by ton618",
      value: formatMicrosCompact(t?.billedMicros),
      caption: t && !t.billedMicros && t.estApiMicros > 0 ? "Your models ran on your own plans" : official ? "Paid from your workspace credits" : "Cloud charges",
      title:
        t && t.machineBilledMicros > 0
          ? official
            ? `Models ${formatMicrosCompact(t.modelBilledMicros)} · Cloud ${formatMicrosCompact(t.machineBilledMicros)}`
            : `Cloud ${formatMicrosCompact(t.machineBilledMicros)}`
          : undefined,
    },
    {
      id: "estApi",
      label: "Est. API value",
      value: formatMicrosCompact(t?.estApiMicros),
      caption: "Ran on your own plans and keys, not billed",
      title: unpriced
        ? `Catalog list price of the same tokens. ${unpriced}`
        : "Catalog list price of the same tokens.",
    },
    {
      id: "tokens",
      label: "Tokens",
      value: formatTokenCount(t?.tokens),
      caption: t ? `${Math.round((t.cacheReadShare ?? 0) * 100)}% read from cache` : "",
    },
  ];
}

/** What was billed, what ran on own plans, and tokens: by model, by member, and private against project work. */
export function SpendSection({ range }: { range: UsageRangeState }): React.JSX.Element {
  const [source, setSource] = React.useState<UsageSummarySource>("all");
  const [metric, setMetric] = React.useState<SpendMetric>("billed");
  const [split, setSplit] = React.useState<SpendSplit>("model");
  const query = useRangeSummary(range, source);
  const summary = query.data;
  const account = useBillingAccount();
  const official = account.data?.officialRoutes !== false;
  const loading = query.isLoading || account.isLoading;
  const stats = React.useMemo(() => statSpecs(summary, official), [summary, official]);
  const chart = React.useMemo(() => {
    if (!summary) return null;
    const built = buildSpendChart(summary, metric, split);
    if (split !== "model") return built;
    // Models split: the maker logo goes in front of every model name (legend and tooltip).
    return {
      ...built,
      series: built.series.map((s) => ({
        ...s,
        icon:
          s.key === "__other" ? undefined : s.key === MACHINES_SPLIT_KEY ? (
            <Cloud className="size-[11px] shrink-0" aria-hidden="true" />
          ) : (
            <ModelLogo model={s.label} size={11} mono />
          ),
      })),
    };
  }, [summary, metric, split]);
  const format = metric === "tokens" ? formatTokenCount : formatMicrosAxis;
  const bucket = summary?.bucket ?? "day";

  return (
    <SettingsSection title="Spend" action={<FilterMenu label="Source" value={source} options={SPEND_SOURCES} onChange={setSource} />}>
      <div
        className={cn(
          CARD_CLASS,
          "flex min-w-0 flex-col transition-opacity duration-200",
          query.isPlaceholderData && "opacity-70",
        )}
      >
        <div
          role="radiogroup"
          aria-label="Metric"
          className="grid grid-cols-1 gap-1.5 p-1.5 @2xl:grid-cols-3"
        >
          {stats.map((stat) => {
            const active = metric === stat.id;
            return (
              <Pressable
                key={stat.id}
                type="button"
                role="radio"
                aria-checked={active}
                title={stat.title}
                onClick={() => setMetric(stat.id)}
                className={cn(
                  "flex min-w-0 cursor-pointer flex-col gap-1 rounded-[calc(var(--radius-card)-4px)] border-[0.5px] px-3.5 py-3 text-left transition-[background-color,border-color,box-shadow] outline-none focus-visible:ring-2 focus-visible:ring-ring/25",
                  active
                    ? "border-border-3 bg-card shadow-plate"
                    : "border-transparent hover:bg-secondary/60",
                )}
              >
                <span className="flex h-4 items-center justify-between gap-2">
                  <span className="truncate text-caption text-muted-foreground-2">{stat.label}</span>
                  <span
                    aria-hidden="true"
                    className={cn(
                      "grid size-4 shrink-0 place-items-center rounded-full border transition-colors",
                      active ? "border-foreground bg-foreground" : "border-border-3",
                    )}
                  >
                    {active && <span className="size-1.5 rounded-full bg-background" />}
                  </span>
                </span>
                <span className="flex h-8 items-center">
                  {loading ? (
                    <Skeleton className="h-6 w-24" />
                  ) : (
                    <span className="truncate text-[24px] leading-8 font-semibold tracking-[-0.02em] text-foreground tabular-nums">
                      {stat.value}
                    </span>
                  )}
                </span>
                <span className="h-4 truncate text-caption text-muted-foreground-2 tabular-nums">
                  {loading ? <Skeleton className="mt-0.5 h-3 w-40" /> : stat.caption}
                </span>
              </Pressable>
            );
          })}
        </div>

        <div className="flex flex-col gap-3 border-t-[0.5px] border-border-1 p-4">
          <div className="flex min-h-7 flex-wrap items-center justify-between gap-2">
            {loading ? (
              <Skeleton className="h-3.5 w-48" />
            ) : (
              <span className="text-caption text-muted-foreground-2">
                {chartCaption(metric, split, bucket)}
              </span>
            )}
            <SegmentedControl aria-label="Split">
              {SPEND_SPLITS.map((s) => (
                <SegmentedControlItem
                  key={s.id}
                  size="sm"
                  active={split === s.id}
                  onClick={() => setSplit(s.id)}
                >
                  {s.label}
                </SegmentedControlItem>
              ))}
            </SegmentedControl>
          </div>
          <StackedColumns
            buckets={chart && !chart.empty ? chart.buckets : []}
            series={chart?.series ?? []}
            height={CHART_HEIGHT}
            format={format}
            loading={loading}
            emptyLabel={!official && metric === "billed" ? "No Cloud charges in this range." : emptySplitLabel(metric, split)}
          />
          <div className="flex min-h-4 items-center">
            {chart && !chart.empty && split !== "total" && chart.series.length > 0 && (
              <ChartLegend series={chart.series} kind="rect" />
            )}
          </div>
        </div>
      </div>
    </SettingsSection>
  );
}
