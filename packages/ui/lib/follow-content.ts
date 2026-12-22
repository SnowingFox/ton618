import { SizeFollower, type BoxSize } from "./follow-size"

export interface FollowContentOptions {
  box: HTMLElement
  /** Lays out at its natural size inside `box`, whatever size the box has at the moment. */
  content: HTMLElement
  /** The widest the content may get, for a box that has a maximum width of its own. */
  maxWidth: () => number
  /** Changes of this element's width are the window's, not the content's: they apply at once. */
  frame: HTMLElement
}

/** Text may stand this far past the inner edge, on the padding, while the box arrives. */
const ON_PADDING = 3
/** A fade can't be seen for this long after it began (ms). */
const UNSEEN_MS = 42

/** Not text: the box may uncover it while it grows, instead of jumping to its size when it loads. */
const CLIPPED = "img"

const followers = new WeakMap<Element, ContentFollower>()

/** The follower of the box that `el` is in, if it is in one. */
export function followerOf(el: Element | null): ContentFollower | null {
  for (let at = el; at; at = at.parentElement) {
    const follower = followers.get(at)
    if (follower) return follower
  }
  return null
}

/** Drawn as wide as the content, with an edge of their own: they must not reach past the box. */
const FULL_WIDTH = "[data-slot=code-block], hr"

/**
 * Lets a box follow its content's size (TON-389). While it moves, the content is laid out at its final
 * width, so nothing wraps again on the way, and nothing is ever cut off. When the box may become wider
 * than before (a table arrived), the text already in it widens with the box and never sticks out. Text
 * that fades in asks first whether the box reaches it (`reaches`). At
 * rest the box has no inline size: it looks and behaves like any other.
 */
export class ContentFollower {
  private held = false
  private follower: SizeFollower
  private padding: BoxSize
  /** The part of the padding after the content. */
  private end: BoxSize
  private stale = false
  private engaged = false
  private shown: BoxSize
  private frameWidth: number
  /** The content's widest layout now, and where it is going. */
  private laid = 0
  private widest = 0
  private wide: HTMLElement[] = []
  private natural = 0
  private observer: ResizeObserver

  constructor(private readonly parts: FollowContentOptions) {
    const { box, content, frame } = parts
    const style = getComputedStyle(box)
    const sum = (...sides: string[]) => sides.reduce((total, side) => total + Number.parseFloat(style.getPropertyValue(side) || "0"), 0)
    this.padding = {
      width: sum("padding-left", "padding-right", "border-left-width", "border-right-width"),
      height: sum("padding-top", "padding-bottom", "border-top-width", "border-bottom-width"),
    }
    this.end = { width: sum("padding-right", "border-right-width"), height: sum("padding-bottom", "border-bottom-width") }
    this.frameWidth = frame.clientWidth
    this.shown = this.measure()
    this.follower = new SizeFollower(this.shown, this.write, this.rest, box)
    this.observer = new ResizeObserver(this.changed)
    this.observer.observe(content)
    this.observer.observe(frame)
    followers.set(content, this)
  }

  stop(): void {
    followers.delete(this.parts.content)
    this.observer.disconnect()
    this.follower.stop()
    this.release()
  }

  /** The content is streaming: keep the size on the box between its changes. */
  hold(): void {
    this.held = true
    if (this.engaged) return
    this.follower.jump(this.shown)
    this.engage()
    this.measure()
  }

  /** The stream ended: give the size back once the box has arrived. */
  settle(): void {
    this.held = false
    if (!this.follower.moving) this.release()
  }

  /** The content has changed and the browser has not reported its size yet. */
  contentChanged(): void {
    this.stale = true
  }

  /** The box contains `el`, or will by the time a fade that begins now can be seen. */
  reaches(el: Element): boolean {
    if (!this.engaged || el.matches(CLIPPED)) return true
    if (this.stale) this.changed()
    const needs = this.sizeFor(el)
    const soon = this.follower.sizeAt(performance.now() + UNSEEN_MS)
    return needs.width <= Math.max(this.shown.width, soon.width) + ON_PADDING && needs.height <= Math.max(this.shown.height, soon.height) + ON_PADDING
  }

  /**
   * `el` began to fade in at `begun`. If the box does not contain it by the time it can be seen,
   * it takes the size it needs at once.
   */
  include(el: Element, begun: number): void {
    if (!this.engaged || el.matches(CLIPPED)) return
    if (this.stale) this.changed()
    const needs = this.sizeFor(el)
    const soon = this.follower.sizeAt(begun + UNSEEN_MS)
    if (needs.width > Math.max(this.shown.width, soon.width) + ON_PADDING || needs.height > Math.max(this.shown.height, soon.height) + ON_PADDING) this.follower.atLeast(needs)
  }

  /** The box that has `el` in it. What scrolls or can't get more room does not ask for it. */
  private sizeFor(el: Element): BoxSize {
    const box = this.parts.box.getBoundingClientRect()
    const at = el.getBoundingClientRect()
    const { width, height } = this.follower.goal
    const right = el.closest("[data-slot=code-block]") ? 0 : at.right - box.left + this.end.width
    return { width: Math.min(right, width), height: Math.min(at.bottom - box.top + this.end.height, height) }
  }

  private changed = (): void => {
    this.stale = false
    const resized = Math.abs(this.parts.frame.clientWidth - this.frameWidth) >= 0.5
    this.frameWidth = this.parts.frame.clientWidth
    if (resized) this.laid = 0
    const target = this.measure()
    if (resized) {
      this.follower.jump(target)
      if (!this.held) this.release()
      return
    }
    if (!this.engaged && Math.abs(target.width - this.shown.width) < 0.2 && Math.abs(target.height - this.shown.height) < 0.2) return
    if (!this.engaged) {
      this.follower.jump(this.shown)
      this.engage()
    }
    this.follower.to(this.measure())
    if (!this.follower.moving) this.rest()
    else this.fit() // Before this frame is painted, not with the next step.
  }

  /** The size the box ends up with. Read from layout, so a running scale does not count. */
  private measure(): BoxSize {
    if (!this.engaged) return this.contentSize()
    this.wide = [...this.parts.content.querySelectorAll<HTMLElement>(FULL_WIDTH)]
    this.widest = Math.max(0, this.parts.maxWidth() - this.padding.width)
    const before = this.laid
    this.lay(this.widest)
    const size = this.contentSize()
    this.natural = size.width - this.padding.width
    if (before === 0 || before >= this.widest - 0.5) return size
    // Wider than so far: the box goes there first, as high as the text is until it has the room.
    this.lay(before)
    return { width: size.width, height: this.contentSize().height }
  }

  private contentSize(): BoxSize {
    const style = getComputedStyle(this.parts.content)
    return { width: Number.parseFloat(style.width) + this.padding.width, height: Number.parseFloat(style.height) + this.padding.height }
  }

  private lay(width: number): void {
    if (this.laid === width) return
    this.laid = width
    this.parts.content.style.maxWidth = `${width}px`
  }

  private engage(): void {
    const { content } = this.parts
    this.engaged = true
    content.style.width = "max-content"
    // A frame around text (a table, code) grows with it at once. The text itself is always inside.
    this.parts.box.style.overflow = "clip"
    this.laid = 0
    this.write(this.shown)
  }

  private release(): void {
    if (!this.engaged) return
    const { box, content } = this.parts
    this.engaged = false
    this.limit("")
    this.wide = []
    box.style.width = ""
    box.style.height = ""
    box.style.overflow = ""
    content.style.width = ""
    content.style.maxWidth = ""
    for (const el of [box, content]) if (!el.getAttribute("style")) el.removeAttribute("style")
    // Its own layout may round differently. That is the new rest, not a change to follow.
    this.shown = this.measure()
  }

  private write = (size: BoxSize): void => {
    this.shown = size
    if (!this.engaged) return
    this.parts.box.style.width = `${size.width}px`
    this.parts.box.style.height = `${size.height}px`
    this.fit()
  }

  /** Lets what is inside go as far as the box does now. */
  private fit(): void {
    const room = this.shown.width - this.padding.width
    // The last pixel at once: a line that fits only then still has frames left to close its space in.
    if (this.laid > 0 && this.laid < this.widest) this.lay(room > Math.min(this.widest, this.natural) - 1 ? this.widest : Math.max(this.laid, room))
    const past = Math.min(this.natural, this.laid) - room
    // A percentage does not count in the content's own width, so this can't feed back into it.
    this.limit(past > 0.2 ? `calc(100% - ${past}px)` : "")
  }

  private limit(max: string): void {
    for (const el of this.wide) {
      if (el.style.maxWidth === max) continue
      el.style.maxWidth = max
      if (!el.getAttribute("style")) el.removeAttribute("style")
    }
  }

  private rest = (): void => {
    if (!this.held) this.release()
  }
}
