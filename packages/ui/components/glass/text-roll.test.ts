import { describe, expect, test } from "bun:test"
import * as React from "react"
import { renderToStaticMarkup } from "react-dom/server"
import { TextRoll, computeTextRollHoldDelay } from "./text-roll"

describe("computeTextRollHoldDelay", () => {
  test("returns remaining hold time bounded at zero", () => {
    expect(computeTextRollHoldDelay(1_000, 1_000, 1_200)).toBe(1_200)
    expect(computeTextRollHoldDelay(1_000, 1_500, 1_200)).toBe(700)
    expect(computeTextRollHoldDelay(1_000, 2_200, 1_200)).toBe(0)
    expect(computeTextRollHoldDelay(1_000, 3_500, 1_200)).toBe(0)
    // Handles backward clock skew safely
    expect(computeTextRollHoldDelay(2_000, 1_500, 1_200)).toBe(1_200)
  })
})

describe("TextRoll", () => {
  test("renders fixed h-5 leading-5 overflow-hidden container with layout+paint containment", () => {
    const html = renderToStaticMarkup(
      React.createElement(TextRoll, {
        text: "Running bun test",
        shimmer: true,
        fadeRight: true,
      })
    )
    expect(html).toContain('data-slot="text-roll"')
    expect(html).toContain("h-5")
    expect(html).toContain("leading-5")
    expect(html).toContain("overflow-hidden")
    expect(html).toContain("contain:layout paint")
    expect(html).toContain("Running bun test")
  })
})
