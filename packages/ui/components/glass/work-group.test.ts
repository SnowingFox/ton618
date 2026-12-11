import { describe, expect, test } from "bun:test"
import { DOT_GRID_LOADER_SHAPES } from "./dot-grid-loader"
import {
  DEFAULT_PLANNING_VERB,
  PLANNING_VERBS,
  TURN_COMPLETION_VERBS,
  pickSpinnerVerb,
} from "./spinner-verbs"
import {
  formatCompactTokens,
  formatWorkDuration,
  splitWorkDuration,
} from "./work-group"

describe("formatWorkDuration", () => {
  test("formats short, minute, and hour durations compactly", () => {
    expect(formatWorkDuration(0)).toBe("1s")
    expect(formatWorkDuration(400)).toBe("1s")
    expect(formatWorkDuration(1000)).toBe("1s")
    expect(formatWorkDuration(12_000)).toBe("12s")
    expect(formatWorkDuration(59_000)).toBe("59s")
    expect(formatWorkDuration(60_000)).toBe("1m 0s")
    expect(formatWorkDuration(271_000)).toBe("4m 31s")
    expect(formatWorkDuration(3_600_000)).toBe("1h 0m 0s")
    expect(formatWorkDuration(3_900_000)).toBe("1h 5m 0s")
  })

  test("splits durations into per-unit segments for independent rolling", () => {
    expect(splitWorkDuration(0)).toEqual([{ value: 1, unit: "s" }])
    expect(splitWorkDuration(28_000)).toEqual([{ value: 28, unit: "s" }])
    expect(splitWorkDuration(60_000)).toEqual([
      { value: 1, unit: "m" },
      { value: 0, unit: "s" },
    ])
    expect(splitWorkDuration(61_000)).toEqual([
      { value: 1, unit: "m" },
      { value: 1, unit: "s" },
    ])
    expect(splitWorkDuration(3_600_000)).toEqual([
      { value: 1, unit: "h" },
      { value: 0, unit: "m" },
      { value: 0, unit: "s" },
    ])
    expect(splitWorkDuration(3_900_000)).toEqual([
      { value: 1, unit: "h" },
      { value: 5, unit: "m" },
      { value: 0, unit: "s" },
    ])
  })
})

describe("formatCompactTokens", () => {
  test("formats compact token counts", () => {
    expect(formatCompactTokens(0)).toBe("0")
    expect(formatCompactTokens(420)).toBe("420")
    expect(formatCompactTokens(2400)).toBe("2.4k")
    expect(formatCompactTokens(1_250_000)).toBe("1.3M")
  })
})

describe("DotGridLoader frames & spinner verbs", () => {
  test("generates valid non-empty geometric dot-grid frame sequences", () => {
    for (const [key, spec] of Object.entries(DOT_GRID_LOADER_SHAPES)) {
      const maxMask = (1 << (spec.dimension * spec.dimension)) - 1
      expect(spec.frames.length, key).toBeGreaterThanOrEqual(6)
      for (const mask of spec.frames) {
        expect(mask).toBeGreaterThan(0)
        expect(mask).toBeLessThanOrEqual(maxMask)
      }
    }
    expect(DOT_GRID_LOADER_SHAPES.sine_3x3.dimension).toBe(3)
    // sweep_3x3: center always lit, a 3-cell arc turns clockwise from 12 o'clock.
    const sweep = DOT_GRID_LOADER_SHAPES.sweep_3x3
    const litCells = (mask: number) =>
      Array.from({ length: 9 }, (_, i) => i).filter((i) => ((mask >> (8 - i)) & 1) === 1)
    expect(sweep.frames).toHaveLength(8)
    expect(litCells(sweep.frames[0]!)).toEqual([0, 1, 2, 4])
    for (const mask of sweep.frames) {
      expect(litCells(mask)).toContain(4)
      expect(litCells(mask)).toHaveLength(4)
    }
    const newlyLit = sweep.frames.map((mask, i) => {
      const prev = sweep.frames[(i - 1 + sweep.frames.length) % sweep.frames.length]!
      return litCells(mask & ~prev)
    })
    expect(newlyLit).toEqual([[2], [5], [8], [7], [6], [3], [0], [1]])
    expect(DOT_GRID_LOADER_SHAPES.braille_3x3.dimension).toBe(3)
    expect(DOT_GRID_LOADER_SHAPES.braille_3x3.frames).toHaveLength(8)
    expect(DOT_GRID_LOADER_SHAPES.braille_4x4.dimension).toBe(4)
    expect(DOT_GRID_LOADER_SHAPES.braille_4x4.frames).toHaveLength(12)
  })

  test("picks deterministic spinner verbs and exposes curated verb lists", () => {
    expect(PLANNING_VERBS[0]).toBe(DEFAULT_PLANNING_VERB)
    expect(TURN_COMPLETION_VERBS.length).toBeGreaterThan(0)
    expect(pickSpinnerVerb("")).toBe(DEFAULT_PLANNING_VERB)
    const first = pickSpinnerVerb("turn_abc123")
    expect(pickSpinnerVerb("turn_abc123")).toBe(first)
    expect(PLANNING_VERBS).toContain(first as (typeof PLANNING_VERBS)[number])
  })
})

describe("WorkGroup header helpers", () => {
  // Imported lazily so the original suite above stays untouched
  test("tokens: real usage wins, estimate only while live, never zero", async () => {
    const { resolveWorkGroupTokens } = await import("./work-group")
    expect(resolveWorkGroupTokens(12_300, 400, true)).toBe(12_300)
    expect(resolveWorkGroupTokens(undefined, 420.4, true)).toBe(420)
    expect(resolveWorkGroupTokens(0, 0, true)).toBeUndefined()
    expect(resolveWorkGroupTokens(undefined, 900, false)).toBeUndefined()
  })

  test("phase seconds never duplicate the header duration", async () => {
    const { shouldShowPhaseSeconds } = await import("./work-group")
    expect(shouldShowPhaseSeconds(5_000, 5_000)).toBe(false)
    expect(shouldShowPhaseSeconds(42_000, 12_000)).toBe(true)
    expect(shouldShowPhaseSeconds(42_000, 400)).toBe(false)
  })

  test("thinking verbs are plain words and rotation is deterministic", async () => {
    const { THINKING_VERBS, rotateSpinnerVerb } = await import("./spinner-verbs")
    expect(rotateSpinnerVerb("turn", 0)).toBe("Thinking")
    expect(rotateSpinnerVerb("turn", 3)).toBe(rotateSpinnerVerb("turn", 3))
    for (const verb of THINKING_VERBS) expect(verb).toMatch(/^[A-Z][a-z]+$/)
  })
})
