import { isEscaped, lineStartOf, type StreamTail } from "./stream-parts"

/**
 * How much of a streaming text is laid out and how much of it may be seen (TON-389). What comes is laid
 * out at once. Words and links wait for their end before they are seen, for a moment; code never waits.
 * Only marks that have no text of their own ("- ", "**", a link's address) are left out until it is there.
 * The Markdown parser says what the text ends in (`StreamTail`); these are only rules for prose.
 */

/** A line that so far holds only its marker: "-", "2.", "##", ">", "- [ ]", "---". */
const MARKER_ONLY_RE = /^\s*(?:(?:(?:[-*+]|\d{1,9}[.)]|#{1,6}|>)\s*)*(?:\[[ xX]?\]?\s*)?|[-*_=]{2,}\s*|=\s*)$/
/** The line under a table's first row. */
const DELIMITER_RE = /^\s*\|[\s|:-]*$/
/** The number of a list item, or just a number. */
const MAYBE_NUMBER_RE = /^\s*(?:[-*+>]\s+)*\d{1,9}$/
/** Scripts written without spaces between words: Chinese, Japanese, Thai, Lao, Tibetan, Burmese, Khmer. */
const NO_SPACES_RE = /[\u0E00-\u109F\u1780-\u17FF\u2E80-\u9FFF\uAC00-\uD7AF\uF900-\uFAFF\uFF00-\uFFEF\u{20000}-\u{3FFFF}]/u
/** Typographic punctuation often written adjacent to CJK without spaces (em-dash, ellipsis, smart quotes, middle dot). */
const BREAK_PUNCT_RE = /[\u00B7\u2014\u2018-\u201F\u2026]/
/** Belongs to the character before it. */
const JOINS_BEFORE_RE = /[\p{M}\p{Variation_Selector}\p{Emoji_Modifier}\u200D\uDC00-\uDFFF]/u
const WORD_RE = /[\p{L}\p{N}]/u
/** A longer run of characters is a path, an address or a hash, not a word that is about to end. */
const MAX_WORD = 20
/** Longer than this, an unfinished link is shown as it is. */
const MAX_UNFINISHED = 240

const isSpace = (c: string | undefined): boolean => c === " " || c === "\n" || c === "\t"
const isMark = (c: string | undefined): boolean => c === "*" || c === "_" || c === "~" || c === "`" || c === "\\"

interface Span {
  from: number
  /** Its end, or null while it is open. */
  to: number | null
  kind: "code" | "link" | "image"
  /** Where the label of an open link ends, or -1 while it goes on. */
  address: number
}

/** The links and inline code between `from` and `to`, an open one last. */
function spansIn(text: string, from: number, to: number): Span[] {
  const spans: Span[] = []
  for (let at = from; at < to; ) {
    const c = text[at]
    if (c === "\\") {
      at += 2
      continue
    }
    if (c === "`") {
      let run = 1
      while (text[at + run] === "`") run += 1
      const close = text.slice(at + run, to).search(new RegExp(`(?<!\`)\`{${run}}(?!\`)`))
      if (close < 0) return [...spans, { from: at, to: null, kind: "code", address: -1 }]
      spans.push({ from: at, to: at + run + close + run, kind: "code", address: -1 })
      at += run + close + run
      continue
    }
    const image = c === "!" && text[at + 1] === "["
    if (c === "[" || image) {
      const kind = image ? "image" : "link"
      const rest = text.slice(at, to)
      const whole = /^!?\[[^\]\n]*\]\([^)\n]*\)/.exec(rest)
      if (whole) {
        spans.push({ from: at, to: at + whole[0].length, kind, address: -1 })
        at += whole[0].length
        continue
      }
      const open = /^!?\[[^\]\n]*(\]\([^)\n]*|\])?$/.exec(rest)
      if (open) return [...spans, { from: at, to: null, kind, address: open[1] ? to - open[1].length : -1 }]
      at += image ? 2 : 1
      continue
    }
    at += 1
  }
  return spans
}

const ITALIC_RE = /\\.|`+[^`]*`+|!?\[[^\]]*\]\([^)]*\)|\*\*|__|~~|\*|_/g

/** Where italic text starts that is still open at the end of `text`, or -1. */
function openItalic(text: string): number {
  let open = -1
  let by = ""
  for (const match of text.matchAll(ITALIC_RE)) {
    const mark = match[0]
    if (mark !== "*" && mark !== "_") continue
    const before = text[match.index - 1]
    const after = text[match.index + 1]
    if (open >= 0 && by === mark && !isSpace(before)) open = -1
    else if (open < 0 && after !== undefined && !isSpace(after) && (before === undefined || !/\w/.test(before))) [open, by] = [match.index, mark]
  }
  return open
}

/** `at` without the spaces and marks before it: they show nothing, or not yet what they mean. */
function bare(text: string, at: number): number {
  const lineStart = lineStartOf(text, text.length)
  let end = at
  while (end > 0 && (isSpace(text[end - 1]) || (end > lineStart && isMark(text[end - 1]) && !isEscaped(text, end - 1)))) end -= 1
  return end
}

/** The end of `text` without spaces, and without marks that open something or are half of a pair. */
function textEnd(text: string, from: number): number {
  const run = /([*_~`])\1*$/.exec(text.slice(lineStartOf(text, text.length)))
  if (!run) return bare(text, text.length)
  const { 0: marks, 1: mark } = run
  const before = text.slice(from, text.length - marks.length)
  const closes = !isSpace(before.at(-1) ?? " ") && new RegExp(`(?<![\\\\\\${mark}])\\${mark}{${marks.length}}(?!\\${mark})`).test(before)
  return closes ? text.length : bare(text, text.length)
}

/**
 * How much of `text` is laid out: all of it but marks at its end that have no text yet, and a code line
 * that is not finished. `late`: what is left out has waited long enough.
 */
export function laidEnd(text: string, tail: StreamTail, late: boolean): number {
  const lineStart = lineStartOf(text, text.length)
  const line = text.slice(lineStart)
  if (tail.kind === "code") {
    const opening = /[`~]/.test(text[tail.start]!) && text.indexOf("\n", tail.start) < 0
    if (opening) return bare(text, lineStart)
    return late || !line.trim() ? text.length : lineStart
  }
  if (line.trim() && (MARKER_ONLY_RE.test(line) || (tail.kind === "prose" && DELIMITER_RE.test(line)))) return bare(text, lineStart)
  const open = spansIn(text, Math.max(lineStart, tail.start), text.length).at(-1)
  if (open?.to === null && text.length - open.from < MAX_UNFINISHED) {
    if (open.kind === "image") return bare(text, open.from)
    if (open.address > open.from + 1) return open.address
  }
  return textEnd(text, tail.start)
}

/** How much of the `laid` text is whole words and things. What was seen `from` the start already stays. */
export function wholeEnd(text: string, laid: number, from: number, tail: StreamTail): number {
  if (tail.kind === "code") return laid
  const lineStart = lineStartOf(text, laid)
  const line = text.slice(lineStart, laid)
  const ended = laid < text.length && text.indexOf("\n", laid) >= 0
  if (/^\s*\|/.test(line) && !(ended && tail.kind === "cell")) return bare(text, lineStart)
  if (!ended && MAYBE_NUMBER_RE.test(line)) return bare(text, lineStart)
  let cut = laid === text.length ? bare(text, lastWordEnd(text, lineStart, laid)) : laid
  for (const span of spansIn(text, Math.max(lineStart, tail.start), text.length)) {
    if (cut <= span.from) break
    if (span.to !== null) cut = Math.min(laid, Math.max(cut, span.to))
    // Once it is seen unfinished, its words come like any others.
    else if (span.from >= from && !text.startsWith("](", span.address) && text.length - span.from < MAX_UNFINISHED) cut = bare(text, span.from)
  }
  // "_config" may be a name or the start of italic text: only its end can tell.
  const start = Math.min(tail.start, cut)
  let italic = openItalic(text.slice(start, cut))
  for (let end = cut + 1; italic >= 0 && end <= laid && isMark(text[end - 1]); end += 1) {
    if (openItalic(text.slice(start, end)) >= 0) continue
    cut = end
    italic = -1
  }
  return italic >= 0 && start + italic >= from ? bare(text, start + italic) : cut
}

/** The end of the last word before `end`, or `end` itself when nothing says that a word goes on there. */
function lastWordEnd(text: string, lineStart: number, end: number): number {
  let start = end
  while (
    start > lineStart &&
    !isSpace(text[start - 1]) &&
    !NO_SPACES_RE.test(text[start - 1]!) &&
    !BREAK_PUNCT_RE.test(text[start - 1]!)
  ) {
    start -= 1
  }
  const word = text.slice(start, end)
  return word.length > MAX_WORD || word.includes("/") ? end : start
}

function cutsAt(text: string, at: number): boolean {
  const before = text[at - 1]
  const after = text[at]
  if (after === undefined) return true
  if (JOINS_BEFORE_RE.test(after) || before === "\u200D") return false
  return (
    isSpace(after) ||
    isSpace(before) ||
    NO_SPACES_RE.test(after) ||
    BREAK_PUNCT_RE.test(after) ||
    (before !== undefined && (NO_SPACES_RE.test(before) || BREAK_PUNCT_RE.test(before)))
  )
}

/** Visual weight of a slice: CJK ideographs are ~2x wider than Latin letters, so pacing treats them evenly. */
export function visualWidth(text: string): number {
  let width = 0
  for (const ch of text) width += NO_SPACES_RE.test(ch) ? 2 : 1
  return width
}

/** The end of the piece of text that starts at `from`: about `size` visual units, up to `ready`. */
export function pieceEnd(text: string, from: number, size: number, ready: number): number {
  const target = Math.max(1, Math.round(size))
  let end = from
  let width = 0
  while (end < ready && width < target) {
    width += NO_SPACES_RE.test(text[end]!) ? 2 : 1
    end += 1
  }
  if (end === from && end < ready) end += 1
  while (end < ready && !(cutsAt(text, end) && WORD_RE.test(text.slice(from, end)))) end += 1
  return end
}
