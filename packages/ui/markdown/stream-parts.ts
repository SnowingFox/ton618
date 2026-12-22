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

const FENCE_RE = /^ {0,3}(`{3,}|~{3,})/
/** In a list, a fence can be indented as far as its item. */
const NESTED_FENCE_RE = /^\s*(`{3,}|~{3,})/
const LIST_RE = /^ {0,3}(?:[-*+]|\d{1,9}[.)])(?:\s|$)/
/** Link definitions and footnotes reach across parts. */
const CROSS_REFERENCE_RE = /^ {0,3}\[[^\]\n]+\]:/m

/** The text needs one parse for the whole document. */
export function needsWholeParse(text: string): boolean {
  return CROSS_REFERENCE_RE.test(text)
}

export function splitStreamParts(text: string): StreamPart[] {
  const parts: StreamPart[] = []
  let start = -1
  let end = 0
  let isList = false
  let blank = false
  let fence: string | null = null
  const close = () => {
    if (start >= 0) parts.push({ start, text: text.slice(start, end) })
    start = -1
  }
  let at = 0
  while (at < text.length) {
    const newline = text.indexOf("\n", at)
    const lineEnd = newline < 0 ? text.length : newline
    const line = text.slice(at, lineEnd)
    if (fence !== null) {
      end = lineEnd
      const mark = NESTED_FENCE_RE.exec(line)?.[1]
      if (mark && mark[0] === fence[0] && mark.length >= fence.length && line.trim() === mark) {
        fence = null
        if (!isList) close()
      }
    } else if (!line.trim()) {
      blank = true
    } else {
      const nested = isList && /^\s/.test(line)
      const mark = (nested ? NESTED_FENCE_RE : FENCE_RE).exec(line)?.[1]
      const continuesList = nested || (isList && LIST_RE.test(line))
      if ((mark && !nested) || (blank && !continuesList)) close()
      if (start < 0) {
        start = at
        isList = false
      }
      // Also a list right below a line of text. Taking more into one part is always safe.
      isList ||= LIST_RE.test(line)
      if (mark) fence = mark
      end = lineEnd
      blank = false
    }
    at = lineEnd + 1
  }
  // Code that is still open keeps its last blank line, as it does in the whole document.
  if (fence !== null) end = text.length
  close()
  return parts
}
