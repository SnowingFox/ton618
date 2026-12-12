import { describe, expect, test } from "bun:test"
import { readFileSync } from "node:fs"
import { resolve } from "node:path"
import * as React from "react"
import { renderToStaticMarkup } from "react-dom/server"

import {
  TON618_FAVICON_SVG,
  TON618_MARK_RECTS,
  Ton618AppIcon,
  Ton618Mark,
  Ton618Wordmark,
} from "./ton618-mark"

describe("Ton618Mark", () => {
  test("geometry stays on the 16x16 integer grid with 4-way mirror symmetry", () => {
    expect(TON618_MARK_RECTS.length).toBe(7)

    const occupied = new Set<string>()
    for (const [x, y, w, h] of TON618_MARK_RECTS) {
      expect(Number.isInteger(x) && Number.isInteger(y)).toBe(true)
      expect(Number.isInteger(w) && Number.isInteger(h)).toBe(true)
      expect(x).toBeGreaterThanOrEqual(0)
      expect(y).toBeGreaterThanOrEqual(0)
      expect(x + w).toBeLessThanOrEqual(16)
      expect(y + h).toBeLessThanOrEqual(16)
      expect(w).toBeGreaterThanOrEqual(2)
      expect(h).toBeGreaterThanOrEqual(2)

      for (let dx = 0; dx < w; dx++) {
        for (let dy = 0; dy < h; dy++) {
          const key = `${x + dx},${y + dy}`
          expect(occupied.has(key)).toBe(false)
          occupied.add(key)
        }
      }
    }

    for (const key of occupied) {
      const [x, y] = key.split(",").map(Number) as [number, number]
      expect(occupied.has(`${15 - x},${y}`)).toBe(true)
      expect(occupied.has(`${x},${15 - y}`)).toBe(true)
    }
  })

  test("renders monochrome currentColor SVG with existing size and className API", () => {
    const html = renderToStaticMarkup(
      React.createElement(Ton618Mark, { size: 28, className: "text-foreground/85" })
    )
    expect(html).toContain('viewBox="0 0 16 16"')
    expect(html).toContain('width="28"')
    expect(html).toContain('height="28"')
    expect(html).toContain('fill="currentColor"')
    expect(html).toContain('shape-rendering="crispEdges"')
    expect(html).toContain("text-foreground/85")
    expect(html.match(/<rect /g)?.length).toBe(TON618_MARK_RECTS.length)
  })

  test("renders the dark rounded-square app-icon variant", () => {
    const viaVariant = renderToStaticMarkup(
      React.createElement(Ton618Mark, { variant: "app-icon", size: 48 })
    )
    const direct = renderToStaticMarkup(React.createElement(Ton618AppIcon, { size: 48 }))

    for (const html of [viaVariant, direct]) {
      expect(html).toContain('viewBox="0 0 24 24"')
      expect(html).toContain('width="48"')
      expect(html).toContain('height="48"')
      expect(html).toContain('fill="#f4f4f2"')
      expect(html).toContain('transform="translate(4 4)"')
    }
  })

  test("Ton618Wordmark renders mark and label and respects showMark", () => {
    const withMark = renderToStaticMarkup(React.createElement(Ton618Wordmark, { markSize: 20 }))
    expect(withMark).toContain('data-slot="ton618-wordmark"')
    expect(withMark).toContain('width="20"')
    expect(withMark).toContain("TON 618")

    const withoutMark = renderToStaticMarkup(
      React.createElement(Ton618Wordmark, { showMark: false })
    )
    expect(withoutMark).not.toContain("<svg")
    expect(withoutMark).toContain("TON 618")
  })

  test("TON618_FAVICON_SVG stays in sync with web and site favicon files", () => {
    const repoRoot = resolve(import.meta.dir, "../../..")
    const webFavicon = readFileSync(resolve(repoRoot, "apps/web/public/favicon.svg"), "utf8").trim()
    const siteIcon = readFileSync(resolve(repoRoot, "apps/site/app/icon.svg"), "utf8").trim()
    expect(webFavicon).toBe(TON618_FAVICON_SVG)
    expect(siteIcon).toBe(TON618_FAVICON_SVG)
  })
})
