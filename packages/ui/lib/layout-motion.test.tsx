import { describe, expect, test } from "bun:test"
import * as React from "react"
import { renderToStaticMarkup } from "react-dom/server"
import { AutoHeight, AutoWidth, Collapse, FlipGroup, SlideIndicator } from "./layout-motion"
import { MOTION_MS, prefersReducedMotion } from "./motion"

describe("layout motion", () => {
  test("durations stay in the 150-220ms band", () => {
    expect(MOTION_MS.fast).toBe(150)
    expect(MOTION_MS.base).toBe(180)
    expect(MOTION_MS.slow).toBe(220)
    expect(prefersReducedMotion()).toBe(false)
  })

  test("Collapse marks state and hides closed content from focus", () => {
    const open = renderToStaticMarkup(<Collapse open>child</Collapse>)
    expect(open).toContain('data-open="true"')
    expect(open).not.toContain("aria-hidden")
    const closed = renderToStaticMarkup(<Collapse open={false}>child</Collapse>)
    expect(closed).toContain('data-open="false"')
    expect(closed).toContain('aria-hidden="true"')
    expect(closed).toContain("child")
    const unmounted = renderToStaticMarkup(
      <Collapse open={false} unmountWhenClosed>
        child
      </Collapse>,
    )
    expect(unmounted).not.toContain("child")
  })

  test("FlipGroup renders its children in a relative box", () => {
    const html = renderToStaticMarkup(
      <FlipGroup signature="a|b">
        <div data-flip-key="a">A</div>
        <div data-flip-key="b">B</div>
      </FlipGroup>,
    )
    expect(html).toContain('data-slot="flip-group"')
    expect(html).toContain('data-flip-key="a"')
  })

  test("AutoWidth / AutoHeight wrap content without a fixed size on first render", () => {
    expect(renderToStaticMarkup(<AutoWidth>label</AutoWidth>)).not.toContain("width:")
    expect(renderToStaticMarkup(<AutoHeight>body</AutoHeight>)).not.toContain("height:")
  })

  test("SlideIndicator starts hidden and unarmed until it is placed", () => {
    const ref = React.createRef<HTMLDivElement>()
    const html = renderToStaticMarkup(<SlideIndicator containerRef={ref} activeKey="x" />)
    expect(html).toContain('data-ready="false"')
    expect(html).toContain("opacity:0")
  })
})
