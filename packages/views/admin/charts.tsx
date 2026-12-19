import * as React from "react";
import {
  Button, Skeleton, cn } from "@ton618/ui";
import {
  buildAreaPath,
  buildLinePath,
  buildSeriesPoints,
  evenFractions,
  nearestIndex,
  niceCeil,
  pickTickIndexes,
  thinTicks,
} from "./chart-geometry";

/**
 * Series colors are design tokens, assigned by meaning and never by rank: ink for the main
 * count, the destructive red for failures/errors, amber for OOM kills, a mid gray for a
 * secondary count. Text never takes a series color.
 */
export const SERIES_COLOR = {
  ink: "var(--chart-1)",
  muted: "var(--chart-3)",
  danger: "var(--destructive)",
  amber: "var(--chart-4)",
} as const;

export interface ChartSeries {
  key: string;
  label: string;
  color: string;
  /** Wash under the line (one series per chart at most, ~10%). */
  area?: boolean;
  /** Small mark before the label (a model's maker logo), in the legend and tooltip. */
  icon?: React.ReactNode;
}

function SeriesLabel({ series, className }: { series: ChartSeries; className?: string }): React.JSX.Element {
  if (!series.icon) return <span className={className}>{series.label}</span>;
  return (
    <span className={cn("inline-flex min-w-0 items-center gap-1", className)}>
      {series.icon}
      <span className="truncate">{series.label}</span>
    </span>
  );
}

export interface ChartBucket {
  /** Tooltip title for this bucket. */
  title: string;
  /** Axis label for this bucket (only some are shown). */
  label: string;
  values: Record<string, number | null>;
  /** 0..1 position; omitted = evenly spaced. */
  x?: number;
  /** Break the lines before this bucket (a gap in the samples). */
  gapBefore?: boolean;
}

const VIEW_W = 1000;

function LegendKey({ color, kind }: { color: string; kind: "line" | "rect" }): React.JSX.Element {
  return kind === "line" ? (
    <span className="inline-block h-0.5 w-3 shrink-0 rounded-full" style={{ background: color }} />
  ) : (
    <span className="inline-block size-2 shrink-0 rounded-[2px]" style={{ background: color }} />
  );
}

export function ChartLegend({
  series,
  kind = "line",
}: {
  series: readonly ChartSeries[];
  kind?: "line" | "rect";
}): React.JSX.Element {
  return (
    <div className="flex flex-wrap items-center gap-x-3 gap-y-1 text-micro text-muted-foreground-2">
      {series.map((s) => (
        <span key={s.key} className="inline-flex items-center gap-1.5">
          <LegendKey color={s.color} kind={kind} />
          <SeriesLabel series={s} />
        </span>
      ))}
    </div>
  );
}

/**
 * Line/area chart on one y axis with a snapping crosshair and a tooltip listing every
 * series at the hovered bucket. Two or more series get a legend.
 */
export function SeriesChart({
  buckets,
  series,
  height = 120,
  format,
  yMax: yMaxProp,
  loading,
  emptyLabel = "No data in this range.",
  maxTicks = 7,
  className,
  reference,
  integer = false,
}: {
  buckets: readonly ChartBucket[];
  series: readonly ChartSeries[];
  height?: number;
  format: (value: number) => string;
  /** Whole-number series (counts): a fractional mid tick is left unlabelled. */
  integer?: boolean;
  /** Fixed axis top (e.g. 100 for CPU %); default is a clean ceiling of the data. */
  yMax?: number;
  loading?: boolean;
  emptyLabel?: string;
  maxTicks?: number;
  className?: string;
  /** Horizontal reference line (memory limit, plan cap). */
  reference?: { value: number; label: string };
}): React.JSX.Element {
  const [hover, setHover] = React.useState<number | null>(null);
  const plotRef = React.useRef<HTMLDivElement>(null);

  const xs = React.useMemo(() => {
    const even = evenFractions(buckets.length);
    return buckets.map((b, i) => b.x ?? even[i] ?? 0);
  }, [buckets]);

  const dataMax = React.useMemo(() => {
    let max = reference?.value ?? 0;
    for (const b of buckets) {
      for (const s of series) {
        const v = b.values[s.key];
        if (typeof v === "number" && Number.isFinite(v)) max = Math.max(max, v);
      }
    }
    return max;
  }, [buckets, series, reference]);
  const yMax = yMaxProp ?? niceCeil(dataMax);

  const paths = React.useMemo(() => {
    return series.map((s) => {
      // A gap inserts a null so the path breaks between the two samples.
      const values: (number | null)[] = [];
      const pointXs: number[] = [];
      buckets.forEach((b, i) => {
        if (b.gapBefore && i > 0) {
          values.push(null);
          pointXs.push(xs[i] ?? 0);
        }
        const v = b.values[s.key];
        values.push(typeof v === "number" ? v : null);
        pointXs.push(xs[i] ?? 0);
      });
      const points = buildSeriesPoints(values, { width: VIEW_W, height, yMax, xs: pointXs });
      return {
        key: s.key,
        color: s.color,
        line: buildLinePath(points),
        area: s.area ? buildAreaPath(points, height) : "",
      };
    });
  }, [buckets, series, xs, height, yMax]);

  const hasData = buckets.some((b) => series.some((s) => typeof b.values[s.key] === "number"));
  // Time-placed samples can bunch up; keep labels at least ~a label width apart.
  const ticks = thinTicks(pickTickIndexes(buckets.length, maxTicks), xs, 0.8 / maxTicks);

  const onPointerMove = (event: React.PointerEvent<HTMLDivElement>) => {
    const rect = plotRef.current?.getBoundingClientRect();
    if (!rect || rect.width <= 0) return;
    const fraction = (event.clientX - rect.left) / rect.width;
    setHover(nearestIndex(Math.min(1, Math.max(0, fraction)), xs));
  };

  const hovered = hover !== null ? buckets[hover] : undefined;
  const hoverX = hover !== null ? (xs[hover] ?? 0) : 0;

  return (
    <div className={cn("flex min-w-0 flex-col gap-1.5", className)}>
      <div className="flex min-w-0">
        {/* Y axis: top, middle, zero */}
        <div className="relative w-10 shrink-0 text-micro text-muted-foreground-3 tabular-nums" style={{ height }}>
          {!loading && hasData &&
            [1, 0.5, 0]
              .filter((f) => !integer || Number.isInteger(yMax * f))
              .map((f) => (
                <span
                  key={f}
                  className="absolute right-2 -translate-y-1/2 whitespace-nowrap"
                  style={{ top: `${(1 - f) * 100}%` }}
                >
                  {format(yMax * f)}
                </span>
              ))}
        </div>
        <div
          ref={plotRef}
          className="relative min-w-0 flex-1"
          style={{ height }}
          onPointerMove={hasData && !loading ? onPointerMove : undefined}
          onPointerLeave={() => setHover(null)}
        >
          {loading ? (
            <Skeleton className="absolute inset-0 rounded-md" />
          ) : !hasData ? (
            <div className="absolute inset-0 grid place-items-center rounded-md border border-dashed border-border-2 text-caption text-muted-foreground-2">
              {emptyLabel}
            </div>
          ) : (
            <>
              <svg
                viewBox={`0 0 ${VIEW_W} ${height}`}
                preserveAspectRatio="none"
                className="absolute inset-0 h-full w-full overflow-visible"
                aria-hidden="true"
              >
                {[0, 0.5, 1].map((f) => (
                  <line
                    key={f}
                    x1={0}
                    x2={VIEW_W}
                    y1={height * f}
                    y2={height * f}
                    stroke="var(--border-1)"
                    strokeWidth={1}
                    vectorEffect="non-scaling-stroke"
                  />
                ))}
                {reference && reference.value > 0 && reference.value <= yMax && (
                  <line
                    x1={0}
                    x2={VIEW_W}
                    y1={height - (reference.value / yMax) * height}
                    y2={height - (reference.value / yMax) * height}
                    stroke="var(--muted-foreground-3)"
                    strokeWidth={1}
                    vectorEffect="non-scaling-stroke"
                  />
                )}
                {paths.map((p) =>
                  p.area ? <path key={`${p.key}-area`} d={p.area} fill={p.color} fillOpacity={0.1} stroke="none" /> : null,
                )}
                {paths.map((p) => (
                  <path
                    key={p.key}
                    d={p.line}
                    fill="none"
                    stroke={p.color}
                    strokeWidth={2}
                    strokeLinejoin="round"
                    strokeLinecap="round"
                    vectorEffect="non-scaling-stroke"
                  />
                ))}
              </svg>
              {reference && reference.value > 0 && reference.value <= yMax && (
                <span
                  className="pointer-events-none absolute right-1 -translate-y-full pb-0.5 text-micro text-muted-foreground-3"
                  style={{ top: `${(1 - reference.value / yMax) * 100}%` }}
                >
                  {reference.label}
                </span>
              )}
              {hovered && (
                <>
                  <div
                    className="pointer-events-none absolute inset-y-0 w-px bg-border-3"
                    style={{ left: `${hoverX * 100}%` }}
                  />
                  {series.map((s) => {
                    const v = hovered.values[s.key];
                    if (typeof v !== "number") return null;
                    const top = (1 - Math.min(v, yMax) / yMax) * 100;
                    return (
                      <span
                        key={s.key}
                        className="pointer-events-none absolute size-2 -translate-x-1/2 -translate-y-1/2 rounded-full ring-2 ring-card"
                        style={{ left: `${hoverX * 100}%`, top: `${top}%`, background: s.color }}
                      />
                    );
                  })}
                  <div
                    className="pointer-events-none absolute top-0 z-10 flex min-w-32 flex-col gap-1 rounded-md border-[0.5px] border-border-2 bg-popover px-2.5 py-1.5 text-micro shadow-card"
                    style={
                      hoverX > 0.6
                        ? { right: `calc(${(1 - hoverX) * 100}% + 8px)` }
                        : { left: `calc(${hoverX * 100}% + 8px)` }
                    }
                  >
                    <span className="text-muted-foreground-2 tabular-nums">{hovered.title}</span>
                    {series.map((s) => {
                      const v = hovered.values[s.key];
                      return (
                        <span key={s.key} className="flex items-center gap-2">
                          <LegendKey color={s.color} kind="line" />
                          <span className="font-medium text-foreground tabular-nums">
                            {typeof v === "number" ? format(v) : "—"}
                          </span>
                          <SeriesLabel series={s} className="ml-auto pl-2 text-muted-foreground-2" />
                        </span>
                      );
                    })}
                  </div>
                </>
              )}
            </>
          )}
        </div>
      </div>
      {/* X axis labels */}
      <div className="relative ml-10 h-4 text-micro text-muted-foreground-3 tabular-nums">
        {!loading &&
          hasData &&
          ticks.map((i, n) => {
            const x = xs[i] ?? 0;
            const edge = n === 0 ? "start" : n === ticks.length - 1 ? "end" : "mid";
            return (
              <span
                key={i}
                className={cn(
                  "absolute top-0 whitespace-nowrap",
                  edge === "mid" && "-translate-x-1/2",
                  edge === "end" && "-translate-x-full",
                )}
                style={{ left: `${x * 100}%` }}
              >
                {buckets[i]?.label}
              </span>
            );
          })}
      </div>
    </div>
  );
}

// ---------------------------------------------------------------------------
// Horizontal bar list (failure codes, usage by model/machine/thread/member)
// ---------------------------------------------------------------------------

export interface BarListRow {
  key: string;
  label: React.ReactNode;
  value: number;
  display: string;
  sub?: React.ReactNode;
  leading?: React.ReactNode;
  title?: string;
}

export function BarList({
  rows,
  loading,
  skeletonRows = 4,
  empty = "Nothing in this range.",
  limit = 8,
  tone = "ink",
}: {
  rows: readonly BarListRow[];
  loading?: boolean;
  skeletonRows?: number;
  empty?: React.ReactNode;
  limit?: number;
  tone?: "ink" | "danger";
}): React.JSX.Element {
  const [showAll, setShowAll] = React.useState(false);
  if (loading) {
    return (
      <div className="flex flex-col gap-3" aria-hidden="true">
        {Array.from({ length: skeletonRows }, (_, i) => (
          <div key={i} className="flex flex-col gap-1.5">
            <div className="flex h-4 items-center justify-between">
              <Skeleton className="h-3 w-32" />
              <Skeleton className="h-3 w-12" />
            </div>
            <Skeleton className="h-1 w-full rounded-full" />
          </div>
        ))}
      </div>
    );
  }
  if (rows.length === 0) {
    return <div className="py-6 text-center text-caption text-muted-foreground-2">{empty}</div>;
  }
  const max = rows.reduce((m, r) => Math.max(m, r.value), 0);
  const visible = showAll ? rows : rows.slice(0, limit);
  return (
    <div className="flex flex-col gap-3">
      {visible.map((row) => (
        <div key={row.key} className="flex flex-col gap-1.5">
          <div className="flex h-4 min-w-0 items-center gap-2 text-caption">
            {row.leading}
            <span className="min-w-0 truncate text-foreground" title={row.title}>
              {row.label}
            </span>
            <span className="ml-auto shrink-0 text-foreground tabular-nums">{row.display}</span>
          </div>
          <div className="h-1 w-full overflow-hidden rounded-full bg-secondary">
            <div
              className={cn(
                "h-full rounded-full transition-[width] duration-500 ease-out",
                tone === "danger" ? "bg-destructive/80" : "bg-foreground/70",
              )}
              style={{ width: `${max > 0 ? Math.max(1, (row.value / max) * 100) : 0}%` }}
            />
          </div>
          {row.sub && <span className="text-micro text-muted-foreground-3 tabular-nums">{row.sub}</span>}
        </div>
      ))}
      {rows.length > limit && (
        <Button variant="ghost"
          type="button"
          onClick={() => setShowAll((v) => !v)}
          className="w-fit cursor-pointer text-caption text-muted-foreground-2 hover:text-foreground"
        >
          {showAll ? "Show less" : `Show ${rows.length - limit} more`}
        </Button>
      )}
    </div>
  );
}

// ---------------------------------------------------------------------------
// Stacked columns (daily usage: machine $ + model $)
// ---------------------------------------------------------------------------

export interface ColumnBucket {
  key: string;
  label: string;
  title: string;
  values: Record<string, number>;
}

export function StackedColumns({
  buckets,
  series,
  height = 120,
  format,
  loading,
  emptyLabel = "No usage in this range.",
}: {
  buckets: readonly ColumnBucket[];
  series: readonly ChartSeries[];
  height?: number;
  format: (value: number) => string;
  loading?: boolean;
  emptyLabel?: string;
}): React.JSX.Element {
  const [hover, setHover] = React.useState<number | null>(null);
  const totals = buckets.map((b) => series.reduce((sum, s) => sum + Math.max(0, b.values[s.key] ?? 0), 0));
  const yMax = niceCeil(Math.max(0, ...totals));
  const hasData = totals.some((t) => t > 0);
  const ticks = pickTickIndexes(buckets.length, 6);
  const hovered = hover !== null ? buckets[hover] : undefined;

  return (
    <div className="flex min-w-0 flex-col gap-1.5">
      <div className="flex min-w-0">
        <div className="relative w-12 shrink-0 text-micro text-muted-foreground-3 tabular-nums" style={{ height }}>
          {!loading && hasData &&
            [1, 0.5, 0].map((f) => (
              <span
                key={f}
                className="absolute right-2 -translate-y-1/2 whitespace-nowrap"
                style={{ top: `${(1 - f) * 100}%` }}
              >
                {format(yMax * f)}
              </span>
            ))}
        </div>
        <div className="relative min-w-0 flex-1" style={{ height }} onPointerLeave={() => setHover(null)}>
          {loading ? (
            <Skeleton className="absolute inset-0 rounded-md" />
          ) : !hasData ? (
            <div className="absolute inset-0 grid place-items-center rounded-md border border-dashed border-border-2 text-caption text-muted-foreground-2">
              {emptyLabel}
            </div>
          ) : (
            <>
              {[0, 0.5, 1].map((f) => (
                <div key={f} className="absolute inset-x-0 h-px bg-border-1" style={{ top: `${f * 100}%` }} />
              ))}
              <div className="absolute inset-0 flex items-end gap-0.5">
                {buckets.map((b, i) => (
                  <div
                    key={b.key}
                    onPointerEnter={() => setHover(i)}
                    className="flex h-full min-w-0 flex-1 cursor-default items-end justify-center"
                  >
                    <div
                      className={cn("flex w-full max-w-6 flex-col-reverse gap-0.5 transition-opacity", hover !== null && hover !== i && "opacity-60")}
                      style={{ height: `${totals[i]! > 0 ? Math.max(2, (totals[i]! / yMax) * 100) : 0}%` }}
                    >
                      {series.map((s, si) => {
                        const v = Math.max(0, b.values[s.key] ?? 0);
                        if (v <= 0) return null;
                        const isTop = series.slice(si + 1).every((next) => (b.values[next.key] ?? 0) <= 0);
                        return (
                          <div
                            key={s.key}
                            className={cn("w-full min-h-px", isTop && "rounded-t-[4px]")}
                            style={{ flexGrow: v, flexBasis: 0, background: s.color }}
                          />
                        );
                      })}
                    </div>
                  </div>
                ))}
              </div>
              {hovered && (
                <div
                  className="pointer-events-none absolute top-0 z-10 flex min-w-36 flex-col gap-1 rounded-md border-[0.5px] border-border-2 bg-popover px-2.5 py-1.5 text-micro shadow-card"
                  style={
                    (hover! + 0.5) / buckets.length > 0.6
                      ? { right: `calc(${(1 - (hover! + 0.5) / buckets.length) * 100}% + 12px)` }
                      : { left: `calc(${((hover! + 0.5) / buckets.length) * 100}% + 12px)` }
                  }
                >
                  <span className="text-muted-foreground-2 tabular-nums">{hovered.title}</span>
                  {series.map((s) => (
                    <span key={s.key} className="flex items-center gap-2">
                      <LegendKey color={s.color} kind="rect" />
                      <span className="font-medium text-foreground tabular-nums">{format(hovered.values[s.key] ?? 0)}</span>
                      <SeriesLabel series={s} className="ml-auto pl-2 text-muted-foreground-2" />
                    </span>
                  ))}
                </div>
              )}
            </>
          )}
        </div>
      </div>
      <div className="relative ml-12 h-4 text-micro text-muted-foreground-3 tabular-nums">
        {!loading &&
          hasData &&
          ticks.map((i) => (
            <span
              key={i}
              className="absolute top-0 -translate-x-1/2 whitespace-nowrap"
              style={{ left: `${((i + 0.5) / buckets.length) * 100}%` }}
            >
              {buckets[i]?.label}
            </span>
          ))}
      </div>
    </div>
  );
}
