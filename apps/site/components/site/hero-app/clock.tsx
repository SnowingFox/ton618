"use client"

import * as React from "react"

/*
 * The story clock as a tiny external store. The root never re-renders while
 * the story plays: leaves subscribe with `useStory(select)` and re-render only
 * when what they select changes (a handful of beats per loop), and the few
 * values that change every frame (typed text, counters, the pointer) are
 * written straight to the DOM with `useClockFrame` / `LiveText`.
 */

export interface StoryClock {
  /** The time the server renders and hydration starts from. */
  readonly initial: number
  get(): number
  subscribe(fn: () => void): () => void
}

export interface WritableStoryClock extends StoryClock {
  set(t: number): void
}

export function createStoryClock(initial: number): WritableStoryClock {
  let t = initial
  const subs = new Set<() => void>()
  return {
    initial,
    get: () => t,
    subscribe(fn) {
      subs.add(fn)
      return () => {
        subs.delete(fn)
      }
    },
    set(next) {
      if (next === t) return
      t = next
      subs.forEach((fn) => fn())
    },
  }
}

const ClockContext = React.createContext<StoryClock>(createStoryClock(0))

export const StoryClockProvider = ClockContext.Provider

type Primitive = string | number | boolean | null | undefined

/** Re-renders the caller only when `select(t)` changes. Return primitives only. */
export function useStory<V extends Primitive>(select: (t: number) => V): V {
  const clock = React.useContext(ClockContext)
  return React.useSyncExternalStore(
    clock.subscribe,
    () => select(clock.get()),
    () => select(clock.initial)
  )
}

/** Runs `apply(t)` on mount and on every clock tick, outside React rendering. */
export function useClockFrame(apply: (t: number) => void) {
  const clock = React.useContext(ClockContext)
  const latest = React.useRef(apply)
  latest.current = apply
  React.useLayoutEffect(() => {
    const run = () => latest.current(clock.get())
    run()
    return clock.subscribe(run)
  }, [clock])
}

/** A text leaf whose content follows the clock without a React render per frame. */
export const LiveText = React.memo(function LiveText({
  text,
  className,
}: {
  text: (t: number) => string
  className?: string
}) {
  const clock = React.useContext(ClockContext)
  const ref = React.useRef<HTMLSpanElement>(null)
  // The rendered child never changes after mount, so React never touches the
  // text node we update below.
  const [initial] = React.useState(() => text(clock.get()))
  const last = React.useRef(initial)
  useClockFrame((t) => {
    const next = text(t)
    if (next === last.current) return
    last.current = next
    const el = ref.current
    if (!el) return
    const node = el.firstChild
    if (node && node.nodeType === Node.TEXT_NODE) node.nodeValue = next
    else el.textContent = next
  })
  return (
    <span ref={ref} className={className}>
      {initial}
    </span>
  )
})
