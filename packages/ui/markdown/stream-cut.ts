/**
 * Where streamed text may be cut (TON-389). Text appears in whole words, so a word is never split
 * between two fading pieces, and never in the middle of something that reads differently once the
 * rest is there: a link, inline code, a list marker, a table row, a code line.
 */

const FENCE_RE = /^\s*(`{3,}|~{3,})/
const TABLE_RE = /^\s*\|/
/** A line that so far holds only its marker: "-", "2.", "##", ">", "- [ ]", "---". */
const MARKER_ONLY_RE = /^\s*(?:(?:(?:[-*+]|\d{1,9}[.)]|#{1,6}|>)\s*)*(?:\[[ xX]?\]?\s*)?|[-*_=]{2,}\s*)$/
const CJK_RE = /[\u2E80-\u9FFF\uAC00-\uD7AF\uF900-\uFAFF\uFF00-\uFFEF]/
const LINK_RE = /!?\[[^\]\n]*\]\([^)\n]*\)/y
const OPEN_LINK_RE = /!?\[[^\]\n]*(?:\](?:\([^)\n]*)?)?$/y
/** Longer than this, an unfinished link or code span is shown as it is. */
const MAX_UNFINISHED = 240

const isSpace = (c: string | undefined): boolean => c === " " || c === "\n" || c === "\t"

/** A word ends before `at`. The end of the text counts only when nothing more will come. */
function wordEndsAt(text: string, at: number, done: boolean): boolean {
  if (at >= text.length) return done || isSpace(text[at - 1]) || CJK_RE.test(text[at - 1] ?? "")
  return isSpace(text[at]) || isSpace(text[at - 1]) || CJK_RE.test(text[at]!) || CJK_RE.test(text[at - 1]!)
}

function wordCut(text: string, from: number, want: number, done: boolean): number {
  for (let at = Math.max(want, from + 1); at <= text.length; at += 1) if (wordEndsAt(text, at, done)) return at
  for (let at = Math.min(want, text.length) - 1; at > from; at -= 1) if (wordEndsAt(text, at, done)) return at
  return from
}

/** The code fence that is open before `end`, or null. */
function openFence(text: string, end: number): string | null {
  let fence: string | null = null
  let at = 0
  while (at < end) {
    const next = text.indexOf("\n", at)
    const line = text.slice(at, next < 0 ? end : next)
    const mark = FENCE_RE.exec(line)?.[1]
    if (mark && fence === null) fence = mark
    else if (mark && fence && mark[0] === fence[0] && mark.length >= fence.length && line.trim() === mark) fence = null
    if (next < 0) break
    at = next + 1
  }
  return fence
}

/** The unfinished or whole link / code span of the line that `cut` falls into. */
function spanAround(text: string, lineStart: number, lineEnd: number, cut: number): { from: number; to: number | null } | null {
  let at = lineStart
  while (at < cut) {
    const c = text[at]
    if (c === "\\") {
      at += 2
      continue
    }
    if (c === "`") {
      let run = 1
      while (text[at + run] === "`") run += 1
      const close = text.slice(at + run, lineEnd).search(new RegExp(`(?<!\`)\`{${run}}(?!\`)`))
      if (close < 0) return { from: at, to: null }
      const to = at + run + close + run
      if (cut < to) return { from: at, to }
      at = to
      continue
    }
    if (c === "[" || (c === "!" && text[at + 1] === "[")) {
      LINK_RE.lastIndex = at
      const whole = LINK_RE.exec(text)
      if (whole) {
        const to = at + whole[0].length
        if (cut < to) return { from: at, to }
        at = to
        continue
      }
      OPEN_LINK_RE.lastIndex = at
      if (lineEnd === text.length && OPEN_LINK_RE.test(text)) return { from: at, to: null }
    }
    at += 1
  }
  return null
}

/**
 * The next cut at or after `want`, or `from` when what comes next has to wait for more text. With
 * `done` nothing more will come (or it was waited for long enough), so nothing waits.
 */
export function streamCut(text: string, from: number, want: number, done: boolean): number {
  let cut = wordCut(text, from, Math.min(want, text.length), done)
  if (cut <= from) return from
  const lineStart = text.lastIndexOf("\n", cut - 1) + 1
  const newline = text.indexOf("\n", Math.max(lineStart, cut - 1))
  const lineEnd = newline < 0 ? text.length : newline
  const wait = done ? text.length : Math.max(from, lineStart)
  const line = text.slice(lineStart, lineEnd)

  const inCode = openFence(text, lineStart) !== null || FENCE_RE.test(line)
  if (inCode || TABLE_RE.test(line)) {
    if (newline < 0) return wait
    const before = text.slice(text.lastIndexOf("\n", lineStart - 2) + 1, Math.max(0, lineStart - 1))
    if (inCode || (lineStart > 0 && TABLE_RE.test(before))) return newline + 1
    // Its first two lines make a table; the first one alone would be a line of text with bars.
    const second = text.indexOf("\n", newline + 1)
    if (second < 0) return done || (newline + 1 < text.length && !TABLE_RE.test(text.slice(newline + 1))) ? newline + 1 : wait
    return TABLE_RE.test(text.slice(newline + 1, second)) ? second + 1 : newline + 1
  }

  if (MARKER_ONLY_RE.test(text.slice(lineStart, cut)) && text.slice(lineStart, cut).trim()) {
    if (!text.slice(cut, lineEnd).trim()) {
      if (newline < 0) return wait
      cut = newline + 1
      return cut
    }
    let word = cut
    while (isSpace(text[word])) word += 1
    const next = wordCut(text, word, word + 1, done)
    if (next <= word) return wait
    cut = next
  }

  const span = spanAround(text, lineStart, lineEnd, cut)
  if (span) {
    if (span.to !== null) return span.to
    if (!done && newline < 0 && text.length - span.from < MAX_UNFINISHED) {
      return MARKER_ONLY_RE.test(text.slice(lineStart, span.from)) ? wait : Math.max(from, span.from)
    }
  }
  return cut
}

const EMPHASIS_RE = /\\.|`+[^`]*`+|!?\[[^\]]*\]\([^)]*\)|\*\*|__|~~|\*|_/g

/**
 * Closes the bold, italic or struck text the last line is still in, so its words are drawn in that
 * style from the first one on, and "**" never shows. Adds only behind the text: offsets stay valid.
 */
export function closeEmphasis(text: string): string {
  const lineStart = text.lastIndexOf("\n") + 1
  const line = text.slice(lineStart)
  const open: string[] = []
  for (const match of line.matchAll(EMPHASIS_RE)) {
    const mark = match[0]
    if (!/^(?:\*\*|__|~~|\*|_)$/.test(mark)) continue
    const before = line[match.index - 1]
    const after = line[match.index + mark.length]
    const top = open.at(-1)
    if (top === mark && before !== undefined && !isSpace(before)) open.pop()
    else if (after !== undefined && !isSpace(after) && (before === undefined || !/\w/.test(before))) open.push(mark)
  }
  return open.length === 0 ? text : text + open.reverse().join("")
}
