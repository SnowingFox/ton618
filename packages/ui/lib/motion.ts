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

/** Same curve as `--motion-ease` in motion.css. */
export const MOTION_EASE_CSS = "cubic-bezier(0.22, 1, 0.36, 1)"

/** True when the user asked the OS for less motion (always false outside the browser). */
export function prefersReducedMotion(): boolean {
  return (
    typeof window !== "undefined" &&
    typeof window.matchMedia === "function" &&
    window.matchMedia("(prefers-reduced-motion: reduce)").matches
  )
}
