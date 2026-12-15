import * as React from "react";
import { RefreshCw } from "lucide-react";
import {
  useBillingUsage,
  useModels,
  useProbeQuotas,
  useQuotas,
  useUsage,
  type HarnessId,
} from "@ton618/core";
import {
  Button,
  HarnessLogo,
  ProviderLogo,
  SettingsCard,
  SettingsSection,
  SpinningLoader,
  cn,
  toast,
} from "@ton618/ui";
import { HARNESS_META, HARNESS_ORDER, formatRelativeTimeAgo } from "../common/format";
import { describeSubscription, mergeSubscriptions } from "./models/model-catalog";
import { QuotaWindows } from "./quota-windows";
import { SettingsPageHeader, StatusDot } from "./settings-page-header";
import { UsageCreditsNotice } from "../billing/credits-notice";
import { BudgetCard } from "./usage/budget-card";
import { DateRangePicker } from "./usage/date-range-picker";
import {
  RANGE_PRESETS,
  buildUsageQuery,
  describeRange,
  localDayBounds,
  type UsageRangeState,
} from "./usage/usage-model";
import {
  BreakdownCard,
  DailyActivityCard,
  MachineBreakdownCard,
  TokenMixCard,
  UsageStatGrid,
} from "./usage/usage-sections";
import { UsageSummarySections } from "./usage/usage-summary-sections";
import { UsageTurnsTable } from "./usage/usage-turns-table";

const TURN_LIMIT_STEPS = [200, 500] as const;

const DAY_MS = 86_400_000;

function billingBoundsForRange(state: UsageRangeState): { from: string; to: string } {
  if (state.range === "custom" && state.from && state.to) {
    const custom = localDayBounds(state.from, state.to);
    if (custom) return custom;
  }
  const now = new Date();
  now.setMinutes(0, 0, 0);
  const to = new Date(now.getTime() + 3_600_000);
  if (state.range === "all") {
    return {
      from: "2020-01-01T00:00:00.000Z",
      to: to.toISOString(),
    };
  }
  const days =
    state.range === "24h"
      ? 1
      : state.range === "7d"
        ? 7
        : state.range === "90d"
          ? 90
          : 30;
  const from = new Date(to.getTime() - days * DAY_MS);
  return { from: from.toISOString(), to: to.toISOString() };
}

export function UsageSettings(): React.JSX.Element {
  const [range, setRange] = React.useState<UsageRangeState>({ range: "30d" });
  const [harness, setHarness] = React.useState<"all" | HarnessId>("all");
  const [limitStep, setLimitStep] = React.useState(0);
  const limit = TURN_LIMIT_STEPS[limitStep]!;

  const query = React.useMemo(
    () => buildUsageQuery(range, harness, limit),
    [harness, limit, range],
  );
  const usageQuery = useUsage(query);
  const data = usageQuery.data;

  const billingBounds = React.useMemo(
    () => billingBoundsForRange(range),
    // eslint-disable-next-line react-hooks/exhaustive-deps
    [range.range, range.from, range.to],
  );
  const billingDailyQuery = useBillingUsage({
    ...billingBounds,
    groupBy: "day",
  });
  const billingMachineQuery = useBillingUsage({
    ...billingBounds,
    groupBy: "machine",
  });

  const modelsQuery = useModels({ staleTime: 5 * 60_000 });
  const modelNames = React.useMemo(() => {
    const map = new Map<string, string>();
    for (const m of modelsQuery.data ?? []) {
      map.set(m.key, m.name);
      if (m.providerModelId) map.set(m.providerModelId, m.name);
    }
    return map;
  }, [modelsQuery.data]);
  const modelName = React.useCallback(
    (key: string) => modelNames.get(key) ?? key,
    [modelNames],
  );
  const modelLabel = React.useCallback(
    (row: { key: string; label: string }) => modelNames.get(row.key) ?? row.label,
    [modelNames],
  );

  const rangeLabel = describeRange(range);
  const turns = data?.turns ?? [];
  const canLoadMore =
    turns.length >= limit && limitStep < TURN_LIMIT_STEPS.length - 1;

  React.useEffect(() => {
    setLimitStep(0);
  }, [range, harness]);

  return (
    <div className="@container flex min-w-0 flex-col gap-6">
      <SettingsPageHeader
        title="Usage"
        description="What's left this period, spend and tokens, and turns across Claude Code, Codex and OpenCode."
      />

      <UsageCreditsNotice />

      <UsageSummarySections />

      {/* Turns and sessions: per-harness analytics over turn usage */}
      <h2 className="-mb-3 px-0.5 text-label font-medium text-foreground">Turns and sessions</h2>
      <div className="flex min-w-0 flex-wrap items-center justify-between gap-2">
        <div className="no-scrollbar inline-flex max-w-full items-center gap-0.5 overflow-x-auto rounded-lg bg-secondary p-0.5 max-sm:flex max-sm:w-full">
          {RANGE_PRESETS.map((preset) => (
            <button
              key={preset.id}
              type="button"
              aria-pressed={range.range === preset.id}
              onClick={() => setRange({ range: preset.id })}
              className={cn(
                "h-7 min-w-10 shrink-0 cursor-pointer rounded-md px-2.5 text-caption font-medium tabular-nums transition-colors max-sm:h-8 max-sm:min-w-0 max-sm:flex-1 max-sm:px-1.5",
                range.range === preset.id
                  ? "bg-card text-foreground shadow-plate"
                  : "text-muted-foreground-1 hover:text-foreground",
              )}
            >
              {preset.label}
            </button>
          ))}
          <span className="mx-0.5 h-4 w-px shrink-0 bg-border-2" />
          <DateRangePicker
            active={range.range === "custom"}
            from={range.from}
            to={range.to}
            onApply={({ from, to }) => setRange({ range: "custom", from, to })}
          />
        </div>

        <div className="no-scrollbar inline-flex max-w-full items-center gap-0.5 overflow-x-auto rounded-lg bg-secondary p-0.5 max-sm:flex max-sm:w-full">
          {(["all", ...HARNESS_ORDER] as const).map((h) => (
            <button
              key={h}
              type="button"
              aria-pressed={harness === h}
              onClick={() => setHarness(h)}
              className={cn(
                "inline-flex h-7 shrink-0 cursor-pointer items-center justify-center gap-1.5 rounded-md px-2.5 text-caption font-medium transition-colors max-sm:h-8 max-sm:flex-1 max-sm:px-1.5",
                harness === h
                  ? "bg-card text-foreground shadow-plate"
                  : "text-muted-foreground-1 hover:text-foreground",
              )}
            >
              {h !== "all" && <HarnessLogo harness={h} size={12} mono={harness !== h} />}
              <span className="sm:hidden">{h === "all" ? "All" : HARNESS_META[h].shortLabel}</span>
              <span className="max-sm:hidden">{h === "all" ? "All harnesses" : HARNESS_META[h].label}</span>
            </button>
          ))}
        </div>
      </div>

      <div className="-mt-3 flex h-4 min-w-0 items-center gap-1.5 text-micro text-muted-foreground-2">
        <span>{rangeLabel}</span>
        {harness !== "all" && <span>· {HARNESS_META[harness].label}</span>}
        {usageQuery.isFetching && <SpinningLoader size={11} className="text-muted-foreground-2" />}
        {usageQuery.isError && (
          <span className="text-destructive">· {usageQuery.error.message}</span>
        )}
      </div>

      <div
        className={cn(
          "flex flex-col gap-4 transition-opacity duration-200",
          usageQuery.isPlaceholderData && "opacity-70",
        )}
      >
        <UsageStatGrid
          totals={data?.totals}
          loading={usageQuery.isLoading}
          machineTotals={billingDailyQuery.data?.totals}
          machineLoading={billingDailyQuery.isLoading}
        />

        <div className="grid grid-cols-1 gap-4 @2xl:grid-cols-2">
          <BudgetCard harness={harness} />
          <TokenMixCard totals={data?.totals} />
        </div>

        <DailyActivityCard
          daily={data?.daily ?? []}
          machineDaily={billingDailyQuery.data?.buckets ?? []}
          rangeState={range}
          rangeLabel={rangeLabel}
        />

        <div className="grid grid-cols-1 gap-4 @2xl:grid-cols-2 @4xl:grid-cols-3">
          <BreakdownCard title="By harness" kind="harness" rows={data?.byHarness ?? []} />
          <BreakdownCard
            title="By model"
            kind="model"
            rows={data?.byModel ?? []}
            labelFor={modelLabel}
          />
          <MachineBreakdownCard
            buckets={billingMachineQuery.data?.buckets ?? []}
            loading={billingMachineQuery.isLoading}
          />
        </div>

        <UsageTurnsTable
          turns={turns}
          canLoadMore={canLoadMore}
          loadingMore={usageQuery.isFetching && limitStep > 0}
          onLoadMore={() => setLimitStep((s) => Math.min(TURN_LIMIT_STEPS.length - 1, s + 1))}
          modelName={modelName}
        />
      </div>

      <LiveQuotasSection />
    </div>
  );
}

function LiveQuotasSection(): React.JSX.Element {
  const quotasQuery = useQuotas();
  const probeQuotas = useProbeQuotas();
  const subscriptions = React.useMemo(
    () => mergeSubscriptions(quotasQuery.data ?? []),
    [quotasQuery.data],
  );

  return (
    <SettingsSection
      title="Subscription limits"
      description="Live rate windows reported by the CLIs and Magpie."
      action={
        <Button
          type="button"
          variant="ghost"
          size="xs"
          disabled={probeQuotas.isPending}
          onClick={() =>
            probeQuotas.mutate(undefined, {
              onSuccess: () => toast.success("Refreshed limits"),
              onError: (err) => toast.error(err.message),
            })
          }
        >
          <RefreshCw className={cn("size-3", probeQuotas.isPending && "animate-spin")} />
          Refresh
        </Button>
      }
    >
      <SettingsCard>
        {subscriptions.map((sub) => {
          const connected = sub.authState === "subscription" || sub.authState === "api_key";
          return (
            <div key={sub.key} className="flex items-center gap-3 px-4 py-2.5">
              <ProviderLogo provider={sub.logo} size={15} mono={!connected} className="shrink-0" />
              <div className="flex min-w-0 flex-1 flex-col">
                <span className="flex items-center gap-2 text-label text-foreground">
                  {sub.label}
                  <StatusDot tone={connected ? "ok" : "off"} />
                </span>
                <span className="truncate text-micro text-muted-foreground-2">
                  {describeSubscription(sub)}
                  {sub.updatedAt ? ` · ${formatRelativeTimeAgo(sub.updatedAt)}` : ""}
                </span>
              </div>
              {sub.windows.length > 0 ? (
                <QuotaWindows windows={sub.windows} className="max-w-[60%]" />
              ) : (
                <span className="text-caption text-muted-foreground-3">—</span>
              )}
            </div>
          );
        })}
      </SettingsCard>
    </SettingsSection>
  );
}
