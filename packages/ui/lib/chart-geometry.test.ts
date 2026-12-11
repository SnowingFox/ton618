import { describe, expect, test } from "bun:test"

import {
  buildAreaPath,
  buildLinePath,
  buildSeriesPoints,
  buildStepAreaPath,
  buildStepPath,
  evenFractions,
  nearestIndex,
  niceCeil,
  pickTickIndexes,
  splitSegments,
  thinTicks,
  timeFractions,
} from "./chart-geometry"

describe("chart-geometry", () => {
  test("evenly spaced points scaled to the box", () => {
    const points = buildSeriesPoints([0, 5, 10], { width: 100, height: 40, yMax: 10 })
    expect(points).toEqual([
      { x: 0, y: 40 },
      { x: 50, y: 20 },
      { x: 100, y: 0 },
    ])
    expect(buildLinePath(points)).toBe("M0,40L50,20L100,0")
  })

  test("area closes down to the baseline", () => {
    const points = buildSeriesPoints([2, 4], { width: 10, height: 10, yMax: 4 })
    expect(buildAreaPath(points, 10)).toBe("M0,5L10,0L10,10L0,10Z")
  })

  test("step path draws horizontal-then-vertical segments", () => {
    const points = buildSeriesPoints([0, 5, 10], { width: 100, height: 40, yMax: 10 })
    expect(buildStepPath(points)).toBe("M0,40H50V20H100V0")
  })

  test("step path handles null gaps and lone-point ticks", () => {
    const points = buildSeriesPoints([2, 4, null, 3], { width: 30, height: 10, yMax: 4 })
    expect(buildStepPath(points)).toBe("M0,5H10V0M28,2.5L32,2.5")
    expect(buildStepPath(points, 3)).toBe("M0,5H10V0M27,2.5L33,2.5")
    expect(buildStepPath([])).toBe("")
    expect(buildStepPath([null, null])).toBe("")
  })

  test("step area closes each multi-point segment down to baseline", () => {
    const points = buildSeriesPoints([2, 4, 1], { width: 20, height: 10, yMax: 4 })
    expect(buildStepAreaPath(points, 10)).toBe("M0,5H10V0H20V7.5L20,10L0,10Z")
  })

  test("step area breaks across null gaps and omits lone points", () => {
    const points = buildSeriesPoints([2, 4, null, 3, null, 1, 2], {
      width: 60,
      height: 10,
      yMax: 4,
    })
    expect(buildStepAreaPath(points, 10)).toBe(
      "M0,5H10V0L10,10L0,10ZM50,7.5H60V5L60,10L50,10Z"
    )
    expect(buildStepAreaPath([{ x: 5, y: 5 }], 10)).toBe("")
  })

  test("null breaks lines into subpaths and splitSegments isolates runs", () => {
    const points = buildSeriesPoints([1, 1, null, 1], { width: 30, height: 10, yMax: 1 })
    expect(splitSegments(points)).toEqual([
      [
        { x: 0, y: 0 },
        { x: 10, y: 0 },
      ],
      [{ x: 30, y: 0 }],
    ])
    expect(buildLinePath(points)).toBe("M0,0L10,0M28,0L32,0")
    expect(buildAreaPath(points, 10)).toBe("M0,0L10,0L10,10L0,10Z")
  })

  test("clamps out-of-range values and guards a zero max", () => {
    const points = buildSeriesPoints([-3, 50, Number.NaN], { width: 20, height: 10, yMax: 0 })
    expect(points.map((p) => p?.y)).toEqual([10, 0, 10])
  })

  test("single value sits in the middle and empty returns empty", () => {
    expect(evenFractions(0)).toEqual([])
    expect(evenFractions(1)).toEqual([0.5])
    expect(buildSeriesPoints([3], { width: 100, height: 10, yMax: 3 })).toEqual([{ x: 50, y: 0 }])
  })

  test("custom x positions", () => {
    const points = buildSeriesPoints([1, 1], { width: 200, height: 10, yMax: 1, xs: [0.25, 0.75] })
    expect(points.map((p) => p?.x)).toEqual([50, 150])
  })

  test("nice axis tops", () => {
    expect(niceCeil(0)).toBe(1)
    expect(niceCeil(-5)).toBe(1)
    expect(niceCeil(7)).toBe(10)
    expect(niceCeil(17)).toBe(20)
    expect(niceCeil(23)).toBe(25)
    expect(niceCeil(0.37)).toBe(0.5)
    expect(niceCeil(100)).toBe(100)
  })

  test("tick indexes step evenly and include both ends", () => {
    expect(pickTickIndexes(24, 7)).toEqual([0, 4, 8, 12, 16, 20, 23])
    expect(pickTickIndexes(24, 5)).toEqual([0, 6, 12, 18, 23])
    expect(pickTickIndexes(30, 7)).toEqual([0, 5, 10, 15, 20, 25, 29])
    expect(pickTickIndexes(22, 4)).toEqual([0, 7, 14, 21])
    expect(pickTickIndexes(23, 4)).toEqual([0, 8, 16, 22])
    expect(pickTickIndexes(3, 5)).toEqual([0, 1, 2])
    expect(pickTickIndexes(0, 5)).toEqual([])
    for (const [n, m] of [
      [24, 7],
      [31, 6],
      [60, 7],
      [100, 5],
    ] as const) {
      expect(pickTickIndexes(n, m).length).toBeLessThanOrEqual(m)
    }
  })

  test("thin ticks drops close labels while preserving the last", () => {
    expect(thinTicks([0, 1, 2, 3], [0, 0.02, 0.5, 1], 0.1)).toEqual([0, 2, 3])
    expect(thinTicks([0, 1, 2], [0, 0.5, 0.55], 0.1)).toEqual([0, 2])
    expect(thinTicks([0, 1], [0, 0.01], 0.1)).toEqual([0])
  })

  test("nearest bucket for crosshair", () => {
    expect(nearestIndex(0.49, evenFractions(3))).toBe(1)
    expect(nearestIndex(0.9, evenFractions(3))).toBe(2)
    expect(nearestIndex(0.5, [])).toBe(-1)
  })

  test("timeFractions flags gaps longer than 3x median step", () => {
    const t0 = 1_000_000
    const times = [t0, t0 + 60_000, t0 + 120_000, t0 + 1_200_000, t0 + 1_260_000]
    const { xs, gapBefore } = timeFractions(times, t0, t0 + 1_260_000)
    expect(xs[0]).toBe(0)
    expect(xs[4]).toBe(1)
    expect(gapBefore).toEqual([false, false, false, true, false])
  })
})
