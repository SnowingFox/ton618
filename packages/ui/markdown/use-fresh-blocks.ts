import * as React from "react"
import { MOTION_TEXT_EASE_CSS, MOTION_TEXT_MS, prefersReducedMotion } from "../lib/motion"

/** What is drawn around the text and would otherwise pop: markers, rules, frames, rows, code lines. */
const BLOCKS = "li, tr, hr, blockquote, img, [data-slot=markdown-table], [data-slot=code-block], .line"

/**
 * Fades in the blocks that a streaming message gains (TON-389), like the text inside them. Code is
 * drawn anew when its colours arrive, so its lines are known by their place, and a fade that already
 * ran goes on. Blocks that were there at mount never fade.
 */
export function useFreshBlocks(frame: React.RefObject<HTMLElement | null>, active: boolean): void {
  const known = React.useRef<WeakSet<Element> | null>(null)
  const lines = React.useRef(new WeakMap<Element, number[]>())
  const animate = React.useCallback((root: HTMLElement) => {
    const first = known.current === null
    const seen = (known.current ??= new WeakSet())
    const now = performance.now()
    for (const el of root.querySelectorAll<HTMLElement>(BLOCKS)) {
      if (seen.has(el)) continue
      seen.add(el)
      let since = now
      if (el.classList.contains("line")) {
        const block = el.closest("[data-slot=code-block]")
        if (!block) continue
        const times = lines.current.get(block) ?? []
        lines.current.set(block, times)
        const place = Array.prototype.indexOf.call(el.parentElement!.querySelectorAll(":scope > .line"), el)
        since = times[place] ??= first ? Number.NEGATIVE_INFINITY : now
      }
      if (first || now - since >= MOTION_TEXT_MS || typeof el.animate !== "function") continue
      const fade = el.animate([{ opacity: 0 }, { opacity: 1 }], { duration: MOTION_TEXT_MS, easing: MOTION_TEXT_EASE_CSS })
      fade.currentTime = now - since
    }
  }, [])

  React.useLayoutEffect(() => {
    if (active && frame.current && !prefersReducedMotion()) animate(frame.current)
  })
  // Code lines are replaced when their colours are ready, without a render of the message.
  React.useEffect(() => {
    const root = frame.current
    if (!active || !root || typeof MutationObserver === "undefined" || prefersReducedMotion()) return
    const observer = new MutationObserver((changes) => {
      if (changes.some((change) => (change.target as Element).closest?.("[data-slot=code-block]"))) animate(root)
    })
    observer.observe(root, { childList: true, subtree: true })
    return () => observer.disconnect()
  }, [active, animate, frame])
}
