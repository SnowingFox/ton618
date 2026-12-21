"use client"

import * as React from "react"

import { cn } from "../../lib/utils"

/**
 * A native scrolling viewport with pixel-based top and bottom edge fades (TON-309, TON-338).
 * The left sidebar and the right workspace panel both use it so content fades under their
 * chrome instead of hard-cutting. Each fade is a gradient overlay in the surface colour whose
 * opacity follows the scroll distance from its edge: 0 at rest at that edge (the first and
 * last rows are never dimmed), full once the content has scrolled one ramp past it. Values
 * are written as CSS variables on scroll, so scrolling never re-renders React.
 */

export const EDGE_FADE_RAMP_PX = 24

export interface EdgeFadeState {
  topOpacity: number
  bottomOpacity: number
  overflowing: boolean
}

export interface EdgeFadeMetrics {
  scrollTop: number
  scrollHeight: number
  clientHeight: number
}

export type EdgeFadeStyleTarget = { style: { setProperty(name: string, value: string): void } }

const clampUnit = (value: number): number => Math.min(1, Math.max(0, value))

/** Calculates edge opacity from pixel distances instead of total scroll percentage. */
export function calculateEdgeFade(
  metrics: EdgeFadeMetrics,
  rampPx = EDGE_FADE_RAMP_PX
): EdgeFadeState {
  const ramp = Math.max(1, rampPx)
  const maxScrollTop = Math.max(0, metrics.scrollHeight - metrics.clientHeight)
  if (maxScrollTop === 0) {
    return { topOpacity: 0, bottomOpacity: 0, overflowing: false }
  }

  const scrollTop = Math.max(0, Math.min(maxScrollTop, metrics.scrollTop))
  const remainingBottom = maxScrollTop - scrollTop
  return {
    topOpacity: clampUnit(scrollTop / ramp),
    bottomOpacity: clampUnit(remainingBottom / ramp),
    overflowing: true,
  }
}

/** CSS variable names for one edge-fade slot (`sidebar-scroll`, `panel-scroll`). */
export function edgeFadeVars(slot: string): { top: string; bottom: string } {
  return { top: `--${slot}-top-opacity`, bottom: `--${slot}-bottom-opacity` }
}

/** Applies the calculated values to `target` as CSS variables. */
export function applyEdgeFade(
  viewport: EdgeFadeMetrics,
  target: EdgeFadeStyleTarget,
  slot: string,
  rampPx = EDGE_FADE_RAMP_PX
): EdgeFadeState {
  const state = calculateEdgeFade(viewport, rampPx)
  const vars = edgeFadeVars(slot)
  target.style.setProperty(vars.top, String(state.topOpacity))
  target.style.setProperty(vars.bottom, String(state.bottomOpacity))
  return state
}

export interface EdgeFadeScrollAreaProps
  extends Omit<React.ComponentPropsWithoutRef<"div">, "children"> {
  children: React.ReactNode
  /** Prefix for the `data-slot` names and CSS variables (`<slot>-area`, `<slot>-viewport`). */
  slot: string
  /** Gradient start colour matching the surface behind the area, e.g. `from-chrome`. */
  fadeClassName: string
  /** Hide the scrollbar (sidebar) or keep the thin app scrollbar (panel). */
  hideScrollbar?: boolean
  /** Classes for the native scrolling viewport. */
  viewportClassName?: string
  /** Classes for the content wrapper whose size is observed. */
  contentClassName?: string
  /** Length in pixels used by each edge fade ramp. */
  fadeRampPx?: number
}

const FADE =
  "pointer-events-none absolute right-0 left-0 z-10 h-6 to-transparent transition-opacity duration-150 ease-out motion-reduce:transition-none"

/** Keep native wheel, touch and keyboard scrolling; only the edges are decorated. */
export function EdgeFadeScrollArea({
  children,
  slot,
  fadeClassName,
  hideScrollbar = true,
  className,
  viewportClassName,
  contentClassName,
  fadeRampPx = EDGE_FADE_RAMP_PX,
  ...props
}: EdgeFadeScrollAreaProps): React.JSX.Element {
  const rootRef = React.useRef<HTMLDivElement>(null)
  const viewportRef = React.useRef<HTMLDivElement>(null)

  React.useLayoutEffect(() => {
    const root = rootRef.current
    const viewport = viewportRef.current
    if (!root || !viewport) return

    const update = () => {
      applyEdgeFade(viewport, root, slot, fadeRampPx)
    }

    update()
    viewport.addEventListener("scroll", update, { passive: true })

    // Content growth (streaming Overview, "Show more", collapsing groups) changes the fades
    // without a scroll event.
    let resizeObserver: ResizeObserver | undefined
    if (typeof ResizeObserver !== "undefined") {
      resizeObserver = new ResizeObserver(update)
      resizeObserver.observe(root)
      resizeObserver.observe(viewport)
      const content = viewport.firstElementChild
      if (content instanceof HTMLElement) resizeObserver.observe(content)
    }

    let mutationObserver: MutationObserver | undefined
    if (typeof MutationObserver !== "undefined") {
      mutationObserver = new MutationObserver(update)
      mutationObserver.observe(viewport, { childList: true, subtree: true })
    }

    return () => {
      viewport.removeEventListener("scroll", update)
      resizeObserver?.disconnect()
      mutationObserver?.disconnect()
    }
  }, [fadeRampPx, slot])

  const vars = edgeFadeVars(slot)
  return (
    <div
      {...props}
      ref={rootRef}
      data-slot={`${slot}-area`}
      className={cn("relative min-h-0 flex-1", className)}
    >
      <div
        ref={viewportRef}
        data-slot={`${slot}-viewport`}
        tabIndex={0}
        className={cn(
          "h-full min-h-0 overscroll-contain overflow-x-hidden overflow-y-auto",
          hideScrollbar && "no-scrollbar",
          viewportClassName
        )}
      >
        <div className={cn("flex min-h-full flex-col", contentClassName)}>{children}</div>
      </div>
      <div
        aria-hidden="true"
        data-slot={`${slot}-fade-top`}
        className={cn(FADE, "top-0 bg-gradient-to-b", fadeClassName)}
        style={{ opacity: `var(${vars.top}, 0)` }}
      />
      <div
        aria-hidden="true"
        data-slot={`${slot}-fade-bottom`}
        className={cn(FADE, "bottom-0 bg-gradient-to-t", fadeClassName)}
        style={{ opacity: `var(${vars.bottom}, 0)` }}
      />
    </div>
  )
}
