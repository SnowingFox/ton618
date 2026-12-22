import { MOTION_FOLLOW_RATE } from "./motion"

/**
 * One way to follow a size that keeps changing (TON-389). A box eases from what is on screen to its
 * target and keeps its speed when the target moves again, so a growing box never starts over. The
 * motion is a critically damped spring: slow start, soft end, no bounce, the same at any frame rate.
 */

export interface SpringValue {
  value: number
  /** Pixels per second. */
  speed: number
}

/** Where a spring is `seconds` later. Exact, so a slow frame lands where many short ones would. */
export function springStep({ value, speed }: SpringValue, target: number, seconds: number, rate = MOTION_FOLLOW_RATE): SpringValue {
  const distance = value - target
  const pull = speed + distance * rate
  const decay = Math.exp(-rate * seconds)
  return { value: target + (distance + pull * seconds) * decay, speed: (speed - pull * rate * seconds) * decay }
}

/** Close enough to its target, and slow enough, that the last bit can't be seen. */
export function springAtRest({ value, speed }: SpringValue, target: number): boolean {
  return Math.abs(value - target) < 0.2 && Math.abs(speed) < 6
}

export interface BoxSize {
  width: number
  height: number
}

/** Marks a row that smooths its own height changes (absorb-height). */
export const SMOOTH_ROW = "data-smooth-row"
const movedInRow = new WeakMap<Element, number>()

/** How much boxes that move by themselves have changed a row's height since the last call. */
export function takeMovedHeight(row: Element): number {
  const moved = movedInRow.get(row) ?? 0
  movedInRow.delete(row)
  return moved
}

/**
 * Follows a box size. `write` puts a size on screen; it runs once per frame while the box moves and
 * never while it is still.
 */
export class SizeFollower {
  private width: SpringValue
  private height: SpringValue
  private target: BoxSize
  private frame = 0
  private last = 0

  constructor(
    from: BoxSize,
    private readonly write: (size: BoxSize) => void,
    private readonly onRest?: () => void,
    private readonly box?: Element,
  ) {
    this.width = { value: from.width, speed: 0 }
    this.height = { value: from.height, speed: 0 }
    this.target = from
  }

  get moving(): boolean {
    return this.frame !== 0
  }

  /** Where it is going. */
  get goal(): BoxSize {
    return this.target
  }

  /** Its size at a time to come (`performance.now()`), counted from its last step, not from this call. */
  sizeAt(time: number): BoxSize {
    const seconds = Math.max(0, time - (this.last || performance.now())) / 1000
    return { width: springStep(this.width, this.target.width, seconds).value, height: springStep(this.height, this.target.height, seconds).value }
  }

  /** At least this big at once, at the speed it has: something on screen has to be inside. */
  atLeast(size: BoxSize): void {
    const before = this.height.value
    this.width.value = Math.max(this.width.value, size.width)
    this.height.value = Math.max(before, size.height)
    this.moved(this.height.value - before)
    this.write({ width: this.width.value, height: this.height.value })
  }

  /** The row knows what its boxes move by themselves. */
  private moved(by: number): void {
    const row = this.box?.closest(`[${SMOOTH_ROW}]`)
    if (row) movedInRow.set(row, (movedInRow.get(row) ?? 0) + by)
  }

  /** Move to a new size, from the size and at the speed on screen now. */
  to(target: BoxSize): void {
    this.target = target
    if (this.frame || (springAtRest(this.width, target.width) && springAtRest(this.height, target.height))) return
    this.last = 0
    this.frame = requestAnimationFrame(this.step)
  }

  /** Take a size at once (the window was resized, reduced motion). */
  jump(target: BoxSize): void {
    this.stop()
    this.target = target
    this.width = { value: target.width, speed: 0 }
    this.height = { value: target.height, speed: 0 }
    this.write(target)
  }

  stop(): void {
    cancelAnimationFrame(this.frame)
    this.frame = 0
  }

  private step = (now: number): void => {
    // The first frame has no length yet; a long pause (a hidden tab) must not count as one.
    const seconds = this.last ? Math.min(0.064, (now - this.last) / 1000) : 1 / 60
    this.last = now
    this.width = springStep(this.width, this.target.width, seconds)
    const before = this.height.value
    this.height = springStep(this.height, this.target.height, seconds)
    const rest = springAtRest(this.width, this.target.width) && springAtRest(this.height, this.target.height)
    this.moved((rest ? this.target.height : this.height.value) - before)
    if (rest) {
      this.jump(this.target)
      this.onRest?.()
      return
    }
    this.write({ width: this.width.value, height: this.height.value })
    this.frame = requestAnimationFrame(this.step)
  }
}
