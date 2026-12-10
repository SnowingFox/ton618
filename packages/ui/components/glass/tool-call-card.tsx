"use client"

import * as React from "react"
import { ChevronDown, ChevronUp } from "lucide-react"

import { cn } from "../../lib/utils"

export interface ToolCallCardProps {
  /** Header row rendered inside the top band of the card. */
  header: React.ReactNode
  /** Card body content (terminal output, diff lines, JSON result, etc.). */
  children?: React.ReactNode
  /** Whether the tool is currently streaming output. */
  isStreaming?: boolean
  /** Controlled expanded state. */
  expanded?: boolean
  /** Initial expanded state for uncontrolled mode. */
  defaultExpanded?: boolean
  onExpandedChange?: (expanded: boolean) => void
  /** Collapsed body max-height in px. Default: 80. */
  collapsedMaxHeight?: number
  /** Disable negative horizontal outdent alignment. */
  disableOutdent?: boolean
  className?: string
  headerClassName?: string
  bodyClassName?: string
}

/**
 * Collapsible tool call card:
 * - Negative horizontal outdent (`mx-[var(--ui-tool-call-card-outdent)]`) so inner
 *   content lines up flush with conversation prose.
 * - `rounded-xl border border-border-2 bg-card`
 * - `80px` collapsed body + `16px` streaming bottom fade + hover-reveal expand pill.
 */
export function ToolCallCard({
  header,
  children,
  isStreaming = false,
  expanded: controlledExpanded,
  defaultExpanded = false,
  onExpandedChange,
  collapsedMaxHeight = 80,
  disableOutdent = false,
  className,
  headerClassName,
  bodyClassName,
}: ToolCallCardProps): React.JSX.Element {
  const [uncontrolledExpanded, setUncontrolledExpanded] = React.useState(defaultExpanded)
  const isControlled = controlledExpanded !== undefined
  const expanded = isControlled ? controlledExpanded : uncontrolledExpanded

  const bodyRef = React.useRef<HTMLDivElement>(null)
  const [isOverflowing, setIsOverflowing] = React.useState(false)

  const toggleExpanded = React.useCallback(() => {
    const next = !expanded
    if (!isControlled) setUncontrolledExpanded(next)
    onExpandedChange?.(next)
  }, [expanded, isControlled, onExpandedChange])

  React.useEffect(() => {
    const el = bodyRef.current
    if (!el) return

    const check = () => {
      setIsOverflowing(el.scrollHeight > collapsedMaxHeight + 4)
    }

    check()
    const observer = new ResizeObserver(check)
    observer.observe(el)
    return () => observer.disconnect()
  }, [children, collapsedMaxHeight, expanded])

  const hasBody = children !== undefined && children !== null

  return (
    <div
      data-slot="tool-call-card"
      data-expanded={expanded || undefined}
      data-streaming={isStreaming || undefined}
      className={cn(
        "group/tool-card relative overflow-hidden rounded-xl border border-border-1 bg-card/85 text-card-foreground transition-colors",
        !disableOutdent && "mx-[var(--ui-tool-call-card-outdent)]",
        className
      )}
    >
      <div
        data-slot="tool-call-card-header"
        className={cn(
          "flex min-h-8 items-center justify-between gap-2 px-3 py-1.5 text-[13px]",
          hasBody && "border-b border-border-1",
          headerClassName
        )}
      >
        {header}
      </div>

      {hasBody && (
        <div className="relative">
          <div
            ref={bodyRef}
            data-slot="tool-call-card-body"
            style={expanded ? undefined : { maxHeight: `${collapsedMaxHeight}px` }}
            className={cn(
              "overflow-hidden transition-[max-height] duration-150 ease-out",
              !expanded && (isOverflowing || isStreaming) && "glass-tool-body-fade",
              bodyClassName
            )}
          >
            {children}
          </div>

          {(isOverflowing || expanded) && (
            <button
              type="button"
              onClick={toggleExpanded}
              aria-expanded={expanded}
              className={cn(
                "absolute right-2 bottom-1.5 inline-flex h-5 cursor-pointer items-center gap-1 rounded-md border border-border-1 bg-popover/95 px-1.5 text-micro font-medium text-muted-foreground-1 shadow-plate backdrop-blur-xs outline-none transition-[opacity,color,background-color] hover:bg-card-hover hover:text-foreground focus-visible:opacity-100 focus-visible:ring-1 focus-visible:ring-ring/40",
                "opacity-0 group-hover/tool-card:opacity-100"
              )}
            >
              {expanded ? (
                <>
                  <ChevronUp className="size-3" />
                  <span>Collapse</span>
                </>
              ) : (
                <>
                  <ChevronDown className="size-3" />
                  <span>Expand</span>
                </>
              )}
            </button>
          )}
        </div>
      )}
    </div>
  )
}
