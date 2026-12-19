import * as React from "react";
import { RefreshCw } from "lucide-react";
import type { AdminOverview, AdminRange, TelemetryEvent } from "@ton618/core";
import { useAdminOverview, useAdminStorage, useHealth } from "@ton618/core";
import { IconButton, Button, Skeleton, cn } from "@ton618/ui";
import { resolveStorageDisplay } from "../common/storage-format";
import {
  ADMIN_RANGES,
  countAwake,
  formatBucketLabel,
  formatBucketTitle,
  formatCount,
  formatLatency,
  formatMicros,
  formatPercentileTile,
  formatRatio,
  formatTimestamp,
  granularityForRange,
} from "./admin-format";
import {
  AdminCard,
  AdminPageHeader,
  AdminTable,
  CellLink,
  KpiGrid,
  Segmented,
  SeverityDot,
  type AdminColumn,
  type KpiTileSpec,
} from "./admin-shared";
import { SERIES_COLOR, ChartLegend, SeriesChart, type ChartBucket, type ChartSeries } from "./charts";

/** Short human message for a telemetry event (falls back to its type). */
export function eventMessage(ev: TelemetryEvent): string {
  const data = ev.data ?? {};
  for (const key of ["message", "error", "reason", "detail", "code"]) {
    const v = data[key];
    if (typeof v === "string" && v.trim()) return v;
  }
  return ev.type;
}

function overviewTiles(o: AdminOverview | undefined): KpiTileSpec[] {
  const awake = o ? countAwake(o.machines.byStatus ?? {}) : null;
  const cold = formatPercentileTile(o?.coldStartMs);
  const wake = formatPercentileTile(o?.wakeMs);
  const memShare = o && o.machines.memoryCapGb > 0 ? o.machines.awakeMemoryGb / o.machines.memoryCapGb : null;
  return [
    {
      key: "awake",
      label: "Awake machines",
      value: awake,
      format: (n) => `${formatCount(n)} / ${formatCount(o?.machines.total ?? 0)}`,
      meter: memShare,
      detail: o
        ? o.machines.memoryCapGb > 0
          ? `${formatCount(o.machines.awakeMemoryGb)} of ${formatCount(o.machines.memoryCapGb)} GB memory`
          : `${formatCount(o.machines.awakeMemoryGb)} GB memory · no cap`
        : undefined,
    },
    {
      key: "runs",
      label: "Runs",
      value: o ? o.runs.total : null,
      format: formatCount,
      detail: o
        ? `${formatRatio(o.runs.successRate)} success · ${formatCount(o.runs.failed)} failed`
        : undefined,
      tone: o && o.runs.total > 0 && o.runs.successRate < 0.8 ? "danger" : "default",
    },
    {
      key: "cold",
      label: "Cold start p50",
      value: cold.empty ? null : (o?.coldStartMs.p50 ?? null),
      format: formatLatency,
      detail: cold.detail,
    },
    {
      key: "wake",
      label: "Wake p50",
      value: wake.empty ? null : (o?.wakeMs.p50 ?? null),
      format: formatLatency,
      detail: wake.detail,
    },
    {
      key: "gateway",
      label: "Gateway requests",
      value: o ? o.gateway.requests : null,
      format: formatCount,
      detail: o
        ? `${formatRatio(o.gateway.errorRate)} errors · p95 ${formatLatency(o.gateway.latencyMs.count > 0 ? o.gateway.latencyMs.p95 : undefined)}`
        : undefined,
      tone: o && o.gateway.errorRate >= 0.05 ? "danger" : "default",
    },
    {
      key: "spend",
      label: "Spend",
      value: o ? o.billing.machineMicros + o.billing.modelMicros : null,
      format: formatMicros,
      detail: o
        ? `Machines ${formatMicros(o.billing.machineMicros)} · Models ${formatMicros(o.billing.modelMicros)}`
        : undefined,
    },
    {
      key: "checkpoints",
      label: "Checkpoints",
      value: o ? o.checkpoint.count : null,
      format: formatCount,
      detail: o
        ? `${formatCount(o.checkpoint.failed)} failed · ${formatRatio(o.checkpoint.restoreSuccessRate)} restores ok`
        : undefined,
    },
    {
      key: "prebuild",
      label: "Prebuild hit rate",
      value: o ? o.prebuild.hitRate * 100 : null,
      format: (n) => formatRatio(n / 100),
      detail: o ? `${formatCount(o.prebuild.ready)} ready · ${formatCount(o.prebuild.failed)} failed` : undefined,
    },
  ];
}

const RUN_SERIES: ChartSeries[] = [
  { key: "runs", label: "Runs", color: SERIES_COLOR.ink, area: true },
  { key: "failures", label: "Failures", color: SERIES_COLOR.danger },
];
const AWAKE_SERIES: ChartSeries[] = [{ key: "awakeMachines", label: "Awake", color: SERIES_COLOR.ink, area: true }];
const GATEWAY_SERIES: ChartSeries[] = [{ key: "gatewayRequests", label: "Requests", color: SERIES_COLOR.ink, area: true }];
const COST_SERIES: ChartSeries[] = [{ key: "costMicros", label: "Cost", color: SERIES_COLOR.ink, area: true }];

const ERROR_COLUMNS: AdminColumn<TelemetryEvent>[] = [
  {
    key: "time",
    header: "Time",
    className: "w-[132px] text-muted-foreground-2 tabular-nums",
    cell: (ev) => formatTimestamp(ev.time),
  },
  {
    key: "type",
    header: "Event",
    className: "w-[200px]",
    cell: (ev) => (
      <span className="inline-flex min-w-0 items-center gap-2">
        <SeverityDot severity={ev.severity} />
        <span className="truncate font-mono text-[11px] text-foreground">{ev.type}</span>
      </span>
    ),
  },
  {
    key: "message",
    header: "Message",
    cell: (ev) => (
      <span className="text-muted-foreground-1" title={eventMessage(ev)}>
        {eventMessage(ev)}
      </span>
    ),
  },
  {
    key: "subject",
    header: "Machine · run",
    className: "w-[160px]",
    skeleton: "w-20",
    cell: (ev) =>
      ev.machineId ? (
        <CellLink to={`/admin/machines/${ev.machineId}`} className="font-mono text-[11px]">
          {ev.machineId.slice(0, 8)}
        </CellLink>
      ) : ev.turnId ? (
        <CellLink to={`/admin/runs/${ev.turnId}`} className="font-mono text-[11px]">
          run {ev.turnId.slice(0, 8)}
        </CellLink>
      ) : (
        <span className="text-muted-foreground-3">{ev.source}</span>
      ),
  },
];

export function AdminOverviewPage(): React.JSX.Element {
  const [range, setRange] = React.useState<AdminRange>("24h");
  const query = useAdminOverview(range);
  const storageQuery = useAdminStorage({ retry: false });
  const healthQuery = useHealth({ retry: false });
  const o = query.data;
  const loading = query.isLoading;
  const granularity = granularityForRange(range);
  const storageLoading =
    storageQuery.isLoading && !storageQuery.data && !healthQuery.data?.storage;
  const storage = resolveStorageDisplay(storageQuery.data, healthQuery.data?.storage);

  const buckets = React.useMemo<ChartBucket[]>(
    () =>
      (o?.series ?? []).map((p) => ({
        title: formatBucketTitle(p.t, granularity),
        label: formatBucketLabel(p.t, granularity),
        values: {
          runs: p.runs,
          failures: p.failures,
          awakeMachines: p.awakeMachines,
          gatewayRequests: p.gatewayRequests,
          costMicros: p.costMicros,
        },
      })),
    [o?.series, granularity],
  );

  return (
    <div className="flex min-w-0 flex-col gap-6">
      <AdminPageHeader
        title="Overview"
        description="Machines, runs, cold starts, gateway traffic and spend across the workspace."
        actions={<Segmented label="Range" options={ADMIN_RANGES} value={range} onChange={setRange} />}
      />

      <div className="-mt-3 flex h-4 items-center gap-1.5 text-micro text-muted-foreground-2">
        <span>{range === "24h" ? "Last 24 hours" : range === "7d" ? "Last 7 days" : "Last 30 days"}</span>
        <span>· refreshes every 15s</span>
        {query.isError && <span className="text-destructive">· {query.error.message}</span>}
      </div>

      <div
        data-slot="admin-storage-line"
        className="flex min-h-9 items-center justify-between gap-3 rounded-lg border border-border-1 bg-surface-1 px-3 py-1.5 text-caption"
      >
        {storageLoading ? (
          <>
            <Skeleton className="h-3.5 w-52" />
            <Skeleton className="h-3.5 w-20" />
          </>
        ) : (
          <>
            <div className="flex min-w-0 items-center gap-2">
              <span
                className={cn(
                  "h-1.5 w-1.5 shrink-0 rounded-full",
                  !storage.known
                    ? "bg-muted-foreground-3"
                    : storage.ok
                      ? "bg-success"
                      : "bg-destructive",
                )}
              />
              <span className="shrink-0 text-muted-foreground-2">Object storage</span>
              <span className="shrink-0 font-medium text-foreground">{storage.providerLabel}</span>
              {storage.target ? (
                <>
                  <span className="hidden shrink-0 text-muted-foreground-3 sm:inline" aria-hidden="true">
                    ·
                  </span>
                  <span
                    className="hidden min-w-0 truncate font-mono text-micro text-muted-foreground-2 sm:inline"
                    title={storage.target}
                  >
                    {storage.target}
                  </span>
                </>
              ) : null}
              {storage.error ? (
                <span className="min-w-0 truncate text-micro text-destructive" title={storage.error}>
                  {storage.error}
                </span>
              ) : null}
            </div>
            <div className="flex shrink-0 items-center gap-2 tabular-nums text-micro text-muted-foreground-2">
              {storage.known && typeof storage.latencyMs === "number" ? (
                <span>{storage.latencyMs}ms</span>
              ) : null}
              <span
                className={cn(
                  "font-medium",
                  !storage.known
                    ? "text-muted-foreground-2"
                    : storage.ok
                      ? "text-success"
                      : "text-destructive",
                )}
              >
                {!storage.known ? "Unconfigured" : storage.ok ? "Healthy" : "Degraded"}
              </span>
              <IconButton
                type="button"
                variant="ghost"
                size="icon-sm"
                className="h-7 w-7 text-muted-foreground-2 hover:text-foreground"
                label="Recheck object storage"
                onClick={() => {
                  void storageQuery.refetch();
                  void healthQuery.refetch();
                }}
              >
                <RefreshCw
                  className={cn("h-3.5 w-3.5", storageQuery.isFetching && "motion-safe:animate-spin")}
                />
              </IconButton>
            </div>
          </>
        )}
      </div>

      <div className={cn("flex flex-col gap-4 transition-opacity duration-200", query.isPlaceholderData && "opacity-70")}>
        <KpiGrid tiles={overviewTiles(o)} loading={loading} columns={4} />

        <div className="grid grid-cols-1 gap-4 @3xl:grid-cols-2">
          <AdminCard title="Runs and failures" aside={<ChartLegend series={RUN_SERIES} />}>
            <SeriesChart buckets={buckets} series={RUN_SERIES} format={formatCount} integer loading={loading} />
          </AdminCard>
          <AdminCard title="Awake machines">
            <SeriesChart buckets={buckets} series={AWAKE_SERIES} format={formatCount} integer loading={loading} />
          </AdminCard>
          <AdminCard title="Gateway requests">
            <SeriesChart buckets={buckets} series={GATEWAY_SERIES} format={formatCount} integer loading={loading} />
          </AdminCard>
          <AdminCard title="Cost">
            <SeriesChart
              buckets={buckets}
              series={COST_SERIES}
              format={(v) => (v === 0 ? "$0" : formatMicros(v))}
              loading={loading}
            />
          </AdminCard>
        </div>

        <AdminTable
          title="Recent errors"
          aside={o ? `${(o.errors ?? []).length}` : undefined}
          columns={ERROR_COLUMNS}
          rows={o?.errors ?? []}
          rowKey={(ev) => ev.id}
          loading={loading}
          error={query.error}
          skeletonRows={5}
          empty="No errors in this range."
          minWidth={640}
        />
      </div>
    </div>
  );
}
