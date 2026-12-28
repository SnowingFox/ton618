import { describe, expect, test } from "bun:test"
import * as React from "react"
import { renderToStaticMarkup } from "react-dom/server"
import { Notice, NoticeAction } from "./notice"

describe("Notice and NoticeAction (TON-603)", () => {
  test("line notice renders flat bg-section well, status icon, and outline xs action", () => {
    const html = renderToStaticMarkup(
      <Notice tone="error" action={<NoticeAction>Retry</NoticeAction>}>
        demo-mac went offline
      </Notice>,
    )
    expect(html).toContain('data-slot="notice"')
    expect(html).toContain('data-form="line"')
    expect(html).toContain('data-tone="error"')
    expect(html).toContain("bg-section")
    expect(html).toContain('data-slot="notice-glyph"')
    expect(html).toContain('data-slot="notice-action"')
    expect(html).toContain("bg-card")
    expect(html).toContain("border-border-2")
    expect(html).not.toContain("bg-destructive-soft")
  })

  test("neutral tone uses muted info glyph without destructive color", () => {
    const html = renderToStaticMarkup(
      <Notice tone="neutral" action={<NoticeAction>Save</NoticeAction>}>
        Work in this sandbox isn&apos;t pushed.
      </Notice>,
    )
    expect(html).toContain('data-tone="neutral"')
    expect(html).toContain("text-muted-foreground-2")
    expect(html).not.toContain("text-destructive")
  })

  test("details render inside the same notice container when defaultOpen is set", () => {
    const html = renderToStaticMarkup(
      <Notice
        defaultOpen
        action={<NoticeAction>Open project</NoticeAction>}
        details={[
          { label: "Code", value: "git_remote_missing" },
          { label: "Request ID", value: "req_123" },
        ]}
      >
        No Git remote configured.
      </Notice>,
    )
    expect(html).toContain('data-slot="notice-details-toggle"')
    expect(html).toContain('aria-expanded="true"')
    expect(html).toContain('data-slot="notice-details"')
    expect(html).toContain("git_remote_missing")
    expect(html).toContain('data-slot="notice-copy"')
  })

  test("block notice keeps centered layout and sm outline action", () => {
    const html = renderToStaticMarkup(
      <Notice form="block" action={<NoticeAction>Try again</NoticeAction>}>
        This panel could not load.
      </Notice>,
    )
    expect(html).toContain('data-form="block"')
    expect(html).toContain("text-center")
    expect(html).toContain("Try again")
  })

  test("NoticeAction outside Notice renders a quiet inline pressable action", () => {
    const html = renderToStaticMarkup(<NoticeAction>Try again</NoticeAction>)
    expect(html).toContain('data-slot="notice-action"')
    expect(html).not.toContain("bg-card")
  })
})
