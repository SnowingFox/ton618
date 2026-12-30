import * as React from "react";
import { ChevronDown, Cloud, TriangleAlert } from "lucide-react";
import {
  type BillingAccount,
  useBillingAccount,
  useLimitsHold,
  useLimitsUnknown,
  useCloudConfig,
  useUsageSummary,
  type CloudPeriodUsage,
  type UsageAllowanceCard,
  type UsageSummary,
  type UsageSummarySource,
} from "@ton618/core";
import {
  Pressable, Button,
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuRadioGroup,
  DropdownMenuRadioItem,
  DropdownMenuTrigger,
  SegmentedControl,
  SegmentedControlItem,
  ModelLogo,
  Skeleton,
  cn,
} from "@ton618/ui";
import { officialPausedUntil } from "../../billing/credits-model";
import { ChartLegend, StackedColumns } from "../../admin/charts";
import { CloudPeriodLines, monthDay } from "./cloud-period-lines";
import { freeCloudTime } from "./free-cloud-time";
import { AppLink } from "../../navigation";
import { formatTokenCount } from "./usage-model";
import {
  SPEND_PERIODS,
  SPEND_SOURCES,
  SPEND_SPLITS,
  buildSpendChart,
  chartCaption,
  emptySplitLabel,
  formatAllowance,
  formatMicrosAxis,
  formatMicrosCompact,
  localTimeZone,
  periodLabel,
  rangeLabel,
  shortDate,
  spendQueryRange,
  type SpendMetric,
  type SpendPeriod,
  type SpendSplit,
} from "./usage-summary-model";

const CHART_HEIGHT = 168;
/** Server key for machine time in the Models split (billing.SplitMachines). */
const MACHINES_SPLIT_KEY = "machines";

/**
 * "What's left" and "Spend and tokens" (modeled on Capy's Usage page). Both read one
 * GET /api/usage/summary: the allowance cards always describe the current period, the spend
 * section follows the period / source dropdowns. The Cloud time of "What's left" is `CloudTimeLeft`.
 */
export function UsageSummarySections(): React.JSX.Element {
  const [period, setPeriod] = React.useState<SpendPeriod>("current");
  const [source, setSource] = React.useState<UsageSummarySource>("all");
  const [metric, setMetric] = React.useState<SpendMetric>("billed");
  const [split, setSplit] = React.useState<SpendSplit>("model");

  const tz = React.useMemo(() => localTimeZone(), []);
  // Recompute the rolling window when the period changes (and on remount); within the hour the
  // query key is stable.
  const range = React.useMemo(() => spendQueryRange(period), [period]);
  const query = useUsageSummary({ ...range, source, tz });
  const summary = query.data;
  const account = useBillingAccount();
  const official = account.data?.officialRoutes !== false;
  const limits = useLimitsHold();
  const unknown = useLimitsUnknown();
  const loading = query.isLoading || account.isLoading;

  return (
    <div className="flex flex-col gap-6">
      {limits && <WhatsLeftSection of="credits" official={official} free={account.data?.modelFree} paused={officialPausedUntil(account.data)} summary={summary} loading={loading || unknown} error={query.error?.message} />}
      <SpendSection
        official={official}
        limits={limits}
        summary={summary}
        loading={loading}
        stale={query.isPlaceholderData}
        period={period}
        onPeriod={setPeriod}
        source={source}
        onSource={setSource}
        metric={metric}
        onMetric={setMetric}
        split={split}
        onSplit={setSplit}
      />
    </div>
  );
}

/** "What's left" of the tab Sandboxes. */
export function CloudTimeLeft(): React.JSX.Element {
  return useLimitsHold() ? <CloudTimeLeftCard /> : <CloudTimeUsed />;
}

/** Where nothing can run out: what was used, and by which threads. */
function CloudTimeUsed(): React.JSX.Element | null {
  const query = useUsageSummary({ source: "all", tz: localTimeZone() });
  const config = useCloudConfig();
  const cloud = query.data?.cloudPeriod;
  if (config.data && !config.data.enabled) return <p className="py-6 text-center text-caption text-muted-foreground-2">Cloud is off on this server.</p>;
  if (!cloud && !query.isLoading) return null;
  return (
    <div className="flex min-w-0 flex-col gap-3 rounded-[var(--radius-card)] border-[0.5px] border-card-hairline bg-card p-4 shadow-card">
      <span className="flex h-6 items-center text-label font-medium text-foreground">Cloud time</span>
      {cloud ? (
        <>
          <span className="text-[24px] leading-8 font-semibold tracking-[-0.02em] text-foreground tabular-nums">
            {formatAllowance(Math.round(cloud.unitSeconds / 60), "minutes")} minutes
          </span>
          <CloudPeriodLines cloud={cloud} showFree={false} />
        </>
      ) : <><Skeleton className="h-8 w-36" /><Skeleton className="h-3.5 w-56" /><Skeleton className="h-3.5 w-40" /></>}
    </div>
  );
}

function CloudTimeLeftCard(): React.JSX.Element {
  const query = useUsageSummary({ source: "all", tz: localTimeZone() });
  const account = useBillingAccount();
  const unknown = useLimitsUnknown();
  return (
    <WhatsLeftSection
      of="machine_minutes"
      official={account.data?.officialRoutes !== false}
      free={account.data?.modelFree}
      paused={officialPausedUntil(account.data)}
      summary={query.data}
      loading={query.isLoading || account.isLoading || unknown}
      error={query.error?.message}
    />
  );
}

// ---------------------------------------------------------------------------
// What's left
// ---------------------------------------------------------------------------

function SectionHeader({
  title,
  detail,
  loading,
  detailWidth = "w-44",
  action,
}: {
  title: string;
  detail?: string;
  loading: boolean;
  detailWidth?: string;
  action?: React.ReactNode;
}): React.JSX.Element {
  return (
    <div className="flex min-h-7 flex-wrap items-center justify-between gap-x-4 gap-y-1.5 px-0.5">
      <h2 className="flex min-w-0 items-baseline gap-2 text-label font-medium text-foreground">
        <span className="shrink-0">{title}</span>
        {loading ? (
          <Skeleton className={cn("h-3.5 self-center", detailWidth)} />
        ) : (
          detail && (
            <span className="truncate text-caption font-normal text-muted-foreground-2 tabular-nums">
              {detail}
            </span>
          )
        )}
      </h2>
      {action && <div className="flex shrink-0 items-center gap-1">{action}</div>}
    </div>
  );
}

function WhatsLeftSection({
  of,
  official,
  free,
  paused,
  summary,
  loading,
  error,
}: {
  /** The card that is shown. The other one is in the other tab. */
  of: "credits" | "machine_minutes";
  official: boolean;
  free: BillingAccount["modelFree"];
  /** Until when no Official model runs at all, also not with credits. */
  paused: string | undefined;
  summary: UsageSummary | undefined;
  loading: boolean;
  error?: string;
}): React.JSX.Element | null {
  const all = summary?.allowances.filter((card) => official || card.key !== "credits") ?? [];
  const cards = all.filter((card) => card.key === of);
  if (of === "credits" && !official) return null;
  return (
    <section className="flex flex-col gap-2.5">
      <SectionHeader
        title="What's left"
        detail={summary ? periodLabel(summary) : error ? "Billing data unavailable" : undefined}
        loading={loading}
        action={
          <AppLink
            to="/settings/billing"
            className="text-caption text-muted-foreground-2 transition-colors hover:text-foreground"
          >
            Manage billing
          </AppLink>
        }
      />
      <div className={cn("grid grid-cols-1 gap-3", official && "@2xl:grid-cols-2")}>
        {loading || cards.length === 0
          ? <AllowanceCardView loading={!error} planName="" />
          : cards.map((card) => card.key === "credits" && free && card.total <= 0 ? (
              <AllowanceCardView key={card.key} card={freeModelsCard(card, free, paused)} planName="" showRunsOutFirst={false} />
            ) : (
              <AllowanceCardView
                key={card.key}
                card={card}
                planName={summary?.planName ?? ""}
                cloud={card.key === "machine_minutes" ? summary?.cloudPeriod : undefined}
                note={card.key === "credits" ? officialNote(free, paused) : undefined}
                showRunsOutFirst={all.length > 1}
              />
            ))}
      </div>
    </section>
  );
}

type FreeModels = NonNullable<BillingAccount["modelFree"]>;
const FREE_MODELS = "Free Official models";

/** Without credits, the free models are what there is. */
function freeModelsCard(card: UsageAllowanceCard, free: FreeModels, paused: string | undefined): UsageAllowanceCard {
  const remaining = paused ? 0 : free.left;
  return { ...card, label: FREE_MODELS, remaining, total: free.micros, fractionLeft: remaining / free.micros, resetsAt: free.resetsAt, runsOutFirst: false };
}

/** With credits, one quiet line: that they don't help now, or that the free models pay first. */
function officialNote(free: BillingAccount["modelFree"], paused: string | undefined): string | undefined {
  if (paused) return `Free models are used up for this month. Official models start again ${monthDay(paused)}`;
  return free && `${FREE_MODELS} first: ${formatAllowance(free.left, "micros")} of ${formatAllowance(free.micros, "micros")} left, start again ${monthDay(free.resetsAt)}`;
}

function AllowanceCardView({
  card,
  loading = false,
  planName,
  cloud,
  note,
  showRunsOutFirst = true,
}: {
  card?: UsageAllowanceCard;
  loading?: boolean;
  planName: string;
  /** The machine minutes card: where they went. */
  cloud?: CloudPeriodUsage;
  /** One more line under the footer. */
  note?: string;
  showRunsOutFirst?: boolean;
}): React.JSX.Element {
  const time = card?.key === "machine_minutes";
  // Without a plan the free hours are what there is.
  const free = time && !card.total ? cloud?.free : undefined;
  const config = useCloudConfig({ enabled: Boolean(cloud) });
  const hours = free && freeCloudTime(free, config.data);
  // The size decides the number: no minutes first that then turn into hours.
  loading ||= config.isLoading;
  const hasAllowance = Boolean(free) || (card?.total ?? 0) > 0;
  const left = free ? Math.max(0, 1 - free.usedMinutes / free.allowedMinutes) : (card?.fractionLeft ?? 0);
  const runsOutFirst = showRunsOutFirst && Boolean(card?.runsOutFirst);
  const footer = free ? `Starts again ${monthDay(free.startsAgainAt)}` : card ? allowanceFooter(card, planName) : "";

  return (
    <div className="flex min-w-0 flex-col gap-3 rounded-[var(--radius-card)] border-[0.5px] border-card-hairline bg-card p-4 shadow-card">
      <div className="flex h-6 items-center justify-between gap-2">
        {loading || !card ? (
          <Skeleton className="h-3.5 w-28" />
        ) : (
          <span className="truncate text-label font-medium text-foreground">{time ? "Cloud time" : card.label}</span>
        )}
        {runsOutFirst && (
          <span className="inline-flex h-6 shrink-0 items-center gap-1 rounded-full border-[0.5px] border-warning-fg/25 bg-warning-subtle px-2 text-micro font-medium text-warning-fg">
            <TriangleAlert className="size-3" />
            Runs out first
          </span>
        )}
      </div>
      <div className="flex min-h-8 flex-wrap items-baseline gap-x-1.5 tabular-nums">
        {loading || !card ? (
          <Skeleton className="h-7 w-36 self-center" />
        ) : (
          <>
            <span className="text-[24px] leading-8 font-semibold tracking-[-0.02em] whitespace-nowrap text-foreground">
              {hours ? `${hours.left} ${hours.unit}` : `${formatAllowance(card.remaining, card.unit)}${time ? " minutes" : ""}`} left
            </span>
            {hasAllowance && (
              <span className="truncate text-caption text-muted-foreground-2">
                of {hours ? [hours.total, hours.size].filter(Boolean).join(" · ") : formatAllowance(card.total, card.unit)}
              </span>
            )}
          </>
        )}
      </div>
      <div className="h-1.5 w-full overflow-hidden rounded-full bg-secondary">
        <div
          className={cn(
            "h-full rounded-full transition-[width] duration-700 ease-out",
            loading || !card || !hasAllowance
              ? "bg-transparent"
              : runsOutFirst || left <= 0.1
                ? "bg-warning"
                : "bg-foreground/75",
          )}
          style={{ width: `${hasAllowance ? Math.min(100, left * 100) : 0}%` }}
        />
      </div>
      <div className="h-4 truncate text-caption text-muted-foreground-2 tabular-nums">
        {loading || !card ? <Skeleton className="h-3.5 w-40" /> : footer}
      </div>
      {note && !loading && <p className="text-caption text-muted-foreground-2 tabular-nums">{note}</p>}
      {cloud && !loading && <CloudPeriodLines cloud={cloud} showFree={!free} />}
    </div>
  );
}

/** Card footer: when the allowance resets, and that purchased balance carries over. */
function allowanceFooter(card: UsageAllowanceCard, planName: string): string {
  const resets = shortDate(card.resetsAt);
  const plan = planName || "This";
  if (card.key === "machine_minutes") {
    return card.total > 0 ? `${formatAllowance(card.total - card.remaining, card.unit)} used · resets ${resets}` : "Your plan has no Cloud time";
  }
  if (card.label === FREE_MODELS) {
    return card.remaining > 0 ? `Yours every month · starts again ${monthDay(card.resetsAt)}` : `Used up for this month · starts again ${monthDay(card.resetsAt)}`;
  }
  const balance = card.balanceMicros ?? 0;
  const included = card.total - balance;
  if (included > 0) {
    return balance > 0
      ? `Plan credits renew ${resets} · ${formatAllowance(balance, "micros")} balance carries over`
      : `Plan credits renew ${resets}`;
  }
  return balance > 0 ? "Purchased balance, doesn't expire" : `${plan} plan includes no credits`;
}

// ---------------------------------------------------------------------------
// Spend and tokens
// ---------------------------------------------------------------------------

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

function statSpecs(summary: UsageSummary | undefined, official: boolean, limits: boolean): StatSpec[] {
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
      caption: t && !t.billedMicros && t.estApiMicros > 0 ? "Your models ran on your own plans" : !official ? "Cloud charges" : limits ? "Paid from your workspace credits" : "Official models and Cloud",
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

function SpendSection({
  official,
  limits,
  summary,
  loading,
  stale,
  period,
  onPeriod,
  source,
  onSource,
  metric,
  onMetric,
  split,
  onSplit,
}: {
  official: boolean;
  limits: boolean;
  summary: UsageSummary | undefined;
  loading: boolean;
  stale: boolean;
  period: SpendPeriod;
  onPeriod: (p: SpendPeriod) => void;
  source: UsageSummarySource;
  onSource: (s: UsageSummarySource) => void;
  metric: SpendMetric;
  onMetric: (m: SpendMetric) => void;
  split: SpendSplit;
  onSplit: (s: SpendSplit) => void;
}): React.JSX.Element {
  const stats = React.useMemo(() => statSpecs(summary, official, limits), [summary, official, limits]);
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
            <ModelLogo model={`${s.key} ${s.label}`} size={11} mono />
          ),
      })),
    };
  }, [summary, metric, split]);
  const format = metric === "tokens" ? formatTokenCount : formatMicrosAxis;
  const bucket = summary?.bucket ?? "day";

  return (
    <section className="flex flex-col gap-2.5">
      <SectionHeader
        title="Spend and tokens"
        detail={summary ? rangeLabel(summary.from, summary.to) : undefined}
        loading={loading}
        detailWidth="w-28"
        action={
          <>
            <FilterMenu label="Period" value={period} options={SPEND_PERIODS} onChange={onPeriod} />
            <FilterMenu label="Source" value={source} options={SPEND_SOURCES} onChange={onSource} />
          </>
        }
      />
      <div
        className={cn(
          "flex min-w-0 flex-col rounded-[var(--radius-card)] border-[0.5px] border-card-hairline bg-card shadow-card transition-opacity duration-200",
          stale && "opacity-70",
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
                onClick={() => onMetric(stat.id)}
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
                  onClick={() => onSplit(s.id)}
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
            emptyLabel={official && !limits && metric === "billed" ? "Nothing was billed in this range." : !official && metric === "billed" ? "No Cloud charges in this range." : emptySplitLabel(metric, split)}
          />
          <div className="flex min-h-4 items-center">
            {chart && !chart.empty && split !== "total" && chart.series.length > 0 && (
              <ChartLegend series={chart.series} kind="rect" />
            )}
          </div>
        </div>
      </div>
    </section>
  );
}
