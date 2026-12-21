"use client"

import { useEffect, useRef, useState, type ReactNode } from "react"
import { Pause, Play } from "lucide-react"
import { Button } from "@ton618/ui/components/ui/button"

import styles from "./workstream.module.css"

/** OffscreenPause prewarms whole sections 200px out. Start this clock only at the figure itself. */
export function DiagramPlayback({ children }: { children: ReactNode }) {
  const figure = useRef<HTMLElement>(null)
  const [paused, setPaused] = useState(false)

  useEffect(() => {
    const el = figure.current
    if (!el) return
    let visible = false
    const sync = () => el.toggleAttribute("data-offscreen", !visible || document.hidden)
    const observer = new IntersectionObserver(([entry]) => {
      visible = entry.isIntersecting
      sync()
    })
    observer.observe(el)
    document.addEventListener("visibilitychange", sync)
    return () => {
      observer.disconnect()
      document.removeEventListener("visibilitychange", sync)
    }
  }, [])

  const Icon = paused ? Play : Pause
  return (
    <>
      <Button
        size="sm"
        variant="ghost"
        className="absolute -top-1 right-0 inline-flex h-7 cursor-pointer items-center gap-1.5 rounded-md px-2 text-[12px] text-muted-foreground hover:bg-accent hover:text-foreground focus-visible:ring-2 focus-visible:ring-ring motion-reduce:hidden"
        aria-controls="workstream-example"
        onClick={() => setPaused(!paused)}
      >
        <Icon aria-hidden className="size-3" />
        {paused ? "Resume" : "Pause"}<span className="sr-only"> animation</span>
      </Button>
      <figure
        ref={figure}
        id="workstream-example"
        data-offscreen=""
        data-paused={paused || undefined}
        className={`ha-root mt-8 rounded-[24px] bg-surface text-[13px] leading-[18px] ${styles.diagram}`}
      >
        {children}
      </figure>
    </>
  )
}
