import { describe, expect, test } from "bun:test"
import {
  computeInlineChangeRange,
  computeInlineHighlights,
  detectLanguageFromPath,
  mergeTokensWithEmphasis,
} from "./diff-syntax"

describe("detectLanguageFromPath", () => {
  test("detects common source languages and filenames", () => {
    expect(detectLanguageFromPath("packages/ui/button.tsx")).toBe("tsx")
    expect(detectLanguageFromPath("server/internal/api/router.go")).toBe("go")
    expect(detectLanguageFromPath("deploy/Dockerfile.prod")).toBe("dockerfile")
    expect(detectLanguageFromPath("Makefile")).toBe("bash")
    expect(detectLanguageFromPath("README.md")).toBe("markdown")
    expect(detectLanguageFromPath("unknown.xyz")).toBeUndefined()
  })
})

describe("computeInlineChangeRange & computeInlineHighlights", () => {
  test("highlights the changed token inside modified lines", () => {
    const { oldRange, newRange } = computeInlineChangeRange(
      'const label = "No Project"',
      'const label = "Conversations"'
    )
    expect(oldRange).toEqual([15, 25])
    expect(newRange).toEqual([15, 28])
  })

  test("skips emphasis when an entire line is replaced with almost no overlap", () => {
    const { oldRange, newRange } = computeInlineChangeRange(
      "aaaaabbbbbccccc",
      "111112222233333"
    )
    expect(oldRange).toBeNull()
    expect(newRange).toBeNull()
  })

  test("pairs consecutive del/add runs for inline highlights", () => {
    const ranges = computeInlineHighlights([
      { type: "context", content: "const x = 1" },
      { type: "del", content: "const mode = 'default'" },
      { type: "add", content: "const mode = 'bypass'" },
    ])
    expect(ranges.get(1)).toEqual([14, 21])
    expect(ranges.get(2)).toEqual([14, 20])
  })
})

describe("mergeTokensWithEmphasis", () => {
  test("splits tokens cleanly across emphasis boundaries", () => {
    const merged = mergeTokensWithEmphasis(
      [
        { content: "const ", lightColor: "#cf222e" },
        { content: "foo = 'old'", lightColor: "#0a3069" },
      ],
      "const foo = 'old'",
      [13, 16]
    )
    expect(merged).toEqual([
      { text: "const ", lightColor: "#cf222e", darkColor: undefined, fontStyle: undefined },
      { text: "foo = '", lightColor: "#0a3069", darkColor: undefined, fontStyle: undefined },
      {
        text: "old",
        lightColor: "#0a3069",
        darkColor: undefined,
        fontStyle: undefined,
        emphasized: true,
      },
      { text: "'", lightColor: "#0a3069", darkColor: undefined, fontStyle: undefined },
    ])
  })
})
