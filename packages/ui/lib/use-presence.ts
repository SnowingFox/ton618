import * as React from "react"

/** Exit animation length shared by dock pills and cards (matches `.glass-sink-out`). */
export const PRESENCE_EXIT_MS = 160

function prefersReducedMotion(): boolean {
  return (
    typeof window !== "undefined" &&
    typeof window.matchMedia === "function" &&
    window.matchMedia("(prefers-reduced-motion: reduce)").matches
  )
}

/**
 * Keep a value rendered for a short exit animation after it goes away: returns
 * the last present value with `leaving: true` for `exitMs`, then null. No
 * delay under `prefers-reduced-motion` or with `exitMs <= 0`.
 */
export function usePresence<T>(
  value: T | null | undefined,
  exitMs: number = PRESENCE_EXIT_MS
): { value: T | null; leaving: boolean } {
  const present = value !== null && value !== undefined
  const lastRef = React.useRef<T | null>(present ? (value as T) : null)
  if (present) lastRef.current = value as T
  const [mounted, setMounted] = React.useState(present)

  React.useEffect(() => {
    if (present) {
      setMounted(true)
      return
    }
    if (!mounted) return
    if (exitMs <= 0 || prefersReducedMotion()) {
      setMounted(false)
      return
    }
    const timer = window.setTimeout(() => setMounted(false), exitMs)
    return () => window.clearTimeout(timer)
  }, [present, mounted, exitMs])

  if (present) return { value: value as T, leaving: false }
  if (!mounted || exitMs <= 0 || lastRef.current === null) return { value: null, leaving: false }
  return { value: lastRef.current, leaving: true }
}

/**
 * The keys a list rendered with on mount. Rows whose key is missing from it were
 * added later and may animate in; rows present from the start never do.
 */
export function useKeysAtMount(keys: readonly string[]): ReadonlySet<string> {
  const ref = React.useRef<ReadonlySet<string> | null>(null)
  if (ref.current === null) ref.current = new Set(keys)
  return ref.current
}
