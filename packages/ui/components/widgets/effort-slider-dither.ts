import {
  bayerThreshold8x8,
  clamp01,
  mulberry32,
  smoothstep,
} from "./pixel-starfield-model"

export const EFFORT_DITHER_SEED = 0x618eff07
export const EFFORT_SWEEP_DURATION_MS = 320
export const EFFORT_SWEEP_SETTLE_MS = 150

export interface EffortTrackSpark {
  /** Normalized x along the full track in (0, 1). */
  nx: number
  /** Normalized y along track height in (0, 1). */
  ny: number
  /** Visual style: crisp 1x1 pixel dot or tiny 3x3 pixel '+' glint. */
  kind: "dot" | "cross"
  /** Twinkle phase offset in radians. */
  phase: number
  /** Twinkle angular speed in rad/s. */
  speed: number
  /** Peak brightness weight in (0, 1]. */
  brightness: number
}

export interface ThumbSpark {
  /** Signed offset in grid cells relative to the thumb edge (negative = behind thumb, positive = ahead of bar). */
  offsetCols: number
  /** Normalized vertical coordinate in (0, 1). */
  ny: number
  /** Whether this sparkle sits ahead of the filled bar in the open track. */
  ahead: boolean
  /** Twinkle phase offset in radians. */
  phase: number
  /** Twinkle angular speed in rad/s. */
  speed: number
  /** Gentle horizontal bob amplitude in cells. */
  driftAmp: number
  /** Peak brightness weight in (0, 1]. */
  brightness: number
}

export interface EffortSweepState {
  fromRatio: number
  toRatio: number
  startMs: number
  durationMs: number
}

export interface EvaluatedSweep {
  /** Current animated ratio in [0, 1]. */
  displayRatio: number
  /** Envelope in [0, 1] controlling the dithered sweep frontier intensity. */
  sweepEnergy: number
  /** +1 when expanding right, -1 when retracting left, 0 at rest. */
  sweepDir: -1 | 0 | 1
  /** Whether the transition (including brief dither settle) is still active. */
  active: boolean
}

/**
 * Evaluate the smooth ease-out sweep between effort stops plus a brief
 * post-arrival dither-frontier settle so the leading edge dissolves gracefully.
 */
export function evaluateEffortSweep(
  sweep: EffortSweepState,
  nowMs: number,
  reducedMotion: boolean
): EvaluatedSweep {
  const delta = sweep.toRatio - sweep.fromRatio
  if (reducedMotion || Math.abs(delta) < 1e-4 || sweep.durationMs <= 0) {
    return {
      displayRatio: clamp01(sweep.toRatio),
      sweepEnergy: 0,
      sweepDir: 0,
      active: false,
    }
  }

  const elapsed = Math.max(0, nowMs - sweep.startMs)
  const dir: -1 | 1 = delta > 0 ? 1 : -1

  if (elapsed < sweep.durationMs) {
    const t = clamp01(elapsed / sweep.durationMs)
    const eased = 1 - Math.pow(1 - t, 3)
    const displayRatio = clamp01(sweep.fromRatio + delta * eased)
    // Strongest frontier early/mid-sweep, tapering gently into settle
    const distanceScale = Math.min(1, Math.abs(delta) * 2.8)
    const energy = (0.35 + 0.65 * Math.sin(t * Math.PI)) * distanceScale
    return {
      displayRatio,
      sweepEnergy: clamp01(energy),
      sweepDir: dir,
      active: true,
    }
  }

  const settleElapsed = elapsed - sweep.durationMs
  if (settleElapsed < EFFORT_SWEEP_SETTLE_MS) {
    const settleT = clamp01(settleElapsed / EFFORT_SWEEP_SETTLE_MS)
    const distanceScale = Math.min(1, Math.abs(delta) * 2.8)
    const energy = (1 - settleT) * (1 - settleT) * 0.35 * distanceScale
    return {
      displayRatio: clamp01(sweep.toRatio),
      sweepEnergy: clamp01(energy),
      sweepDir: dir,
      active: true,
    }
  }

  return {
    displayRatio: clamp01(sweep.toRatio),
    sweepEnergy: 0,
    sweepDir: 0,
    active: false,
  }
}

/**
 * Compute horizontal shimmer pulse in [0, 1] gliding slowly left-to-right
 * across the filled dither zone.
 */
export function sampleEffortShimmer(
  u: number,
  ny: number,
  elapsedSec: number
): number {
  const cycleSec = 4.8
  const wavePos = ((elapsedSec % cycleSec) / cycleSec) * 1.65 - 0.32
  const slanted = u - (ny - 0.5) * 0.14
  const dist = (slanted - wavePos) / 0.14
  return Math.exp(-(dist * dist))
}

/**
 * Sample the halftone dot density (for contrasting `primary-foreground` pixels
 * over the `primary` fill) at normalized horizontal fill coordinate `u` in [0, 1].
 * Keeps the far-left end rich solid primary and opens smoothly into crisp
 * 8x8 Bayer dots approaching the thumb, modulated by the traveling shimmer wave.
 */
export function sampleEffortHalftoneDensity(
  u: number,
  ny: number,
  elapsedSec: number,
  animated: boolean
): { density: number; shimmer: number } {
  const baseRamp = smoothstep(0.08, 1.0, clamp01(u))
  const baseDensity = baseRamp * 0.48
  if (!animated) {
    return { density: baseDensity, shimmer: 0 }
  }
  const shimmer = sampleEffortShimmer(u, ny, elapsedSec)
  // Subtle boost inside the shimmer band while preserving solid far-left anchor
  const density = clamp01(baseDensity + shimmer * 0.11 * smoothstep(0.04, 0.28, u))
  return { density, shimmer }
}

/**
 * Sample the sweeping Bayer 8x8 dithered frontier density in [0, 1] ahead of
 * `barRightCol` during an effort-level transition.
 */
export function sampleSweepFrontierDensity(
  col: number,
  barRightCol: number,
  sweepEnergy: number,
  sweepDir: -1 | 0 | 1
): number {
  if (sweepEnergy <= 0.01 || sweepDir === 0) return 0
  const frontierCols = Math.max(5, Math.round(13 * sweepEnergy))
  const distAhead = col - barRightCol
  if (distAhead < 0 || distAhead >= frontierCols) return 0
  const frac = distAhead / frontierCols
  // Expanding sweeps lead with crisp scattering pixels; retracting leaves a softer evaporating dust trail
  const peak = sweepDir > 0 ? 0.86 : 0.68
  return clamp01(Math.pow(1 - frac, 1.45) * peak * sweepEnergy)
}

/**
 * Deterministically build the small constellation of pixel stars embedded in
 * the filled slider track and the sparkle cluster orbiting near the thumb.
 */
export function buildEffortSparks(
  seed: number = EFFORT_DITHER_SEED
): {
  trackSparks: readonly EffortTrackSpark[]
  thumbSparks: readonly ThumbSpark[]
} {
  const rng = mulberry32(seed)
  const trackSparks: EffortTrackSpark[] = []
  const count = 12

  for (let i = 0; i < count; i++) {
    // Evenly stratified horizontally so every effort level (Med/High/XHigh/Max) reveals fresh stars
    const slotStart = 0.05 + (i / count) * 0.86
    const nx = slotStart + rng() * (0.7 / count)
    const ny = 0.18 + rng() * 0.64
    const isCross = i === 2 || i === 6 || i === 10
    trackSparks.push({
      nx,
      ny,
      kind: isCross ? "cross" : "dot",
      phase: rng() * Math.PI * 2,
      speed: 1.15 + rng() * 1.45,
      brightness: isCross ? 0.78 : 0.44 + rng() * 0.42,
    })
  }

  const thumbSparks: ThumbSpark[] = [
    // 4 sparkles nestled in the dithered wake right behind the thumb
    { offsetCols: -2.5, ny: 0.24, ahead: false, phase: 0.3, speed: 2.1, driftAmp: 0.6, brightness: 0.9 },
    { offsetCols: -5.0, ny: 0.74, ahead: false, phase: 1.9, speed: 1.75, driftAmp: 0.8, brightness: 0.84 },
    { offsetCols: -8.0, ny: 0.34, ahead: false, phase: 3.5, speed: 1.5, driftAmp: 0.9, brightness: 0.76 },
    { offsetCols: -11.0, ny: 0.64, ahead: false, phase: 5.0, speed: 1.9, driftAmp: 0.7, brightness: 0.68 },
    // 3 quiet stardust sparkles drifting just ahead of the thumb in the open track
    { offsetCols: 2.2, ny: 0.3, ahead: true, phase: 1.1, speed: 2.2, driftAmp: 0.8, brightness: 0.65 },
    { offsetCols: 5.0, ny: 0.72, ahead: true, phase: 2.9, speed: 1.85, driftAmp: 1.0, brightness: 0.52 },
    { offsetCols: 8.2, ny: 0.48, ahead: true, phase: 4.4, speed: 1.6, driftAmp: 0.9, brightness: 0.42 },
  ]

  return { trackSparks, thumbSparks }
}

/**
 * Determine whether a cell at `(col, row)` passes the 8x8 Bayer threshold with
 * optional subtle per-cell shimmer breathing.
 */
export function passesEffortBayer(
  col: number,
  row: number,
  density: number
): boolean {
  return density > bayerThreshold8x8(col, row)
}
