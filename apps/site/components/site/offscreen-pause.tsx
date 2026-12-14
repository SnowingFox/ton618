"use client"

import * as React from "react"

/**
 * Pauses the CSS loops (shimmers, pings, carets, loaders) of every top-level
 * page block that is scrolled out of view, so offscreen sections cost no
 * paint. One IntersectionObserver for the page; it sets `data-offscreen`,
 * and globals.css pauses animations under it. Renders nothing.
 */
export function OffscreenPause({ selector = "main > *" }: { selector?: string }) {
  React.useEffect(() => {
    const els = Array.from(document.querySelectorAll<HTMLElement>(selector))
    if (!els.length) return
    const io = new IntersectionObserver(
      (entries) => {
        for (const e of entries) e.target.toggleAttribute("data-offscreen", !e.isIntersecting)
      },
      { rootMargin: "200px 0px" }
    )
    els.forEach((el) => io.observe(el))
    return () => {
      io.disconnect()
      els.forEach((el) => el.removeAttribute("data-offscreen"))
    }
  }, [selector])
  return null
}
