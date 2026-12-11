/**
 * Parser, validator, palette, and value formatting helpers for Markdown ```chart / ```viz blocks.
 */

export interface ChartStat {
  label: string
  value: string | number
  detail?: string
}

export interface ChartSeriesSpec {
  key: string
  label: string
  values: (number | null)[]
  color?: string
}

export type ChartType = "line" | "step" | "area" | "bar"

export interface ChartViewSpec {
  id: string
  label: string
  type: ChartType
  xLabels: string[]
  series: ChartSeriesSpec[]
  unit?: string
  yMax?: number
  integer?: boolean
}

export interface ChartSpec {
  title?: string
  subtitle?: string
  stats?: ChartStat[]
  views: ChartViewSpec[]
}

/**
 * Fixed categorical palette order. Series index 8+ folds to `var(--chart-other)` and
 * is never cycled. Text never uses series colors.
 */
export const CHART_PALETTE = [
  "var(--chart-1)",
  "var(--chart-2)",
  "var(--chart-3)",
  "var(--chart-4)",
  "var(--chart-5)",
  "var(--chart-6)",
  "var(--chart-7)",
  "var(--chart-8)",
] as const

export const CHART_OTHER_COLOR = "var(--chart-other)"

const VALID_CHART_TYPES = new Set<ChartType>(["line", "step", "area", "bar"])
const SAFE_COLOR_RE =
  /^(?:var\(--[A-Za-z0-9_-]+\)|#[0-9a-fA-F]{3,8}|(?:rgb|rgba|hsl|hsla|oklch|oklab)\([^;{}()]+\))$/

/** Assign color by series index (0..7 -> `--chart-1..8`, 8+ -> `--chart-other`, never cycled). */
export function getSeriesColor(index: number, customColor?: string): string {
  if (typeof customColor === "string" && SAFE_COLOR_RE.test(customColor.trim())) {
    return customColor.trim()
  }
  if (index >= 0 && index < CHART_PALETTE.length) {
    return CHART_PALETTE[index]!
  }
  return CHART_OTHER_COLOR
}

function isPlainObject(value: unknown): value is Record<string, unknown> {
  return typeof value === "object" && value !== null && !Array.isArray(value)
}

function nonEmptyString(value: unknown): string | undefined {
  if (typeof value !== "string") return undefined
  const trimmed = value.trim()
  return trimmed.length > 0 ? trimmed : undefined
}

function parseStat(raw: unknown): ChartStat | null {
  if (!isPlainObject(raw)) return null
  const label = nonEmptyString(raw.label)
  if (!label) return null
  const val = raw.value
  if (typeof val !== "string" && (typeof val !== "number" || !Number.isFinite(val))) {
    return null
  }
  const detail = nonEmptyString(raw.detail)
  return detail !== undefined ? { label, value: val, detail } : { label, value: val }
}

function parseSeries(raw: unknown, index: number, targetLen: number): ChartSeriesSpec | null {
  if (!isPlainObject(raw)) return null
  const rawLabel = nonEmptyString(raw.label)
  const rawKey = nonEmptyString(raw.key)
  const label = rawLabel ?? rawKey
  const key = rawKey ?? rawLabel ?? `series-${index}`
  if (!label) return null
  if (!Array.isArray(raw.values) || raw.values.length === 0) return null

  const values: (number | null)[] = []
  for (const item of raw.values) {
    if (item === null) {
      values.push(null)
    } else if (typeof item === "number") {
      values.push(Number.isFinite(item) ? item : null)
    } else {
      return null
    }
  }

  // Align series values length with xLabels length so geometry never goes out of bounds.
  while (values.length < targetLen) values.push(null)
  if (values.length > targetLen) values.length = targetLen

  const color = nonEmptyString(raw.color)
  const safeColor = color && SAFE_COLOR_RE.test(color) ? color : undefined

  return safeColor !== undefined
    ? { key, label, values, color: safeColor }
    : { key, label, values }
}

function parseView(raw: unknown, index: number, fallbackLabel?: string): ChartViewSpec | null {
  if (!isPlainObject(raw)) return null
  if (typeof raw.type !== "string" || !VALID_CHART_TYPES.has(raw.type as ChartType)) {
    return null
  }
  const type = raw.type as ChartType

  if (!Array.isArray(raw.xLabels) || raw.xLabels.length === 0) return null
  const xLabels: string[] = []
  for (const item of raw.xLabels) {
    if (typeof item === "string") {
      xLabels.push(item)
    } else if (typeof item === "number" && Number.isFinite(item)) {
      xLabels.push(String(item))
    } else {
      return null
    }
  }

  if (!Array.isArray(raw.series) || raw.series.length === 0) return null
  const series: ChartSeriesSpec[] = []
  const seenKeys = new Set<string>()
  for (let i = 0; i < raw.series.length; i++) {
    const parsed = parseSeries(raw.series[i], i, xLabels.length)
    if (!parsed) return null
    let uniqueKey = parsed.key
    let suffix = 2
    while (seenKeys.has(uniqueKey)) {
      uniqueKey = `${parsed.key}-${suffix++}`
    }
    seenKeys.add(uniqueKey)
    series.push(uniqueKey === parsed.key ? parsed : { ...parsed, key: uniqueKey })
  }

  const id = nonEmptyString(raw.id) ?? `view-${index}`
  const label = nonEmptyString(raw.label) ?? fallbackLabel ?? `View ${index + 1}`
  const unit = nonEmptyString(raw.unit)
  const yMax =
    typeof raw.yMax === "number" && Number.isFinite(raw.yMax) && raw.yMax > 0
      ? raw.yMax
      : undefined
  const integer = typeof raw.integer === "boolean" ? raw.integer : undefined

  const view: ChartViewSpec = { id, label, type, xLabels, series }
  if (unit !== undefined) view.unit = unit
  if (yMax !== undefined) view.yMax = yMax
  if (integer !== undefined) view.integer = integer
  return view
}

/**
 * Parse and validate a ChartSpec JSON string.
 * Supports both multi-view JSON (`{ views: [...] }`) and shorthand single-view JSON
 * (`{ type, xLabels, series, ... }`). Returns `null` on invalid JSON or schema mismatch.
 */
export function parseChartSpec(raw: string): ChartSpec | null {
  const trimmed = raw.trim()
  if (!trimmed) return null

  let parsed: unknown
  try {
    parsed = JSON.parse(trimmed)
  } catch {
    return null
  }
  if (!isPlainObject(parsed)) return null

  const title = nonEmptyString(parsed.title)
  const subtitle = nonEmptyString(parsed.subtitle)

  let stats: ChartStat[] | undefined
  if (Array.isArray(parsed.stats)) {
    const validStats = parsed.stats.map(parseStat).filter((s): s is ChartStat => s !== null)
    if (validStats.length > 0) stats = validStats
  }

  let views: ChartViewSpec[]
  if (Array.isArray(parsed.views)) {
    if (parsed.views.length === 0) return null
    views = []
    const seenIds = new Set<string>()
    for (let i = 0; i < parsed.views.length; i++) {
      const view = parseView(parsed.views[i], i)
      if (!view) return null
      let uniqueId = view.id
      let suffix = 2
      while (seenIds.has(uniqueId)) {
        uniqueId = `${view.id}-${suffix++}`
      }
      seenIds.add(uniqueId)
      views.push(uniqueId === view.id ? view : { ...view, id: uniqueId })
    }
  } else {
    // Shorthand single-view spec at the top level.
    const single = parseView(parsed, 0, title ?? "Chart")
    if (!single) return null
    views = [single]
  }

  const spec: ChartSpec = { views }
  if (title !== undefined) spec.title = title
  if (subtitle !== undefined) spec.subtitle = subtitle
  if (stats !== undefined) spec.stats = stats
  return spec
}

const PREFIX_UNITS = new Set(["$", "€", "£", "¥"])
const ATTACHED_SUFFIX_UNITS = new Set(["%", "ms", "s", "m", "h", "d", "px", "x", "×", "°", "°C", "°F"])

/** Format a numeric chart value cleanly for axis ticks, tooltips, and table cells. */
export function formatChartValue(
  value: number,
  opts?: { unit?: string; integer?: boolean; compact?: boolean }
): string {
  if (!Number.isFinite(value)) return "—"
  const rounded = opts?.integer ? Math.round(value) : value
  const abs = Math.abs(rounded)

  let numStr: string
  if (opts?.compact && abs >= 1_000_000_000) {
    numStr = `${Number((rounded / 1_000_000_000).toFixed(1))}B`
  } else if (opts?.compact && abs >= 1_000_000) {
    numStr = `${Number((rounded / 1_000_000).toFixed(1))}M`
  } else if (opts?.compact && abs >= 10_000) {
    numStr = `${Number((rounded / 1_000).toFixed(1))}K`
  } else if (opts?.integer || Number.isInteger(rounded)) {
    numStr = Math.round(rounded).toLocaleString("en-US")
  } else {
    numStr = Number(rounded.toFixed(2)).toLocaleString("en-US", { maximumFractionDigits: 2 })
  }

  const unit = opts?.unit?.trim()
  if (!unit) return numStr
  if (PREFIX_UNITS.has(unit)) return `${unit}${numStr}`
  if (ATTACHED_SUFFIX_UNITS.has(unit)) return `${numStr}${unit}`
  return `${numStr} ${unit}`
}
