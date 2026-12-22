/**
 * Which lines of a streaming text are code (TON-389). What is in a code block is taken literally: nothing
 * is completed or closed there. When in doubt a line counts as code.
 */

export const FENCE_RE = /^(`{3,}|~{3,})/
/** A line of nothing but fence characters: a fence that may still get longer. */
export const FENCE_START_RE = /^(?:`+|~+)$/
/** Quote and list markers a fence can stand behind. */
export const CONTAINER_RE = /^(?:\s*(?:>|(?:[-*+]|\d{1,9}[.)])(?=\s)))*\s*/
export const QUOTE_RE = /^[\s>]*/
const QUOTED_RE = /^ {0,3}(?:>[ \t]?)+/
const LIST_ITEM_RE = /^\s*(?:[-*+]|\d{1,9}[.)])\s+/
/** The line starts a block of its own, right below other text too. */
const BLOCK_START_RE = /^\s*(?:[-*+]\s|\d{1,9}[.)]\s|#{1,6}\s|>|\|)/
/** Five or more spaces behind a list marker: its text is code. */
const CODE_ITEM_RE = /^\s*(?:[-*+]|\d{1,9}[.)])(?: {5,}| *\t\s)/

export function lineStartOf(text: string, at: number): number {
  return text.lastIndexOf("\n", at - 1) + 1
}

/** The columns a line is indented by. */
function indentOf(line: string): number {
  let columns = 0
  for (const c of line) {
    if (c === " ") columns += 1
    else if (c === "\t") columns += 4 - (columns % 4)
    else break
  }
  return columns
}

interface Fence {
  mark: string
  /** Where the text of the list item it stands in starts, or 0. */
  column: number
  quoted: boolean
}

/**
 * Reads the text line by line and knows whether the next line is code. Text only ever grows, so the
 * scan goes on from where it was: a long reply is read once, not once per delta or per line.
 */
export class CodeScan {
  private at = 0
  private fence: Fence | null = null
  /** Where the text of each open list item starts, outermost first. */
  private items: number[] = []
  /** Indented code can begin at the next line: it does not go on with a paragraph. */
  private free = true
  /** The last line with text was indented code. */
  private indentedLast = false
  /** Where the paragraph, list item, heading or table row starts that the next line may go on with. */
  private prose = 0

  /** Whether a code fence is open at the start of the line at `lineStart`. */
  openAt(text: string, lineStart: number): boolean {
    this.goTo(text, lineStart)
    return this.fence !== null
  }

  /** Whether `line`, at `lineStart`, is code without a fence: indented by four more than what it stands in. */
  isIndented(text: string, lineStart: number, line: string): boolean {
    this.goTo(text, lineStart)
    return this.fence === null && this.indented(line)
  }

  /** Where the text starts that `line`, at `lineStart`, belongs to: marks before it have no meaning for it. */
  proseStart(text: string, lineStart: number, line: string): number {
    this.goTo(text, lineStart)
    return BLOCK_START_RE.test(line) ? lineStart : this.prose
  }

  /** Whether the line at `lineStart`, with nothing in it so far, comes right after indented code. */
  followsIndented(text: string, lineStart: number): boolean {
    this.goTo(text, lineStart)
    return this.indentedLast
  }

  private goTo(text: string, lineStart: number): void {
    if (lineStart < this.at) {
      this.at = 0
      this.fence = null
      this.items = []
      this.free = true
      this.prose = 0
      this.indentedLast = false
    }
    while (this.at < lineStart) {
      const newline = text.indexOf("\n", this.at)
      const end = newline < 0 ? text.length : newline
      const line = text.slice(this.at, end)
      this.read(line)
      if (this.fence || this.free) this.prose = end + 1
      else if (BLOCK_START_RE.test(line)) this.prose = this.at
      this.at = end + 1
    }
  }

  private read(line: string): void {
    if (this.fence) {
      const over = ends(line, this.fence)
      if (!over) return
      this.fence = null
      this.free = true
      if (over === "closed") return
    }
    if (!line.trim()) {
      this.free = true
      return
    }
    this.indentedLast = this.indented(line)
    if (this.indentedLast) {
      this.free = true
      return
    }
    const indent = indentOf(line)
    while (this.items.length > 0 && indent < this.items.at(-1)!) this.items.pop()
    this.fence = this.opens(line)
    const item = LIST_ITEM_RE.exec(line)
    if (item) this.items.push(item[0].length)
    this.free = /^\s*#{1,6}\s/.test(line)
  }

  private indented(line: string): boolean {
    const quoted = QUOTED_RE.exec(line)
    if (quoted) return indentOf(line.slice(quoted[0].length)) >= 4
    if (CODE_ITEM_RE.test(line)) return true
    const indent = indentOf(line)
    const column = this.items.findLast((item) => item <= indent) ?? 0
    return this.free && indent >= column + 4
  }

  private opens(line: string): Fence | null {
    const before = CONTAINER_RE.exec(line)![0]
    const mark = FENCE_RE.exec(line.slice(before.length))?.[1]
    if (!mark || (mark[0] === "`" && line.slice(before.length + mark.length).includes("`"))) return null
    if (before.includes(">")) return { mark, column: 0, quoted: true }
    if (before.trim()) return { mark, column: before.length, quoted: false }
    const column = this.items.at(-1) ?? 0
    return indentOf(line) < column + 4 ? { mark, column, quoted: false } : null
  }
}

/** The line ends the fence: with its own closing line, or because the list item or quote is over. */
function ends(line: string, { mark, column, quoted }: Fence): "closed" | "outside" | null {
  if (quoted ? !QUOTED_RE.test(line) : line.trim() && indentOf(line) < column) return "outside"
  const inner = quoted ? line.replace(QUOTED_RE, "") : line
  const closing = inner.trim()
  return indentOf(inner) < column + 4 && FENCE_START_RE.test(closing) && closing[0] === mark[0] && closing.length >= mark.length ? "closed" : null
}
