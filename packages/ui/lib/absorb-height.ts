import { SMOOTH_ROW, springAtRest, springStep, takeMovedHeight, type SpringValue } from "./follow-size"
import { prefersReducedMotion } from "./motion"

/**
 * Smooths the sudden height changes of a row in a scrolling list (TON-389). When something in it
 * appears or goes away, the space it takes opens or closes with the shared spring instead of in one
 * frame. The content is laid out at once and never cut off; only what follows it moves. Changes that
 * are smooth already (a bubble that follows its text, a panel that opens) pass through, and so does
 * everything outside the window. Nothing runs while no height changes.
 *
 * `row` needs `contain: layout`: content that reaches past it for a moment must not count as
 * something to scroll to. `content` is the one element in it, at its natural height.
 */

export type RowOrigin =
  /** It was there when the list opened, or was loaded above. It settles for a moment first. */
  | "history"
  /** It was made here: it opens from nothing, and its bubble has its own entrance. */
  | "sent"
  /** It came in at the end: it opens from nothing. */
  | "arrived"

/** Images and code of a row that was already there find their size within this. */
export const HISTORY_SETTLE_MS = 1000
const SIZE_PROPERTIES = /^(?:height|max-height|grid-template-rows|all)$/

let passThisFrame = false

/** Heights that change before the next frame apply at once (older rows were added above). */
export function passHeights(): void {
  passThisFrame = true
  requestAnimationFrame(() => setTimeout(() => (passThisFrame = false)))
}

/** A size transition or animation runs in the row, so its height changes step by step already. */
function animatesSize(row: Element): boolean {
  return row.getAnimations({ subtree: true }).some((animation) => {
    if (typeof CSSTransition !== "undefined" && animation instanceof CSSTransition) return SIZE_PROPERTIES.test(animation.transitionProperty)
    const effect = animation.effect
    return effect instanceof KeyframeEffect && effect.getKeyframes().some((frame) => "height" in frame)
  })
}

function onScreen(row: Element): boolean {
  const box = row.getBoundingClientRect()
  return box.bottom >= 0 && box.top <= window.innerHeight
}

class Row {
  private size: { width: number; height: number } | null = null
  /** How much taller (or shorter) the row is than its content. */
  private extra: SpringValue = { value: 0, speed: 0 }
  private readonly since = performance.now()
  private frame = 0
  private last = 0

  constructor(private readonly row: HTMLElement, private readonly origin: RowOrigin) {}

  changed(width: number, height: number): void {
    const before = this.size
    this.size = { width, height }
    if (!before) {
      if (this.origin !== "history" && height > 0 && onScreen(this.row)) this.open(-height)
      return
    }
    // What a box in it moved by itself is smooth already; the rest is not.
    const delta = height - before.height - takeMovedHeight(this.row)
    if (Math.abs(width - before.width) >= 0.5) return this.stop()
    if (delta === 0 && !this.frame) return
    const settling = this.origin === "history" && performance.now() - this.since < HISTORY_SETTLE_MS
    if (Math.abs(delta) >= 2 && !settling && !passThisFrame && onScreen(this.row) && !animatesSize(this.row)) this.open(-delta)
    else if (this.frame) this.show()
  }

  /** Rows below it became part of it: it is as tall as all of them, and settles to its own height. */
  took(by: number): void {
    if (this.size && by >= 2 && onScreen(this.row)) this.open(by)
  }

  stop(): void {
    cancelAnimationFrame(this.frame)
    this.frame = 0
    this.extra = { value: 0, speed: 0 }
    this.row.style.height = ""
  }

  /** Keeps the height (and the speed) on screen while the content is suddenly `-by` taller. */
  private open(by: number): void {
    this.extra = { value: Math.max(-this.size!.height, this.extra.value + by), speed: this.extra.speed }
    this.show()
    if (this.frame) return
    this.last = 0
    this.frame = requestAnimationFrame(this.step)
  }

  private show(): void {
    this.row.style.height = `${this.size!.height + this.extra.value}px`
  }

  private step = (now: number): void => {
    const seconds = this.last ? Math.min(0.064, (now - this.last) / 1000) : 1 / 60
    this.last = now
    this.extra = springStep(this.extra, 0, seconds)
    if (springAtRest(this.extra, 0)) return this.stop()
    this.show()
    this.frame = requestAnimationFrame(this.step)
  }
}

const rows = new WeakMap<Element, Row>()
let observer: ResizeObserver | null = null

/** Starts smoothing `row` around `content`. One observer serves every row. Returns how to stop. */
export function absorbHeight(row: HTMLElement, content: HTMLElement, origin: RowOrigin): () => void {
  if (typeof ResizeObserver === "undefined" || prefersReducedMotion()) return () => undefined
  observer ??= new ResizeObserver((entries) => {
    for (const { target, contentRect } of entries) rows.get(target)?.changed(contentRect.width, contentRect.height)
  })
  row.setAttribute(SMOOTH_ROW, "")
  rows.set(content, new Row(row, origin))
  observer.observe(content)
  return () => {
    observer?.unobserve(content)
    rows.get(content)?.stop()
    rows.delete(content)
    row.removeAttribute(SMOOTH_ROW)
  }
}

/** The rows below went into this one in the same frame, and took `by` pixels with them. */
export function absorbRowsBelow(content: HTMLElement, by: number): void {
  rows.get(content)?.took(by)
}
