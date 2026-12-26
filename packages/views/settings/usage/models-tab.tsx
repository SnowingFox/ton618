import * as React from "react";
import { useBillingAccount, useUsage, type UsageBreakdownRow } from "@ton618/core";
import { ModelName, Notice, NoticeAction, SettingsCard, cn } from "@ton618/ui";
import { AppLink } from "../../navigation";
import { creditsLeft } from "./credits-left";
import { MonthlyBudget } from "./monthly-budget";
import { useModelNames, useRangeSummary } from "./use-usage-page";
import { usageAddress } from "./usage-address";
import { buildUsageQuery, cacheHitRate, fillDailySeries, formatTokenCount, tokenMix, type UsageRangeState } from "./usage-model";
import { DetailLines, USAGE_ROW, UsageChart, UsageNumbers, UsageRestRow, UsageRowsLoading, type UsageNumber } from "./usage-overview-parts";
import { formatCost, formatMicrosCompact } from "./usage-summary-model";

const MOST_MODELS = 7;

/** What the models cost in the range. Everything that was counted for it stands on the page behind "All turns". */
export function ModelsTab({ range }: { range: UsageRangeState }): React.JSX.Element {
  const query = useUsage(React.useMemo(() => buildUsageQuery(range, "all", 1), [range]));
  const usage = query.data, totals = usage?.totals;
  const spend = useRangeSummary(range), summary = spend.data;
  const account = useBillingAccount();
  const name = useModelNames();
  const days = React.useMemo(() => fillDailySeries(usage?.daily ?? [], range), [range, usage]);
  // Where nothing has a price the columns are tokens.
  const priced = (totals?.totalCostUsd ?? 0) > 0;
  const columns = React.useMemo(() => days.map((d) => ({ day: d.day, value: priced ? d.costUsd : d.totalTokens })), [days, priced]);

  const failed = !usage && query.isError;
  const loading = !totals && !failed;
  const credits = creditsLeft(account.data, summary);
  const numbers: UsageNumber[] = [
    {
      label: "Cost", value: totals ? formatCost(totals.totalCostUsd) : "—", loading,
      details: (
        <>
          <DetailLines
            lines={[
              summary && ["Billed by ton618", formatMicrosCompact(summary.totals.billedMicros)],
              summary && ["Your own plans, estimated", formatMicrosCompact(summary.totals.estApiMicros)],
              totals && totals.turnCount > 0 && ["Per turn", formatCost(totals.totalCostUsd / totals.turnCount)],
            ]}
          />
          <MonthlyBudget />
        </>
      ),
    },
    {
      label: "Tokens", value: totals ? formatTokenCount(totals.totalTokens) : "—", loading,
      details: totals && <DetailLines lines={[...tokenMix(totals).map((s) => [s.label, formatTokenCount(s.value)] as const), ["From cache", `${Math.round(cacheHitRate(totals) * 100)}%`]]} />,
    },
    {
      label: "Turns", value: totals ? totals.turnCount.toLocaleString("en-US") : "—", loading,
      details: totals && <DetailLines lines={[["Sessions", totals.threadCount.toLocaleString("en-US")], ...(usage?.byHarness ?? []).map((h) => [h.label, h.turns.toLocaleString("en-US")] as const)]} />,
    },
  ];
  if (credits) {
    numbers.push({
      ...credits, loading: false,
      details: (
        <>
          <DetailLines lines={credits.lines} />
          <AppLink to="/settings/billing" className="w-fit text-caption text-muted-foreground-1 transition-colors hover:text-foreground">Billing</AppLink>
        </>
      ),
    });
  } else if (!account.isError && (account.isPending || (!summary && !spend.isError && account.data.officialRoutes !== false))) numbers.push({ label: "Credits left", value: "", loading: true, details: null });

  return (
    <div className={cn("flex flex-col gap-3 transition-opacity duration-200", query.isPlaceholderData && "opacity-70")}>
      <UsageNumbers numbers={numbers} />
      {failed ? (
        <Notice details={[{ label: "Message", value: query.error!.message }]} action={<NoticeAction onClick={() => void query.refetch()}>Try again</NoticeAction>}>
          What the models used couldn't load.
        </Notice>
      ) : (
        <UsageChart
          days={columns}
          label={priced ? "Cost per day" : "Tokens per day"}
          loading={loading}
          empty="No turns in this range"
          describe={(from, to) => {
            const part = days.slice(from, to), sum = (of: (d: (typeof days)[number]) => number) => part.reduce((n, d) => n + of(d), 0);
            return `${formatCost(sum((d) => d.costUsd))} · ${formatTokenCount(sum((d) => d.totalTokens))} tokens · ${sum((d) => d.turns).toLocaleString("en-US")} turns`;
          }}
        />
      )}
      <SettingsCard data-slot="usage-models">
        {loading ? <UsageRowsLoading /> : modelRows(usage?.byModel ?? []).map((m) => (
          <div key={m.key} className={USAGE_ROW}>
            {m.key === OTHER ? <span className="min-w-0 truncate text-muted-foreground-1">{m.label}</span> : <ModelName name={name(m.key, m.label)} model={`${m.key} ${m.label}`} size={13} title={m.key} className="gap-2 text-foreground" />}
            <span className="ml-auto shrink-0 text-muted-foreground-2 tabular-nums">{formatTokenCount(m.tokens)}</span>
            <span className="w-20 shrink-0 text-right text-foreground tabular-nums">{formatCost(m.costUsd)}</span>
          </div>
        ))}
        <UsageRestRow to={usageAddress({ range, page: "turns" })}>All turns</UsageRestRow>
      </SettingsCard>
    </div>
  );
}

const OTHER = "\0other";

/** The most expensive ones first, and one row for all that have no place. */
function modelRows(rows: readonly UsageBreakdownRow[]): Pick<UsageBreakdownRow, "key" | "label" | "tokens" | "costUsd">[] {
  const sorted = [...rows].sort((a, b) => b.costUsd - a.costUsd || b.tokens - a.tokens);
  if (sorted.length <= MOST_MODELS) return sorted;
  const rest = sorted.slice(MOST_MODELS - 1);
  return [...sorted.slice(0, MOST_MODELS - 1), { key: OTHER, label: `${rest.length} more models`, tokens: rest.reduce((n, m) => n + m.tokens, 0), costUsd: rest.reduce((n, m) => n + m.costUsd, 0) }];
}
