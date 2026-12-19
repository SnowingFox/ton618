import * as React from "react";
import type { OutcomeDirection, OutcomeReading } from "@galaxia/core";
import { cn, nearestIndex, niceCeil } from "@galaxia/ui";
import {
  chartRange,
  formatMetricNumber,
  formatMetricValue,
  formatShortDate,
  sortedReadings,
} from "./outcome-model";

const W = 300;
const H = 100;

export interface OutcomeChartProps {
  readings: readonly OutcomeReading[];
  target?: number | null;
  baseline?: number | null;
  unit?: string;
  direction: OutcomeDirection;
  kind?: "line" | "bars";
  /** Plot height in px (labels sit outside it). */
  height?: number;
  /** Crosshair + value readout on hover, y labels and gridlines (detail view). */
  interactive?: boolean;
  /** A quiet vertical marker where tracking started (detail view). */
  trackingStartMs?: number | null;
  /** The line reads as done (target met / completed): a quiet green. */
  met?: boolean;
  /** Hide the "Target N" legend (the caller shows it). */
  hideTargetLabel?: boolean;
  className?: string;
}

function niceTicks(min: number, max: number, count = 3): number[] {
  const span = max - min;
  if (span <= 0) return [min];
  const step = niceCeil(span / count);
  const start = Math.ceil(min / step) * step;
  const out: number[] = [];
  for (let v = start; v <= max + 1e-9 && out.length < 6; v += step) out.push(Number(v.toPrecision(10)));
  return out;
}

/**
 * A small hand-drawn metric chart: the readings as a line (or bars for whole counts), a soft
 * fill under it, the target as a thin dashed line, dates below. In the detail view it adds light
 * y labels, soft gridlines and a quiet "Tracking start" marker. Muted ink in both themes; the
 * only accent is a quiet green once the target is met.
 */
export function OutcomeChart({
  readings,
  target,
  baseline,
  unit,
  direction: _direction,
  kind = "line",
  height = 76,
  interactive = false,
  trackingStartMs = null,
  met = false,
  hideTargetLabel = false,
  className,
}: OutcomeChartProps): React.JSX.Element {
  const gradientId = React.useId();
  const boxRef = React.useRef<HTMLDivElement>(null);
  const [hover, setHover] = React.useState<number | null>(null);

  const series = React.useMemo(() => sortedReadings(readings), [readings]);
  const values = React.useMemo(() => series.map((r) => r.value), [series]);
  const range = React.useMemo(
    () => chartRange(values, target, baseline, kind),
    [values, target, baseline, kind],
  );
  const t0 = series.length > 0 ? Date.parse(series[0]!.measuredAt) : 0;
  const t1 = series.length > 0 ? Date.parse(series[series.length - 1]!.measuredAt) : 0;
  const xs = React.useMemo(() => {
    if (series.length === 0) return [];
    if (kind === "bars") return series.map((_, i) => (i + 0.5) / series.length);
    if (series.length === 1) return [0.5];
    const span = Math.max(1, t1 - t0);
    return series.map((r) => (Date.parse(r.measuredAt) - t0) / span);
  }, [series, kind, t0, t1]);

  const yOf = React.useCallback(
    (v: number) => {
      const f = (v - range.min) / (range.max - range.min || 1);
      return H - Math.max(0, Math.min(1, f)) * H;
    },
    [range],
  );

  const points = React.useMemo(
    () => values.map((v, i) => ({ x: (xs[i] ?? 0) * W, y: yOf(v) })),
    [values, xs, yOf],
  );
  const linePath = React.useMemo(
    () => points.map((p, i) => `${i === 0 ? "M" : "L"}${p.x.toFixed(2)},${p.y.toFixed(2)}`).join(""),
    [points],
  );
  const areaPath =
    points.length > 1
      ? `${linePath}L${points[points.length - 1]!.x.toFixed(2)},${H}L${points[0]!.x.toFixed(2)},${H}Z`
      : "";

  const targetY = target != null && Number.isFinite(target) ? yOf(target) : null;
  const ink = met ? "var(--chart-6)" : "var(--muted-foreground-1)";
  const active = hover;
  const shown = active ?? (points.length > 0 ? points.length - 1 : null);
  const shownPoint = shown !== null ? points[shown] : null;
  const barW = kind === "bars" && series.length > 0 ? Math.min(16, (W / series.length) * 0.58) : 0;
  const ticks = interactive ? niceTicks(range.min, range.max) : [];
  let trackX: number | null = null;
  if (interactive && trackingStartMs && series.length > 1 && trackingStartMs > t0 && trackingStartMs <= t1) {
    if (kind === "bars") {
      const idx = series.findIndex((r) => Date.parse(r.measuredAt) >= trackingStartMs);
      trackX = idx >= 0 ? (xs[idx] ?? 0) - 0.5 / series.length : null;
    } else {
      trackX = (trackingStartMs - t0) / Math.max(1, t1 - t0);
    }
  }

  const onMove = (e: React.PointerEvent<HTMLDivElement>) => {
    if (!interactive || !boxRef.current || xs.length === 0) return;
    const rect = boxRef.current.getBoundingClientRect();
    if (rect.width <= 0) return;
    setHover(nearestIndex(Math.max(0, Math.min(1, (e.clientX - rect.left) / rect.width)), xs));
  };

  const first = series[0];
  const last = series[series.length - 1];
  const labelW = interactive ? 32 : 0;

  return (
    <div data-slot="outcome-chart" className={cn("flex flex-col gap-1.5", className)}>
      {!hideTargetLabel && target != null && Number.isFinite(target) && (
        <div className="flex justify-end text-micro leading-none text-muted-foreground-2 tabular-nums">
          <span className="inline-flex items-center gap-1.5">
            <span aria-hidden="true" className="w-3 border-t border-dashed border-muted-foreground-3" />
            Target {formatMetricValue(target, unit)}
          </span>
        </div>
      )}
      <div className="flex" style={{ height }}>
        {interactive && (
          <div className="relative shrink-0" style={{ width: labelW }} aria-hidden="true">
            {ticks.map((v) => (
              <span
                key={v}
                className="absolute right-2 -translate-y-1/2 text-micro leading-none text-muted-foreground-3 tabular-nums"
                style={{ top: `${(yOf(v) / H) * 100}%` }}
              >
                {formatMetricNumber(v)}
              </span>
            ))}
          </div>
        )}
        <div
          ref={boxRef}
          onPointerMove={onMove}
          onPointerLeave={() => setHover(null)}
          className={cn("relative min-w-0 flex-1 select-none", interactive && "cursor-crosshair")}
        >
          {series.length === 0 ? (
            <div className="absolute inset-0 grid place-items-center rounded-md border-[0.5px] border-dashed border-border-2 text-caption text-muted-foreground-3">
              No readings yet
            </div>
          ) : (
            <svg
              viewBox={`0 0 ${W} ${H}`}
              preserveAspectRatio="none"
              aria-hidden="true"
              className="absolute inset-0 block size-full overflow-visible"
            >
              <defs>
                <linearGradient id={gradientId} x1="0" y1="0" x2="0" y2="1">
                  <stop offset="0%" stopColor={ink} stopOpacity={0.14} />
                  <stop offset="100%" stopColor={ink} stopOpacity={0} />
                </linearGradient>
              </defs>
              {ticks.map((v) => (
                <line
                  key={v}
                  x1={0}
                  y1={yOf(v)}
                  x2={W}
                  y2={yOf(v)}
                  stroke="var(--border-1)"
                  strokeWidth={1}
                  strokeDasharray="2 3"
                  vectorEffect="non-scaling-stroke"
                />
              ))}
              <line x1={0} y1={H} x2={W} y2={H} stroke="var(--border-1)" strokeWidth={1} vectorEffect="non-scaling-stroke" />
              {kind === "bars" ? (
                points.map((p, i) => (
                  <rect
                    key={series[i]!.id}
                    x={p.x - barW / 2}
                    y={p.y}
                    width={barW}
                    height={Math.max(0.5, H - p.y)}
                    rx={1.5}
                    fill={ink}
                    fillOpacity={i === (active ?? points.length - 1) ? 0.72 : 0.24}
                  />
                ))
              ) : (
                <>
                  {areaPath && <path d={areaPath} fill={`url(#${gradientId})`} />}
                  <path
                    d={linePath}
                    fill="none"
                    stroke={ink}
                    strokeWidth={1.6}
                    strokeLinejoin="round"
                    strokeLinecap="round"
                    vectorEffect="non-scaling-stroke"
                  />
                </>
              )}
              {targetY !== null && (
                <line
                  x1={0}
                  y1={targetY}
                  x2={W}
                  y2={targetY}
                  stroke="var(--muted-foreground-3)"
                  strokeWidth={1}
                  strokeDasharray="3 3"
                  vectorEffect="non-scaling-stroke"
                />
              )}
              {trackX !== null && (
                <line
                  x1={trackX * W}
                  y1={0}
                  x2={trackX * W}
                  y2={H}
                  stroke="var(--muted-foreground-3)"
                  strokeWidth={1}
                  vectorEffect="non-scaling-stroke"
                />
              )}
              {interactive && active !== null && points[active] && (
                <line
                  x1={points[active]!.x}
                  y1={0}
                  x2={points[active]!.x}
                  y2={H}
                  stroke="var(--border-2)"
                  strokeWidth={1}
                  vectorEffect="non-scaling-stroke"
                />
              )}
            </svg>
          )}
          {trackX !== null && (
            <span
              className="pointer-events-none absolute -top-4 -translate-x-1/2 text-micro leading-none whitespace-nowrap text-muted-foreground-2"
              style={{ left: `${trackX * 100}%` }}
            >
              Tracking start
            </span>
          )}
          {kind === "line" && shownPoint && (
            <span
              aria-hidden="true"
              className="pointer-events-none absolute size-[7px] -translate-x-1/2 -translate-y-1/2 rounded-full ring-2 ring-card"
              style={{ left: `${(shownPoint.x / W) * 100}%`, top: `${(shownPoint.y / H) * 100}%`, background: ink }}
            />
          )}
          {interactive && active !== null && series[active] && (
            <span
              className="pointer-events-none absolute top-0 z-10 -translate-x-1/2 -translate-y-[calc(100%+4px)] rounded-[4px] border-[0.5px] border-border-2 bg-popover px-1.5 py-0.5 text-micro whitespace-nowrap text-foreground shadow-overlay tabular-nums"
              style={{ left: `clamp(32px, ${((points[active]?.x ?? 0) / W) * 100}%, calc(100% - 32px))` }}
            >
              {formatMetricValue(series[active]!.value, unit)}
              <span className="ml-1 text-muted-foreground-2">{formatShortDate(series[active]!.measuredAt)}</span>
            </span>
          )}
        </div>
      </div>
      <div
        className="flex items-center justify-between text-micro leading-none text-muted-foreground-3 tabular-nums"
        style={{ paddingLeft: labelW }}
      >
        <span>{formatShortDate(first?.measuredAt)}</span>
        {series.length > 1 && <span>{formatShortDate(last?.measuredAt)}</span>}
      </div>
    </div>
  );
}

/** Skeleton with the chart's footprint (plot + date row). */
export function OutcomeChartSkeleton({ height = 76 }: { height?: number }): React.JSX.Element {
  return (
    <div className="flex flex-col gap-1.5" aria-hidden="true">
      <div className="w-full rounded-md bg-secondary/60" style={{ height }} />
      <div className="h-2.5" />
    </div>
  );
}

/**
 * Budget ring: the share still available as an arc ("126 / 400 left"). Neutral ink, a warm
 * tone under 20% left, the muted destructive tone when out.
 */
export function BudgetRing({
  leftFraction,
  level,
  size = 14,
}: {
  leftFraction: number;
  level: "ok" | "low" | "out" | "none";
  size?: number;
}): React.JSX.Element {
  const r = (size - 2.5) / 2;
  const c = 2 * Math.PI * r;
  const f = level === "none" ? 0 : Math.max(0, Math.min(1, leftFraction));
  const color =
    level === "out" ? "var(--destructive)" : level === "low" ? "var(--warning-fg)" : "var(--muted-foreground-1)";
  return (
    <svg width={size} height={size} viewBox={`0 0 ${size} ${size}`} aria-hidden="true" className="shrink-0 -rotate-90">
      <circle
        cx={size / 2}
        cy={size / 2}
        r={r}
        fill="none"
        stroke="var(--border-2)"
        strokeWidth={1.5}
        strokeDasharray={level === "none" ? "1.5 2" : undefined}
      />
      {f > 0 && (
        <circle
          cx={size / 2}
          cy={size / 2}
          r={r}
          fill="none"
          stroke={color}
          strokeWidth={1.5}
          strokeLinecap="round"
          strokeDasharray={`${(c * f).toFixed(2)} ${c.toFixed(2)}`}
        />
      )}
    </svg>
  );
}
