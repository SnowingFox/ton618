/**
 * Pure geometry helpers for hand-built SVG charts. Charts draw in a fixed viewBox
 * stretched to their box (`preserveAspectRatio="none"`, strokes keep their width with
 * `vector-effect: non-scaling-stroke`), so everything here is plain numbers in viewBox
 * units.
 */

export interface ChartPoint {
  x: number
  y: number
}

export interface SeriesGeometry {
  width: number
  height: number
  /** Top of the y scale; values at or above it sit on the top edge. */
  yMax: number
  /**
   * Horizontal position of each value as a 0..1 fraction. Defaults to evenly spaced, with a
   * single value centred.
   */
  xs?: readonly number[]
}

function round2(n: number): number {
  return Math.round(n * 100) / 100
}

/** Evenly spaced 0..1 positions for `count` buckets (a single bucket sits in the middle). */
export function evenFractions(count: number): number[] {
  if (count <= 0) return []
  if (count === 1) return [0.5]
  return Array.from({ length: count }, (_, i) => i / (count - 1))
}

/**
 * Values to viewBox points. `null` (a gap: no sample) stays `null` so the path breaks
 * there. Negative and non-finite values clamp to the baseline.
 */
export function buildSeriesPoints(
  values: readonly (number | null)[],
  geom: SeriesGeometry
): (ChartPoint | null)[] {
  const xs = geom.xs ?? evenFractions(values.length)
  const yMax = geom.yMax > 0 ? geom.yMax : 1
  return values.map((value, i) => {
    if (value === null) return null
    const v = Number.isFinite(value) ? Math.max(0, Math.min(value, yMax)) : 0
    const fx = xs[i] ?? 0
    return { x: round2(fx * geom.width), y: round2(geom.height - (v / yMax) * geom.height) }
  })
}

/** Runs of consecutive non-null points. */
export function splitSegments(points: readonly (ChartPoint | null)[]): ChartPoint[][] {
  const segments: ChartPoint[][] = []
  let current: ChartPoint[] = []
  for (const p of points) {
    if (p === null) {
      if (current.length > 0) segments.push(current)
      current = []
    } else {
      current.push(p)
    }
  }
  if (current.length > 0) segments.push(current)
  return segments
}

/**
 * SVG path for a line through the points; each gap starts a new subpath. A lone point
 * becomes a short flat tick so it stays visible.
 */
export function buildLinePath(points: readonly (ChartPoint | null)[], tick = 2): string {
  return splitSegments(points)
    .map((seg) => {
      if (seg.length === 1) {
        const p = seg[0]!
        return `M${round2(p.x - tick)},${p.y}L${round2(p.x + tick)},${p.y}`
      }
      return seg.map((p, i) => `${i === 0 ? "M" : "L"}${p.x},${p.y}`).join("")
    })
    .join("")
}

/** Closed area under each segment down to the baseline (`height`). */
export function buildAreaPath(points: readonly (ChartPoint | null)[], height: number): string {
  return splitSegments(points)
    .filter((seg) => seg.length > 1)
    .map((seg) => {
      const first = seg[0]!
      const last = seg[seg.length - 1]!
      const line = seg.map((p, i) => `${i === 0 ? "M" : "L"}${p.x},${p.y}`).join("")
      return `${line}L${last.x},${height}L${first.x},${height}Z`
    })
    .join("")
}

/**
 * SVG path for a horizontal-then-vertical step line (`H${p.x}V${p.y}`) per contiguous
 * non-null segment. A lone point becomes a short flat tick so it stays visible.
 */
export function buildStepPath(points: readonly (ChartPoint | null)[], tick = 2): string {
  return splitSegments(points)
    .map((seg) => {
      if (seg.length === 1) {
        const p = seg[0]!
        return `M${round2(p.x - tick)},${p.y}L${round2(p.x + tick)},${p.y}`
      }
      return seg.map((p, i) => (i === 0 ? `M${p.x},${p.y}` : `H${p.x}V${p.y}`)).join("")
    })
    .join("")
}

/** Closed stepped area under each contiguous non-null segment down to `height`. */
export function buildStepAreaPath(
  points: readonly (ChartPoint | null)[],
  height: number
): string {
  return splitSegments(points)
    .filter((seg) => seg.length > 1)
    .map((seg) => {
      const first = seg[0]!
      const last = seg[seg.length - 1]!
      const step = seg.map((p, i) => (i === 0 ? `M${p.x},${p.y}` : `H${p.x}V${p.y}`)).join("")
      return `${step}L${last.x},${height}L${first.x},${height}Z`
    })
    .join("")
}

/** Round a maximum up to a clean axis top: 1, 2, 2.5, 5 × 10^k (0 → 1). */
export function niceCeil(value: number): number {
  if (!Number.isFinite(value) || value <= 0) return 1
  const exp = Math.floor(Math.log10(value))
  const base = 10 ** exp
  for (const step of [1, 2, 2.5, 5, 10]) {
    const candidate = step * base
    if (candidate >= value - 1e-9) return Number(candidate.toPrecision(12))
  }
  return 10 * base
}

/**
 * At most `maxTicks` bucket indexes for x-axis labels: the first, then every `step` buckets
 * (one whole step so labels read 02:00, 06:00, 10:00…), and the last. When the last falls
 * within half a step of the previous tick it replaces it instead of crowding it.
 */
export function pickTickIndexes(count: number, maxTicks: number): number[] {
  if (count <= 0) return []
  if (count <= maxTicks) return Array.from({ length: count }, (_, i) => i)
  if (maxTicks <= 1) return [count - 1]
  const last = count - 1
  const step = Math.ceil(last / (maxTicks - 1))
  const out: number[] = []
  for (let i = 0; i <= last; i += step) out.push(i)
  const tail = out[out.length - 1]!
  if (tail !== last) {
    if (last - tail < step / 2 && out.length > 1) out[out.length - 1] = last
    else out.push(last)
  }
  return out
}

/**
 * Drop tick indexes whose x sits closer than `minGap` (0..1) to the previous kept tick, so
 * time-placed samples never stack labels. The last tick wins over the one before it.
 */
export function thinTicks(
  indexes: readonly number[],
  xs: readonly number[],
  minGap: number
): number[] {
  const out: number[] = []
  for (const i of indexes) {
    const x = xs[i] ?? 0
    const prev = out[out.length - 1]
    if (prev !== undefined && x - (xs[prev] ?? 0) < minGap) {
      if (i === indexes[indexes.length - 1] && out.length > 1) out[out.length - 1] = i
      continue
    }
    out.push(i)
  }
  return out
}

/** Index of the bucket nearest to a 0..1 pointer position. */
export function nearestIndex(fraction: number, xs: readonly number[]): number {
  if (xs.length === 0) return -1
  let best = 0
  let bestDist = Number.POSITIVE_INFINITY
  for (let i = 0; i < xs.length; i++) {
    const d = Math.abs((xs[i] ?? 0) - fraction)
    if (d < bestDist) {
      best = i
      bestDist = d
    }
  }
  return best
}

/**
 * 0..1 positions for samples placed by time within [from, to]; also returns `gapBefore[i]`
 * when the step from sample i-1 is more than `gapFactor` × the median step, so the line
 * breaks instead of drawing a ramp across the gap.
 */
export function timeFractions(
  times: readonly number[],
  from: number,
  to: number,
  gapFactor = 3
): { xs: number[]; gapBefore: boolean[] } {
  const span = Math.max(1, to - from)
  const xs = times.map((t) => Math.min(1, Math.max(0, (t - from) / span)))
  const steps: number[] = []
  for (let i = 1; i < times.length; i++) steps.push(times[i]! - times[i - 1]!)
  const sorted = [...steps].sort((a, b) => a - b)
  const median = sorted.length > 0 ? sorted[Math.floor(sorted.length / 2)]! : 0
  const gapBefore = times.map((t, i) =>
    i > 0 && median > 0 ? t - times[i - 1]! > median * gapFactor : false
  )
  return { xs, gapBefore }
}
