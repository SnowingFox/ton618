import { describe, expect, spyOn, test } from "bun:test"
import * as React from "react"
import { renderToStaticMarkup } from "react-dom/server"
import { DOT_GRID_LOADER_SHAPES } from "./dot-grid-loader"
import {
  DEFAULT_PLANNING_VERB,
  PLANNING_VERBS,
  TURN_COMPLETION_VERBS,
  pickSpinnerVerb,
} from "./spinner-verbs"
import { TextRoll } from "./text-roll"
import {
  WORK_VERB_COLUMN,
  WorkGroup,
  WorkGroupLiveActivityRow,
  formatCompactTokens,
  formatWorkDuration,
  splitWorkDuration,
  stepWorkGroupLatch,
  type WorkGroupActivity,
  type WorkGroupAggregateSummary,
  type WorkGroupLatchState,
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

describe("WorkGroup anti-twitch latch & unified TextRoll", () => {
  const summaryOne: WorkGroupAggregateSummary = {
    action: "Ran",
    detailParts: [
      { kind: "commands", text: "1 command", commandCount: 1, count: 1, unitSuffix: " command" },
    ],
  }
  const thinkingActivity: WorkGroupActivity = { kind: "thinking", label: "", startedAtMs: 1_000 }
  const toolActivity: WorkGroupActivity = {
    kind: "tool",
    label: "Running bun test",
    startedAtMs: 5_000,
  }

  test("stepWorkGroupLatch monotonically latches summary and activity during an active turn", () => {
    let state: WorkGroupLatchState = { summary: undefined, activity: undefined }

    // 1. Initial thinking: no summary yet, live line active
    const step1 = stepWorkGroupLatch(state, {
      isActive: true,
      showCollapsedBody: true,
      showLiveActivity: true,
      aggregateSummary: undefined,
      resolvedActivity: thinkingActivity,
    })
    state = step1.next
    expect(step1.showSummaryLine).toBe(false)
    expect(step1.showLiveLine).toBe(true)
    expect(step1.displayActivity).toEqual(thinkingActivity)

    // 2. First settled tool arrives while 2nd tool runs
    const step2 = stepWorkGroupLatch(state, {
      isActive: true,
      showCollapsedBody: true,
      showLiveActivity: true,
      aggregateSummary: summaryOne,
      resolvedActivity: toolActivity,
    })
    state = step2.next
    expect(step2.showSummaryLine).toBe(true)
    expect(step2.displaySummary).toEqual(summaryOne)
    expect(step2.showLiveLine).toBe(true)
    expect(step2.displayActivity).toEqual(toolActivity)

    // 3. Mid-turn transient undefined gap: both rows stay latched (zero 20px collapse/bounce)
    const step3 = stepWorkGroupLatch(state, {
      isActive: true,
      showCollapsedBody: true,
      showLiveActivity: true,
      aggregateSummary: undefined,
      resolvedActivity: undefined,
    })
    state = step3.next
    expect(step3.showSummaryLine).toBe(true)
    expect(step3.displaySummary).toEqual(summaryOne)
    expect(step3.showLiveLine).toBe(true)
    expect(step3.displayActivity).toEqual(toolActivity)

    // 4. User expands WorkGroup: collapsed rows hide without losing active latch
    const step4 = stepWorkGroupLatch(state, {
      isActive: true,
      showCollapsedBody: false,
      showLiveActivity: true,
      aggregateSummary: summaryOne,
      resolvedActivity: toolActivity,
    })
    state = step4.next
    expect(step4.showSummaryLine).toBe(false)
    expect(step4.showLiveLine).toBe(false)
    expect(state.summary).toEqual(summaryOne)
    expect(state.activity).toEqual(toolActivity)

    // 5. Turn completes: latch resets cleanly
    const step5 = stepWorkGroupLatch(state, {
      isActive: false,
      showCollapsedBody: false,
      showLiveActivity: true,
      aggregateSummary: summaryOne,
      resolvedActivity: undefined,
    })
    expect(step5.showSummaryLine).toBe(false)
    expect(step5.showLiveLine).toBe(false)
    expect(step5.next).toEqual({ summary: undefined, activity: undefined })
  })

  test("WorkGroupLiveActivityRow keeps a single TextRoll at child 0 across thinking/tool/waiting/planning", () => {
    const cases: Array<{
      activity: WorkGroupActivity
      thinkingLabel: string
      showPhaseSeconds: boolean
      expectedText: string
      expectedFadeRight: boolean
    }> = [
      {
        activity: { kind: "thinking", label: "" },
        thinkingLabel: "Thinking",
        showPhaseSeconds: false,
        expectedText: "Thinking",
        expectedFadeRight: false,
      },
      {
        activity: { kind: "thinking", label: "" },
        thinkingLabel: "Pondering",
        showPhaseSeconds: true,
        expectedText: "Pondering",
        expectedFadeRight: false,
      },
      {
        activity: { kind: "tool", label: "Running bun test" },
        thinkingLabel: "",
        showPhaseSeconds: false,
        expectedText: "Running bun test",
        expectedFadeRight: true,
      },
      {
        activity: { kind: "waiting", label: "Waiting for approval" },
        thinkingLabel: "",
        showPhaseSeconds: false,
        expectedText: "Waiting for approval",
        expectedFadeRight: true,
      },
      {
        activity: { kind: "planning", label: "Planning" },
        thinkingLabel: "",
        showPhaseSeconds: false,
        expectedText: "Planning",
        expectedFadeRight: true,
      },
    ]

    for (const c of cases) {
      const el = WorkGroupLiveActivityRow({
        activity: c.activity,
        thinkingLabel: c.thinkingLabel,
        showPhaseSeconds: c.showPhaseSeconds,
        phaseElapsedMs: 12_000,
      })
      const children = React.Children.toArray(
        (el.props as { children: React.ReactNode }).children
      ) as React.ReactElement[]
      expect(children).toHaveLength(2)
      const textRollEl = children[0]!
      const phaseDurationEl = children[1]!
      expect(textRollEl.type).toBe(TextRoll)
      expect((textRollEl.props as { text: string }).text).toBe(c.expectedText)
      expect((textRollEl.props as { fadeRight: boolean }).fadeRight).toBe(c.expectedFadeRight)
      expect((phaseDurationEl.props as { "data-slot": string })["data-slot"]).toBe(
        "work-group-phase-duration"
      )
      expect((phaseDurationEl.props as { "data-visible": string })["data-visible"]).toBe(
        c.showPhaseSeconds ? "true" : "false"
      )
    }
  })

  test("the live verb column: Working and Thinking share one width so their timers line up", () => {
    expect(WORK_VERB_COLUMN).toEqual(["Working", "Thinking"])

    const header = renderToStaticMarkup(
      React.createElement(WorkGroup, {
        isActive: true,
        startedAtMs: Date.now() - 38_000,
        hasFinalAnswer: false,
        stepCount: 0,
        children: null,
      })
    )
    // The header verb sits in a grid cell sized by both words (invisible sizers + the live word)
    const verb = header.match(/data-slot="work-group-verb"[^>]*>([^]*?)<\/span><\/span>/)?.[0] ?? ""
    expect(verb).toContain("inline-grid")
    for (const word of WORK_VERB_COLUMN) expect(verb).toContain(`>${word}</span>`)
    expect(verb.match(/invisible/g)).toHaveLength(WORK_VERB_COLUMN.length)

    // The live thinking word reserves the same column; tool lines don't (they fill the row)
    const thinking = WorkGroupLiveActivityRow({
      activity: { kind: "thinking", label: "" },
      thinkingLabel: "Thinking",
      showPhaseSeconds: true,
      phaseElapsedMs: 11_000,
    })
    const tool = WorkGroupLiveActivityRow({
      activity: { kind: "tool", label: "Running bun test" },
      thinkingLabel: "",
      showPhaseSeconds: false,
      phaseElapsedMs: 0,
    })
    const rollOf = (el: React.ReactElement) =>
      (React.Children.toArray((el.props as { children: React.ReactNode }).children)[0] as React.ReactElement)
        .props as { minWidthText?: readonly string[] }
    expect(rollOf(thinking).minWidthText).toEqual(WORK_VERB_COLUMN)
    expect(rollOf(tool).minWidthText).toBeUndefined()

    const roll = renderToStaticMarkup(
      React.createElement(TextRoll, { text: "Thinking", minWidthText: WORK_VERB_COLUMN })
    )
    expect(roll.match(/invisible col-start-1 row-start-1/g)).toHaveLength(2)
  })

  test("WorkGroup renders fixed header/row heights, layout containment, and zero render warnings", () => {
    const errorSpy = spyOn(console, "error").mockImplementation(() => {})
    const warnSpy = spyOn(console, "warn").mockImplementation(() => {})
    try {
      const html = renderToStaticMarkup(
        React.createElement(WorkGroup, {
          isActive: true,
          startedAtMs: Date.now() - 26_000,
          estimatedTokens: 1500,
          hasFinalAnswer: false,
          stepCount: 2,
          aggregateSummary: summaryOne,
          currentActivity: toolActivity,
          verbSeed: "turn_1",
          children: React.createElement("div", null, "step rows"),
        })
      )
      expect(errorSpy).not.toHaveBeenCalled()
      expect(warnSpy).not.toHaveBeenCalled()
      expect(html).toContain('data-slot="work-group-header"')
      expect(html).toContain("h-[22px]")
      expect(html).toContain("leading-[18px]")
      expect(html).toContain('data-slot="work-group-collapsed-body"')
      expect(html).toContain("contain:layout style")
      expect(html).toContain('data-slot="work-group-summary"')
      expect(html).toContain('data-slot="work-group-live-activity"')
      expect(html).toContain('data-slot="text-roll"')
      expect(html).toContain("Running bun test")
      // No CSS grid-row collapse wrapper that would bounce ResizeObserver inside virtualizer
      expect(html).not.toContain("grid-rows-[0fr]")
      expect(html).not.toContain("grid-rows-[1fr]")
    } finally {
      errorSpy.mockRestore()
      warnSpy.mockRestore()
    }
  })
})
