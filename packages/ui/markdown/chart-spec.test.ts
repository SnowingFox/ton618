import { describe, expect, test } from "bun:test"

import {
  CHART_OTHER_COLOR,
  CHART_PALETTE,
  formatChartValue,
  getSeriesColor,
  parseChartSpec,
} from "./chart-spec"

describe("parseChartSpec", () => {
  test("parses multi-view chart spec with stats and metadata", () => {
    const raw = JSON.stringify({
      title: "Latency overview",
      subtitle: "Last 24h",
      stats: [
        { label: "P50", value: "42ms", detail: "-8% vs yesterday" },
        { label: "Requests", value: 12450 },
      ],
      views: [
        {
          id: "p50",
          label: "P50",
          type: "line",
          xLabels: ["00:00", "06:00", "12:00"],
          unit: "ms",
          series: [
            { key: "api", label: "API", values: [38, 42, 41] },
            { key: "worker", label: "Worker", values: [55, null, 49] },
          ],
        },
        {
          id: "rps",
          label: "RPS",
          type: "bar",
          xLabels: ["00:00", "06:00", "12:00"],
          integer: true,
          yMax: 500,
          series: [{ key: "req", label: "Requests", values: [120, 340, 290] }],
        },
      ],
    })
    const spec = parseChartSpec(raw)
    expect(spec).not.toBeNull()
    expect(spec?.title).toBe("Latency overview")
    expect(spec?.subtitle).toBe("Last 24h")
    expect(spec?.stats).toHaveLength(2)
    expect(spec?.views).toHaveLength(2)
    expect(spec?.views[0]?.series[1]?.values).toEqual([55, null, 49])
    expect(spec?.views[1]?.yMax).toBe(500)
    expect(spec?.views[1]?.integer).toBe(true)
  })

  test("parses shorthand single-view JSON without views wrapper", () => {
    const raw = JSON.stringify({
      title: "Step rate",
      type: "step",
      xLabels: ["Mon", "Tue", "Wed"],
      unit: "%",
      series: [{ key: "ok", label: "Success", values: [98.5, 99.1, 99.4] }],
    })
    const spec = parseChartSpec(raw)
    expect(spec).not.toBeNull()
    expect(spec?.views).toHaveLength(1)
    expect(spec?.views[0]?.type).toBe("step")
    expect(spec?.views[0]?.label).toBe("Step rate")
    expect(spec?.views[0]?.unit).toBe("%")
  })

  test("pads short series and trims long series to match xLabels length", () => {
    const raw = JSON.stringify({
      type: "area",
      xLabels: ["A", "B", "C"],
      series: [
        { key: "short", label: "Short", values: [1] },
        { key: "long", label: "Long", values: [1, 2, 3, 4, 5] },
      ],
    })
    const spec = parseChartSpec(raw)
    expect(spec?.views[0]?.series[0]?.values).toEqual([1, null, null])
    expect(spec?.views[0]?.series[1]?.values).toEqual([1, 2, 3])
  })

  test("rejects malformed JSON and invalid chart specs", () => {
    expect(parseChartSpec("")).toBeNull()
    expect(parseChartSpec("{not json")).toBeNull()
    expect(parseChartSpec("[]")).toBeNull()
    expect(parseChartSpec(JSON.stringify({ views: [] }))).toBeNull()
    expect(
      parseChartSpec(
        JSON.stringify({
          type: "pie",
          xLabels: ["A"],
          series: [{ key: "s", label: "S", values: [1] }],
        })
      )
    ).toBeNull()
    expect(
      parseChartSpec(
        JSON.stringify({
          type: "line",
          xLabels: [],
          series: [{ key: "s", label: "S", values: [1] }],
        })
      )
    ).toBeNull()
    expect(
      parseChartSpec(
        JSON.stringify({
          type: "line",
          xLabels: ["A"],
          series: [{ key: "s", label: "S", values: ["bad"] }],
        })
      )
    ).toBeNull()
  })

  test("rejects unsafe CSS colors in series specs", () => {
    const raw = JSON.stringify({
      type: "line",
      xLabels: ["A", "B"],
      series: [
        { key: "safe", label: "Safe", values: [1, 2], color: "var(--chart-2)" },
        { key: "unsafe", label: "Unsafe", values: [2, 3], color: "red; background: url(http://x)" },
      ],
    })
    const spec = parseChartSpec(raw)
    expect(spec?.views[0]?.series[0]?.color).toBe("var(--chart-2)")
    expect(spec?.views[0]?.series[1]?.color).toBeUndefined()
  })
})

describe("getSeriesColor", () => {
  test("assigns --chart-1..8 in fixed order and folds index 8+ to --chart-other without cycling", () => {
    expect(CHART_PALETTE).toHaveLength(8)
    for (let i = 0; i < 8; i++) {
      expect(getSeriesColor(i)).toBe(`var(--chart-${i + 1})`)
    }
    expect(getSeriesColor(8)).toBe(CHART_OTHER_COLOR)
    expect(getSeriesColor(9)).toBe(CHART_OTHER_COLOR)
    expect(getSeriesColor(25)).toBe(CHART_OTHER_COLOR)
  })
})

describe("formatChartValue", () => {
  test("formats units, currency prefixes, integers, and compact large numbers", () => {
    expect(formatChartValue(42, { unit: "ms" })).toBe("42ms")
    expect(formatChartValue(98.5, { unit: "%" })).toBe("98.5%")
    expect(formatChartValue(120, { unit: "$" })).toBe("$120")
    expect(formatChartValue(15, { unit: "req/s" })).toBe("15 req/s")
    expect(formatChartValue(12500, { compact: true })).toBe("12.5K")
    expect(formatChartValue(2400000, { compact: true })).toBe("2.4M")
    expect(formatChartValue(3.7, { integer: true })).toBe("4")
  })
})
