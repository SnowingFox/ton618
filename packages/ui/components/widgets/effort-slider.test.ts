import { describe, expect, test } from "bun:test"
import * as React from "react"
import { renderToStaticMarkup } from "react-dom/server"
import { BayerDitherCanvas } from "./bayer-dither"
import { EffortSlider } from "./effort-slider"
import {
  EFFORT_DITHER_SEED,
  EFFORT_SWEEP_DURATION_MS,
  EFFORT_SWEEP_SETTLE_MS,
  buildEffortSparks,
  evaluateEffortSweep,
  passesEffortBayer,
  sampleEffortHalftoneDensity,
  sampleEffortShimmer,
  sampleSweepFrontierDensity,
} from "./effort-slider-dither"

describe("EffortSlider & pixel dither track", () => {
  const efforts = ["low", "medium", "high", "xhigh", "max"] as const

  test("renders accessible slider markup with pixelated dither canvas, thumb, and labels", () => {
    const html = renderToStaticMarkup(
      React.createElement(EffortSlider, {
        efforts,
        value: "high",
        onChange: () => {},
      })
    )

    expect(html).toContain('role="slider"')
    expect(html).toContain('aria-valuenow="2"')
    expect(html).toContain('aria-valuemax="4"')
    expect(html).toContain('aria-valuetext="High"')
    expect(html).toContain('data-slot="effort-slider-canvas"')
    expect(html).toContain('data-slot="effort-slider-thumb"')
    expect(html).toContain("[image-rendering:pixelated]")
    expect(html).toContain("Low")
    expect(html).toContain("Med")
    expect(html).toContain("High")
    expect(html).toContain("XHigh")
    expect(html).toContain("Max")
  })

  test("BayerDitherCanvas supports 8x8 matrix and twinkle mode cleanly on SSR", () => {
    const html = renderToStaticMarkup(
      React.createElement(BayerDitherCanvas, {
        from: 0,
        to: 0.55,
        start: 0.5,
        slant: -0.45,
        matrix: "8x8",
        twinkle: true,
        active: true,
      })
    )
    expect(html).toContain("<canvas")
    expect(html).toContain('data-slot="bayer-dither-canvas"')
    expect(html).toContain('aria-hidden="true"')
    expect(html).toContain("[image-rendering:pixelated]")
  })

  test("evaluateEffortSweep eases smoothly during transition and snaps under reduced motion", () => {
    const sweep = {
      fromRatio: 0.25,
      toRatio: 0.75,
      startMs: 1000,
      durationMs: EFFORT_SWEEP_DURATION_MS,
    }

    const start = evaluateEffortSweep(sweep, 1000, false)
    expect(start.displayRatio).toBeCloseTo(0.25, 5)
    expect(start.sweepDir).toBe(1)
    expect(start.active).toBe(true)

    const mid = evaluateEffortSweep(sweep, 1000 + EFFORT_SWEEP_DURATION_MS / 2, false)
    expect(mid.displayRatio).toBeGreaterThan(0.5)
    expect(mid.displayRatio).toBeLessThan(0.75)
    expect(mid.sweepEnergy).toBeGreaterThan(0.7)
    expect(mid.active).toBe(true)

    const settle = evaluateEffortSweep(
      sweep,
      1000 + EFFORT_SWEEP_DURATION_MS + EFFORT_SWEEP_SETTLE_MS / 2,
      false
    )
    expect(settle.displayRatio).toBeCloseTo(0.75, 5)
    expect(settle.sweepEnergy).toBeGreaterThan(0)
    expect(settle.sweepEnergy).toBeLessThan(mid.sweepEnergy)
    expect(settle.active).toBe(true)

    const done = evaluateEffortSweep(
      sweep,
      1000 + EFFORT_SWEEP_DURATION_MS + EFFORT_SWEEP_SETTLE_MS + 10,
      false
    )
    expect(done.displayRatio).toBeCloseTo(0.75, 5)
    expect(done.sweepEnergy).toBe(0)
    expect(done.sweepDir).toBe(0)
    expect(done.active).toBe(false)

    // Reduced motion snaps immediately with zero frontier energy
    const reduced = evaluateEffortSweep(sweep, 1000 + 40, true)
    expect(reduced.displayRatio).toBeCloseTo(0.75, 5)
    expect(reduced.sweepEnergy).toBe(0)
    expect(reduced.active).toBe(false)
  })

  test("halftone density stays solid on the left, opens toward the thumb, and shimmers when animated", () => {
    const leftStatic = sampleEffortHalftoneDensity(0.02, 0.5, 1.0, false)
    const rightStatic = sampleEffortHalftoneDensity(0.95, 0.5, 1.0, false)

    expect(leftStatic.density).toBe(0)
    expect(leftStatic.shimmer).toBe(0)
    expect(rightStatic.density).toBeGreaterThan(0.42)
    expect(rightStatic.shimmer).toBe(0)

    // Find a timestamp where the shimmer wave passes near u = 0.6
    let peakShimmer = 0
    for (let t = 0; t < 4.8; t += 0.1) {
      peakShimmer = Math.max(peakShimmer, sampleEffortShimmer(0.6, 0.5, t))
    }
    expect(peakShimmer).toBeGreaterThan(0.9)

    const animatedPeak = sampleEffortHalftoneDensity(0.6, 0.5, 2.7, true)
    const staticSame = sampleEffortHalftoneDensity(0.6, 0.5, 2.7, false)
    expect(animatedPeak.density).toBeGreaterThanOrEqual(staticSame.density)
  })

  test("sweep frontier decays outward ahead of barRightCol and vanishes at rest", () => {
    expect(sampleSweepFrontierDensity(60, 60, 0, 0)).toBe(0)
    const near = sampleSweepFrontierDensity(61, 60, 0.9, 1)
    const far = sampleSweepFrontierDensity(68, 60, 0.9, 1)
    const outside = sampleSweepFrontierDensity(90, 60, 0.9, 1)

    expect(near).toBeGreaterThan(0.5)
    expect(far).toBeGreaterThan(0)
    expect(far).toBeLessThan(near)
    expect(outside).toBe(0)
  })

  test("buildEffortSparks is deterministic and populates track stars and thumb sparkles", () => {
    const a = buildEffortSparks(EFFORT_DITHER_SEED)
    const b = buildEffortSparks(EFFORT_DITHER_SEED)
    expect(a).toEqual(b)

    expect(a.trackSparks.length).toBeGreaterThanOrEqual(10)
    expect(a.trackSparks.some((s) => s.kind === "cross")).toBe(true)
    expect(a.trackSparks.some((s) => s.kind === "dot")).toBe(true)

    expect(a.thumbSparks.some((s) => !s.ahead)).toBe(true)
    expect(a.thumbSparks.some((s) => s.ahead)).toBe(true)
  })

  test("passesEffortBayer respects density extremes across the 8x8 matrix", () => {
    for (let r = 0; r < 8; r++) {
      for (let c = 0; c < 8; c++) {
        expect(passesEffortBayer(c, r, 0)).toBe(false)
        expect(passesEffortBayer(c, r, 1)).toBe(true)
      }
    }
  })
})
