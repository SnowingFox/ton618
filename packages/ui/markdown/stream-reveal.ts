import { followerOf, type ContentFollower } from "../lib/follow-content"
import { MOTION_TEXT_EASE_CSS, MOTION_TEXT_MS } from "../lib/motion"
import { visualWidth } from "./stream-cut"
import type { StreamPiece } from "./stream-plan"

/** How far the visible text stays behind the arriving one, so bursts come out as an even flow. */
const CATCH_UP_MS = 72
/** After the last delta everything that is left becomes visible within this long. */
const FINISH_MS = 150
/** Never slower than this (visual units per ms). */
const MIN_RATE = 0.08
/** A long word may take this much from the ones after it (visual units). */
const MAX_DEBT = 4

const FRAME_MS = 16
/** What waits longer than this has become visible by itself (`.sd-fade-wait`). */
const LATE_MS = 800

const WAITING = "sd-fade-wait"
/** Drawn around the text: they appear with the first thing in them. */
const FRAMES = "li, tr, blockquote, [data-slot=markdown-table], [data-slot=code-block]"
/** Everything that would pop: text, what is drawn around it, and what has no text. */
const UNITS = `.${WAITING}, ${FRAMES}, hr, img, .line`

interface Unit {
  /** What it draws: several when it reaches from one paragraph into the next. All of it needs room. */
  els: HTMLElement[]
  chars: number
  frames: HTMLElement[]
  begin: (now: number) => void
}

function show(el: HTMLElement): void {
  el.classList.remove(WAITING)
  if (!el.className) el.removeAttribute("class")
}

function fade(el: HTMLElement, elapsed: number): void {
  show(el)
  if (elapsed < MOTION_TEXT_MS && typeof el.animate === "function") {
    el.animate([{ opacity: 0 }, { opacity: 1 }], { duration: MOTION_TEXT_MS, easing: MOTION_TEXT_EASE_CSS }).currentTime = elapsed
  }
}

/**
 * Makes the laid-out text of a streaming message visible, in the order of the document and at an even
 * pace (TON-389). Inside a box that follows its content, a word begins to fade in only when the box
 * reaches it, so the box always contains its text. Works on the elements directly: a frame costs no
 * render, and nothing runs once everything is visible.
 */
export class StreamReveal {
  private known: WeakSet<Element> | null = null
  /** When each line of a code block began, by its place: the block is drawn anew with its colours. */
  private lines = new WeakMap<Element, (number | null)[]>()
  private queue: Unit[] = []
  /** Since when an element waits. */
  private waiting = new WeakMap<Element, number>()
  private last: { els: readonly HTMLElement[]; at: number } = { els: [], at: 0 }
  private frame = 0
  private stepped = 0
  private credit = 0
  private finishRate = 0
  private ending = false

  /** `fromNothing`: the message began empty, so nothing in it was there before. */
  constructor(readonly root: HTMLElement, fromNothing: boolean, private readonly onAllVisible: () => void) {
    if (fromNothing) this.known = new WeakSet()
  }

  /** After each change of the document. What was there the first time and has no piece is just there. */
  sync(pieces: readonly StreamPiece[], ready: number, ending: boolean): void {
    const now = performance.now()
    this.ending = ending
    followerOf(this.root)?.contentChanged()
    this.collect(pieces.filter((piece) => piece.start < ready), now)
    this.contain()
    if (this.queue.length > 0) this.frame ||= requestAnimationFrame(this.step)
    else if (!this.frame) this.onAllVisible()
  }

  stop(): void {
    cancelAnimationFrame(this.frame)
    this.frame = 0
  }

  /** Reduced motion or a hidden tab: everything is there at once. */
  showAll(): void {
    this.stop()
    this.queue = []
    for (const el of this.root.querySelectorAll<HTMLElement>(`.${WAITING}`)) show(el)
    this.known = null
  }

  private collect(pieces: readonly StreamPiece[], now: number): void {
    const first = this.known === null
    const known = (this.known ??= new WeakSet())
    const pieceOf = new Map<Element, StreamPiece>()
    for (const piece of pieces) if (piece.begun === null) for (const span of piece.spans) pieceOf.set(span, piece)
    const queue: Unit[] = []
    const unitOf = new Map<StreamPiece, Unit>()
    let frames: HTMLElement[] = []
    let code: Element | null = null
    let times: (number | null)[] = []
    let place = 0
    const wait = (unit: Omit<Unit, "frames">): Unit => {
      const added = { ...unit, frames }
      queue.push(added)
      frames = []
      return added
    }
    for (const el of this.root.querySelectorAll<HTMLElement>(UNITS)) {
      if (el.classList.contains(WAITING) && !this.waiting.has(el)) this.waiting.set(el, now)
      const piece = pieceOf.get(el)
      if (piece) {
        const chars = visualWidth(el.textContent ?? "")
        const unit = unitOf.get(piece)
        if (!unit) {
          unitOf.set(piece, wait({ els: [el], chars, begin: (at) => this.beginPiece(piece, at) }))
          continue
        }
        // Over a bold word or into the next list item: it begins as one.
        unit.els.push(el)
        unit.chars += chars
        unit.frames = [...unit.frames, ...frames]
        frames = []
        continue
      }
      if (el.localName === "span" && !el.classList.contains("line") && !el.matches(FRAMES)) {
        // A word that is still coming: what is drawn around it waits with it.
        frames = []
        continue
      }
      if (el.classList.contains("line")) {
        // Counted on the way, not looked up among its siblings: a block can have thousands of lines.
        if (el.parentElement !== code) {
          code = el.parentElement
          place = 0
          times = this.timesOf(el.closest("[data-slot=code-block]") ?? this.root)
        }
        const index = place++
        const own = times
        if (known.has(el)) continue
        if (first) own[index] = Number.NEGATIVE_INFINITY
        const begun = own[index] ?? null
        if (begun !== null) {
          known.add(el)
          fade(el, now - begun)
          continue
        }
        el.classList.add(WAITING)
        wait({ els: [el], chars: el.textContent!.length, begin: (at) => this.beginBlock(el, (own[index] = at)) })
        continue
      }
      const isCode = el.matches("[data-slot=code-block]")
      // Without colours it has no lines. The ones it shows are not new when the colours come.
      const plain = isCode && !el.querySelector(".line") ? el.querySelector("pre")!.textContent!.split("\n").length : 0
      const begins = (at: number) => {
        this.beginBlock(el, at)
        for (let line = 0, own = this.timesOf(el); line < plain; line += 1) own[line] ??= at
      }
      if (known.has(el) || (first && !el.querySelector(`.${WAITING}`))) {
        known.add(el)
        for (let line = 0, own = plain ? this.timesOf(el) : []; line < plain; line += 1) own[line] ??= first ? Number.NEGATIVE_INFINITY : now
        continue
      }
      el.classList.add(WAITING)
      if (!plain && el.matches(FRAMES)) frames.push(el)
      else wait({ els: [el], chars: plain ? el.querySelector("pre")!.textContent!.length : 1, begin: begins })
    }
    // Frames with nothing in them yet.
    for (const el of frames) queue.push({ els: [el], frames: [], chars: 1, begin: (at) => this.beginBlock(el, at) })
    this.queue = queue
    // A piece that draws nothing (a link's address) is over as soon as it is its turn.
    const next = pieces.findIndex((piece) => piece.begun === null && piece.spans.size > 0)
    for (const piece of next < 0 ? pieces : pieces.slice(0, next)) piece.begun ??= now
  }

  private timesOf(block: Element): (number | null)[] {
    const times = this.lines.get(block) ?? []
    this.lines.set(block, times)
    return times
  }

  private beginPiece(piece: StreamPiece, now: number): void {
    piece.begun ??= now
    for (const span of piece.spans) {
      if (this.isLate(span, now)) show(span)
      else span.className = "sd-fade-in"
    }
  }

  private beginBlock(el: HTMLElement, now: number): void {
    this.known!.add(el)
    if (this.isLate(el, now)) show(el)
    else fade(el, performance.now() - now)
  }

  /** It is visible already: another fade would make it blink. */
  private isLate(el: Element, now: number): boolean {
    return now - (this.waiting.get(el) ?? now) >= LATE_MS
  }

  private begin(unit: Unit, now: number): void {
    for (const el of unit.frames) this.beginBlock(el, now)
    unit.begin(now)
    this.last = { els: unit.els, at: now }
  }

  /** Text that is visible may have moved with the change (its line broke elsewhere): the box goes along. */
  private contain(): void {
    const box = followerOf(this.root)
    for (const el of this.last.els) if (el.isConnected) box?.include(el, this.last.at)
  }

  private step = (): void => {
    const now = performance.now()
    const elapsed = this.stepped ? Math.min(64, now - this.stepped) : FRAME_MS
    this.stepped = now
    const waiting = this.queue.reduce((sum, unit) => sum + unit.chars, 0)
    // At the end one steady speed: slowing down towards the last word would drag it out.
    if (!this.ending) this.finishRate = 0
    else if (!this.finishRate) {
      this.finishRate = waiting / FINISH_MS
      this.credit = Math.max(0, this.credit)
    }
    this.credit += elapsed * Math.max(MIN_RATE, this.finishRate || waiting / CATCH_UP_MS)
    const box: ContentFollower | null = followerOf(this.root)
    while (this.queue[0] && this.credit >= 1) {
      const unit = this.queue[0]
      if (box && !unit.els.every((el) => box.reaches(el))) {
        // What it could have shown by now follows as soon as there is room.
        this.credit = Math.min(this.credit, unit.chars + 1)
        break
      }
      this.queue.shift()
      this.credit = Math.max(-MAX_DEBT, this.credit - unit.chars)
      this.begin(unit, now)
    }
    if (this.queue.length > 0) {
      this.frame = requestAnimationFrame(this.step)
      return
    }
    this.frame = 0
    this.stepped = 0
    this.credit = 0
    this.finishRate = 0
    this.onAllVisible()
  }
}
