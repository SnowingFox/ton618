import * as React from "react"
import { MOTION_TEXT_MS, prefersReducedMotion } from "../lib/motion"
import type { StreamPart } from "./stream-parts"
import { StreamPlan, type StreamPiece } from "./stream-plan"
import { StreamReveal } from "./stream-reveal"

export interface StreamedText {
  /** What is laid out, also what is not visible yet, in parts that are parsed on their own. */
  parts: readonly StreamPart[]
  /** More text is coming: marks at the end may still be open. */
  open: boolean
  /** The text ends with a link's label, and its address is still coming. */
  label: boolean
  /** Pieces that wait for their turn or are fading in, oldest first. */
  pieces: readonly StreamPiece[]
}

/** The reader has selected text in here: its nodes must stay as they are. */
function holdsSelection(el: HTMLElement | null): boolean {
  const selection = document.getSelection()
  if (!el || !selection || selection.isCollapsed) return false
  return [selection.anchorNode, selection.focusNode].some((node) => node && el.contains(node))
}

/**
 * The text of a streaming message (TON-389). `StreamPlan` decides what can be shown and lays it out at
 * once; `StreamReveal` makes it visible at an even pace, inside the box that grows for it. Text that was
 * there at mount is just there unless it is `fresh` (it arrived just now), as is everything under
 * reduced motion or in a hidden tab.
 *
 * What is shown is derived during render, never set from an effect: effects run on every delta, and a
 * synchronous setState there chains one nested update per streamed event until React throws "Maximum
 * update depth exceeded" (TON-95). Only timers draw again: when held text has waited long enough, and
 * when the last pieces have faded in and turn into plain text. Then nothing is left running.
 */
export function useStreamedText(
  content: string,
  isStreaming: boolean,
  { fresh = false, frame }: { fresh?: boolean; frame?: React.RefObject<HTMLElement | null> } = {},
): StreamedText {
  const [, redraw] = React.useReducer((n: number) => n + 1, 0)
  /** Kept from its event: asking for it makes the browser lay out the page. */
  const selected = React.useRef(false)
  // Once a message has streamed, its end is shown the same way.
  const streamed = React.useRef(false)
  if (isStreaming) streamed.current = true
  const paced = streamed.current && !prefersReducedMotion() && !(typeof document !== "undefined" && document.hidden)

  const planRef = React.useRef<StreamPlan | null>(null)
  const plan = (planRef.current ??= new StreamPlan(content, fresh && isStreaming))
  plan.update(content, { streaming: isStreaming, paced, selected: selected.current }, performance.now())
  const active = paced && (isStreaming || plan.pieces.length > 0)

  const reveal = React.useRef<StreamReveal | null>(null)
  const settling = React.useRef(0)
  const onAllVisible = React.useCallback(() => {
    window.clearTimeout(settling.current)
    const { pieces } = planRef.current!
    if (selected.current || pieces.every((piece) => piece.begun === null)) return
    const newest = pieces.reduce((latest, piece) => Math.max(latest, piece.begun ?? 0), 0)
    settling.current = window.setTimeout(redraw, Math.max(0, newest + MOTION_TEXT_MS + 8 - performance.now()))
  }, [])

  const ending = !isStreaming
  const sync = React.useCallback(() => {
    const root = frame?.current
    if (!root) return
    if (reveal.current?.root !== root) {
      reveal.current?.stop()
      reveal.current = new StreamReveal(root, planRef.current!.fromNothing, onAllVisible)
    }
    reveal.current.sync(planRef.current!.pieces, planRef.current!.ready, ending)
  }, [frame, ending, onAllVisible])
  React.useLayoutEffect(() => {
    if (active) sync()
    else if (!paced) reveal.current?.showAll()
  })

  React.useEffect(() => {
    if (!active || plan.heldUntil === null) return
    // It may be over already when the page was busy. The next draw makes all of it visible, so this ends.
    const timer = window.setTimeout(redraw, Math.max(0, plan.heldUntil - performance.now()) + 1)
    return () => window.clearTimeout(timer)
  })

  // Code is drawn anew when its colours are ready, without a render of the message.
  React.useEffect(() => {
    const root = frame?.current
    if (!active || !root || typeof MutationObserver === "undefined") return
    const observer = new MutationObserver((changes) => {
      if (changes.some((change) => (change.target as Element).closest?.("[data-slot=code-block]"))) sync()
    })
    observer.observe(root, { childList: true, subtree: true })
    return () => observer.disconnect()
  }, [active, frame, sync, plan.length > 0])

  React.useEffect(() => {
    if (!active || typeof document === "undefined" || typeof document.getSelection !== "function") return
    const read = () => {
      const held = selected.current
      selected.current = holdsSelection(frame?.current ?? null)
      // What faded in under the selection turns into plain text once the reader lets go of it.
      if (held && !selected.current) redraw()
    }
    read()
    document.addEventListener("selectionchange", read)
    return () => {
      selected.current = false
      document.removeEventListener("selectionchange", read)
    }
  }, [active, frame])

  React.useEffect(
    () => () => {
      reveal.current?.stop()
      window.clearTimeout(settling.current)
    },
    []
  )

  const parts = React.useMemo(() => plan.parts(content), [plan, content, plan.length])
  return { parts, open: isStreaming, label: isStreaming && content.startsWith("](", plan.length), pieces: plan.pieces }
}
