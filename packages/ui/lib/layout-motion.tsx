import * as React from "react"
import { cn } from "./utils"
import { MOTION_MS, prefersReducedMotion } from "./motion"

/*
 * Shared layout motion (TON-161). Small pieces that make size and position changes glide instead
 * of jump, all transform/opacity based (the collapse animates grid rows, AutoWidth/AutoHeight one
 * box's size), all instant under prefers-reduced-motion:
 *
 * - <Collapse open>: auto-height open/close (grid rows 0fr → 1fr).
 * - <FlipGroup signature>: FLIP moves for children marked data-flip-key when their order or set
 *   changes; rows added after mount fade in, removed rows fade out in place.
 * - <AutoWidth>: a pill/chip whose label changes eases to its new width.
 * - <AutoHeight>: a menu/popover body whose content changes eases to its new height.
 * - <SlideIndicator>: one bar/plate that slides to the active tab ([data-indicator-key]).
 *
 * CSS lives in styles/motion.css section 11.
 */

/* -------------------------------------------------------------------------- */
/* Collapse                                                                    */
/* -------------------------------------------------------------------------- */

export interface CollapseProps extends React.HTMLAttributes<HTMLDivElement> {
  open: boolean
  /** Unmount the children once closed (after the close transition). Default false. */
  unmountWhenClosed?: boolean
  children: React.ReactNode
  innerClassName?: string
}

/** Auto-height open/close. Content stays mounted (and hidden from focus) unless unmountWhenClosed. */
export function Collapse({
  open,
  unmountWhenClosed = false,
  children,
  className,
  innerClassName,
  ...rest
}: CollapseProps): React.JSX.Element {
  const [rendered, setRendered] = React.useState(open)
  React.useEffect(() => {
    if (open) {
      setRendered(true)
      return
    }
    if (!unmountWhenClosed) return
    if (prefersReducedMotion()) {
      setRendered(false)
      return
    }
    const timer = window.setTimeout(() => setRendered(false), MOTION_MS.base + 20)
    return () => window.clearTimeout(timer)
  }, [open, unmountWhenClosed])
  const showChildren = open || rendered || !unmountWhenClosed

  return (
    <div
      data-slot="collapse"
      data-open={open ? "true" : "false"}
      aria-hidden={open ? undefined : true}
      inert={open ? undefined : true}
      className={cn("galaxia-collapse", className)}
      {...rest}
    >
      <div className={innerClassName}>{showChildren ? children : null}</div>
    </div>
  )
}

/* -------------------------------------------------------------------------- */
/* FLIP                                                                        */
/* -------------------------------------------------------------------------- */

interface FlipBox {
  x: number
  y: number
  w: number
  h: number
}

interface FlipSnapshot {
  boxes: Map<string, FlipBox>
  /** The old row elements (React drops them on commit; a removed one fades out in place). */
  elements: Map<string, { el: HTMLElement; parent: string | null }>
}

function measureFlipChildren(container: HTMLElement): Map<string, { el: HTMLElement; box: FlipBox }> {
  const out = new Map<string, { el: HTMLElement; box: FlipBox }>()
  const base = container.getBoundingClientRect()
  const sx = container.scrollLeft
  const sy = container.scrollTop
  container.querySelectorAll<HTMLElement>("[data-flip-key]").forEach((el) => {
    const key = el.dataset.flipKey
    if (!key || out.has(key)) return
    const r = el.getBoundingClientRect()
    out.set(key, {
      el,
      box: { x: r.left - base.left + sx, y: r.top - base.top + sy, w: r.width, h: r.height },
    })
  })
  return out
}

/** The nearest ancestor (inside the group) that is itself a FLIP item, so nested moves don't add up. */
function flipParentKey(el: HTMLElement, container: HTMLElement): string | null {
  let node = el.parentElement
  while (node && node !== container) {
    if (node.dataset.flipKey) return node.dataset.flipKey
    node = node.parentElement
  }
  return null
}

export interface FlipGroupProps extends React.HTMLAttributes<HTMLDivElement> {
  /**
   * Changes whenever the order or set of items changes (e.g. the keys joined). Nothing is
   * measured while it stays the same, so live updates inside rows cost nothing.
   */
  signature: string
  /** Skip all motion (e.g. a long list). FLIP also turns itself off above `maxItems`. */
  disabled?: boolean
  maxItems?: number
  /** Fade removed rows out where they were. Default true. */
  exit?: boolean
  children: React.ReactNode
}

/**
 * Children (at any depth) marked `data-flip-key` glide to their new place when `signature`
 * changes; new keys fade in, removed keys fade out. Mount never animates.
 */
export class FlipGroup extends React.Component<FlipGroupProps> {
  private ref = React.createRef<HTMLDivElement>()

  override getSnapshotBeforeUpdate(prev: FlipGroupProps): FlipSnapshot | null {
    const container = this.ref.current
    if (prev.signature === this.props.signature || this.props.disabled || !container || prefersReducedMotion()) {
      return null
    }
    const measured = measureFlipChildren(container)
    if (measured.size > (this.props.maxItems ?? 80)) return null
    const boxes = new Map<string, FlipBox>()
    const elements = new Map<string, { el: HTMLElement; parent: string | null }>()
    for (const [key, { el, box }] of measured) {
      boxes.set(key, box)
      elements.set(key, { el, parent: flipParentKey(el, container) })
    }
    return { boxes, elements }
  }

  override componentDidUpdate(_prev: FlipGroupProps, _state: unknown, snap: FlipSnapshot | null): void {
    if (!snap) return
    const container = this.ref.current
    if (!container) return
    const after = measureFlipChildren(container)

    if (this.props.exit !== false) {
      for (const [key, { el, parent }] of snap.elements) {
        // Only the outermost removed row fades; its removed children go with it.
        if (after.has(key) || (parent && !after.has(parent) && snap.elements.has(parent))) continue
        if (el.isConnected) continue
        const box = snap.boxes.get(key)!
        el.removeAttribute("data-flip-key")
        el.querySelectorAll("[data-flip-key]").forEach((n) => n.removeAttribute("data-flip-key"))
        el.setAttribute("aria-hidden", "true")
        el.setAttribute("inert", "")
        Object.assign(el.style, {
          position: "absolute",
          left: `${box.x}px`,
          top: `${box.y}px`,
          width: `${box.w}px`,
          height: `${box.h}px`,
          margin: "0",
          transform: "",
          pointerEvents: "none",
          transition: `opacity ${MOTION_MS.fast}ms var(--motion-ease)`,
        })
        container.appendChild(el)
        requestAnimationFrame(() => {
          el.style.opacity = "0"
        })
        window.setTimeout(() => el.remove(), MOTION_MS.fast + 40)
      }
    }

    const deltas = new Map<string, { dx: number; dy: number }>()
    for (const [key, { box }] of after) {
      const before = snap.boxes.get(key)
      if (before) deltas.set(key, { dx: before.x - box.x, dy: before.y - box.y })
    }

    for (const [key, { el }] of after) {
      const d = deltas.get(key)
      if (!d) {
        // Entered after mount (a parent that entered carries it in).
        const parent = flipParentKey(el, container)
        if (parent && !deltas.has(parent)) continue
        el.classList.remove("galaxia-flip-enter")
        void el.offsetWidth
        el.classList.add("galaxia-flip-enter")
        el.addEventListener("animationend", () => el.classList.remove("galaxia-flip-enter"), { once: true })
        continue
      }
      const parent = flipParentKey(el, container)
      const pd = parent ? deltas.get(parent) : undefined
      const dx = d.dx - (pd?.dx ?? 0)
      const dy = d.dy - (pd?.dy ?? 0)
      if (Math.abs(dx) < 0.5 && Math.abs(dy) < 0.5) continue
      el.style.transition = "none"
      el.style.transform = `translate(${dx}px, ${dy}px)`
      void el.offsetWidth
      el.style.transition = `transform ${MOTION_MS.base}ms var(--motion-ease)`
      el.style.transform = ""
      const clear = () => {
        el.style.transition = ""
      }
      el.addEventListener("transitionend", clear, { once: true })
      window.setTimeout(clear, MOTION_MS.base + 60)
    }
  }

  override render(): React.ReactNode {
    const { signature: _s, disabled: _d, maxItems: _m, exit: _e, className, children, ...rest } = this.props
    return (
      <div ref={this.ref} data-slot="flip-group" className={cn("relative", className)} {...rest}>
        {children}
      </div>
    )
  }
}

/* -------------------------------------------------------------------------- */
/* AutoWidth / AutoHeight                                                      */
/* -------------------------------------------------------------------------- */

function useMeasuredSize(
  ref: React.RefObject<HTMLElement | null>,
  axis: "width" | "height",
): number | null {
  const [size, setSize] = React.useState<number | null>(null)
  React.useLayoutEffect(() => {
    const el = ref.current
    if (!el) return
    const read = () => {
      const next = axis === "width" ? el.offsetWidth : el.offsetHeight
      setSize((prev) => (prev === next ? prev : next))
    }
    read()
    if (typeof ResizeObserver === "undefined") return
    const ro = new ResizeObserver(read)
    ro.observe(el)
    return () => ro.disconnect()
  }, [ref, axis])
  return size
}

export interface AutoWidthProps extends React.HTMLAttributes<HTMLSpanElement> {
  children: React.ReactNode
  innerClassName?: string
}

/** A pill/chip whose label changes: the box eases to the new width instead of snapping. */
export function AutoWidth({ children, className, innerClassName, style, ...rest }: AutoWidthProps): React.JSX.Element {
  const inner = React.useRef<HTMLSpanElement>(null)
  const width = useMeasuredSize(inner, "width")
  return (
    <span
      data-slot="auto-width"
      className={cn("galaxia-auto-width", className)}
      style={{ ...style, width: width ?? undefined }}
      {...rest}
    >
      <span ref={inner} className={cn("inline-flex shrink-0 items-center whitespace-nowrap", innerClassName)}>
        {children}
      </span>
    </span>
  )
}

export interface AutoHeightProps extends React.HTMLAttributes<HTMLDivElement> {
  children: React.ReactNode
  innerClassName?: string
}

/** A menu or popover body whose content changes: the box eases to the new height. */
export function AutoHeight({ children, className, innerClassName, style, ...rest }: AutoHeightProps): React.JSX.Element {
  const inner = React.useRef<HTMLDivElement>(null)
  const height = useMeasuredSize(inner, "height")
  return (
    <div
      data-slot="auto-height"
      className={cn("galaxia-auto-height", className)}
      style={{ ...style, height: height ?? undefined }}
      {...rest}
    >
      <div ref={inner} className={cn("flow-root", innerClassName)}>
        {children}
      </div>
    </div>
  )
}

/* -------------------------------------------------------------------------- */
/* Sliding indicator                                                           */
/* -------------------------------------------------------------------------- */

export interface SlideIndicatorProps extends React.HTMLAttributes<HTMLSpanElement> {
  /**
   * The element that holds the tabs (position: relative). Optional: by default it is the
   * indicator's own parent, which is also safer (a parent's ref is attached after a child's
   * layout effect runs, so a passed ref is still null on mount).
   */
  containerRef?: React.RefObject<HTMLElement | null>
  /** `data-indicator-key` of the active tab; null hides the indicator. */
  activeKey: string | null
}

/**
 * One bar or plate that slides to the active tab. Tabs carry `data-indicator-key`; style the
 * indicator with className (height, color, radius, top/bottom). The first placement is instant.
 */
export function SlideIndicator({
  containerRef,
  activeKey,
  className,
  style,
  ...rest
}: SlideIndicatorProps): React.JSX.Element {
  const selfRef = React.useRef<HTMLSpanElement>(null)
  const [pos, setPos] = React.useState<{ x: number; w: number } | null>(null)
  const [ready, setReady] = React.useState(false)

  React.useLayoutEffect(() => {
    const container = containerRef?.current ?? selfRef.current?.parentElement ?? null
    if (!container) return
    const place = () => {
      if (!activeKey) {
        setPos(null)
        return
      }
      const el = container.querySelector<HTMLElement>(`[data-indicator-key="${CSS.escape(activeKey)}"]`)
      if (!el) {
        setPos(null)
        return
      }
      const c = container.getBoundingClientRect()
      const r = el.getBoundingClientRect()
      const next = { x: r.left - c.left + container.scrollLeft, w: r.width }
      setPos((prev) => (prev && prev.x === next.x && prev.w === next.w ? prev : next))
    }
    place()
    if (typeof ResizeObserver === "undefined") return
    const ro = new ResizeObserver(place)
    ro.observe(container)
    container.querySelectorAll("[data-indicator-key]").forEach((n) => ro.observe(n))
    return () => ro.disconnect()
  }, [containerRef, activeKey])

  // Arm the transition one frame after the first placement so the indicator never slides in
  // from x=0 on mount.
  React.useEffect(() => {
    if (!pos || ready) return
    const id = requestAnimationFrame(() => setReady(true))
    return () => cancelAnimationFrame(id)
  }, [pos, ready])

  return (
    <span
      ref={selfRef}
      aria-hidden="true"
      data-slot="slide-indicator"
      data-ready={ready ? "true" : "false"}
      className={cn("galaxia-slide-indicator", className)}
      style={
        {
          ...style,
          opacity: pos ? undefined : 0,
          "--galaxia-indicator-x": `${pos?.x ?? 0}px`,
          "--galaxia-indicator-w": `${pos?.w ?? 0}px`,
        } as React.CSSProperties
      }
      {...rest}
    />
  )
}
