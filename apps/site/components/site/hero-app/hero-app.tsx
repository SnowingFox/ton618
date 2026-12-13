"use client"

import * as React from "react"
import { cn } from "cn"

import { AppWindow } from "./app-window"
import { DESIGN_H, DESIGN_W, FINAL_T, T } from "./timeline"

/** Below this container width the mock shows the center column only. */
const COMPACT_BELOW = 720
const COMPACT_W = 440
const COMPACT_H = 620
/** Re-render the story at ~30 fps; typing and counters need no more. */
const FRAME_MS = 33

/**
 * Freeze the story at a given time with `?hero-t=<ms>` (used to record the
 * key beats). Read once on the client.
 */
function frozenTime(): number | null {
  if (typeof window === "undefined") return null
  const raw = new URLSearchParams(window.location.search).get("hero-t")
  if (raw == null) return null
  const n = Number(raw)
  return Number.isFinite(n) ? n : null
}

function useStoryClock(root: React.RefObject<HTMLElement | null>) {
  const [t, setT] = React.useState(FINAL_T)
  const [paused, setPaused] = React.useState(true)
  const [ready, setReady] = React.useState(false)
  const hovering = React.useRef(false)
  const visible = React.useRef(false)
  const reduced = React.useRef(false)
  const frozen = React.useRef<number | null>(null)
  const clock = React.useRef(0)
  const wake = React.useRef<() => void>(() => {})

  React.useEffect(() => {
    const el = root.current
    if (!el) return
    frozen.current = frozenTime()
    const mq = window.matchMedia("(prefers-reduced-motion: reduce)")
    reduced.current = mq.matches
    if (frozen.current != null) setT(frozen.current)
    else if (!reduced.current) setT(0)
    setReady(true)

    let raf = 0
    let last = 0
    let acc = 0
    const isRunning = () => visible.current && !hovering.current && !reduced.current && frozen.current == null
    const tick = (now: number) => {
      const dt = last ? Math.min(100, now - last) : 0
      last = now
      if (!isRunning()) {
        // Idle (offscreen, hovered, reduced motion, frozen): stop the loop; wake() restarts it.
        raf = 0
        last = 0
        return
      }
      raf = requestAnimationFrame(tick)
      clock.current = (clock.current + dt) % T.loop
      acc += dt
      if (acc >= FRAME_MS) {
        acc = 0
        setT(clock.current)
      }
    }

    const wakeLoop = () => {
      if (!raf && isRunning()) raf = requestAnimationFrame(tick)
    }
    wake.current = wakeLoop

    const io = new IntersectionObserver(
      ([entry]) => {
        visible.current = !!entry?.isIntersecting
        setPaused(!visible.current || hovering.current)
        wakeLoop()
      },
      { threshold: 0.15 }
    )
    io.observe(el)

    const onMotion = () => {
      reduced.current = mq.matches
      if (mq.matches) setT(FINAL_T)
      wakeLoop()
    }
    mq.addEventListener("change", onMotion)

    wakeLoop()
    return () => {
      wake.current = () => {}
      if (raf) cancelAnimationFrame(raf)
      io.disconnect()
      mq.removeEventListener("change", onMotion)
    }
  }, [root])

  const setHover = React.useCallback((on: boolean) => {
    hovering.current = on
    setPaused(on || !visible.current)
    wake.current()
  }, [])

  return { t, paused, ready, setHover }
}

/** Fades the content out at the end of a loop and back in at the start. */
function storyOpacity(t: number): number {
  if (t >= T.fadeOut) return Math.max(0, 1 - (t - T.fadeOut) / (T.loop - T.fadeOut))
  if (t < 300) return 0
  if (t < 800) return (t - 300) / 500
  return 1
}

/**
 * The homepage's first showcase: a complete ton618 window in which a captain
 * takes a request, fans it out to four crew threads, lands a stacked PR and
 * asks for one approval. Drawn in DOM and CSS, scaled to fit its column.
 */
export function HeroApp({ className }: { className?: string }) {
  const root = React.useRef<HTMLDivElement>(null)
  const { t, paused, ready, setHover } = useStoryClock(root)
  const [box, setBox] = React.useState<{ w: number; compact: boolean } | null>(null)

  React.useEffect(() => {
    const el = root.current
    if (!el) return
    const ro = new ResizeObserver(([entry]) => {
      const w = entry?.contentRect.width ?? 0
      setBox({ w, compact: w < COMPACT_BELOW })
    })
    ro.observe(el)
    return () => ro.disconnect()
  }, [])

  const compact = box?.compact ?? false
  const dw = compact ? COMPACT_W : DESIGN_W
  const dh = compact ? COMPACT_H : DESIGN_H
  const scale = box ? Math.min(1, box.w / dw) : 1
  const wide = box ? !compact : true

  return (
    <figure
      className={cn("ha-root relative m-0", className)}
      onPointerEnter={() => setHover(true)}
      onPointerLeave={() => setHover(false)}
    >
      <figcaption className="sr-only">
        A ton618 window. You ask the Web captain to fix a sign-up form that wipes everything when the email
        is taken. The captain files issue TON-128 and splits it into four crew threads that run in parallel;
        they finish one by one, a stack of three pull requests (#355 to #357) opens and is restacked as each
        layer lands, and the only thing left for you is one approval: merge #357.
      </figcaption>
      {/* Two fixed footprints (full window, center column) set by CSS, so the box never jumps on load. */}
      <div
        ref={root}
        aria-hidden
        className={cn(
          "relative w-full",
          // Until it is measured, a window-shaped skeleton holds the exact footprint.
          box ? null : "ha-window aspect-[440/620] rounded-[14px] min-[784px]:aspect-[1136/700]"
        )}
        style={box ? { height: Math.round(dh * scale) } : undefined}
      >
        <div
          data-paused={paused || undefined}
          className={cn(
            "ha-window absolute top-0 left-0 origin-top-left overflow-hidden rounded-[14px] transition-opacity duration-500",
            ready && box ? "opacity-100" : "opacity-0"
          )}
          style={{ width: dw, height: dh, transform: `scale(${scale})` }}
        >
          <div className="size-full" style={{ opacity: storyOpacity(t) }}>
            <AppWindow t={t} compact={!wide} />
          </div>
        </div>
      </div>
    </figure>
  )
}
