import { describe, expect, test } from "bun:test"
import * as React from "react"
import { renderToStaticMarkup } from "react-dom/server"
import { Button } from "./button"

describe("Button hierarchy and solid primary texture (TON-227)", () => {
  test("primary carries Capy-like solid texture tokens: border, top inset highlight, plate shadow, hover, active press", () => {
    const html = renderToStaticMarkup(
      <Button variant="primary" size="sm">
        Approve
      </Button>
    )
    expect(html).toContain('data-slot="button"')
    expect(html).toContain('data-variant="primary"')
    expect(html).toContain("bg-primary")
    expect(html).toContain("text-primary-foreground")
    expect(html).toContain("border-primary-border")
    expect(html).toContain("inset_0_1px_0_var(--primary-highlight),var(--sh-plate)")
    expect(html).toContain("hover:bg-primary-hover")
    expect(html).toContain("active:shadow-none")
    expect(html).toContain("active:not-aria-[haspopup]:brightness-97")
    expect(html).toContain("motion-reduce:transition-none")
  })

  test("secondary (plate / outline) and tertiary (ghost) expose clear hierarchy", () => {
    const plate = renderToStaticMarkup(<Button variant="plate" size="sm">Save</Button>)
    expect(plate).toContain('data-variant="plate"')
    expect(plate).toContain("bg-button")
    expect(plate).toContain("var(--sh-plate)")
    expect(plate).toContain("active:shadow-none")

    const outline = renderToStaticMarkup(<Button variant="outline" size="sm">View plan</Button>)
    expect(outline).toContain('data-variant="outline"')
    expect(outline).toContain("border-border-2")
    expect(outline).toContain("bg-button")
    expect(outline).not.toContain("bg-transparent")

    const ghost = renderToStaticMarkup(<Button variant="ghost" size="sm">Dismiss</Button>)
    expect(ghost).toContain('data-variant="ghost"')
    expect(ghost).toContain("text-(--intent-muted)")
  })

  test("shape pill and danger intent survive twMerge and compose cleanly with all sizes", () => {
    const pillSm = renderToStaticMarkup(
      <Button variant="primary" size="sm" shape="pill">
        Allow
      </Button>
    )
    expect(pillSm).toContain("rounded-full")
    expect(pillSm).toContain("px-3.5")
    expect(pillSm).toContain("md:px-3.5")
    expect(pillSm).not.toContain("md:px-2")

    const pillLg = renderToStaticMarkup(
      <Button variant="primary" size="lg" shape="pill">
        Approve
      </Button>
    )
    expect(pillLg).toContain("rounded-full")
    expect(pillLg).not.toContain("rounded-[6px]")
    expect(pillLg).toContain("px-[var(--button-padding-lg)]")
    expect(pillLg).not.toContain("px-3.5")

    const pillIcon = renderToStaticMarkup(
      <Button variant="primary" size="icon-sm" shape="pill" aria-label="Approve">
        ✓
      </Button>
    )
    expect(pillIcon).toContain("rounded-full")
    expect(pillIcon).toContain("size-[var(--button-height-sm)]")
    expect(pillIcon).not.toContain("px-3.5")

    const danger = renderToStaticMarkup(
      <Button variant="ghost" intent="danger" size="sm">
        Deny
      </Button>
    )
    expect(danger).toContain('data-intent="danger"')
    expect(danger).toContain('data-variant="ghost"')
  })
})
