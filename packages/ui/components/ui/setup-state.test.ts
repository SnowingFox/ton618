import { describe, expect, test } from "bun:test"
import * as React from "react"
import { renderToStaticMarkup } from "react-dom/server"

import { SETUP_STATE_LABELS, SetupRow, SetupState, isSetupStateBusy } from "./setup-state"

describe("SetupState", () => {
  test("dot + default label; detail and one action after a middle dot", () => {
    const html = renderToStaticMarkup(
      React.createElement(SetupState, {
        state: "found",
        label: "Found on MacBook",
        detail: "signed in as ana@acme.dev",
        action: React.createElement("button", { type: "button" }, "Connect"),
      })
    )
    expect(html).toContain('data-state="found"')
    expect(html).toContain('data-slot="setup-state-dot"')
    expect(html).toContain("Found on MacBook")
    expect(html).toContain("signed in as ana@acme.dev")
    expect(html).toContain("·")
    expect(html).toContain("Connect")
  })

  test("busy states use the pixel loader and shimmer, never a ring spinner", () => {
    expect(isSetupStateBusy("detecting")).toBe(true)
    expect(isSetupStateBusy("working")).toBe(true)
    expect(isSetupStateBusy("connected")).toBe(false)
    const html = renderToStaticMarkup(React.createElement(SetupState, { state: "detecting" }))
    expect(html).toContain('data-slot="dot-grid-loader"')
    expect(html).toContain("galaxia-shimmer")
    expect(html).toContain(SETUP_STATE_LABELS.detecting)
  })

  test("errors keep neutral text: no red label, only a muted dot", () => {
    const html = renderToStaticMarkup(
      React.createElement(SetupState, { state: "error", label: "Couldn't clone acme/web" })
    )
    expect(html).not.toContain("text-destructive")
    expect(html).toContain("bg-destructive/60")
  })

  test("missing has no dot", () => {
    const html = renderToStaticMarkup(React.createElement(SetupState, { state: "missing" }))
    expect(html).not.toContain('data-slot="setup-state-dot"')
    expect(html).toContain("Not found")
  })

  test("SetupRow: icon, title, state line, one trailing action", () => {
    const html = renderToStaticMarkup(
      React.createElement(SetupRow, {
        icon: React.createElement("svg"),
        title: "Claude Code",
        state: "found",
        stateLabel: "Found on this computer",
        action: React.createElement("button", { type: "button" }, "Connect"),
      })
    )
    expect(html).toContain('data-slot="setup-row"')
    expect(html).toContain("Claude Code")
    expect(html).toContain("Found on this computer")
    expect(html).toContain("opacity-60")
  })
})
