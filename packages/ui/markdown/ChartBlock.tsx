"use client"

import * as React from "react"
import { Check, Copy, Maximize2 } from "lucide-react"

import {
  buildAreaPath,
  buildLinePath,
  buildSeriesPoints,
  buildStepPath,
  evenFractions,
  nearestIndex,
  niceCeil,
  pickTickIndexes,
  thinTicks,
} from "../lib/chart-geometry"
import { copyText } from "../lib/clipboard"
import { cn } from "../lib/utils"
import { CodeBlock } from "./CodeBlock"
import {
  formatChartValue,
  getSeriesColor,
  parseChartSpec,
  type ChartViewSpec,
} from "./chart-spec"
import { ZoomPanLightbox } from "./ZoomPanLightbox"

export interface ChartBlockProps {
  /** Raw JSON chart specification. */
  code: string
  /** Fence language (`chart` or `viz`). */
  language?: string
  /** `false` while the fence is still streaming. */
  complete?: boolean
  className?: string
}

type DisplayMode = "chart" | "data"

const VIEW_W = 1000

const segmentedButtonClass =
  "inline-flex h-5 cursor-pointer items-center justify-center rounded-[5px] px-1.5 text-micro font-medium outline-none transition-colors focus-visible:ring-1 focus-visible:ring-ring/40"

const iconButtonClass =
  "inline-flex size-6 cursor-pointer items-center justify-center rounded-md text-muted-foreground-2 outline-none transition-[background-color,color] hover:bg-secondary hover:text-foreground focus-visible:ring-1 focus-visible:ring-ring/40"

function SeriesSwatch({
  color,
  kind,
}: {
  color: string
  kind: "line" | "rect"
}): React.JSX.Element {
  return kind === "line" ? (
    <span
      aria-hidden="true"
      className="inline-block h-0.5 w-3 shrink-0 rounded-full"
      style={{ background: color }}
    />
  ) : (
    <span
      aria-hidden="true"
      className="inline-block size-2 shrink-0 rounded-[2px]"
      style={{ background: color }}
    />
  )
}

interface InteractiveChartPlotProps {
  view: ChartViewSpec
  height?: number
  maxTicks?: number
}

function InteractiveChartPlot({
  view,
  height = 176,
  maxTicks = 7,
}: InteractiveChartPlotProps): React.JSX.Element {
  const [hoverIndex, setHoverIndex] = React.useState<number | null>(null)
  const plotRef = React.useRef<HTMLDivElement>(null)

  React.useEffect(() => {
    setHoverIndex(null)
  }, [view])

  const count = view.xLabels.length
  const isBar = view.type === "bar"

  const resolvedSeries = React.useMemo(
    () =>
      view.series.map((s, idx) => ({
        ...s,
        resolvedColor: getSeriesColor(idx, s.color),
      })),
    [view.series]
  )

  const xs = React.useMemo(() => {
    if (isBar) {
      return count > 0 ? Array.from({ length: count }, (_, i) => (i + 0.5) / count) : []
    }
    return evenFractions(count)
  }, [count, isBar])

  const dataMax = React.useMemo(() => {
    let max = 0
    for (const s of resolvedSeries) {
      for (const v of s.values) {
        if (typeof v === "number" && Number.isFinite(v)) {
          max = Math.max(max, v)
        }
      }
    }
    return max
  }, [resolvedSeries])

  const yMax = view.yMax ?? niceCeil(dataMax)
  const hasData = resolvedSeries.some((s) => s.values.some((v) => typeof v === "number"))

  const paths = React.useMemo(() => {
    if (isBar) return []
    return resolvedSeries.map((s) => {
      const points = buildSeriesPoints(s.values, { width: VIEW_W, height, yMax, xs })
      return {
        key: s.key,
        color: s.resolvedColor,
        strokePath: view.type === "step" ? buildStepPath(points) : buildLinePath(points),
        areaPath: view.type === "area" ? buildAreaPath(points, height) : "",
      }
    })
  }, [isBar, resolvedSeries, height, yMax, xs, view.type])

  const xTicks = React.useMemo(() => {
    const raw = pickTickIndexes(count, maxTicks)
    return thinTicks(raw, xs, 0.75 / maxTicks)
  }, [count, maxTicks, xs])

  const yTickFractions = React.useMemo(
    () => [1, 0.5, 0].filter((f) => !view.integer || Number.isInteger(yMax * f)),
    [view.integer, yMax]
  )

  const handlePointerMove = React.useCallback(
    (event: React.PointerEvent<HTMLDivElement>) => {
      const rect = plotRef.current?.getBoundingClientRect()
      if (!rect || rect.width <= 0 || xs.length === 0) return
      const fraction = Math.min(1, Math.max(0, (event.clientX - rect.left) / rect.width))
      setHoverIndex(nearestIndex(fraction, xs))
    },
    [xs]
  )

  const handleKeyDown = React.useCallback(
    (event: React.KeyboardEvent<HTMLDivElement>) => {
      if (!hasData || count === 0) return
      if (event.key === "ArrowRight") {
        event.preventDefault()
        setHoverIndex((prev) => (prev === null ? 0 : Math.min(count - 1, prev + 1)))
      } else if (event.key === "ArrowLeft") {
        event.preventDefault()
        setHoverIndex((prev) => (prev === null ? count - 1 : Math.max(0, prev - 1)))
      } else if (event.key === "Escape") {
        setHoverIndex(null)
      }
    },
    [hasData, count]
  )

  const formatAxis = React.useCallback(
    (value: number) =>
      formatChartValue(value, { unit: view.unit, integer: view.integer, compact: yMax >= 10_000 }),
    [view.unit, view.integer, yMax]
  )

  const formatTooltip = React.useCallback(
    (value: number) => formatChartValue(value, { unit: view.unit, integer: view.integer }),
    [view.unit, view.integer]
  )

  const hoverX = hoverIndex !== null ? (xs[hoverIndex] ?? 0) : 0
  const hoveredLabel = hoverIndex !== null ? view.xLabels[hoverIndex] : undefined

  return (
    <div className="flex min-w-0 flex-col gap-2">
      {resolvedSeries.length >= 2 && (
        <div
          className="flex flex-wrap items-center gap-x-3.5 gap-y-1 text-micro text-muted-foreground-2"
          aria-label="Series legend"
        >
          {resolvedSeries.map((s) => (
            <span key={s.key} className="inline-flex items-center gap-1.5">
              <SeriesSwatch color={s.resolvedColor} kind={isBar ? "rect" : "line"} />
              <span>{s.label}</span>
            </span>
          ))}
        </div>
      )}

      <div className="flex min-w-0">
        {/* Y-axis ticks */}
        <div
          className="relative w-12 shrink-0 text-micro text-muted-foreground-3 tabular-nums"
          style={{ height }}
          aria-hidden="true"
        >
          {hasData &&
            yTickFractions.map((f) => (
              <span
                key={f}
                className="absolute right-2 -translate-y-1/2 whitespace-nowrap"
                style={{ top: `${(1 - f) * 100}%` }}
              >
                {formatAxis(yMax * f)}
              </span>
            ))}
        </div>

        {/* Plot canvas */}
        <div
          ref={plotRef}
          tabIndex={hasData ? 0 : undefined}
          role="img"
          aria-label={`${view.label} ${view.type} chart with ${count} points`}
          className="relative min-w-0 flex-1 outline-none focus-visible:ring-1 focus-visible:ring-ring/40"
          style={{ height }}
          onPointerMove={hasData ? handlePointerMove : undefined}
          onPointerLeave={() => setHoverIndex(null)}
          onBlur={() => setHoverIndex(null)}
          onKeyDown={handleKeyDown}
        >
          {!hasData ? (
            <div className="absolute inset-0 grid place-items-center rounded-md border-[0.5px] border-dashed border-border-2 text-caption text-muted-foreground-2">
              No numeric data to plot.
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
                {!isBar &&
                  paths.map((p) =>
                    p.areaPath ? (
                      <path
                        key={`${p.key}-area`}
                        d={p.areaPath}
                        fill={p.color}
                        fillOpacity={0.1}
                        stroke="none"
                      />
                    ) : null
                  )}
                {!isBar &&
                  paths.map((p) => (
                    <path
                      key={p.key}
                      d={p.strokePath}
                      fill="none"
                      stroke={p.color}
                      strokeWidth={2}
                      strokeLinejoin={view.type === "step" ? "miter" : "round"}
                      strokeLinecap="round"
                      vectorEffect="non-scaling-stroke"
                    />
                  ))}
              </svg>

              {isBar && (
                <div
                  className={cn(
                    "absolute inset-0 flex items-end px-0.5",
                    count > 12 ? "gap-0.5" : "gap-1"
                  )}
                >
                  {view.xLabels.map((xLabel, bucketIdx) => (
                    <div
                      key={`${xLabel}-${bucketIdx}`}
                      className={cn(
                        "flex h-full min-w-0 flex-1 items-end justify-center gap-[2px] transition-opacity duration-100 motion-reduce:transition-none",
                        hoverIndex !== null && hoverIndex !== bucketIdx && "opacity-55"
                      )}
                    >
                      {resolvedSeries.map((s) => {
                        const rawVal = s.values[bucketIdx]
                        const v =
                          typeof rawVal === "number" && Number.isFinite(rawVal)
                            ? Math.max(0, Math.min(rawVal, yMax))
                            : null
                        const pct = v !== null && v > 0 ? Math.max(2, (v / yMax) * 100) : 0
                        return (
                          <div
                            key={s.key}
                            className="max-w-6 flex-1 rounded-t-[4px]"
                            style={{
                              height: `${pct}%`,
                              background: v !== null && v > 0 ? s.resolvedColor : "transparent",
                            }}
                          />
                        )
                      })}
                    </div>
                  ))}
                </div>
              )}

              {hoverIndex !== null && hoveredLabel !== undefined && (
                <>
                  {!isBar && (
                    <>
                      <div
                        className="pointer-events-none absolute inset-y-0 w-px bg-border-3"
                        style={{ left: `${hoverX * 100}%` }}
                      />
                      {resolvedSeries.map((s) => {
                        const v = s.values[hoverIndex]
                        if (typeof v !== "number" || !Number.isFinite(v)) return null
                        const clamped = Math.max(0, Math.min(v, yMax))
                        const topPct = (1 - clamped / yMax) * 100
                        return (
                          <span
                            key={s.key}
                            className="pointer-events-none absolute size-2 -translate-x-1/2 -translate-y-1/2 rounded-full ring-2 ring-panel"
                            style={{
                              left: `${hoverX * 100}%`,
                              top: `${topPct}%`,
                              background: s.resolvedColor,
                            }}
                          />
                        )
                      })}
                    </>
                  )}

                  <div
                    role="status"
                    className="pointer-events-none absolute top-0 z-10 flex min-w-36 flex-col gap-1 rounded-md border-[0.5px] border-border-2 bg-popover px-2.5 py-1.5 text-micro shadow-card"
                    style={
                      hoverX > 0.6
                        ? { right: `calc(${(1 - hoverX) * 100}% + 10px)` }
                        : { left: `calc(${hoverX * 100}% + 10px)` }
                    }
                  >
                    <span className="font-medium text-muted-foreground-2 tabular-nums">
                      {hoveredLabel}
                    </span>
                    {resolvedSeries.map((s) => {
                      const v = s.values[hoverIndex]
                      return (
                        <span key={s.key} className="flex items-center gap-2">
                          <SeriesSwatch color={s.resolvedColor} kind={isBar ? "rect" : "line"} />
                          <span className="font-medium text-foreground tabular-nums">
                            {typeof v === "number" && Number.isFinite(v) ? formatTooltip(v) : "—"}
                          </span>
                          <span className="ml-auto truncate pl-2 text-muted-foreground-2">
                            {s.label}
                          </span>
                        </span>
                      )
                    })}
                  </div>
                </>
              )}
            </>
          )}
        </div>
      </div>

      {/* X-axis ticks */}
      <div className="relative ml-12 h-4 text-micro text-muted-foreground-3 tabular-nums">
        {hasData &&
          xTicks.map((idx, n) => {
            const x = xs[idx] ?? 0
            const align = isBar
              ? "mid"
              : n === 0
                ? "start"
                : n === xTicks.length - 1
                  ? "end"
                  : "mid"
            return (
              <span
                key={idx}
                className={cn(
                  "absolute top-0 whitespace-nowrap",
                  align === "mid" && "-translate-x-1/2",
                  align === "end" && "-translate-x-full"
                )}
                style={{ left: `${x * 100}%` }}
              >
                {view.xLabels[idx]}
              </span>
            )
          })}
      </div>
    </div>
  )
}

function ChartDataTable({ view }: { view: ChartViewSpec }): React.JSX.Element {
  const resolvedSeries = React.useMemo(
    () =>
      view.series.map((s, idx) => ({
        ...s,
        resolvedColor: getSeriesColor(idx, s.color),
      })),
    [view.series]
  )

  return (
    <div className="overflow-x-auto rounded-md border-[0.5px] border-border-1">
      <table className="w-full border-collapse text-caption">
        <thead className="border-b-[0.5px] border-border-1 bg-card/60">
          <tr>
            <th className="px-2.5 py-1.5 text-left font-medium text-muted-foreground-2">Point</th>
            {resolvedSeries.map((s) => (
              <th
                key={s.key}
                className="px-2.5 py-1.5 text-right font-medium text-foreground"
              >
                <span className="inline-flex items-center justify-end gap-1.5">
                  <SeriesSwatch
                    color={s.resolvedColor}
                    kind={view.type === "bar" ? "rect" : "line"}
                  />
                  <span>{s.label}</span>
                </span>
              </th>
            ))}
          </tr>
        </thead>
        <tbody className="divide-y-[0.5px] divide-border-1">
          {view.xLabels.map((xLabel, rowIdx) => (
            <tr key={`${xLabel}-${rowIdx}`} className="transition-colors hover:bg-row-hover">
              <td className="px-2.5 py-1.5 text-left text-muted-foreground-1 tabular-nums">
                {xLabel}
              </td>
              {resolvedSeries.map((s) => {
                const v = s.values[rowIdx]
                return (
                  <td
                    key={s.key}
                    className="px-2.5 py-1.5 text-right font-medium text-foreground tabular-nums"
                  >
                    {typeof v === "number" && Number.isFinite(v)
                      ? formatChartValue(v, { unit: view.unit, integer: view.integer })
                      : "—"}
                  </td>
                )
              })}
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  )
}

/**
 * Interactive chart block for ```chart and ```viz JSON fences.
 * Renders optional KPI stats, multi-view switcher tabs, interactive SVG plots
 * (`line`, `step`, `area`, `bar`), an accessible `Chart | Data` table toggle,
 * JSON copy, and zoom lightbox.
 */
export function ChartBlock({
  code,
  complete = true,
  className,
}: ChartBlockProps): React.JSX.Element {
  const [displayMode, setDisplayMode] = React.useState<DisplayMode>("chart")
  const [activeViewIdx, setActiveViewIdx] = React.useState(0)
  const [copied, setCopied] = React.useState(false)
  const [zoomOpen, setZoomOpen] = React.useState(false)

  const spec = React.useMemo(() => {
    if (!complete) return null
    return parseChartSpec(code)
  }, [code, complete])

  React.useEffect(() => {
    setActiveViewIdx(0)
  }, [code])

  const handleCopy = React.useCallback(async () => {
    if (await copyText(code)) {
      setCopied(true)
      window.setTimeout(() => setCopied(false), 1800)
    }
  }, [code])

  if (!complete || !spec) {
    return <CodeBlock code={code} language="json" mode="full" className={className} />
  }

  const safeIdx = activeViewIdx < spec.views.length ? activeViewIdx : 0
  const activeView = spec.views[safeIdx]!
  const headerTitle = spec.title ?? activeView.label ?? "Chart"

  return (
    <div
      data-slot="chart-block"
      data-mode={displayMode}
      className={cn(
        "group relative my-3 overflow-hidden rounded-[var(--radius-card)] border-[0.5px] border-border-1 bg-panel text-foreground last:mb-0",
        className
      )}
    >
      {/* Header */}
      <div className="flex min-h-9 items-center justify-between gap-2 border-b-[0.5px] border-border-1 py-1.5 pr-1.5 pl-3">
        <div className="min-w-0">
          <div className="truncate text-label font-medium text-foreground">{headerTitle}</div>
          {spec.subtitle && (
            <div className="truncate text-micro text-muted-foreground-2">{spec.subtitle}</div>
          )}
        </div>
        <div className="flex shrink-0 items-center gap-1">
          <div
            role="group"
            aria-label="Chart display mode"
            className="flex items-center rounded-md bg-secondary/70 p-px"
          >
            {(["chart", "data"] as const).map((option) => (
              <button
                key={option}
                type="button"
                aria-pressed={displayMode === option}
                onClick={() => setDisplayMode(option)}
                className={cn(
                  segmentedButtonClass,
                  displayMode === option
                    ? "bg-card text-foreground shadow-xs"
                    : "text-muted-foreground-2 hover:text-foreground"
                )}
              >
                {option === "chart" ? "Chart" : "Data"}
              </button>
            ))}
          </div>
          <button
            type="button"
            onClick={handleCopy}
            aria-label={copied ? "Copied JSON" : "Copy JSON"}
            title={copied ? "Copied JSON" : "Copy JSON"}
            className={iconButtonClass}
          >
            {copied ? <Check className="size-3.5 text-success" /> : <Copy className="size-3.5" />}
          </button>
          <button
            type="button"
            onClick={() => setZoomOpen(true)}
            aria-label="Expand chart"
            title="Expand"
            className={iconButtonClass}
          >
            <Maximize2 className="size-3.5" />
          </button>
        </div>
      </div>

      {/* Optional KPI stat strip */}
      {spec.stats && spec.stats.length > 0 && (
        <div
          className={cn(
            "grid divide-x-[0.5px] divide-border-1 border-b-[0.5px] border-border-1 bg-card/40",
            spec.stats.length === 1 && "grid-cols-1",
            spec.stats.length === 2 && "grid-cols-2",
            spec.stats.length === 3 && "grid-cols-2 sm:grid-cols-3",
            spec.stats.length >= 4 && "grid-cols-2 sm:grid-cols-4"
          )}
        >
          {spec.stats.map((stat, idx) => (
            <div key={`${stat.label}-${idx}`} className="flex min-w-0 flex-col gap-0.5 px-3 py-2">
              <span className="truncate text-micro text-muted-foreground-2">{stat.label}</span>
              <span className="truncate text-title-sm font-semibold text-foreground tabular-nums">
                {typeof stat.value === "number"
                  ? stat.value.toLocaleString("en-US")
                  : stat.value}
              </span>
              {stat.detail && (
                <span className="truncate text-micro text-muted-foreground-3 tabular-nums">
                  {stat.detail}
                </span>
              )}
            </div>
          ))}
        </div>
      )}

      {/* Multi-view switcher */}
      {spec.views.length > 1 && (
        <div
          role="tablist"
          aria-label="Chart views"
          className="flex items-center gap-1 overflow-x-auto border-b-[0.5px] border-border-1 px-3 py-1.5"
        >
          {spec.views.map((v, idx) => {
            const active = idx === safeIdx
            return (
              <button
                key={v.id}
                type="button"
                role="tab"
                aria-selected={active}
                onClick={() => setActiveViewIdx(idx)}
                className={cn(
                  "inline-flex h-6 shrink-0 cursor-pointer items-center rounded-md px-2 text-micro font-medium outline-none transition-colors focus-visible:ring-1 focus-visible:ring-ring/40",
                  active
                    ? "bg-secondary text-foreground"
                    : "text-muted-foreground-2 hover:bg-secondary/50 hover:text-foreground"
                )}
              >
                {v.label}
              </button>
            )
          })}
        </div>
      )}

      {/* Plot or accessible Data table */}
      <div className="p-3.5">
        {displayMode === "data" ? (
          <ChartDataTable view={activeView} />
        ) : (
          <InteractiveChartPlot view={activeView} height={176} />
        )}
      </div>

      {/* Zoom lightbox */}
      <ZoomPanLightbox
        open={zoomOpen}
        onOpenChange={setZoomOpen}
        title={headerTitle}
        actions={
          <button
            type="button"
            onClick={handleCopy}
            aria-label={copied ? "Copied JSON" : "Copy JSON"}
            title={copied ? "Copied JSON" : "Copy JSON"}
            className={iconButtonClass}
          >
            {copied ? <Check className="size-3.5 text-success" /> : <Copy className="size-3.5" />}
          </button>
        }
      >
        <div className="w-[min(82vw,960px)] rounded-[var(--radius-card)] border-[0.5px] border-border-1 bg-panel p-5">
          {spec.views.length > 1 && (
            <div className="mb-3 flex items-center gap-1 overflow-x-auto">
              {spec.views.map((v, idx) => (
                <button
                  key={v.id}
                  type="button"
                  onClick={() => setActiveViewIdx(idx)}
                  className={cn(
                    "inline-flex h-6 shrink-0 cursor-pointer items-center rounded-md px-2 text-micro font-medium outline-none transition-colors focus-visible:ring-1 focus-visible:ring-ring/40",
                    idx === safeIdx
                      ? "bg-secondary text-foreground"
                      : "text-muted-foreground-2 hover:bg-secondary/50 hover:text-foreground"
                  )}
                >
                  {v.label}
                </button>
              ))}
            </div>
          )}
          <InteractiveChartPlot view={activeView} height={340} maxTicks={10} />
        </div>
      </ZoomPanLightbox>
    </div>
  )
}
