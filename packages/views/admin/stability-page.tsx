import * as React from "react";
import type { AdminRange, AdminStability } from "@galaxia/core";
import { useAdminStability } from "@galaxia/core";
import { cn } from "@galaxia/ui";
import {
  ADMIN_RANGES,
  formatBucketLabel,
  formatBucketTitle,
  formatCount,
  formatLatency,
  formatRatio,
  granularityForRange,
} from "./admin-format";
import {
  AdminCard,
  AdminPageHeader,
  AdminTable,
  CellLink,
  KpiGrid,
  Pill,
  Segmented,
  type AdminColumn,
} from "./admin-shared";
import { BarList, ChartLegend, SERIES_COLOR, SeriesChart, type ChartBucket, type ChartSeries } from "./charts";

type MachineErrorRow = AdminStability["machineErrors"][number];
type LifecycleRow = AdminStability["lifecycle"][number];

const SERIES: ChartSeries[] = [
  { key: "wakes", label: "Wakes", color: SERIES_COLOR.ink },
  { key: "sleeps", label: "Sleeps", color: SERIES_COLOR.muted },
  { key: "errors", label: "Errors", color: SERIES_COLOR.danger },
  { key: "oom", label: "OOM kills", color: SERIES_COLOR.amber },
];

const MACHINE_ERROR_COLUMNS: AdminColumn<MachineErrorRow>[] = [
  {
    key: "machine",
    header: "Machine",
    className: "w-[220px]",
    cell: (r) => (
      <CellLink to={`/admin/machines/${r.machineId}`} title={r.machineId}>
        {r.name || r.machineId.slice(0, 8)}
      </CellLink>
    ),
  },
  {
    key: "errors",
    header: "Errors",
    className: "w-[80px] text-right tabular-nums",
    skeleton: "w-8",
    cell: (r) => <span className="text-destructive">{formatCount(r.errors)}</span>,
  },
  {
    key: "last",
    header: "Last error",
    cell: (r) => <span className="text-muted-foreground-1" title={r.lastError}>{r.lastError ?? "—"}</span>,
  },
];

const LIFECYCLE_COLUMNS: AdminColumn<LifecycleRow>[] = [
  {
    key: "type",
    header: "Operation",
    cell: (r) => <span className="font-mono text-[11px] text-foreground">{r.type}</span>,
  },
  {
    key: "count",
    header: "Count",
    className: "w-[88px] text-right tabular-nums",
    skeleton: "w-8",
    cell: (r) => formatCount(r.count),
  },
  {
    key: "failed",
    header: "Failed",
    className: "w-[120px] text-right tabular-nums",
    skeleton: "w-10",
    cell: (r) =>
      r.failed > 0 ? (
        <span className="text-destructive">
          {formatCount(r.failed)} <span className="text-muted-foreground-3">({formatRatio(r.count > 0 ? r.failed / r.count : 0)})</span>
        </span>
      ) : (
        <span className="text-muted-foreground-3">0</span>
      ),
  },
  {
    key: "p95",
    header: "p95",
    className: "w-[88px] text-right tabular-nums",
    skeleton: "w-10",
    cell: (r) => formatLatency(r.p95Ms),
  },
];

export function AdminStabilityPage(): React.JSX.Element {
  const [range, setRange] = React.useState<AdminRange>("7d");
  const query = useAdminStability(range);
  const s = query.data;
  const loading = query.isLoading;
  const granularity = granularityForRange(range);

  const buckets = React.useMemo<ChartBucket[]>(
    () =>
      (s?.series ?? []).map((p) => ({
        title: formatBucketTitle(p.t, granularity),
        label: formatBucketLabel(p.t, granularity),
        values: { wakes: p.wakes, sleeps: p.sleeps, errors: p.errors, oom: p.oom },
      })),
    [s?.series, granularity],
  );

  const totalFailures = (s?.failureCodes ?? []).reduce((sum, f) => sum + f.count, 0);

  return (
    <div className="flex min-w-0 flex-col gap-6">
      <AdminPageHeader
        title="Stability"
        description="Where runs and machines fail: error codes, lifecycle operations, OOM kills and disconnects."
        actions={<Segmented label="Range" options={ADMIN_RANGES} value={range} onChange={setRange} />}
      />

      <div className={cn("flex flex-col gap-4 transition-opacity duration-200", query.isPlaceholderData && "opacity-70")}>
        {query.isError && <span className="-mt-3 text-micro text-destructive">{query.error.message}</span>}
        <KpiGrid
          loading={loading}
          tiles={[
            {
              key: "oom",
              label: "OOM kills",
              value: s ? s.oomKills : null,
              format: formatCount,
              tone: s && s.oomKills > 0 ? "danger" : "default",
              detail: "Processes killed for memory",
            },
            {
              key: "disconnects",
              label: "Daemon disconnects",
              value: s ? s.daemonDisconnects : null,
              format: formatCount,
              detail: "Machine node dropped its socket",
            },
            {
              key: "repairs",
              label: "Reconciler repairs",
              value: s ? s.reconcilerRepairs : null,
              format: formatCount,
              detail: "Drift fixed between DB and provider",
            },
          ]}
        />

        <AdminCard title="Lifecycle activity" aside={<ChartLegend series={SERIES} />}>
          <SeriesChart buckets={buckets} series={SERIES} format={formatCount} integer loading={loading} height={140} />
        </AdminCard>

        <div className="grid grid-cols-1 gap-4 @3xl:grid-cols-2">
          <AdminCard title="Failure codes" aside={s ? `${formatCount(totalFailures)} failures` : undefined}>
            <BarList
              loading={loading}
              tone="danger"
              empty="No failures in this range."
              rows={(s?.failureCodes ?? []).map((f) => ({
                key: f.code,
                label: <span className="font-mono text-[11px]">{f.code}</span>,
                value: f.count,
                display: formatCount(f.count),
                sub: totalFailures > 0 ? `${formatRatio(f.count / totalFailures)} of failures` : undefined,
              }))}
            />
          </AdminCard>
          <AdminTable
            title="Lifecycle operations"
            columns={LIFECYCLE_COLUMNS}
            rows={s?.lifecycle ?? []}
            rowKey={(r) => r.type}
            loading={loading}
            skeletonRows={5}
            empty="No lifecycle operations in this range."
            minWidth={420}
          />
        </div>

        <AdminTable
          title="Machine errors"
          aside={
            s ? (
              <Pill tone={(s.machineErrors ?? []).length > 0 ? "danger" : "neutral"}>
                {(s.machineErrors ?? []).length} machines
              </Pill>
            ) : undefined
          }
          columns={MACHINE_ERROR_COLUMNS}
          rows={(s?.machineErrors ?? []).slice().sort((a, b) => b.errors - a.errors || a.machineId.localeCompare(b.machineId))}
          rowKey={(r) => r.machineId}
          loading={loading}
          skeletonRows={4}
          empty="No machine errors in this range."
          minWidth={560}
        />
      </div>
    </div>
  );
}
