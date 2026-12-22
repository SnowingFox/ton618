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

/**
 * Lets a box follow its content's size (TON-389). While it moves, the content is already laid out at
 * its final width, so nothing wraps again on the way, and nothing is ever cut off. At rest the box has
 * no inline size: it looks and behaves like any other.
 */
export class ContentFollower {
  /** Keep the size on the box between changes (the content is still streaming). */
  hold = false
  private follower: SizeFollower
  private padding: BoxSize
  private engaged = false
  private shown: BoxSize
  private frameWidth: number
  private observer: ResizeObserver

  constructor(private readonly parts: FollowContentOptions) {
    const { box, content, frame } = parts
    const style = getComputedStyle(box)
    const sum = (...sides: string[]) => sides.reduce((total, side) => total + Number.parseFloat(style.getPropertyValue(side) || "0"), 0)
    this.padding = {
      width: sum("padding-left", "padding-right", "border-left-width", "border-right-width"),
      height: sum("padding-top", "padding-bottom", "border-top-width", "border-bottom-width"),
    }
    this.frameWidth = frame.clientWidth
    this.shown = this.measure()
    this.follower = new SizeFollower(this.shown, this.write, this.rest)
    this.observer = new ResizeObserver(this.changed)
    this.observer.observe(content)
    this.observer.observe(frame)
  }

  stop(): void {
    this.observer.disconnect()
    this.follower.stop()
    this.release()
  }

  /** The stream ended: give the size back once the box has arrived. */
  settle(): void {
    this.hold = false
    if (!this.follower.moving) this.release()
  }

  private changed = (): void => {
    const target = this.measure()
    const resized = Math.abs(this.parts.frame.clientWidth - this.frameWidth) >= 0.5
    this.frameWidth = this.parts.frame.clientWidth
    if (resized) {
      this.follower.jump(target)
      if (!this.hold) this.release()
      return
    }
    if (!this.engaged && Math.abs(target.width - this.shown.width) < 0.2 && Math.abs(target.height - this.shown.height) < 0.2) return
    if (!this.engaged) {
      this.follower.jump(this.shown)
      this.engage()
    }
    this.follower.to(this.measure())
    if (!this.follower.moving) this.rest()
  }

  /** The size the box ends up with. Read from layout, so a running scale does not count. */
  private measure(): BoxSize {
    const { content } = this.parts
    const max = `${Math.max(0, this.parts.maxWidth() - this.padding.width)}px`
    if (this.engaged && content.style.maxWidth !== max) content.style.maxWidth = max
    const style = getComputedStyle(content)
    return { width: Number.parseFloat(style.width) + this.padding.width, height: Number.parseFloat(style.height) + this.padding.height }
  }

  private engage(): void {
    const { content } = this.parts
    this.engaged = true
    content.style.width = "max-content"
    content.style.maxWidth = `${Math.max(0, this.parts.maxWidth() - this.padding.width)}px`
    this.write(this.shown)
  }

  private release(): void {
    if (!this.engaged) return
    const { box, content } = this.parts
    this.engaged = false
    box.style.width = ""
    box.style.height = ""
    content.style.width = ""
    content.style.maxWidth = ""
    // Its own layout may round differently. That is the new rest, not a change to follow.
    this.shown = this.measure()
  }

  private write = (size: BoxSize): void => {
    this.shown = size
    if (!this.engaged) return
    this.parts.box.style.width = `${size.width}px`
    this.parts.box.style.height = `${size.height}px`
  }

  private rest = (): void => {
    if (!this.hold) this.release()
  }
}
