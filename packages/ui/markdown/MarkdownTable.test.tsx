import { describe, expect, test } from "bun:test"
import * as React from "react"
import { renderToStaticMarkup } from "react-dom/server"
import { isProseCell } from "./MarkdownTable"
import { StreamingMarkdown } from "./StreamingMarkdown"

function report(columns: number): string {
  const labels = ["ID", "标题", "模型", "详细说明", "Owner", "Branch", "Status", "CI", "Added", "Removed"]
  const values = [
    "TON-313", "保留草稿", "Model 4.6 · high", "切换项目时保留草稿并显示 `PROJECT_SETUP_TIMEOUT_SECONDS`。",
    "Rowan", "`release`", "ready", "passed", "+425", "−8",
  ]
  const row = (cells: string[], end: string) => "| " + [...cells.slice(0, columns - 1), end].join(" | ") + " |"
  return [
    "当前状态", "", row(labels, "Updated"), row(labels.map(() => "---"), "---:"), row(values, "12-21 20:43"),
  ].join("\n")
}

describe("chat Markdown tables", () => {
  test("dates, IDs, model names and short CJK labels keep their intrinsic width", () => {
    for (const label of ["2026-12-20 09:34", "TH-1234", "Model 4.6 · high", "更新（本地时间）", ""]) {
      expect(isProseCell(label)).toBe(false)
    }
    expect(isProseCell("这是一个需要自动换行的说明文本。")).toBe(true)
    expect(isProseCell("PROJECT_SETUP_TIMEOUT_SECONDS")).toBe(true)
  })
  for (const mode of ["minimal", "full"] as const) {
    for (const isStreaming of [true, false]) {
      test(`${mode} ${isStreaming ? "streaming" : "final"} keeps all columns and wraps code inside a single scroller`, () => {
        for (const columns of [7, 11]) {
          const html = renderToStaticMarkup(
            <StreamingMarkdown content={report(columns)} isStreaming={isStreaming} mode={mode} />
          )
          expect(html.match(/data-slot="table-scroll"/g)).toHaveLength(1)
          expect(html.match(/<th[ >]/g)).toHaveLength(columns)
          expect(html.match(/<td[ >]/g)).toHaveLength(columns)
          expect(html).toContain("text-align:right")
          expect(html).toContain("12-21 20:43")
          expect(html).toContain("PROJECT_SETUP_TIMEOUT_SECONDS")
          expect(html).toContain("min-w-36")
          expect(html).toContain("align-top")
          expect(html).toContain("wrap-anywhere")
          expect(html).toContain("overflow-x-auto")
          expect(html.indexOf("当前状态")).toBeLessThan(html.indexOf("table-scroll"))
        }
      })
    }
  }
  test("short tables have no forced full width, focus stop or scroll hint before overflow", () => {
    const html = renderToStaticMarkup(
      <StreamingMarkdown content={"| ID | Count |\n|---|---|\n| A | 2 |"} isStreaming={false} />
    )
    expect(html).toContain("w-fit max-w-full")
    expect(html).not.toContain("min-w-36")
    expect(html).not.toContain("Scroll table")
    expect(html).not.toContain("tabindex")
  })
})
