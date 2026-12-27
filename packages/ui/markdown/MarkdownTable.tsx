"use client"

import * as React from "react"
import { ChevronLeft, ChevronRight } from "lucide-react"
import type { Components } from "react-markdown"
import { Button } from "../components/ui/button"
import { cn } from "../lib/utils"

/** Short values size to their contents. Longer prose can yield space to adjacent
 * columns without shrinking to a single word or CJK character per line. */
export function isProseCell(text: string): boolean {
  let units = 0
  for (const char of text.trim()) {
    units += /[\p{Script=Han}\p{Script=Hiragana}\p{Script=Katakana}\p{Script=Hangul}]/u.test(char) ? 2 : 1
    if (units > 22) return true
  }
  return false
}

function cellText(node: { value?: unknown; children?: readonly object[] }): string {
  if (typeof node.value === "string") return node.value
  return node.children?.map(cellText).join("") ?? ""
}

const Cell: NonNullable<Components["td"]> = ({ node, children, style }) => {
  const prose = node && isProseCell(cellText(node))
  return (
    <td style={style} className="p-1.5 align-top text-foreground/90">
      <div className={prose ? "max-w-[26rem] min-w-36" : "inline-block w-max max-w-44 align-top"}>{children}</div>
    </td>
  )
}

const Heading: NonNullable<Components["th"]> = ({ children, style }) => (
  <th style={style} className="p-1.5 text-left align-top font-medium text-foreground">
    <div className="inline-block w-max max-w-48 align-top">{children}</div>
  </th>
)

function MarkdownTable({ children }: { children?: React.ReactNode }) {
  const viewport = React.useRef<HTMLDivElement>(null)
  const [edges, setEdges] = React.useState({ left: false, right: false })
  const measure = React.useCallback(() => {
    const el = viewport.current
    if (!el) return
    const left = el.scrollLeft > 1
    const right = el.scrollWidth - el.clientWidth - el.scrollLeft > 1
    setEdges((prev) => prev.left === left && prev.right === right ? prev : { left, right })
  }, [])

  React.useLayoutEffect(() => {
    const el = viewport.current
    if (!el) return
    measure()
    if (typeof ResizeObserver === "undefined") return
    const observer = new ResizeObserver(measure)
    observer.observe(el)
    if (el.firstElementChild) observer.observe(el.firstElementChild)
    return () => observer.disconnect()
  }, [measure])

  const overflow = edges.left || edges.right
  return (
    <div data-slot="markdown-table" className="relative my-2.5 w-fit max-w-full min-w-0 rounded-[var(--radius-card)] border-[0.5px] border-border-1 first:mt-0 last:mb-0">
      <div
        ref={viewport}
        data-slot="table-scroll"
        role={overflow ? "region" : undefined}
        aria-label={overflow ? "Scrollable table" : undefined}
        tabIndex={overflow ? 0 : undefined}
        onScroll={measure}
        className="max-w-full overflow-x-auto overscroll-x-contain rounded-[inherit] outline-none focus-visible:ring-2 focus-visible:ring-ring/50"
      >
        <table className="border-collapse text-[12px] leading-[1.45] wrap-anywhere tabular-nums [&_code]:whitespace-normal">
          {children}
        </table>
      </div>
      {(["left", "right"] as const).map((side) => {
        if (!edges[side]) return null
        const left = side === "left"
        const Icon = left ? ChevronLeft : ChevronRight
        return (
          <div
            key={side}
            className={cn(
              "pointer-events-none absolute inset-y-0 w-7 from-panel to-transparent",
              left ? "left-0 rounded-l-[inherit] bg-gradient-to-r" : "right-0 rounded-r-[inherit] bg-gradient-to-l"
            )}
          >
            <Button
              type="button"
              variant="plate"
              size="icon-xs"
              aria-label={`Scroll table ${side}`}
              className="pointer-events-auto absolute inset-x-0.5 top-0.5 rounded-full"
              onClick={(event) => {
                const el = viewport.current
                if (!el) return
                if (event.detail === 0) el.focus({ preventScroll: true })
                el.scrollBy({ left: (left ? -1 : 1) * el.clientWidth * 0.8 })
              }}
            >
              <Icon aria-hidden className="size-3.5" />
            </Button>
          </div>
        )
      })}
    </div>
  )
}

export const markdownTableComponents: Partial<Components> = {
  table: MarkdownTable,
  thead: ({ children }) => <thead className="border-b-[0.5px] border-border-1 bg-secondary/35">{children}</thead>,
  tbody: ({ children }) => (
    <tbody className="divide-y-[0.5px] divide-border-1 [&_tr]:transition-colors [&_tr:hover]:bg-row-hover">
      {children}
    </tbody>
  ),
  th: Heading,
  td: Cell,
}
