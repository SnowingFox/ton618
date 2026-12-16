import { describe, expect, test } from "bun:test"
import { readFileSync } from "node:fs"
import { resolve } from "node:path"
import * as React from "react"
import { renderToStaticMarkup } from "react-dom/server"

import {
  TON618_DETAILED_MIN_SIZE,
  TON618_DETAILED_RECTS,
  TON618_DETAILED_VIEWBOX,
  TON618_FAVICON_SVG,
  TON618_FLAT_VIEWBOX,
  TON618_SMALL_RECTS,
  TON618_SMALL_VIEWBOX,
  Ton618AppIcon,
  Ton618Mark,
  Ton618Wordmark,
} from "./ton618-mark"

function assertNonOverlappingIntegerRects(
  rects: ReadonlyArray<readonly [number, number, number, number]>,
  viewBox: number
) {
  expect(rects.length).toBeGreaterThan(0)
  const occupied = new Set<string>()
  for (const [x, y, w, h] of rects) {
    expect(Number.isInteger(x) && Number.isInteger(y)).toBe(true)
    expect(Number.isInteger(w) && Number.isInteger(h)).toBe(true)
    expect(x).toBeGreaterThanOrEqual(0)
    expect(y).toBeGreaterThanOrEqual(0)
    expect(w).toBeGreaterThan(0)
    expect(h).toBeGreaterThan(0)
    expect(x + w).toBeLessThanOrEqual(viewBox)
    expect(y + h).toBeLessThanOrEqual(viewBox)

    for (let dx = 0; dx < w; dx++) {
      for (let dy = 0; dy < h; dy++) {
        const key = `${x + dx},${y + dy}`
        expect(occupied.has(key)).toBe(false)
        occupied.add(key)
      }
    }
  }
}

describe("Ton618Mark", () => {
  test("small (20x20) and detailed (160x160) geometries stay on clean non-overlapping integer grids", () => {
    assertNonOverlappingIntegerRects(TON618_SMALL_RECTS, TON618_SMALL_VIEWBOX)
    assertNonOverlappingIntegerRects(TON618_DETAILED_RECTS, TON618_DETAILED_VIEWBOX)
  })

  test("defaults to the flat single-colour mark at every size (TON-161)", () => {
    for (const size of [16, 20, 32, 48]) {
      const html = renderToStaticMarkup(React.createElement(Ton618Mark, { size, className: "text-foreground" }))
      expect(html).toContain(`viewBox="0 0 ${TON618_FLAT_VIEWBOX} ${TON618_FLAT_VIEWBOX}"`)
      expect(html).toContain('data-detail="flat"')
      expect(html).toContain(`width="${size}"`)
      expect(html).toContain('stroke="currentColor"')
      expect(html).not.toContain("<rect x=\"0\"")
      expect(html).not.toContain("crispEdges")
    }
    // Two marks on one page never share a mask id.
    const twice = renderToStaticMarkup(
      React.createElement("div", null, React.createElement(Ton618Mark), React.createElement(Ton618Mark)),
    )
    const ids = [...twice.matchAll(/mask id="([^"]+)"/g)].map((m) => m[1])
    expect(new Set(ids).size).toBe(2)
  })

  test("auto still switches between the pixel sprite below 28px and the halftone mark at 28px+", () => {
    const smallHtml = renderToStaticMarkup(
      React.createElement(Ton618Mark, { size: 18, detail: "auto", className: "text-foreground" })
    )
    expect(smallHtml).toContain(`viewBox="0 0 ${TON618_SMALL_VIEWBOX} ${TON618_SMALL_VIEWBOX}"`)
    expect(smallHtml).toContain('width="18"')
    expect(smallHtml).toContain('fill="currentColor"')
    expect(smallHtml).toContain('shape-rendering="crispEdges"')
    expect(smallHtml.match(/<rect /g)?.length).toBe(TON618_SMALL_RECTS.length)

    const detailedHtml = renderToStaticMarkup(
      React.createElement(Ton618Mark, {
        size: TON618_DETAILED_MIN_SIZE,
        detail: "auto",
        className: "text-foreground/90",
      })
    )
    expect(detailedHtml).toContain(
      `viewBox="0 0 ${TON618_DETAILED_VIEWBOX} ${TON618_DETAILED_VIEWBOX}"`
    )
    expect(detailedHtml).toContain(`width="${TON618_DETAILED_MIN_SIZE}"`)
    expect(detailedHtml).toContain('fill="currentColor"')
    expect(detailedHtml).toContain('shape-rendering="crispEdges"')
    expect(detailedHtml).toContain("text-foreground/90")
    expect(detailedHtml.match(/<rect /g)?.length).toBe(TON618_DETAILED_RECTS.length)
  })

  test("respects explicit detail override and string sizes", () => {
    const forcedSmall = renderToStaticMarkup(
      React.createElement(Ton618Mark, { size: 48, detail: "small" })
    )
    expect(forcedSmall).toContain(`viewBox="0 0 ${TON618_SMALL_VIEWBOX} ${TON618_SMALL_VIEWBOX}"`)

    const forcedDetailed = renderToStaticMarkup(
      React.createElement(Ton618Mark, { size: "2rem", detail: "auto" })
    )
    expect(forcedDetailed).toContain(
      `viewBox="0 0 ${TON618_DETAILED_VIEWBOX} ${TON618_DETAILED_VIEWBOX}"`
    )
  })

  test("renders the dark rounded-square app-icon variant", () => {
    const viaVariant = renderToStaticMarkup(
      React.createElement(Ton618Mark, { variant: "app-icon", size: 48 })
    )
    const direct = renderToStaticMarkup(React.createElement(Ton618AppIcon, { size: 48 }))

    for (const html of [viaVariant, direct]) {
      expect(html).toContain('viewBox="0 0 200 200"')
      expect(html).toContain('width="48"')
      expect(html).toContain('height="48"')
      expect(html).toContain('fill="#f4f4f2"')
      expect(html).toContain('transform="translate(20 20)"')
    }

    const tinyAppIcon = renderToStaticMarkup(React.createElement(Ton618AppIcon, { size: 16 }))
    expect(tinyAppIcon).toContain('transform="translate(20 20) scale(8)"')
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
