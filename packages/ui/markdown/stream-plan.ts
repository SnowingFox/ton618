import { MOTION_TEXT_MS } from "../lib/motion"
import { laidEnd, pieceEnd, visualWidth, wholeEnd } from "./stream-cut"
import { StreamBlocks, type StreamPart } from "./stream-parts"

/** A piece of streamed text that fades in as one (TON-389). */
export interface StreamPiece {
  /** Offset of its first character. */
  start: number
  /** When its fade began (`performance.now()`), or null while it is laid out but not to be seen yet. */
  begun: number | null
  /** The elements that draw it: more than one when it reaches over a bold word, for example. */
  spans: Set<HTMLElement>
}

/** A word or link that is not finished waits this long for its end, from when its first character came. */
export const HOLD_MS = 250
/** A burst comes out over about this many frames, each with a piece of its own. */
const MAX_PIECES = 8
const FRAME_MS = 16
const SMALLEST_PIECE = 3
/** Text that comes in at once goes on screen line by line at least. */
const LARGEST_PIECE = 56
/** However much comes in at once. */
const MOST_AT_ONCE = 200

export interface StreamMode {
  streaming: boolean
  /** Off under reduced motion and in a hidden tab: everything is there at once. */
  paced: boolean
  /** The reader has selected text in here: its elements must stay as they are. */
  selected: boolean
}

/**
 * What a streaming message lays out, and in which pieces. All text is laid out as it arrives, also what
 * may not be seen yet, so a box around it knows where it is going; `StreamReveal` makes the pieces visible.
 * Knows no React and no DOM: time comes in as an argument.
 */
export class StreamPlan {
  /** What is laid out. */
  length: number
  /** What may become visible: less than `length` while a word or link is still coming. */
  ready: number
  pieces: readonly StreamPiece[] = []
  /** When each length of the text had arrived, for the part that is not shown yet. */
  private arrivals: { length: number; at: number; late?: boolean }[] = []
  private received: string
  private grewAt = 0
  private blocks = new StreamBlocks()
  /** Nothing was there when it was drawn first: all of it came in front of the reader. */
  readonly fromNothing: boolean

  constructor(content: string, fresh: boolean) {
    this.length = fresh ? 0 : content.length
    this.ready = this.length
    this.received = fresh ? "" : content
    this.fromNothing = this.length === 0
  }

  /** What is laid out, in parts that are parsed on their own. */
  parts(content: string): StreamPart[] {
    this.blocks.read(content)
    return this.blocks.parts(this.length)
  }

  update(content: string, { streaming, paced, selected }: StreamMode, now: number): void {
    if (content.length < this.length) {
      this.length = content.length
      this.ready = Math.min(this.ready, this.length)
      this.pieces = this.pieces.filter((piece) => piece.start < this.length)
    }
    if (content !== this.received) {
      this.arrivals.push({ length: content.length, at: now })
      this.received = content
    }
    if (!paced) {
      this.length = content.length
      this.ready = content.length
      this.pieces = this.pieces.length > 0 ? [] : this.pieces
      this.arrivals = []
      return
    }
    if (!selected && this.pieces[0] && settled(this.pieces[0], now)) this.pieces = this.pieces.filter((piece) => !settled(piece, now))
    if (this.ready < content.length) this.grow(content, streaming, now)
    // Space at the end is not something the reader waits for. In code it counts: it can be copied.
    const inCode = this.blocks.tail.kind === "code"
    const next = this.arrivals.findIndex((arrival) => (inCode ? arrival.length > this.ready : content.slice(this.ready, arrival.length).trim()))
    this.arrivals = next < 0 ? [] : this.arrivals.slice(next)
  }

  /** When what is held back has waited long enough, or null when nothing is. Asked for once: marks without a text stay out. */
  get heldUntil(): number | null {
    const first = this.arrivals[0]
    return first && !first.late ? first.at + HOLD_MS : null
  }

  private grow(content: string, streaming: boolean, now: number): void {
    this.blocks.read(content)
    const { tail } = this.blocks
    const first = this.arrivals[0]
    if (first && now >= first.at + HOLD_MS) first.late = true
    const late = first?.late === true
    const length = streaming ? Math.max(this.length, laidEnd(content, tail, late)) : content.length
    const ready = !streaming || late ? length : Math.max(this.ready, Math.min(length, wholeEnd(content, length, this.ready, tail)))
    if (ready <= this.ready && length <= this.length) return
    const frames = this.grewAt
      ? Math.min(MAX_PIECES, Math.max(2, Math.round((now - this.grewAt) / FRAME_MS)))
      : MAX_PIECES
    const waiting = visualWidth(content.slice(this.ready, ready))
    const size = Math.max(Math.min(LARGEST_PIECE, Math.max(SMALLEST_PIECE, waiting / frames)), waiting / MOST_AT_ONCE)
    const starts: number[] = []
    for (let at = this.ready; at < ready; at = pieceEnd(content, at, size, ready)) starts.push(at)
    // What is still coming is one piece, and stays the same one while it grows.
    if (length > ready) starts.push(ready)
    const known = new Map(this.pieces.map((piece) => [piece.start, piece]))
    this.pieces = [
      ...this.pieces.filter((piece) => piece.start < this.ready),
      ...starts.map((start) => known.get(start) ?? { start, begun: null, spans: new Set<HTMLElement>() }),
    ]
    if (ready > this.ready) this.grewAt = now
    this.ready = ready
    this.length = length
  }
}

/** Fully faded in: it can go back to plain text. */
function settled(piece: StreamPiece, now: number): boolean {
  return piece.begun !== null && now - piece.begun >= MOTION_TEXT_MS
}
