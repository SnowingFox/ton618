import { describe, expect, test } from "bun:test"
import { durationSlotWidthCh, formatDuration, splitDuration } from "./duration"

describe("formatDuration", () => {
  test("keeps every lower unit once a higher one is present", () => {
    expect(formatDuration(59_999)).toBe("59s")
    expect(formatDuration(60_000)).toBe("1m 0s")
    expect(formatDuration(61_000)).toBe("1m 1s")
    expect(formatDuration(608_000)).toBe("10m 8s")
    expect(formatDuration(3_600_000)).toBe("1h 0m 0s")
    expect(formatDuration(4_205_000)).toBe("1h 10m 5s")
    expect(formatDuration(86_400_000)).toBe("1d 0h 0m 0s")
    expect(formatDuration(183_845_000)).toBe("2d 3h 4m 5s")
  })

  test("floors instead of rounding up into the next unit", () => {
    expect(formatDuration(119_999)).toBe("1m 59s")
    expect(formatDuration(3_599_999)).toBe("59m 59s")
    expect(formatDuration(86_399_999)).toBe("23h 59m 59s")
  })

  test("never shows zero or decimal seconds", () => {
    expect(formatDuration(0)).toBe("1s")
    expect(formatDuration(400)).toBe("1s")
    expect(formatDuration(9_500)).toBe("9s")
    expect(formatDuration(Number.NaN)).toBe("1s")
  })

  test("splits into the same per-unit parts for rolling digits", () => {
    expect(splitDuration(60_000)).toEqual([
      { value: 1, unit: "m" },
      { value: 0, unit: "s" },
    ])
    expect(splitDuration(3_600_000)).toEqual([
      { value: 1, unit: "h" },
      { value: 0, unit: "m" },
      { value: 0, unit: "s" },
    ])
    expect(splitDuration(183_845_000).map((p) => p.unit)).toEqual(["d", "h", "m", "s"])
  })

  test("reserves a slot width per segment count", () => {
    expect(durationSlotWidthCh(9_000)).toBe(3)
    expect(durationSlotWidthCh(10_000)).toBe(3)
    expect(durationSlotWidthCh(608_000)).toBe(7)
    expect(durationSlotWidthCh(4_205_000)).toBe(11)
  })
})
