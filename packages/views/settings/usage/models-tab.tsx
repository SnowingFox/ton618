import * as React from "react";
import { useBillingAccount, useUsage, type UsageBreakdownRow } from "@ton618/core";
import { ModelName, Notice, NoticeAction, SettingsCard, cn } from "@ton618/ui";
import { AppLink } from "../../navigation";
import { BilledMembers } from "./billed-members";
import { creditsLeft } from "./credits-left";
import { MonthlyBudget } from "./monthly-budget";
import { useModelNames, useRangeSummary } from "./use-usage-page";
import { usageAddress } from "./usage-address";
import { utcDays } from "./usage-columns";
import { MemberRows, ModelsOfDays, costRows, otherCounts } from "./usage-day";
import { buildUsageQuery, cacheHitRate, fillDailySeries, formatTokenCount, tokenMix, type UsageRangeState } from "./usage-model";
import { DetailLines, DetailRows, USAGE_ROW, UsageChart, UsageMoreRow, UsageNumbers, UsageRestRow, UsageRowsLoading, type UsageNumber } from "./usage-overview-parts";
import { formatCost, formatMicrosCompact } from "./usage-summary-model";

const MOST_MODELS = 7;

/** What the models cost in the range. A number and a column open what they are made of; every turn stands behind "All turns". */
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

  // The most expensive ones first. A row for one more would be no shorter than that one.
  const [all, setAll] = React.useState(false);
  const models = [...(usage?.byModel ?? [])].sort((a, b) => b.costUsd - a.costUsd || b.tokens - a.tokens);
  const cut = all || models.length <= MOST_MODELS ? models.length : MOST_MODELS - 1;
  const shown = models.slice(0, cut), rest = models.slice(cut);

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
              summary && summary.totals.machineBilledMicros > 0 && ["Of that for Cloud", formatMicrosCompact(summary.totals.machineBilledMicros)],
              summary && ["Your own plans, estimated", formatMicrosCompact(summary.totals.estApiMicros)],
              totals && totals.turnCount > 0 && ["Per turn", formatCost(totals.totalCostUsd / totals.turnCount)],
              summary && summary.totals.unpricedTokens > 0 && ["Tokens without a price", <span key="unpriced" title={summary.totals.unpricedModels.join(", ")}>{formatTokenCount(summary.totals.unpricedTokens)}</span>],
            ]}
          />
          <BilledMembers summary={summary} all={usageAddress({ range, page: "turns" })} />
          <MonthlyBudget />
        </>
      ),
    },
    {
      label: "Tokens", value: totals ? formatTokenCount(totals.totalTokens) : "—", loading,
      details: totals && (
        <>
          <DetailLines lines={[...tokenMix(totals).map((s) => [s.label, formatTokenCount(s.value)] as const), ["From cache", `${Math.round(cacheHitRate(totals) * 100)}%`]]} />
          <DetailRows rows={(summary?.splits.private ?? []).filter((s) => s.totals.tokens > 0).map((s) => ({ key: s.key, label: s.label, values: [formatTokenCount(s.totals.tokens)] }))} />
        </>
      ),
    },
    {
      label: "Turns", value: totals ? totals.turnCount.toLocaleString("en-US") : "—", loading,
      details: totals && (
        <>
          <DetailLines lines={[["Sessions", totals.threadCount.toLocaleString("en-US")]]} />
          <DetailRows title="Harnesses" {...costRows(usage.byHarness, (h) => h.label, (h) => h.turns)} />
          <MemberRows members={usage.byMember} count />
        </>
      ),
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
          details={(from, to) => <ModelsOfDays {...utcDays(days[from]!.day, days[to - 1]!.day, usage ?? {})} name={name} />}
          describe={(from, to) => {
            const part = days.slice(from, to), sum = (of: (d: (typeof days)[number]) => number) => part.reduce((n, d) => n + of(d), 0);
            return `${formatCost(sum((d) => d.costUsd))} · ${formatTokenCount(sum((d) => d.totalTokens))} tokens · ${sum((d) => d.turns).toLocaleString("en-US")} turns`;
          }}
        />
      )}
      <SettingsCard data-slot="usage-models">
        {loading ? <UsageRowsLoading /> : shown.map((m) => (
          <div key={m.key} title={otherCounts(m)} className={USAGE_ROW}>
            <ModelName name={name(m.key, m.label)} model={`${m.key} ${m.label}`} size={13} className="gap-2 text-foreground" />
            <ModelValues rows={[m]} />
          </div>
        ))}
        {rest.length > 0 && <UsageMoreRow label={`${rest.length} more models`} values={<ModelValues rows={rest} />} onClick={() => setAll(true)} />}
        <UsageRestRow to={usageAddress({ range, page: "turns" })}>All turns</UsageRestRow>
      </SettingsCard>
    </div>
  );
}

function ModelValues({ rows }: { rows: readonly UsageBreakdownRow[] }): React.JSX.Element {
  return (
    <>
      <span className="ml-auto shrink-0 text-muted-foreground-2 tabular-nums">{formatTokenCount(rows.reduce((n, m) => n + m.tokens, 0))}</span>
      <span className="w-20 shrink-0 text-right text-foreground tabular-nums">{formatCost(rows.reduce((n, m) => n + m.costUsd, 0))}</span>
    </>
  );
}
