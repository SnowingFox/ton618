import { describe, expect, test } from "bun:test"
import * as React from "react"
import { renderToStaticMarkup } from "react-dom/server"
import { EditToolView, splitDisplayPath } from "./edit-tool-view"

const DIFF = "@@ -1,2 +1,2 @@\n context\n-old line\n+new line\n"

describe("splitDisplayPath", () => {
  test("keeps the file name and up to two parent directories", () => {
    expect(splitDisplayPath("/repo/server/internal/turn/bot_preamble_test.go", "/repo")).toEqual({
      fileName: "bot_preamble_test.go",
      dirHint: "…/internal/turn",
      relPath: "server/internal/turn/bot_preamble_test.go",
    })
    expect(splitDisplayPath("docs/README.md")).toEqual({
      fileName: "README.md",
      dirHint: "docs",
      relPath: "docs/README.md",
    })
    expect(splitDisplayPath("/repo/README.md", "/repo/")).toEqual({
      fileName: "README.md",
      relPath: "README.md",
    })
  })
})

describe("EditToolView", () => {
  test("collapsed row reads `Edited <logo> name +a −d` without the directory", () => {
    const html = renderToStaticMarkup(
      <EditToolView filePath="/repo/server/internal/turn/bot_preamble_test.go" cwd="/repo" diff={DIFF} />
    )
    expect(html).toContain("Edited")
    expect(html).toContain('data-slot="edit-file-logo"')
    expect(html).toContain('data-file-type="go"')
    expect(html).toContain("bot_preamble_test.go")
    expect(html).not.toContain("…/internal/turn")
    expect(html.indexOf("Edited")).toBeLessThan(html.indexOf('data-file-type="go"'))
    expect(html.indexOf('data-file-type="go"')).toBeLessThan(html.indexOf("bot_preamble_test.go<"))
  })

  test("card header shows logo, file name, muted directory and stats", () => {
    const html = renderToStaticMarkup(
      <EditToolView
        filePath="/repo/server/internal/turn/bot_preamble_test.go"
        cwd="/repo"
        diff={DIFF}
        defaultExpanded
        onFileClick={() => undefined}
      />
    )
    const header = html.slice(html.indexOf('data-slot="edit-card-header"'))
    expect(header).toContain('data-file-type="go"')
    expect(header).toMatch(/>bot_preamble_test\.go<\/span><span data-slot="edit-card-dir"[^>]*>…\/internal\/turn</)
    expect(header).toContain("+1")
    expect(header).toContain("−1")
    expect(header).toContain(">Diff<")
  })
})
