import { readFileSync } from "node:fs"
import { resolve } from "node:path"
import { describe, expect, test } from "bun:test"

interface FontFaceBlock {
  family: string
  style?: string
  weight?: string
  unicodeRange?: string
  sizeAdjust?: string
  ascentOverride?: string
  descentOverride?: string
  lineGapOverride?: string
}

type CodePointRange = readonly [start: number, end: number]

function stripCssComments(css: string): string {
  return css.replace(/\/\*[\s\S]*?\*\//g, "")
}

function parseFontFaces(css: string): FontFaceBlock[] {
  const cleaned = stripCssComments(css)
  const blocks: FontFaceBlock[] = []
  const re = /@font-face\s*\{([^}]*)\}/g
  for (const match of cleaned.matchAll(re)) {
    const body = match[1] ?? ""
    const decl = (prop: string): string | undefined => {
      const m = new RegExp(`(?:^|;)\\s*${prop}\\s*:\\s*([^;]+)`, "i").exec(body)
      return m?.[1]?.trim()
    }
    const rawFamily = decl("font-family")
    if (!rawFamily) continue
    blocks.push({
      family: rawFamily.replace(/^["']|["']$/g, ""),
      style: decl("font-style"),
      weight: decl("font-weight"),
      unicodeRange: decl("unicode-range"),
      sizeAdjust: decl("size-adjust"),
      ascentOverride: decl("ascent-override"),
      descentOverride: decl("descent-override"),
      lineGapOverride: decl("line-gap-override"),
    })
  }
  return blocks
}

function parseUnicodeRange(value: string): CodePointRange[] {
  return value.split(",").map((rawToken) => {
    const token = rawToken.trim()
    const m = /^U\+([0-9A-Fa-f]{1,6})(?:-([0-9A-Fa-f]{1,6}))?$/.exec(token)
    if (!m) {
      throw new Error(`Invalid unicode-range token: ${token}`)
    }
    const start = Number.parseInt(m[1]!, 16)
    const end = m[2] ? Number.parseInt(m[2], 16) : start
    if (start > end || end > 0x10ffff) {
      throw new Error(`Out-of-bounds unicode-range token: ${token}`)
    }
    return [start, end] as const
  })
}

function containsCodePoint(ranges: CodePointRange[], codePoint: number): boolean {
  return ranges.some(([start, end]) => codePoint >= start && codePoint <= end)
}

const TOKENS_CSS_PATH = resolve(import.meta.dir, "tokens.css")
const REPO_ROOT = resolve(import.meta.dir, "../../..")

describe("Inter typography unicode-range rules (TON-322)", () => {
  const tokensCss = readFileSync(TOKENS_CSS_PATH, "utf8")
  const fontFaces = parseFontFaces(tokensCss)

  const excludedGlyphs = [
    // Enclosed Alphanumerics (U+2460–24FF)
    "①",
    "②",
    "③",
    "⑨",
    "⑩",
    "⑳",
    "⓪",
    "⓿",
    "Ⓐ",
    "Ⓩ",
    "ⓐ",
    "ⓩ",
    "⑴",
    "⑵",
    "⒈",
    "⓫",
    // Dingbats circled digits (U+2776–2793)
    "❶",
    "❷",
    "❸",
    "❿",
    "➀",
    "➁",
    "➂",
    "➉",
    "➊",
    "➋",
    "➌",
    "➓",
    // Squared Latin capitals in Inter (U+1F130–1F149)
    "🄰",
    "🅉",
  ]

  const includedGlyphs = ["A", "g", "0", "2", "—", "“", "”", "•", "→", "%"]
  const includedBoundaryCodePoints = [0x0000, 0x245f, 0x2500, 0x2775, 0x2794, 0x1f12f, 0x1f14a, 0x10ffff]

  test("excludes enclosed alphanumerics & circled digits from Inter normal, italic, and Inter Fallback", () => {
    const interNormal = fontFaces.find((f) => f.family === "Inter" && f.style === "normal")
    const interItalic = fontFaces.find((f) => f.family === "Inter" && f.style === "italic")
    const interFallback = fontFaces.find((f) => f.family === "Inter Fallback")

    expect(interNormal).toBeDefined()
    expect(interItalic).toBeDefined()
    expect(interFallback).toBeDefined()

    for (const face of [interNormal!, interItalic!, interFallback!]) {
      expect(face.unicodeRange).toBeDefined()
      const ranges = parseUnicodeRange(face.unicodeRange!)

      for (const glyph of excludedGlyphs) {
        const cp = glyph.codePointAt(0)!
        expect(containsCodePoint(ranges, cp)).toBe(false)
      }

      for (const glyph of includedGlyphs) {
        const cp = glyph.codePointAt(0)!
        expect(containsCodePoint(ranges, cp)).toBe(true)
      }

      for (const cp of includedBoundaryCodePoints) {
        expect(containsCodePoint(ranges, cp)).toBe(true)
      }
    }
  })

  test("defines Inter Enclosed fallback with matched metrics and wires it into --font-inter", () => {
    const enclosedFaces = fontFaces.filter((f) => f.family === "Inter Enclosed")
    expect(enclosedFaces.length).toBeGreaterThanOrEqual(3)

    for (const face of enclosedFaces) {
      expect(face.unicodeRange).toBeDefined()
      expect(face.sizeAdjust).toBe("95%")
      expect(face.ascentOverride).toBeDefined()
      expect(face.descentOverride).toBeDefined()
      expect(face.lineGapOverride).toBe("0%")

      const ranges = parseUnicodeRange(face.unicodeRange!)
      for (const glyph of ["①", "②", "⑩", "⑳", "⓪", "❶", "➀", "Ⓐ", "ⓐ", "⑴", "⓿"]) {
        expect(containsCodePoint(ranges, glyph.codePointAt(0)!)).toBe(true)
      }
      for (const glyph of ["A", "g", "僵"]) {
        expect(containsCodePoint(ranges, glyph.codePointAt(0)!)).toBe(false)
      }
    }

    expect(tokensCss).toMatch(/--font-inter:\s*"Inter",\s*"Inter Enclosed",\s*"Inter Fallback",/)
  })

  test("keeps the next/font InterVariable declaration of apps/docs aligned, and the site's cut of it away from other scripts", () => {
    const expectedRange = "U+0000-245F, U+2500-2775, U+2794-1F12F, U+1F14A-10FFFF"
    const docs = readFileSync(resolve(REPO_ROOT, "apps/docs/app/layout.tsx"), "utf8")
    expect(docs).toContain("InterVariable.woff2")
    expect(docs).toContain(`prop: "unicode-range"`)
    expect(docs).toContain(expectedRange)

    const site = readFileSync(resolve(REPO_ROOT, "apps/site/app/(landing)/layout.tsx"), "utf8")
    const ranges = parseUnicodeRange(/value: "(U\+[^"]+)"/.exec(site)![1]!)
    for (const glyph of ["A", "g", "é", "→", "“", "·"]) expect(containsCodePoint(ranges, glyph.codePointAt(0)!)).toBe(true)
    for (const glyph of ["①", "僵", "。"]) expect(containsCodePoint(ranges, glyph.codePointAt(0)!)).toBe(false)
  })
})
