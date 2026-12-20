import { describe, expect, test } from "bun:test"
import * as React from "react"

import { DialogContent, DialogFooter, DialogHeader } from "./dialog"

type AnyElement = React.ReactElement<{ className?: string; children?: React.ReactNode; "data-slot"?: string }>

function findBySlot(node: React.ReactNode, slot: string): AnyElement | undefined {
  if (!React.isValidElement(node)) return undefined
  const el = node as AnyElement
  if (el.props["data-slot"] === slot) return el
  const children = React.Children.toArray(el.props.children)
  for (const child of children) {
    const found = findBySlot(child, slot)
    if (found) return found
  }
  return undefined
}

describe("Dialog scroll & overflow contract (TON-247)", () => {
  test("DialogContent prevents horizontal overflow and constrains its grid column", () => {
    const tree = DialogContent({ children: React.createElement("div", null, "Body") })
    const popup = findBySlot(tree, "dialog-content")
    expect(popup).toBeDefined()
    const classes = (popup!.props.className ?? "").split(/\s+/)

    expect(classes).toContain("overflow-x-hidden")
    expect(classes).toContain("overflow-y-auto")
    expect(classes).toContain("overscroll-contain")
    expect(classes).toContain("grid-cols-[minmax(0,1fr)]")
    expect(classes).not.toContain("overflow-auto")
  })

  test("DialogContent preserves caller overflow and layout overrides via tailwind-merge", () => {
    const pinnedTree = DialogContent({
      className: "flex flex-col gap-0 overflow-hidden p-0 sm:max-w-[480px]",
      children: React.createElement("div", null, "Body"),
    })
    const pinnedPopup = findBySlot(pinnedTree, "dialog-content")
    const pinnedClasses = (pinnedPopup!.props.className ?? "").split(/\s+/)
    expect(pinnedClasses).toContain("overflow-hidden")
    expect(pinnedClasses).toContain("flex")
    expect(pinnedClasses).toContain("flex-col")
    expect(pinnedClasses).not.toContain("overflow-x-hidden")
    expect(pinnedClasses).not.toContain("overflow-y-auto")

    const imageTree = DialogContent({
      className: "overflow-auto p-0",
      children: React.createElement("img", { alt: "preview" }),
    })
    const imagePopup = findBySlot(imageTree, "dialog-content")
    const imageClasses = (imagePopup!.props.className ?? "").split(/\s+/)
    expect(imageClasses).toContain("overflow-auto")
    expect(imageClasses).not.toContain("overflow-x-hidden")
    expect(imageClasses).not.toContain("overflow-y-auto")
  })

  test("DialogHeader includes min-w-0 and DialogFooter allows zeroing negative margins", () => {
    const header = DialogHeader({ children: "Title" }) as AnyElement
    expect((header.props.className ?? "").split(/\s+/)).toContain("min-w-0")

    const footer = DialogFooter({ className: "m-0 shrink-0", children: "Actions" }) as AnyElement
    const footerClasses = (footer.props.className ?? "").split(/\s+/)
    expect(footerClasses).toContain("m-0")
    expect(footerClasses).toContain("shrink-0")
    expect(footerClasses).not.toContain("-mx-4")
    expect(footerClasses).not.toContain("-mb-4")
  })
})
