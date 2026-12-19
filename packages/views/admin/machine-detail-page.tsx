import * as React from "react";
import { useParams } from "react-router-dom";
import { ArrowLeft } from "lucide-react";
import type {
  MachineCheckpoint,
  MachineInstance,
  MachineLease,
  MachineMetricSample,
  MachineMetricsRange,
  TelemetryEvent,
} from "@galaxia/core";
import { useAdminEvents, useAdminMachine, useAdminMachineMetrics } from "@galaxia/core";
import { Skeleton, cn } from "@galaxia/ui";
import { formatRelativeTimeAgo } from "../common/format";
import { AppLink } from "../navigation";
import {
  METRICS_RANGES,
  formatBucketLabel,
  formatBucketTitle,
  formatBytes,
  formatTimestamp,
  granularityForRange,
} from "./admin-format";
import {
  AdminCard,
  AdminTable,
  CellLink,
  IdText,
  KeyValueGrid,
  LoadMoreFooter,
  MachineStatus,
  Pill,
  Segmented,
  SeverityDot,
  useCursorRows,
  type AdminColumn,
} from "./admin-shared";
import { SERIES_COLOR, SeriesChart, type ChartBucket } from "./charts";
import { timeFractions } from "./chart-geometry";
import { eventMessage } from "./overview-page";

const RANGE_MS: Record<MachineMetricsRange, number> = { "1h": 3_600_000, "24h": 86_400_000 };

/** Metric samples → chart buckets placed by time, with gaps where the machine slept. */
export function metricBuckets(
  samples: readonly MachineMetricSample[],
  range: MachineMetricsRange,
  now: number,
): ChartBucket[] {
  const from = now - RANGE_MS[range];
  // Only samples inside the window: older ones (clock skew, a wide server bucket) would pile
  // up on the left edge.
  const sorted = samples
    .filter((s) => {
      const t = Date.parse(s.time);
      return t >= from && t <= now + 60_000;
    })
    .sort((a, b) => Date.parse(a.time) - Date.parse(b.time));
  const times = sorted.map((s) => Date.parse(s.time));
  const { xs, gapBefore } = timeFractions(times, from, now);
  const granularity = granularityForRange(range);
  return sorted.map((s, i) => ({
    title: formatBucketTitle(s.time, granularity === "minute" ? "minute" : "hour"),
    label: formatBucketLabel(s.time, granularity === "minute" ? "minute" : "hour"),
    x: xs[i],
    gapBefore: gapBefore[i],
    values: {
      cpu: s.cpuPercent,
      mem: s.memUsedBytes,
      disk: s.diskUsedBytes,
    },
  }));
}

const LIFECYCLE_COLUMNS: AdminColumn<TelemetryEvent>[] = [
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
    header: "Detail",
    cell: (ev) => <span className="text-muted-foreground-1">{eventMessage(ev)}</span>,
  },
  {
    key: "run",
    header: "Run",
    className: "w-[96px]",
    skeleton: "w-14",
    cell: (ev) =>
      ev.turnId ? (
        <CellLink to={`/admin/runs/${ev.turnId}`} className="font-mono text-[11px]">
          {ev.turnId.slice(0, 8)}
        </CellLink>
      ) : (
        <span className="text-muted-foreground-3">{ev.source}</span>
      ),
  },
];

const INSTANCE_COLUMNS: AdminColumn<MachineInstance>[] = [
  { key: "gen", header: "Gen", className: "w-[56px] tabular-nums", skeleton: "w-6", cell: (i) => i.generation },
  {
    key: "state",
    header: "State",
    className: "w-[104px]",
    cell: (i) => (
      <Pill tone={i.state === "failed" || i.state === "missing" ? "danger" : i.state === "running" ? "credit" : "neutral"}>
        {i.state}
      </Pill>
    ),
  },
  { key: "provider", header: "Provider", className: "w-[96px] capitalize", cell: (i) => i.provider },
  {
    key: "ref",
    header: "Provider ref",
    cell: (i) => (
      <span title={i.providerRef} className="font-mono text-[11px] text-muted-foreground-1">
        {i.providerRef}
      </span>
    ),
  },
  {
    key: "started",
    header: "Started",
    className: "w-[132px] text-muted-foreground-2 tabular-nums",
    cell: (i) => formatTimestamp(i.startedAt ?? i.createdAt),
  },
  {
    key: "stopped",
    header: "Stopped",
    className: "w-[132px] text-muted-foreground-2 tabular-nums",
    cell: (i) => (i.stoppedAt ? formatTimestamp(i.stoppedAt) : i.error ? <span className="text-destructive">{i.error}</span> : "—"),
  },
];

const CHECKPOINT_COLUMNS: AdminColumn<MachineCheckpoint>[] = [
  {
    key: "time",
    header: "Created",
    className: "w-[132px] text-muted-foreground-2 tabular-nums",
    cell: (c) => formatTimestamp(c.createdAt),
  },
  { key: "kind", header: "Kind", className: "w-[88px]", cell: (c) => <Pill>{c.kind}</Pill> },
  {
    key: "status",
    header: "Status",
    className: "w-[100px]",
    cell: (c) => (
      <Pill tone={c.status === "failed" ? "danger" : c.status === "committed" ? "credit" : "warn"}>{c.status}</Pill>
    ),
  },
  { key: "reason", header: "Reason", cell: (c) => <span className="text-muted-foreground-1">{c.error ?? c.reason}</span> },
  { key: "gen", header: "Gen", className: "w-[56px] text-right tabular-nums", skeleton: "w-6", cell: (c) => c.generation },
  {
    key: "size",
    header: "Size",
    className: "w-[96px] text-right tabular-nums",
    cell: (c) => <span className="text-foreground">{formatBytes(c.sizeBytes)}</span>,
  },
  {
    key: "files",
    header: "Files",
    className: "w-[72px] text-right tabular-nums",
    skeleton: "w-8",
    cell: (c) => <span className="text-muted-foreground-1">{c.fileCount.toLocaleString()}</span>,
  },
];

const LEASE_COLUMNS: AdminColumn<MachineLease>[] = [
  { key: "kind", header: "Lease", className: "w-[120px]", cell: (l) => <Pill>{l.kind.replace("_", " ")}</Pill> },
  {
    key: "holder",
    header: "Holder",
    cell: (l) => <span className="font-mono text-[11px] text-muted-foreground-1">{l.holder || "—"}</span>,
  },
  { key: "gen", header: "Gen", className: "w-[56px] tabular-nums", skeleton: "w-6", cell: (l) => l.generation },
  {
    key: "expires",
    header: "Expires",
    className: "w-[132px] text-muted-foreground-2 tabular-nums",
    cell: (l) => formatTimestamp(l.expiresAt),
  },
  {
    key: "max",
    header: "Max until",
    className: "w-[132px] text-muted-foreground-2 tabular-nums",
    cell: (l) => (l.maxUntil ? formatTimestamp(l.maxUntil) : "—"),
  },
];

export function AdminMachineDetailPage(): React.JSX.Element {
  const { machineId = "" } = useParams<{ machineId: string }>();
  const [range, setRange] = React.useState<MachineMetricsRange>("1h");
  const machineQuery = useAdminMachine(machineId);
  const metricsQuery = useAdminMachineMetrics(machineId, range);
  const eventsQuery = useAdminEvents({ machineId });
  const events = useCursorRows(eventsQuery);
  const m = machineQuery.data;
  const loading = machineQuery.isLoading;

  const fetchedAt = metricsQuery.dataUpdatedAt || Date.now();
  const samples = metricsQuery.data?.samples ?? [];
  const buckets = React.useMemo(() => metricBuckets(samples, range, fetchedAt), [samples, range, fetchedAt]);
  const latest = samples.length > 0 ? samples[samples.length - 1] : m?.latestMetrics;
  const memLimit = latest?.memLimitBytes ?? 0;
  const diskTotal = latest?.diskTotalBytes ?? 0;

  return (
    <div className="flex min-w-0 flex-col gap-6">
      <div className="flex flex-col gap-2">
        <AppLink
          to="/admin/machines"
          className="inline-flex w-fit items-center gap-1 text-caption text-muted-foreground-2 transition-colors hover:text-foreground"
        >
          <ArrowLeft className="size-3.5" />
          Machines
        </AppLink>
        <div className="flex flex-wrap items-start justify-between gap-3">
          <div className="flex min-w-0 flex-col gap-1">
            <h1 className="flex h-7 min-w-0 items-center gap-2 text-title font-semibold tracking-[-0.02em] text-foreground">
              {loading ? <Skeleton className="h-6 w-48" /> : <span className="truncate">{m?.name || machineId}</span>}
            </h1>
            <div className="flex h-4 min-w-0 items-center gap-2 text-caption text-muted-foreground-2">
              {loading ? (
                <Skeleton className="h-3 w-64" />
              ) : m ? (
                <>
                  <MachineStatus status={m.displayStatus} />
                  <span>·</span>
                  <span className="capitalize">{m.provider}</span>
                  <span>·</span>
                  <span>{m.size}</span>
                  <span>·</span>
                  <span className="font-mono text-[11px]">{m.id}</span>
                </>
              ) : (
                <span className="text-destructive">{machineQuery.error?.message ?? "Machine not found."}</span>
              )}
            </div>
          </div>
          <Segmented label="Metrics range" options={METRICS_RANGES} value={range} onChange={setRange} />
        </div>
      </div>

      <div className={cn("grid grid-cols-1 gap-4 @3xl:grid-cols-3 transition-opacity", metricsQuery.isPlaceholderData && "opacity-70")}>
        <AdminCard title="CPU" aside={latest ? `${Math.round(latest.cpuPercent)}%` : undefined}>
          <SeriesChart
            buckets={buckets}
            series={[{ key: "cpu", label: "CPU", color: SERIES_COLOR.ink, area: true }]}
            format={(v) => `${Math.round(v)}%`}
            yMax={100}
            height={96}
            maxTicks={4}
            loading={metricsQuery.isLoading}
            emptyLabel="No samples (asleep)."
          />
        </AdminCard>
        <AdminCard
          title="Memory"
          aside={latest ? `${formatBytes(latest.memUsedBytes)} / ${formatBytes(memLimit)}` : undefined}
        >
          <SeriesChart
            buckets={buckets}
            series={[{ key: "mem", label: "Memory", color: SERIES_COLOR.ink, area: true }]}
            format={formatBytes}
            yMax={memLimit > 0 ? memLimit : undefined}
            height={96}
            maxTicks={4}
            loading={metricsQuery.isLoading}
            emptyLabel="No samples (asleep)."
          />
        </AdminCard>
        <AdminCard
          title="Disk"
          aside={latest ? `${formatBytes(latest.diskUsedBytes)} / ${formatBytes(diskTotal)}` : undefined}
        >
          <SeriesChart
            buckets={buckets}
            series={[{ key: "disk", label: "Disk", color: SERIES_COLOR.ink, area: true }]}
            format={formatBytes}
            yMax={diskTotal > 0 ? diskTotal : undefined}
            height={96}
            maxTicks={4}
            loading={metricsQuery.isLoading}
            emptyLabel="No samples (asleep)."
          />
        </AdminCard>
      </div>

      <AdminCard title="Raw state" aside={m ? `updated ${formatRelativeTimeAgo(m.updatedAt)}` : undefined}>
        <KeyValueGrid
          loading={loading}
          items={[
            { label: "State", value: m?.state, mono: true },
            { label: "Desired", value: m?.desiredState, mono: true },
            { label: "State version", value: m?.stateVersion },
            { label: "Generation", value: m?.generation },
            { label: "Node", value: m?.nodeId, mono: true },
            { label: "Reason", value: m?.stateReason || m?.error || "—" },
            { label: "Awake since", value: m?.awakeSince ? formatTimestamp(m.awakeSince) : "—" },
            { label: "Slept at", value: m?.sleptAt ? formatTimestamp(m.sleptAt) : "—" },
            { label: "Keep awake until", value: m?.keepAwakeUntil ? formatTimestamp(m.keepAwakeUntil) : "—" },
            { label: "Hibernates", value: m?.hibernatesAt ? formatTimestamp(m.hibernatesAt) : "—" },
            { label: "Reclaims", value: m?.reclaimsAt ? formatTimestamp(m.reclaimsAt) : "—" },
            { label: "Last checkpoint", value: <IdText id={m?.lastCheckpointId} /> },
          ]}
        />
      </AdminCard>

      <AdminTable
        title="Active leases"
        aside={m ? `${(m.activeLeases ?? []).length}` : undefined}
        columns={LEASE_COLUMNS}
        rows={m?.activeLeases ?? []}
        rowKey={(l) => l.id}
        loading={loading}
        skeletonRows={2}
        empty="No active leases. The machine sleeps once idle."
        minWidth={600}
      />

      <div className="grid grid-cols-1 gap-4">
        <AdminTable
          title="Instances"
          aside={m?.instances ? `${m.instances.length}` : undefined}
          columns={INSTANCE_COLUMNS}
          rows={(m?.instances ?? []).slice().sort((a, b) => b.generation - a.generation)}
          rowKey={(i) => i.id}
          loading={loading}
          skeletonRows={3}
          empty="No instances yet."
          minWidth={680}
        />
        <AdminTable
          title="Checkpoints"
          aside={m?.checkpoints ? `${m.checkpoints.length}` : undefined}
          columns={CHECKPOINT_COLUMNS}
          rows={(m?.checkpoints ?? []).slice().sort((a, b) => Date.parse(b.createdAt) - Date.parse(a.createdAt))}
          rowKey={(c) => c.id}
          loading={loading}
          skeletonRows={3}
          empty="No checkpoints yet."
          minWidth={720}
        />
      </div>

      <AdminTable
        title="Lifecycle events"
        columns={LIFECYCLE_COLUMNS}
        rows={events.rows}
        rowKey={(ev) => ev.id}
        loading={eventsQuery.isLoading}
        error={eventsQuery.error}
        skeletonRows={6}
        empty="No events recorded for this machine."
        minWidth={640}
        footer={<LoadMoreFooter noun="events" {...events.footer} />}
      />
    </div>
  );
}
