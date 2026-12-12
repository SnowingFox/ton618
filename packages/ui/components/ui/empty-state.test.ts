import { describe, expect, test } from "bun:test"
import * as React from "react"
import { renderToStaticMarkup } from "react-dom/server"

import {
  EMPTY_STATE_ILLUSTRATIONS,
  EmptyState,
  pixelIllustrationRows,
  pixelIllustrationRuns,
} from "./empty-state"

describe("EmptyState", () => {
  test("renders illustration, title, description, mono detail and action", () => {
    const html = renderToStaticMarkup(
      React.createElement(EmptyState, {
        illustration: "machine-asleep",
        title: "Machine is asleep",
        description: "Files appear once it wakes.",
        detail: "/workspace/skills",
        action: React.createElement("button", { type: "button" }, "Wake machine"),
      })
    )
    expect(html).toContain('data-slot="empty-state"')
    expect(html).toContain('data-name="machine-asleep"')
    expect(html).toContain("Machine is asleep")
    expect(html).toContain("Files appear once it wakes.")
    expect(html).toContain("font-mono")
    expect(html).toContain("/workspace/skills")
    expect(html).toContain("Wake machine")
  })

  test("every pixel illustration is a 22×14 grid of known cells", () => {
    for (const name of EMPTY_STATE_ILLUSTRATIONS) {
      const rows = pixelIllustrationRows(name)
      expect(rows.length).toBe(14)
      for (const row of rows) {
        expect(row.length).toBe(22)
        expect(/^[.#ozZ]+$/.test(row)).toBe(true)
      }
      const html = renderToStaticMarkup(
        React.createElement(EmptyState, { illustration: name, title: name })
      )
      expect(html).toContain(`data-name="${name}"`)
      expect(html).toContain("<rect")
    }
  })

  test("pixelIllustrationRuns merges horizontal runs per tone", () => {
    expect(pixelIllustrationRuns([".##o.zZ"])).toEqual([
      { x: 1, y: 0, width: 2, tone: "ink" },
      { x: 3, y: 0, width: 1, tone: "accent" },
      { x: 5, y: 0, width: 1, tone: "z1" },
      { x: 6, y: 0, width: 1, tone: "z2" },
    ])
  })
})
