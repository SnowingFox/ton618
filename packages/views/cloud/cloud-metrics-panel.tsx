import * as React from "react";
import {
  useCloudSandboxMetrics,
  type CloudConfig,
  type CloudSandbox,
  type CloudSandboxMetric,
} from "@ton618/core";
import {
  Skeleton,
  buildAreaPath,
  buildLinePath,
  buildSeriesPoints,
  cn,
  evenFractions,
  nearestIndex,
} from "@ton618/ui";
import { countedDiskFolder, formatBytes, formatClock, formatMiB } from "./cloud-model";

const GIB = 1024 ** 3;
const MIB = 1024 ** 2;
const SPARK_W = 268;
const SPARK_H = 30;
const MAX_BUFFERED_SANDBOXES = 20;
const MAX_BUFFERED_POINTS = 60;
const METRICS_WINDOW_MS = 15 * 60_000;

interface BufferedMetrics {
  savedAt: number;
  samples: CloudSandboxMetric[];
}

/**
 * Per-sandbox in-memory metrics buffer so providers that return only 1 sample per poll
 * still build a smooth sparkline while the popover stays open. Entries expire after 15m
 * so reopening a popover later never displays stale readings as live.
 */
const metricsBuffer = new Map<string, BufferedMetrics>();

export function clearCloudMetricsBuffer(): void {
  metricsBuffer.clear();
}

function capitalize(value: string): string {
  return value ? value.charAt(0).toUpperCase() + value.slice(1) : value;
}

export interface CloudPopoverHardware {
  /** Size label ("Large", "XL"), falling back to "Cloud" when size is unknown. */
  title: string;
  /** Compact 1-line hardware spec ("4 vCPU · 8 GB · 40 GB disk"). */
  spec: string;
  memTotalBytes: number;
  diskTotalBytes: number;
}

/** Resolve header title and 1-line hardware specs from the sandbox or workspace size ladder. */
export function cloudPopoverHardware(
  sandbox: Pick<CloudSandbox, "size" | "vcpu" | "memoryMb" | "diskMb"> | null,
  config: Pick<CloudConfig, "sizes" | "defaultSize"> | undefined,
): CloudPopoverHardware {
  const sizes = config?.sizes ?? [];
  const sizeId = sandbox?.size || config?.defaultSize || "";
  const rung = sizeId ? sizes.find((s) => s.id === sizeId) : undefined;
  const title = rung?.label || (sizeId ? capitalize(sizeId) : "Cloud");
  const vcpu = sandbox?.vcpu || rung?.vcpu || 0;
  const memoryMb = sandbox?.memoryMb || rung?.memoryMb || 0;
  const diskMb = sandbox?.diskMb || rung?.diskMb || 0;
  const spec = [
    vcpu ? `${vcpu} vCPU` : "",
    memoryMb ? formatMiB(memoryMb) : "",
    diskMb ? `${formatMiB(diskMb)} disk` : "",
  ]
    .filter(Boolean)
    .join(" · ");
  return {
    title,
    spec,
    memTotalBytes: memoryMb * MIB,
    diskTotalBytes: diskMb * MIB,
  };
}

function formatGbNumber(gb: number): string {
  if (!Number.isFinite(gb) || gb <= 0) return "0";
  if (gb < 0.01) return "<0.01";
  if (gb < 0.1) return gb.toFixed(2);
  const rounded = Math.round(gb * 10) / 10;
  return Number.isInteger(rounded) ? String(rounded) : rounded.toFixed(1);
}

/** Compact GiB pair ("0.5 of 8 GB", "7.8 of 40 GB"); falls back to formatted bytes if total is unknown. */
export function formatGiBOf(usedBytes: number, totalBytes: number): string {
  const safeUsed = Number.isFinite(usedBytes) && usedBytes > 0 ? usedBytes : 0;
  if (!Number.isFinite(totalBytes) || totalBytes <= 0) {
    return formatBytes(safeUsed);
  }
  return `${formatGbNumber(safeUsed / GIB)} of ${formatGbNumber(totalBytes / GIB)} GB`;
}

/**
 * Merge buffered metrics with an incoming poll, sorted ascending by timestamp, deduplicated
 * per second (latest sample wins), pruned to the newest `windowMs` window (default 15m),
 * and capped to `maxPoints` (default 60).
 */
export function mergeCloudMetrics(
  prev: readonly CloudSandboxMetric[],
  incoming: readonly CloudSandboxMetric[] | undefined,
  maxPoints = MAX_BUFFERED_POINTS,
  windowMs = METRICS_WINDOW_MS,
): CloudSandboxMetric[] {
  const combined: { ms: number; sample: CloudSandboxMetric }[] = [];
  for (const list of [prev, incoming]) {
    if (!list) continue;
    for (const sample of list) {
      if (!sample?.at) continue;
      const ms = Date.parse(sample.at);
      if (Number.isFinite(ms)) combined.push({ ms, sample });
    }
  }
  if (combined.length === 0) return [];
  combined.sort((a, b) => a.ms - b.ms);
  const newestMs = combined[combined.length - 1]!.ms;
  const cutoff = newestMs - windowMs;
  const deduped: CloudSandboxMetric[] = [];
  let lastSec = Number.NaN;
  for (const { ms, sample } of combined) {
    if (ms < cutoff) continue;
    const sec = Math.floor(ms / 1000);
    if (sec === lastSec) {
      deduped[deduped.length - 1] = sample;
    } else {
      deduped.push(sample);
      lastSec = sec;
    }
  }
  return deduped.length > maxPoints ? deduped.slice(-maxPoints) : deduped;
}

function readFreshBuffer(sandboxId: string): CloudSandboxMetric[] {
  const entry = metricsBuffer.get(sandboxId);
  if (!entry) return [];
  if (Date.now() - entry.savedAt > METRICS_WINDOW_MS) return [];
  return entry.samples;
}

function isNonRetryableClientError(err: unknown): boolean {
  const status = (err as { status?: number } | null)?.status;
  return typeof status === "number" && status >= 400 && status < 500;
}

function useAccumulatedCloudMetrics(sandboxId: string, enabled: boolean) {
  const query = useCloudSandboxMetrics(sandboxId, "15m", {
    enabled,
    retry: (count, error) => !isNonRetryableClientError(error) && count < 2,
    refetchInterval: (q) => {
      if (!enabled) return false;
      if (isNonRetryableClientError(q.state.error)) return false;
      return 5000;
    },
  });
  const buffered = readFreshBuffer(sandboxId);
  const samples = React.useMemo(
    () => mergeCloudMetrics(buffered, query.data),
    [buffered, query.data],
  );

  React.useEffect(() => {
    if (!query.data || query.data.length === 0) return;
    const prev = readFreshBuffer(sandboxId);
    const next = mergeCloudMetrics(prev, query.data);
    metricsBuffer.delete(sandboxId);
    metricsBuffer.set(sandboxId, { savedAt: Date.now(), samples: next });
    if (metricsBuffer.size > MAX_BUFFERED_SANDBOXES) {
      const oldest = metricsBuffer.keys().next().value;
      if (oldest !== undefined) metricsBuffer.delete(oldest);
    }
  }, [sandboxId, query.data]);

  return { samples, isLoading: query.isLoading };
}

/**
 * Airy live telemetry sparkline for CPU / Memory: calm `--chart-1` stroke over a subtle dotted
 * baseline with a light area wash and a snapping hover crosshair pinned by sample timestamp.
 */
function MiniMetricSparkline({
  label,
  currentText,
  values,
  times,
  yMax,
  valueSlotClass,
  formatValue,
}: {
  label: string;
  currentText: string;
  values: readonly number[];
  times: readonly string[];
  yMax: number;
  valueSlotClass: string;
  formatValue: (value: number) => string;
}): React.JSX.Element {
  const [hoverAt, setHoverAt] = React.useState<string | null>(null);
  const boxRef = React.useRef<HTMLDivElement>(null);

  const safeYMax = yMax > 0 ? yMax : 1;
  const xs = React.useMemo(
    () => (values.length === 1 ? [0.5] : evenFractions(values.length)),
    [values.length],
  );

  const { points, linePath, areaPath } = React.useMemo(() => {
    if (values.length === 1) {
      const pair = buildSeriesPoints([values[0]!, values[0]!], {
        width: SPARK_W,
        height: SPARK_H,
        yMax: safeYMax,
        xs: [0, 1],
      });
      return {
        points: buildSeriesPoints(values, {
          width: SPARK_W,
          height: SPARK_H,
          yMax: safeYMax,
          xs,
        }),
        linePath: buildLinePath(pair, 0),
        areaPath: buildAreaPath(pair, SPARK_H),
      };
    }
    const pts = buildSeriesPoints(values, {
      width: SPARK_W,
      height: SPARK_H,
      yMax: safeYMax,
      xs,
    });
    return {
      points: pts,
      linePath: buildLinePath(pts, 4),
      areaPath: buildAreaPath(pts, SPARK_H),
    };
  }, [values, safeYMax, xs]);

  const matchedIdx = hoverAt !== null ? times.indexOf(hoverAt) : -1;
  const activeIdx = matchedIdx >= 0 && matchedIdx < values.length ? matchedIdx : null;
  const activePoint = activeIdx !== null ? points[activeIdx] : null;
  const headerValue = activeIdx !== null ? formatValue(values[activeIdx]!) : currentText;
  const hoverTime = activeIdx !== null && times[activeIdx] ? formatClock(times[activeIdx]) : "";

  const handleMouseMove = (e: React.MouseEvent<HTMLDivElement>) => {
    if (values.length === 0 || !boxRef.current) return;
    const rect = boxRef.current.getBoundingClientRect();
    if (rect.width <= 0) return;
    const frac = Math.max(0, Math.min(1, (e.clientX - rect.left) / rect.width));
    const idx = nearestIndex(frac, xs);
    setHoverAt(times[idx] ?? null);
  };

  return (
    <div className="flex flex-col gap-1.5">
      <div className="flex items-baseline justify-between gap-2 text-caption">
        <span className="text-muted-foreground-2">{label}</span>
        <span className="inline-flex items-baseline justify-end gap-1.5 text-muted-foreground-1 tabular-nums">
          {hoverTime && <span className="text-micro text-muted-foreground-3">{hoverTime}</span>}
          <span className={cn("text-right", valueSlotClass, activeIdx !== null && "text-foreground")}>
            {headerValue}
          </span>
        </span>
      </div>
      <div
        ref={boxRef}
        onMouseMove={handleMouseMove}
        onMouseLeave={() => setHoverAt(null)}
        className="relative h-[30px] w-full cursor-crosshair select-none"
      >
        <svg
          viewBox={`0 -2 ${SPARK_W} ${SPARK_H + 3}`}
          preserveAspectRatio="none"
          aria-label={`${label}: ${currentText}`}
          className="block size-full overflow-visible"
        >
          <line
            x1={0}
            y1={SPARK_H}
            x2={SPARK_W}
            y2={SPARK_H}
            stroke="var(--border-2)"
            strokeWidth={1}
            strokeDasharray="1.5 3"
            vectorEffect="non-scaling-stroke"
          />
          {areaPath && <path d={areaPath} fill="var(--chart-1)" fillOpacity={0.06} />}
          {linePath && (
            <path
              d={linePath}
              fill="none"
              stroke="var(--chart-1)"
              strokeWidth={1.5}
              strokeLinecap="round"
              strokeLinejoin="round"
              vectorEffect="non-scaling-stroke"
            />
          )}
        </svg>

        {activePoint && (
          <>
            <div
              aria-hidden="true"
              className="pointer-events-none absolute inset-y-0 w-px bg-border-3"
              style={{ left: `${(activePoint.x / SPARK_W) * 100}%` }}
            />
            <div
              aria-hidden="true"
              className="pointer-events-none absolute size-1.5 -translate-x-1/2 -translate-y-1/2 rounded-full ring-[1.5px] ring-popover"
              style={{
                left: `${(activePoint.x / SPARK_W) * 100}%`,
                top: `${((activePoint.y + 2) / (SPARK_H + 3)) * 100}%`,
                background: "var(--chart-1)",
              }}
            />
          </>
        )}
      </div>
    </div>
  );
}

/**
 * Live telemetry body inside the awake Cloud popover: CPU sparkline, Memory sparkline, Disk bar.
 * Renders a matching skeleton while the first sample loads, and quietly returns null if metrics
 * fail or come back empty.
 */
export function CloudMetricsPanel({
  sandboxId,
  provider,
  hardware,
  enabled,
}: {
  sandboxId: string;
  provider?: string;
  hardware: CloudPopoverHardware;
  enabled: boolean;
}): React.JSX.Element | null {
  const { samples, isLoading } = useAccumulatedCloudMetrics(sandboxId, enabled);
  const latest = samples.length > 0 ? samples[samples.length - 1] : undefined;

  if (!latest) {
    if (!isLoading) return null;
    return (
      <div
        data-slot="footer-cloud-metrics-skeleton"
        aria-hidden="true"
        className="flex flex-col gap-3 border-b-[0.5px] border-border-1 px-4 py-3.5"
      >
        <div className="flex flex-col gap-1.5">
          <div className="flex justify-between">
            <Skeleton className="h-4 w-8 rounded-[3px]" />
            <Skeleton className="h-4 w-8 rounded-[3px]" />
          </div>
          <Skeleton className="h-[30px] w-full rounded-[3px]" />
        </div>
        <div className="flex flex-col gap-1.5">
          <div className="flex justify-between">
            <Skeleton className="h-4 w-12 rounded-[3px]" />
            <Skeleton className="h-4 w-20 rounded-[3px]" />
          </div>
          <Skeleton className="h-[30px] w-full rounded-[3px]" />
        </div>
        <div className="flex flex-col gap-1.5">
          <div className="flex justify-between">
            <Skeleton className="h-4 w-8 rounded-[3px]" />
            <Skeleton className="h-4 w-20 rounded-[3px]" />
          </div>
          <Skeleton className="h-1.5 w-full rounded-full" />
        </div>
      </div>
    );
  }

  const memTotal = latest.memTotal > 0 ? latest.memTotal : hardware.memTotalBytes;
  const diskTotal = latest.diskTotal > 0 ? latest.diskTotal : hardware.diskTotalBytes;
  const cpuValues = samples.map((s) => Math.max(0, Math.min(100, s.cpuUsedPct)));
  const memValues = samples.map((s) => Math.max(0, s.memUsed));
  const times = samples.map((s) => s.at);
  const memYMax = memTotal > 0 ? memTotal : Math.max(...memValues, 1);
  const diskPct = diskTotal > 0 ? Math.max(0, Math.min(100, (latest.diskUsed / diskTotal) * 100)) : 0;
  // 0 is a disk nobody has measured yet: the image alone fills some of it.
  const showDisk = latest.diskUsed > 0;

  return (
    <div
      data-slot="footer-cloud-metrics"
      className="flex flex-col gap-3 border-b-[0.5px] border-border-1 px-4 py-3.5"
    >
      <MiniMetricSparkline
        label="CPU"
        currentText={`${Math.round(Math.max(0, Math.min(100, latest.cpuUsedPct)))}%`}
        values={cpuValues}
        times={times}
        yMax={100}
        valueSlotClass="min-w-[4ch]"
        formatValue={(v) => `${Math.round(v)}%`}
      />
      <MiniMetricSparkline
        label="Memory"
        currentText={formatGiBOf(latest.memUsed, memTotal)}
        values={memValues}
        times={times}
        yMax={memYMax}
        valueSlotClass="min-w-[12ch]"
        formatValue={(v) => formatGiBOf(v, memTotal)}
      />
      {showDisk && (
        <div className="flex flex-col gap-1.5">
          <div className="flex items-baseline justify-between gap-2 text-caption">
            <span className="text-muted-foreground-2">{["Disk", countedDiskFolder(provider)].filter(Boolean).join(" · ")}</span>
            <span className="text-muted-foreground-1 tabular-nums">
              {formatGiBOf(latest.diskUsed, diskTotal)}
            </span>
          </div>
          {diskTotal > 0 && (
            <div
              role="meter"
              aria-label="Disk usage"
              aria-valuemin={0}
              aria-valuemax={100}
              aria-valuenow={Math.round(diskPct)}
              className="h-1.5 w-full overflow-hidden rounded-full bg-secondary"
            >
              <div
                className={cn(
                  "h-full rounded-full transition-[width] duration-300 ease-out motion-reduce:transition-none",
                  diskPct >= 90 ? "bg-destructive/80" : "bg-[var(--chart-1)]",
                )}
                style={{ width: `${diskPct > 0 ? Math.max(2, diskPct) : 0}%` }}
              />
            </div>
          )}
        </div>
      )}
    </div>
  );
}
