import { describe, expect, test } from "bun:test"
import { TON_COLOR_THEMES } from "./themes"

describe("TON_COLOR_THEMES", () => {
  test("includes Default plus curated light/dark presets", () => {
    expect(TON_COLOR_THEMES).toHaveLength(12)
    const ids = TON_COLOR_THEMES.map((t) => t.id)
    expect(ids).toEqual([
      "default",
      "slate",
      "terracotta",
      "cobalt",
      "emerald",
      "crimson",
      "amber",
      "violet",
      "oled",
      "catppuccin",
      "everforest",
      "gruvbox",
    ])
  })

  test("provides valid hex swatch pairs for light and dark modes", () => {
    const hexRegex = /^#[0-9a-f]{6}$/i
    for (const theme of TON_COLOR_THEMES) {
      expect(theme.label.length).toBeGreaterThan(0)
      expect(hexRegex.test(theme.lightBg)).toBe(true)
      expect(hexRegex.test(theme.lightAccent)).toBe(true)
      expect(hexRegex.test(theme.darkBg)).toBe(true)
      expect(hexRegex.test(theme.darkAccent)).toBe(true)
    }
  })
})
