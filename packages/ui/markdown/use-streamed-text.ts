import * as React from "react"
import { MOTION_TEXT_MS, prefersReducedMotion } from "../lib/motion"
import { streamCut } from "./stream-cut"
import { pieceSettled, type StreamPiece } from "./stream-fade"

/** How far the shown text stays behind the arriving one, so bursts come out as an even flow. */
const CATCH_UP_MS = 90
/** After the last delta everything that is left follows within this long, however much it is. */
const FINISH_MS = 160
/** Never slower than this (characters per ms). */
const MIN_RATE = 0.06
/** A word or link that is not finished waits this long for its end. */
const HOLD_MS = 260
/** Further behind than this (a tab that slept), the text just appears. */
const JUMP_CHARS = 1600

const NO_PIECES: readonly StreamPiece[] = []

interface Shown {
  length: number
  pieces: readonly StreamPiece[]
}

export interface StreamedText {
  text: string
  /** Pieces still fading in, oldest first. */
  pieces: readonly StreamPiece[]
  /** More text is coming, or is still being shown. */
  growing: boolean
}

/** A reply that has just begun shows its first words at once, already fading in; other text is just there. */
function shownAtMount(content: string, fresh: boolean): Shown {
  if (!fresh || content.length === 0 || prefersReducedMotion()) return { length: content.length, pieces: NO_PIECES }
  return { length: streamCut(content, 0, 1, true), pieces: [{ start: 0, at: performance.now() }] }
}

/** The reader has selected text in here: its nodes must stay as they are. */
function holdsSelection(el: HTMLElement | null): boolean {
  const selection = document.getSelection()
  if (!el || !selection || selection.isCollapsed) return false
  return [selection.anchorNode, selection.focusNode].some((node) => node && el.contains(node))
}

/**
 * The part of a streamed message on screen (TON-389): bursts of deltas come out as an even flow of
 * whole words, each a piece that fades in, and the rest follows quickly when the stream ends. Text
 * that was there at mount shows at once unless it is `fresh` (it arrived just now), as does everything
 * under reduced motion or in a hidden tab.
 *
 * Those cases are derived during render, never set from the effect: the effect runs on every delta,
 * and a synchronous setState there chains one nested update per streamed event until React throws
 * "Maximum update depth exceeded" (TON-95). Only the paced steps set state, outside React's commit,
 * and nothing runs once the text is complete and has faded in.
 */
export function useStreamedText(
  content: string,
  isStreaming: boolean,
  { fresh = false, frame }: { fresh?: boolean; frame?: React.RefObject<HTMLElement | null> } = {},
): StreamedText {
  const [shown, setShown] = React.useState<Shown>(() => shownAtMount(content, fresh && isStreaming))
  // Once a message has streamed, its end is shown by the same steps.
  const streamed = React.useRef(false)
  if (isStreaming) streamed.current = true
  const paced = streamed.current && !prefersReducedMotion() && !(typeof document !== "undefined" && document.hidden)
  // Text shown in full while pacing was off stays shown when pacing resumes.
  const inFull = React.useRef(paced ? shown.length : content.length)
  if (!paced) inFull.current = content.length
  const length = paced ? Math.min(Math.max(shown.length, inFull.current), content.length) : content.length
  const pieces = paced && shown.length <= content.length ? shown.pieces : NO_PIECES

  const live = React.useRef({ content, isStreaming, length, pieces, budget: 0, last: 0, arrived: 0, finishRate: 0 })
  if (live.current.content !== content) live.current.arrived = performance.now()
  Object.assign(live.current, { content, isStreaming, length, pieces })

  // One loop at a time, kept running across deltas (TON-43): restarting it on every delta starved
  // it whenever deltas came faster than frames.
  const frameId = React.useRef(0)
  const timer = React.useRef(0)
  const stop = React.useCallback(() => {
    cancelAnimationFrame(frameId.current)
    clearTimeout(timer.current)
    frameId.current = 0
  }, [])

  /** Kept from its event: asking for it makes the browser lay out the page, and `step` runs on every frame. */
  const selected = React.useRef(false)

  const step = React.useCallback(() => {
    const s = live.current
    frameId.current = 0
    const now = performance.now()
    const elapsed = s.last ? Math.min(64, now - s.last) : 16
    s.last = now
    const waiting = s.content.length - s.length
    let next = s.length
    let held = false
    if (waiting > JUMP_CHARS) {
      next = s.content.length
    } else if (waiting > 0) {
      // At the end one steady speed: slowing down towards the last word would drag it out.
      if (s.isStreaming) s.finishRate = 0
      else s.finishRate ||= waiting / FINISH_MS
      s.budget += elapsed * Math.max(MIN_RATE, s.finishRate || waiting / CATCH_UP_MS)
      if (s.budget >= 1) {
        const done = !s.isStreaming || now - s.arrived >= HOLD_MS
        next = streamCut(s.content, s.length, s.length + Math.floor(s.budget), done)
        held = next === s.length
        s.budget = held ? 1 : Math.max(-24, s.budget - (next - s.length))
      }
    }
    // Faded pieces become plain text again, but never under the reader's selection.
    const settle = s.pieces.length > 0 && pieceSettled(s.pieces[0]!, now) && !selected.current
    if (next !== s.length || settle) {
      const kept = settle ? s.pieces.filter((piece) => !pieceSettled(piece, now)) : s.pieces
      const fresh = next > s.length && waiting <= JUMP_CHARS ? [{ start: s.length, at: now }] : []
      const after: Shown = { length: next, pieces: kept.length + fresh.length > 0 ? [...kept, ...fresh] : NO_PIECES }
      Object.assign(s, after)
      setShown(after)
    }
    if (s.length < s.content.length) {
      if (held) timer.current = window.setTimeout(step, Math.max(16, s.arrived + HOLD_MS - now))
      else frameId.current = requestAnimationFrame(step)
      return
    }
    s.last = 0
    s.budget = 0
    const newest = s.pieces.at(-1)
    if (newest && !pieceSettled(newest, now)) timer.current = window.setTimeout(step, newest.at + MOTION_TEXT_MS - now + 8)
  }, [])

  React.useEffect(() => {
    if (!paced) {
      stop()
      return
    }
    if (frameId.current || live.current.length >= content.length) return
    clearTimeout(timer.current)
    frameId.current = requestAnimationFrame(step)
  }, [content, isStreaming, paced, step, stop])
  React.useEffect(() => stop, [stop])
  const watching = paced && (isStreaming || pieces.length > 0)
  React.useEffect(() => {
    if (!watching || typeof document === "undefined" || typeof document.getSelection !== "function") return
    const read = () => {
      const held = selected.current
      selected.current = holdsSelection(frame?.current ?? null)
      // What faded in under the selection turns into plain text once the reader lets go of it.
      if (!held || selected.current || frameId.current) return
      clearTimeout(timer.current)
      frameId.current = requestAnimationFrame(step)
    }
    read()
    document.addEventListener("selectionchange", read)
    return () => {
      selected.current = false
      document.removeEventListener("selectionchange", read)
    }
  }, [watching, frame, step])

  return {
    text: length >= content.length ? content : content.slice(0, length),
    pieces,
    growing: isStreaming || length < content.length,
  }
}
