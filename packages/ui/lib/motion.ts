export const UI_EASE_OUT = [0.22, 1, 0.36, 1] as const
export const UI_EASE_IN = [0.4, 0, 1, 1] as const
export const UI_EASE_OUT_CSS = "cubic-bezier(0.22, 1, 0.36, 1)"
export const MOTION_EASE_CUBIC_CSS = "cubic-bezier(0.22, 0.61, 0.36, 1)"
export const MOTION_EASE_QUINT_CSS = "cubic-bezier(0.22, 1, 0.36, 1)"

export const UI_MOTION_DURATION = {
  micro: 0.1,
  fast: 0.15,
  standard: 0.2,
  slow: 0.3,
} as const

/** Shared layout-motion durations in ms (TON-161): 150 / 180 / 220, ease-out, no bounce. */
export const MOTION_MS = {
  fast: 150,
  base: 180,
  slow: 220,
} as const

/** Same curve as `--motion-ease` in layout-motion.css. */
export const MOTION_EASE_CSS = "cubic-bezier(0.22, 1, 0.36, 1)"

/** Streamed text fades in this long (`--motion-text`), gentle at first so its box contains it, then smooth ease-out (TON-389, TON-607). */
export const MOTION_TEXT_MS = 300
/** Same curve as `--motion-text-ease` in layout-motion.css. */
export const MOTION_TEXT_EASE_CSS = "cubic-bezier(0.37, 0, 0.25, 1)"

/** Something new in the chat fades in this long; what it replaces is gone after `MOTION_EXIT_MS`. */
export const MOTION_ENTER_MS = 220
export const MOTION_EXIT_MS = 100

/** A size that changes once (`--motion-size`). */
export const MOTION_SIZE_MS = 240

/** How fast a box follows a size that keeps changing (1/s): most of the way in about 150ms. */
export const MOTION_FOLLOW_RATE = 24

/** True when the user asked the OS for less motion (always false outside the browser). */
export function prefersReducedMotion(): boolean {
  return (
    typeof window !== "undefined" &&
    typeof window.matchMedia === "function" &&
    window.matchMedia("(prefers-reduced-motion: reduce)").matches
  )
}
