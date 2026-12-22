import { CodeScan, CONTAINER_RE, FENCE_RE, FENCE_START_RE, QUOTE_RE, lineStartOf } from "./stream-code"

/**
 * How much of a streaming text can be shown (TON-389). Words come whole, and what reads differently
 * once the rest is there (a link, inline code, a table row, a code line) waits for it, but never
 * longer than one deadline: with `late` everything a reader could see is shown. Only markup that has
 * no text of its own ("- ", "**", a link's address) can wait longer.
 */

/**
 * `whole`: finished words and things only. `letters`: also the letters of a word that is still coming.
 * `late`: the oldest held character waited long enough.
 */
export type StreamWait = "whole" | "letters" | "late" | "done"

const TABLE_RE = /^ {0,3}\|/
const DELIMITER_RE = /^[\s|:-]*$/
/** A line that so far holds only its marker: "-", "2.", "##", ">", "- [ ]", "---". */
const MARKER_ONLY_RE = /^\s*(?:(?:(?:[-*+]|\d{1,9}[.)]|#{1,6}|>)\s*)*(?:\[[ xX]?\]?\s*)?|[-*_=]{2,}\s*|=\s*)$/
/** The number of a list item, or just a number. */
const MAYBE_NUMBER_RE = /^\s*(?:[-*+>]\s+)*\d{1,9}$/
/** Scripts written without spaces between words: Chinese, Japanese, Thai, Lao, Tibetan, Burmese, Khmer. */
const NO_SPACES_RE = /[\u0E00-\u109F\u1780-\u17FF\u2E80-\u9FFF\uAC00-\uD7AF\uF900-\uFAFF\uFF00-\uFFEF\u{20000}-\u{3FFFF}]/u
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
  /** Where an open link's address starts, or -1 while its label is not finished. */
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
      if (open) return [...spans, { from: at, to: null, kind, address: open[1]?.startsWith("](") ? to - open[1].length : -1 }]
      at += image ? 2 : 1
      continue
    }
    at += 1
  }
  return spans
}

interface OpenMark {
  mark: string
  at: number
}

const EMPHASIS_RE = /\\.|`+[^`]*`+|!?\[[^\]]*\]\([^)]*\)|\*\*|__|~~|\*|_/g

/** The bold, struck and italic text that is still open at the end of `text`, outermost first. */
function openEmphasis(text: string): OpenMark[] {
  const open: OpenMark[] = []
  for (const match of text.matchAll(EMPHASIS_RE)) {
    const mark = match[0]
    if (!/^(?:\*\*|__|~~|\*|_)$/.test(mark)) continue
    const before = text[match.index - 1]
    const after = text[match.index + mark.length]
    if (open.at(-1)?.mark === mark && before !== undefined && !isSpace(before)) open.pop()
    else if (after !== undefined && !isSpace(after) && (before === undefined || !/\w/.test(before))) open.push({ mark, at: match.index })
  }
  return open
}

/** How many table lines stand right above the line that starts at `lineStart`: none, one or more (2). */
function tableLinesAbove(text: string, lineStart: number): number {
  let lines = 0
  for (let start = lineStart; start > 0 && lines < 2; lines += 1) {
    const previous = lineStartOf(text, start - 1)
    if (!TABLE_RE.test(text.slice(previous, start))) break
    start = previous
  }
  return lines
}

/** How much of `text` can be shown now, never less than `from`. */
export function readyTo(text: string, from: number, wait: StreamWait, code = new CodeScan()): number {
  if (wait === "done") return text.length
  const late = wait === "late"
  const lineStart = lineStartOf(text, text.length)
  const line = text.slice(lineStart)
  /** `at` without the spaces and marks before it: they show nothing, or not yet what they mean. */
  const bare = (at: number): number => {
    let end = at
    while (end > 0 && (isSpace(text[end - 1]) || (end > lineStart && isMark(text[end - 1])))) end -= 1
    return end
  }
  const hold = (at: number): number => Math.max(from, bare(at))

  if (code.openAt(text, lineStart)) {
    if (!line.trim()) return text.length
    return late && !FENCE_START_RE.test(line.replace(QUOTE_RE, "")) ? text.length : Math.max(from, lineStart)
  }
  if (line.trim() && code.isIndented(text, lineStart, line)) return late ? text.length : hold(lineStart)
  // The end of its line makes it a block, with its Copy button.
  if (!line.trim() && code.followsIndented(text, lineStart)) return text.length
  const inner = line.replace(CONTAINER_RE, "")
  if (FENCE_RE.test(inner) || FENCE_START_RE.test(inner)) return hold(lineStart)

  if (!line && lineStart > 0) {
    // A table's first line alone would be a line of text with bars.
    const previous = lineStartOf(text, lineStart - 1)
    if (!late && TABLE_RE.test(text.slice(previous, lineStart)) && tableLinesAbove(text, previous) === 0) return hold(previous)
  } else if (TABLE_RE.test(line)) {
    const above = tableLinesAbove(text, lineStart)
    if (above === 1 && DELIMITER_RE.test(line)) return hold(lineStart)
    if (!late && above !== 1 && lineStart >= from) return hold(lineStart)
  }
  if (line.trim() && (MARKER_ONLY_RE.test(line) || (!late && MAYBE_NUMBER_RE.test(line)))) return hold(lineStart)

  let cut = bare(text.length)
  if (wait === "whole" && cut === text.length) cut = bare(lastWordEnd(text, lineStart, cut))
  for (const span of spansIn(text, lineStart, text.length)) {
    if (cut <= span.from) break
    // Once it is shown unfinished, its words come like any others.
    const begun = span.from < from
    if (span.to !== null) cut = Math.max(cut, span.to)
    else if (span.kind === "code") cut = begun || (late && WORD_RE.test(text.slice(span.from, cut))) ? cut : bare(span.from)
    else if (text.length - span.from >= MAX_UNFINISHED) break
    else if (span.address < 0) cut = late || begun ? cut : bare(span.from)
    else cut = span.kind === "link" && span.address > span.from + 1 ? span.address : bare(span.from)
  }
  const start = code.proseStart(text, lineStart, line)
  const italicAt = (end: number): number | null => openEmphasis(text.slice(start, end)).find(({ mark }) => mark.length === 1)?.at ?? null
  let italic = italicAt(cut)
  // The mark that ends it may be among the last characters: then it is whole.
  for (let end = cut + 1; italic !== null && end <= text.length && isMark(text[end - 1]); end += 1) {
    if (italicAt(end) !== null) continue
    cut = end
    italic = null
  }
  // "_config" may be a name or the start of italic text: only its end can tell.
  if (!late && italic !== null && start + italic >= from) cut = bare(start + italic)
  if (cut > lineStart && MARKER_ONLY_RE.test(text.slice(lineStart, cut))) cut = bare(lineStart)
  return Math.max(from, cut)
}

/** The end of the last word before `end`, or `end` itself when nothing says that a word goes on there. */
function lastWordEnd(text: string, lineStart: number, end: number): number {
  let start = end
  while (start > lineStart && !isSpace(text[start - 1]) && !NO_SPACES_RE.test(text[start - 1]!)) start -= 1
  const word = text.slice(start, end)
  return word.length > MAX_WORD || word.includes("/") ? end : start
}

function cutsAt(text: string, at: number): boolean {
  const before = text[at - 1]
  const after = text[at]
  if (after === undefined) return true
  if (JOINS_BEFORE_RE.test(after) || before === "\u200D") return false
  return isSpace(after) || isSpace(before) || NO_SPACES_RE.test(after) || (before !== undefined && NO_SPACES_RE.test(before))
}

/** The end of the piece of text that starts at `from`: about `size` characters, up to `ready`. */
export function pieceEnd(text: string, from: number, size: number, ready: number, code = new CodeScan()): number {
  let cut = Math.min(ready, from + Math.max(1, Math.round(size)))
  while (cut < ready && !(cutsAt(text, cut) && WORD_RE.test(text.slice(from, cut)))) cut += 1
  if (cut >= ready) return ready
  const lineStart = lineStartOf(text, cut)
  const newline = text.indexOf("\n", cut - 1)
  const lineEnd = newline < 0 ? text.length : newline
  const opened = FENCE_RE.exec(text.slice(lineStart, lineEnd).replace(CONTAINER_RE, ""))?.[1]
  if (opened || code.openAt(text, lineStart)) {
    // Code fades line by line on its own, so all of it is one piece.
    let end = lineEnd + 1
    while (end < ready && code.openAt(text, end)) end = (text.indexOf("\n", end) + 1 || text.length + 1)
    return Math.min(ready, end)
  }
  if (TABLE_RE.test(text.slice(lineStart, lineEnd))) return Math.min(ready, lineEnd + 1)
  const span = spansIn(text, lineStart, lineEnd).find(({ from: start, to }) => start < cut && (to === null || cut < to))
  return span ? Math.min(ready, span.to ?? lineEnd) : cut
}

/**
 * What has to follow the shown text so that it looks as it will once the rest is there: the end of
 * bold text, inline code or a link's label, or the line that makes a table of its first row. `next` is
 * what follows in the message. Adds only behind the text, so offsets stay valid, and never in a code
 * block: what is in there is taken literally, on screen and by the Copy button.
 */
export function closeOpenMarks(text: string, next: string, code = new CodeScan()): string {
  const lineStart = lineStartOf(text, text.length)
  const line = text.slice(lineStart)
  if (code.openAt(text, lineStart) || FENCE_RE.test(line.replace(CONTAINER_RE, "")) || code.isIndented(text, lineStart, line)) return ""
  const start = code.proseStart(text, lineStart, line)
  const last = text.slice(start)
  const inlineCode = spansIn(last, 0, last.length).find(({ kind, to }) => kind === "code" && to === null)
  const prose = inlineCode ? last.slice(0, inlineCode.from) : last
  const close = openEmphasis(prose).filter(({ mark }) => mark.length === 2)
  const label = next.startsWith("](") && !inlineCode ? prose.lastIndexOf("[") : -1
  if (label >= 0 && !prose.includes("]", label)) close.push({ mark: "]()", at: label })
  let closing = inlineCode ? /^`+/.exec(last.slice(inlineCode.from))![0] : ""
  for (const { mark } of close.sort((a, b) => b.at - a.at)) closing += mark
  if (TABLE_RE.test(last) && tableLinesAbove(text, start) === 0) {
    const cells = last.trim().replace(/^\||\|$/g, "").split(/(?<!\\)\|/).length
    closing += `\n|${" --- |".repeat(cells)}`
  }
  return closing
}
