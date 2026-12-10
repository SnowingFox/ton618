"use client"

import * as React from "react"
import { cn } from "../lib/utils"
import { tokenizeCodeLines, type HighlightedToken } from "./CodeBlock"

export type LineChangeKind = "add" | "modify"

export interface LineHighlightRange {
  start: number
  end: number
}

export interface CodeViewerProps {
  code: string
  language?: string
  wrap?: boolean
  /** 1-indexed line number -> git gutter change marker. */
  lineChanges?: ReadonlyMap<number, LineChangeKind>
  /** 1-indexed inclusive line range highlighted by user selection. */
  highlightRange?: LineHighlightRange | null
  /** Optional case-insensitive substring to highlight across lines. */
  searchQuery?: string
  /** 1-indexed line number to scroll into view (e.g. active search match). */
  scrollToLine?: number | null
  onLineClick?: (lineNumber: number, shiftKey: boolean) => void
  className?: string
}

function renderWithSearchHighlight(
  text: string,
  queryLower: string,
  style?: React.CSSProperties,
  keyPrefix = ""
): React.ReactNode {
  if (!queryLower || !text) {
    return (
      <span style={style} key={keyPrefix}>
        {text}
      </span>
    )
  }
  const lower = text.toLowerCase()
  if (!lower.includes(queryLower)) {
    return (
      <span style={style} key={keyPrefix}>
        {text}
      </span>
    )
  }

  const parts: React.ReactNode[] = []
  let cursor = 0
  let matchIdx = 0
  while (cursor < text.length) {
    const found = lower.indexOf(queryLower, cursor)
    if (found === -1) {
      parts.push(
        <span key={`${keyPrefix}-t-${cursor}`} style={style}>
          {text.slice(cursor)}
        </span>
      )
      break
    }
    if (found > cursor) {
      parts.push(
        <span key={`${keyPrefix}-t-${cursor}`} style={style}>
          {text.slice(cursor, found)}
        </span>
      )
    }
    const end = found + queryLower.length
    parts.push(
      <span key={`${keyPrefix}-m-${matchIdx++}`} style={style}>
        <mark className="rounded-[2px] bg-warning/30 px-0 text-inherit ring-1 ring-warning-fg/25">
          {text.slice(found, end)}
        </mark>
      </span>
    )
    cursor = end
  }
  return parts
}

/**
 * Full-canvas dual-theme syntax-highlighted code viewer with aligned line
 * numbers, git gutter markers, clickable line/range highlighting, and in-file
 * search match highlighting.
 */
export function CodeViewer({
  code,
  language,
  wrap = false,
  lineChanges,
  highlightRange,
  searchQuery,
  scrollToLine,
  onLineClick,
  className,
}: CodeViewerProps): React.JSX.Element {
  const plainLines = React.useMemo(
    () => (code.length === 0 ? [""] : code.split("\n")),
    [code]
  )
  const [tokenLines, setTokenLines] = React.useState<HighlightedToken[][] | null>(
    null
  )
  const lineRefs = React.useRef<Map<number, HTMLDivElement>>(new Map())

  React.useEffect(() => {
    let cancelled = false
    setTokenLines(null)
    if (!language || code.length > 200_000) return
    void tokenizeCodeLines(code, language).then((result) => {
      if (!cancelled) setTokenLines(result)
    })
    return () => {
      cancelled = true
    }
  }, [code, language])

  React.useEffect(() => {
    if (!scrollToLine) return
    lineRefs.current
      .get(scrollToLine)
      ?.scrollIntoView({ behavior: "smooth", block: "center" })
  }, [scrollToLine])

  const queryLower = (searchQuery ?? "").trim().toLowerCase()
  const gutterCh = Math.max(3, String(plainLines.length).length + 1)

  return (
    <div
      data-slot="code-viewer"
      className={cn(
        "min-h-full w-full py-2.5 font-mono text-[12.5px] leading-[21px] text-foreground",
        className
      )}
    >
      <div className={cn("min-w-full", !wrap && "w-max")}>
        {plainLines.map((rawLine, idx) => {
          const lineNumber = idx + 1
          const tokens = tokenLines?.[idx]
          const change = lineChanges?.get(lineNumber)
          const isHighlighted = Boolean(
            highlightRange &&
              lineNumber >= highlightRange.start &&
              lineNumber <= highlightRange.end
          )

          return (
            <div
              key={lineNumber}
              ref={(el) => {
                if (el) lineRefs.current.set(lineNumber, el)
                else lineRefs.current.delete(lineNumber)
              }}
              data-line-number={lineNumber}
              data-highlighted={isHighlighted ? "true" : undefined}
              className={cn(
                "group/code-line relative flex items-start transition-colors",
                isHighlighted
                  ? "bg-primary/[0.08]"
                  : "hover:bg-foreground/[0.025]"
              )}
            >
              {/* Left gutter accent bar for selection or git changes */}
              <span
                aria-hidden="true"
                className={cn(
                  "absolute top-0 bottom-0 left-0 w-[2.5px]",
                  isHighlighted
                    ? "bg-primary-ink/70"
                    : change === "add"
                      ? "bg-diff-add/55"
                      : change === "modify"
                        ? "bg-warning-fg/55"
                        : "bg-transparent"
                )}
              />

              {/* Clickable line number gutter */}
              <button
                type="button"
                tabIndex={-1}
                onClick={(e) => onLineClick?.(lineNumber, e.shiftKey)}
                style={{ minWidth: `${gutterCh + 2}ch` }}
                title={
                  onLineClick
                    ? "Click to highlight line (Shift+click for range)"
                    : undefined
                }
                className={cn(
                  "shrink-0 pr-4 pl-3 text-right text-[11.5px] leading-[21px] tabular-nums select-none",
                  onLineClick && "cursor-pointer",
                  isHighlighted
                    ? "font-medium text-foreground"
                    : "text-muted-foreground-3/75 group-hover/code-line:text-muted-foreground-2"
                )}
              >
                {lineNumber}
              </button>

              {/* Syntax-highlighted line content */}
              <div
                className={cn(
                  "shiki min-w-0 flex-1 pr-6",
                  wrap ? "whitespace-pre-wrap break-words" : "whitespace-pre"
                )}
              >
                {tokens && tokens.length > 0 ? (
                  tokens.map((tok, tIdx) => {
                    const style: React.CSSProperties = {}
                    if (tok.lightColor) {
                      ;(style as Record<string, string>)["--shiki-light"] =
                        tok.lightColor
                    }
                    if (tok.darkColor) {
                      ;(style as Record<string, string>)["--shiki-dark"] =
                        tok.darkColor
                    }
                    if (tok.fontStyle) {
                      if (tok.fontStyle & 1) style.fontStyle = "italic"
                      if (tok.fontStyle & 2) style.fontWeight = 600
                      if (tok.fontStyle & 4) style.textDecoration = "underline"
                    }
                    return renderWithSearchHighlight(
                      tok.content,
                      queryLower,
                      style,
                      `${lineNumber}-${tIdx}`
                    )
                  })
                ) : rawLine.length > 0 ? (
                  renderWithSearchHighlight(
                    rawLine,
                    queryLower,
                    undefined,
                    `${lineNumber}-p`
                  )
                ) : (
                  " "
                )}
              </div>
            </div>
          )
        })}
      </div>
    </div>
  )
}
