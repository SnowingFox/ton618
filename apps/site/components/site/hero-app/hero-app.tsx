"use client"

import * as React from "react"
import { cn } from "cn"

import { AppWindow } from "./app-window"
import { StoryClockProvider, createStoryClock, useClockFrame, type WritableStoryClock } from "./clock"
import { FINAL_T, T } from "./timeline"

/** Advance the story at ~30 fps; typing and counters need no more. */
const FRAME_MS = 33
/** When the story starts, hold the delivered frame this long before it fades into the loop. */
const START_HOLD_MS = 900

/**
 * Freeze the story at a given time with `?hero-t=<ms>` (used to record the
 * key beats). Read once on the client.
 */
function frozenTime(): number | null {
  const raw = new URLSearchParams(window.location.search).get("hero-t")
  if (raw == null) return null
  const n = Number(raw)
  return Number.isFinite(n) ? n : null
}

/**
 * Runs inline right after the server HTML of the window is parsed: if the
 * site fonts are not loaded yet, the window's content waits for them (at most
 * 6 s) while its frame stays as the placeholder, so the text never reflows
 * under the reader (no layout shift from the font swap). With fonts cached,
 * or without JS, it shows at once.
 */
const HOLD_FOR_FONTS = `(function(){try{var s=document.currentScript,w=s&&s.parentElement.querySelector(".ha-window"),f=document.fonts;if(!w||!f||!f.load)return;var m=w.querySelector(".font-mono"),fams=[getComputedStyle(w).fontFamily,m&&getComputedStyle(m).fontFamily].filter(Boolean);if(fams.every(function(x){return f.check("13px "+x)}))return;w.setAttribute("data-fonts","pending");var done=function(){w.removeAttribute("data-fonts")};Promise.race([Promise.all(fams.map(function(x){return f.load("13px "+x)})),new Promise(function(r){setTimeout(r,6000)})]).then(done,done)}catch(e){}})()`

/** Run `fn` once the main thread is idle (after hydration and first paint). */
function whenIdle(fn: () => void): () => void {
  if (typeof window.requestIdleCallback === "function") {
    const id = window.requestIdleCallback(fn, { timeout: 1200 })
    return () => window.cancelIdleCallback(id)
  }
  const id = window.setTimeout(fn, 200)
  return () => window.clearTimeout(id)
}

/**
 * Drives the story clock with one rAF loop that only runs while the mock is
 * on screen, the tab is visible, the pointer is not over it and motion is
 * allowed. Nothing here sets React state: the clock notifies the leaves that
 * subscribed to it, and `data-paused` is written straight to the DOM.
 */
function useStoryDriver(
  clock: WritableStoryClock,
  root: React.RefObject<HTMLElement | null>,
  windowEl: React.RefObject<HTMLElement | null>
) {
  const hovering = React.useRef(false)
  const sync = React.useRef<() => void>(() => {})

  React.useEffect(() => {
    const el = root.current
    if (!el) return
    const mq = window.matchMedia("(prefers-reduced-motion: reduce)")
    const frozen = frozenTime()
    if (frozen != null) {
      clock.set(frozen)
      return
    }

    let visible = false
    let started = false
    let raf = 0
    let last = 0
    let acc = 0
    let story = FINAL_T

    const tick = (now: number) => {
      raf = requestAnimationFrame(tick)
      const dt = last ? Math.min(100, now - last) : 0
      last = now
      story = (story + dt) % T.loop
      acc += dt
      if (acc >= FRAME_MS) {
        acc = 0
        clock.set(story)
      }
    }

    const update = () => {
      const running = started && visible && !hovering.current && !mq.matches && !document.hidden
      const w = windowEl.current
      if (w) w.toggleAttribute("data-paused", !running)
      if (running && !raf) {
        last = 0
        raf = requestAnimationFrame(tick)
      } else if (!running && raf) {
        cancelAnimationFrame(raf)
        raf = 0
      }
    }
    sync.current = update

    // The server rendered the delivered frame; start the story only once the
    // page has settled, so the mock never competes with hydration.
    const cancelIdle = whenIdle(() => {
      if (mq.matches) return
      started = true
      story = T.fadeOut - START_HOLD_MS
      clock.set(story)
      update()
    })

    const io = new IntersectionObserver(
      ([entry]) => {
        visible = !!entry?.isIntersecting
        update()
      },
      { threshold: 0.15 }
    )
    io.observe(el)

    const onMotion = () => {
      if (mq.matches) {
        story = FINAL_T
        clock.set(FINAL_T)
      } else if (!started) {
        started = true
        story = T.fadeOut - START_HOLD_MS
      }
      update()
    }
    mq.addEventListener("change", onMotion)
    document.addEventListener("visibilitychange", update)

    return () => {
      cancelIdle()
      cancelAnimationFrame(raf)
      io.disconnect()
      mq.removeEventListener("change", onMotion)
      document.removeEventListener("visibilitychange", update)
      sync.current = () => {}
    }
  }, [clock, root, windowEl])

  return React.useCallback((on: boolean) => {
    hovering.current = on
    sync.current()
  }, [])
}

/** Fades the content out at the end of a loop and back in at the start. */
function storyOpacity(t: number): number {
  if (t >= T.fadeOut) return Math.max(0, 1 - (t - T.fadeOut) / (T.loop - T.fadeOut))
  if (t < 300) return 0
  if (t < 800) return (t - 300) / 500
  return 1
}

/** The story layer: its opacity follows the clock, written to the DOM per frame. */
function StoryLayer({ children }: { children: React.ReactNode }) {
  const ref = React.useRef<HTMLDivElement>(null)
  useClockFrame((t) => {
    const el = ref.current
    if (!el) return
    const o = String(storyOpacity(t))
    if (el.style.opacity !== o) el.style.opacity = o
  })
  return (
    <div ref={ref} className="size-full">
      {children}
    </div>
  )
}

/**
 * The homepage's first showcase: a complete galaxia window in which a captain
 * takes a request, fans it out to four crew threads, lands a stacked PR and
 * asks for one approval. Drawn in DOM and CSS, scaled to fit its column.
 *
 * The server renders the delivered frame, scaled and laid out by CSS alone
 * (container query units), so it is visible before any JS runs and never
 * shifts. After hydration and an idle beat the story starts playing; with
 * prefers-reduced-motion it stays on that frame.
 */
export function HeroApp({ className }: { className?: string }) {
  const root = React.useRef<HTMLDivElement>(null)
  const windowEl = React.useRef<HTMLDivElement>(null)
  const [clock] = React.useState(() => createStoryClock(FINAL_T))
  const setHover = useStoryDriver(clock, root, windowEl)

  return (
    <figure
      className={cn("ha-root relative m-0", className)}
      onPointerEnter={() => setHover(true)}
      onPointerLeave={() => setHover(false)}
    >
      <figcaption className="sr-only">
        A galaxia window. You ask the Web captain to fix a sign-up form that wipes everything when the email
        is taken. The captain files issue TON-128 and splits it into four crew threads that run in parallel;
        they finish one by one, a stack of three pull requests (#355 to #357) opens and is restacked as each
        layer lands, and the only thing left for you is one approval: merge #357.
      </figcaption>
      {/* Footprint and scale come from CSS (see .ha-stage in globals.css), so the box never jumps. */}
      <div ref={root} aria-hidden className="ha-stage relative w-full">
        <div
          ref={windowEl}
          data-paused
          suppressHydrationWarning
          className="ha-window absolute top-0 left-0 origin-top-left overflow-hidden rounded-[14px]"
        >
          <StoryClockProvider value={clock}>
            <StoryLayer>
              <AppWindow />
            </StoryLayer>
          </StoryClockProvider>
        </div>
        <script dangerouslySetInnerHTML={{ __html: HOLD_FOR_FONTS }} />
      </div>
    </figure>
  )
}
