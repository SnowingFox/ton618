import * as React from "react";
import { useBillingUsage, type BillingAccount, type BillingUsageBucket, type BillingUsageReport } from "@ton618/core";
import { NumberRoll, Skeleton, cn } from "@ton618/ui";
import { formatTokenCount } from "../settings/usage/usage-model";
import { formatBucketLabel, formatCount, formatDate, formatMachineMinutes, formatMicros } from "./admin-format";
import { AdminCard, AdminTable, CellLink, Segmented, type AdminColumn } from "./admin-shared";
import { ChartLegend, SERIES_COLOR, StackedColumns, type ChartSeries, type ColumnBucket } from "./charts";
import { MachineLink } from "./run-links";

type GroupBy = BillingUsageReport["groupBy"];
type UsageWindow = "period" | "7d" | "30d";

const GROUP_OPTIONS: readonly { id: GroupBy; label: string }[] = [
  { id: "day", label: "Day" },
  { id: "model", label: "Model" },
  { id: "machine", label: "Machine" },
  { id: "thread", label: "Thread" },
  { id: "member", label: "Member" },
];

const WINDOW_OPTIONS: readonly { id: UsageWindow; label: string }[] = [
  { id: "period", label: "This period" },
  { id: "7d", label: "7d" },
  { id: "30d", label: "30d" },
];

const DAY_SERIES: ChartSeries[] = [
  { key: "machine", label: "Machines", color: SERIES_COLOR.ink },
  { key: "model", label: "Models", color: SERIES_COLOR.muted },
];

/** Stable "now" per window choice so the query key doesn't churn every render. */
function windowBounds(usageWindow: UsageWindow, account: BillingAccount | undefined): { from?: string; to?: string } {
  if (usageWindow === "period") {
    return account ? { from: account.periodStart, to: account.periodEnd } : {};
  }
  const days = usageWindow === "7d" ? 7 : 30;
  const now = new Date();
  now.setMinutes(0, 0, 0);
  const to = new Date(now.getTime() + 3_600_000);
  const from = new Date(to.getTime() - days * 86_400_000);
  return { from: from.toISOString(), to: to.toISOString() };
}

function bucketCell(groupBy: GroupBy, b: BillingUsageBucket): React.ReactNode {
  const label = b.label || b.key;
  // "Other threads" is a sum without a page of its own.
  switch (b.key ? groupBy : undefined) {
    case "day":
      return <span className="text-foreground tabular-nums">{formatBucketLabel(`${b.key}T12:00:00`, "day")}</span>;
    case "machine":
      return (
        <MachineLink id={b.key} title={b.key}>{label}</MachineLink>
      );
    case "thread":
      return (
        <CellLink to={`/threads/${b.key}`} title={b.key}>
          {label}
        </CellLink>
      );
    default:
      return (
        <span className="text-foreground" title={b.key}>
          {label}
        </span>
      );
  }
}

/** What was billed, by day, model, machine, thread or member. In Admin and in Settings. */
export function BilledUsageSection({ account, title = "Usage" }: { account: BillingAccount | undefined; title?: React.ReactNode }): React.JSX.Element {
  const [groupBy, setGroupBy] = React.useState<GroupBy>("day");
  const [usageWindow, setUsageWindow] = React.useState<UsageWindow>("period");
  const bounds = React.useMemo(
    () => windowBounds(usageWindow, account),
    // Only the period bounds matter; the account object changes on every metering tick.
    // eslint-disable-next-line react-hooks/exhaustive-deps
    [usageWindow, account?.periodStart, account?.periodEnd],
  );
  const query = useBillingUsage({ groupBy, ...bounds }, { enabled: usageWindow !== "period" || Boolean(account) });
  const report = query.data;
  const loading = query.isLoading || (usageWindow === "period" && !account);
  const totals = report?.totals;

  const buckets = React.useMemo(() => {
    const list = report?.buckets ?? [];
    if (groupBy === "day") return list.slice().sort((a, b) => a.key.localeCompare(b.key));
    return list
      .slice()
      .sort((a, b) => Number(!a.key) - Number(!b.key) || b.machineMicros + b.modelMicros - (a.machineMicros + a.modelMicros) || a.key.localeCompare(b.key));
  }, [report?.buckets, groupBy]);

  const columns = React.useMemo<ColumnBucket[]>(
    () =>
      groupBy === "day"
        ? buckets.map((b) => ({
            key: b.key,
            label: formatBucketLabel(`${b.key}T12:00:00`, "day"),
            title: formatDate(`${b.key}T12:00:00`),
            values: { machine: b.machineMicros, model: b.modelMicros },
          }))
        : [],
    [buckets, groupBy],
  );

  const tableColumns: AdminColumn<BillingUsageBucket>[] = [
    {
      key: "key",
      header: GROUP_OPTIONS.find((g) => g.id === groupBy)?.label ?? "Key",
      cell: (b) => bucketCell(groupBy, b),
    },
    {
      key: "minutes",
      header: "Machine minutes",
      className: "w-[104px] text-right tabular-nums text-muted-foreground-1",
      cell: (b) => formatCount(b.machineMinutes),
    },
    {
      key: "machine",
      header: "Machines",
      className: "w-[96px] text-right tabular-nums",
      cell: (b) => formatMicros(b.machineMicros),
    },
    {
      key: "model",
      header: "Models",
      className: "w-[96px] text-right tabular-nums",
      cell: (b) => formatMicros(b.modelMicros),
    },
    {
      key: "tokens",
      header: "Tokens in · out",
      className: "w-[128px] text-right tabular-nums text-muted-foreground-1",
      cell: (b) => `${formatTokenCount(b.inputTokens)} · ${formatTokenCount(b.outputTokens)}`,
    },
    {
      key: "byok",
      header: "BYOK tokens",
      className: "w-[104px] text-right tabular-nums text-muted-foreground-2",
      cell: (b) => (b.byokTokens > 0 ? formatTokenCount(b.byokTokens) : "—"),
    },
    {
      key: "total",
      header: "Total",
      className: "w-[96px] text-right tabular-nums font-medium",
      cell: (b) => <span className="text-foreground">{formatMicros(b.machineMicros + b.modelMicros)}</span>,
    },
  ];

  const stats = [
    { key: "total", label: "Billed", value: totals ? totals.machineMicros + totals.modelMicros : null, format: formatMicros },
    { key: "machine", label: "Machine time", value: totals?.machineMicros ?? null, format: formatMicros, sub: totals ? formatMachineMinutes(totals.machineMinutes) : "" },
    { key: "model", label: "Model usage", value: totals?.modelMicros ?? null, format: formatMicros, sub: totals ? `${formatTokenCount(totals.inputTokens)} in · ${formatTokenCount(totals.outputTokens)} out` : "" },
    { key: "byok", label: "BYOK tokens", value: totals?.byokTokens ?? null, format: formatTokenCount, sub: account?.billingEnforced === false ? "On your own keys" : "Not billed to credits" },
  ];

  return (
    <section className="flex flex-col gap-3">
      <div className="flex flex-wrap items-end justify-between gap-2 px-0.5">
        {title && <h2 className="text-label font-medium text-foreground">{title}</h2>}
        <div className="flex flex-wrap items-center gap-2">
          <Segmented label="Window" options={WINDOW_OPTIONS} value={usageWindow} onChange={setUsageWindow} />
          <Segmented label="Group by" options={GROUP_OPTIONS} value={groupBy} onChange={setGroupBy} />
        </div>
      </div>

      <div className={cn("flex flex-col gap-3 transition-opacity duration-200", query.isPlaceholderData && "opacity-70")}>
        <div className="grid grid-cols-2 gap-px overflow-hidden rounded-[var(--radius-card)] border-[0.5px] border-card-hairline bg-border-1 shadow-card @3xl:grid-cols-4">
          {stats.map((s) => (
            <div key={s.key} className="flex min-w-0 flex-col gap-1 bg-card px-4 py-3">
              <span className="text-micro text-muted-foreground-2">{s.label}</span>
              <span className="flex h-7 items-center">
                {loading || s.value === null ? (
                  <Skeleton className="h-6 w-20" />
                ) : (
                  <NumberRoll value={s.value} format={s.format} className="font-sans text-title font-semibold tracking-[-0.02em] text-foreground" />
                )}
              </span>
              <span className="h-4 truncate text-micro text-muted-foreground-3 tabular-nums">{loading ? "" : (s.sub ?? "")}</span>
            </div>
          ))}
        </div>

        {groupBy === "day" && (
          <AdminCard title="Daily spend" aside={<ChartLegend series={DAY_SERIES} kind="rect" />}>
            <StackedColumns
              buckets={columns}
              series={DAY_SERIES}
              format={(v) => (v === 0 ? "$0" : formatMicros(v))}
              loading={loading}
            />
          </AdminCard>
        )}

        <AdminTable
          columns={tableColumns}
          rows={buckets}
          rowKey={(b) => b.key}
          loading={loading}
          error={query.error}
          skeletonRows={6}
          empty="No billed usage in this window."
          minWidth={820}
        />
      </div>
    </section>
  );
}
