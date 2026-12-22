import { CodeScan, FENCE_START_RE, QUOTE_RE } from "./stream-code"

/**
 * Splits a streaming document into parts that can be parsed on their own, so only the last one is
 * parsed again as text arrives (TON-147). Drawn one after the other inside one element, the parts
 * give the same document as parsing the whole text, so nothing changes when the stream ends
 * (TON-389).
 */

export interface StreamPart {
  /** Offset of the part's first character in the whole text; it never changes while text is added. */
  start: number
  text: string
}

const QUOTED_RE = /^ {0,3}>/
const LIST_RE = /^ {0,3}(?:[-*+]|\d{1,9}[.)])(?:\s|$)/
/** A code block without a fence: blank lines between its lines belong to it. */
const INDENTED_RE = /^(?: {4}| {0,3}\t)/
/** Link definitions and footnotes reach across parts. */
const CROSS_REFERENCE_RE = /^ {0,3}\[[^\]\n]+\]:/m

/** The text needs one parse for the whole document. */
export function needsWholeParse(text: string): boolean {
  return CROSS_REFERENCE_RE.test(text)
}

export function splitStreamParts(text: string): StreamPart[] {
  const parts: StreamPart[] = []
  const code = new CodeScan()
  let start = -1
  let end = 0
  let isList = false
  let blank = false
  /** The last line is code: it keeps the blank lines behind it, as it does in the whole document. */
  let inCode = false
  const close = () => {
    if (start >= 0) parts.push({ start, text: text.slice(start, end) })
    start = -1
  }
  let at = 0
  while (at < text.length) {
    const newline = text.indexOf("\n", at)
    const lineEnd = newline < 0 ? text.length : newline
    const line = text.slice(at, lineEnd)
    const before = code.openAt(text, at)
    const after = code.openAt(text, lineEnd + 1)
    const quoted = QUOTED_RE.test(line)
    if (before && (after || FENCE_START_RE.test(line.replace(QUOTE_RE, "").trimEnd()))) {
      end = lineEnd
      if (!after && !isList && !quoted) close()
    } else if (!line.trim()) {
      blank = true
    } else {
      const nested = isList && /^\s/.test(line)
      const indented = INDENTED_RE.test(line)
      const continues = nested || indented || (isList && LIST_RE.test(line))
      if ((after && !nested && !quoted) || (blank && !continues)) close()
      if (start < 0) {
        start = at
        isList = false
      }
      // Also a list right below a line of text. Taking more into one part is always safe.
      isList ||= LIST_RE.test(line)
      end = lineEnd
      blank = false
      inCode = indented
    }
    at = lineEnd + 1
    if (at >= text.length && start >= 0 && (after || inCode)) end = text.length
  }
  close()
  return parts
}
