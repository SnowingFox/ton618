import remarkGfm from "remark-gfm"
import remarkParse from "remark-parse"
import { unified } from "unified"

/**
 * The blocks of a streaming message, as the Markdown parser sees them (TON-389). Only the last ones are
 * parsed again as text arrives (TON-147). Drawn one after the other inside one element, the parts give
 * the same document as parsing the whole text, so nothing changes when the stream ends.
 */

export interface StreamPart {
  /** Offset of the part's first character in the whole text; it never changes while text is added. */
  start: number
  text: string
}

/** A node of the parsed Markdown. */
export interface MdastNode {
  type: string
  value?: string
  url?: string
  align?: unknown
  children?: MdastNode[]
  position?: { start: MdastPoint; end: MdastPoint }
}

export interface MdastPoint {
  line: number
  column: number
  offset?: number
}

/** What the text ends in: the block that the next character goes to. */
export interface StreamTail {
  /** `prose`: text with marks in it. `code`: taken literally. `other`: a rule, an empty list item, HTML. */
  kind: "prose" | "cell" | "code" | "other"
  /** Where it starts in the whole text. */
  start: number
}

const CONTAINERS = new Set(["root", "blockquote", "list", "listItem", "table", "tableRow", "footnoteDefinition"])

const parser = unified().use(remarkParse).use(remarkGfm, { singleTilde: false }).freeze()

export function parseMarkdown(text: string): MdastNode {
  return parser.parse(text) as MdastNode
}

/** A link definition or a footnote, also in a quote or a list: it reaches across parts. */
function hasDefinition(node: MdastNode): boolean {
  if (node.type === "definition" || node.type === "footnoteDefinition") return true
  return CONTAINERS.has(node.type) && node.children!.some(hasDefinition)
}

/** What a part is, without where it is. */
function shape(nodes: readonly MdastNode[]): string {
  return JSON.stringify(nodes, (key, value) => (key === "position" ? undefined : value))
}

/** The innermost block that a parsed text ends in. */
export function lastBlock(tree: MdastNode): MdastNode {
  let node = tree
  while (CONTAINERS.has(node.type) && node.children?.length) node = node.children.at(-1)!
  return node
}

/** An odd number of backslashes before it: the character is only itself. */
export function isEscaped(source: string, at: number): boolean {
  let from = at
  while (source[from - 1] === "\\") from -= 1
  return (at - from) % 2 === 1
}

export function lineStartOf(text: string, at: number): number {
  return text.lastIndexOf("\n", at - 1) + 1
}

export class StreamBlocks {
  tail: StreamTail = { kind: "other", start: 0 }
  private text = ""
  /** Blocks that nothing can change any more. */
  private closed: StreamPart[] = []
  /** Where the rest starts. */
  private from = 0
  /** Once a definition was seen the text stays in one piece. */
  private whole = false

  read(text: string): void {
    if (text === this.text) return
    if (!text.startsWith(this.text)) {
      this.closed = []
      this.from = 0
      this.whole = false
    }
    this.text = text
    const base = this.from
    const tree = parseMarkdown(text.slice(base))
    this.whole ||= hasDefinition(tree)
    const cut = this.lastCut(text, base, tree.children!)
    if (cut > base) {
      this.closed.push({ start: base, text: text.slice(base, cut) })
      this.from = cut
    }
    const last = lastBlock(tree)
    const kind = last.type === "code" ? "code" : last.type === "tableCell" ? "cell" : last.type === "paragraph" || last.type === "heading" ? "prose" : "other"
    this.tail = { kind, start: base + (last.position?.start.offset ?? 0) }
  }

  /** The last place where the text can be cut without changing what it is, or `base`. */
  private lastCut(text: string, base: number, blocks: readonly MdastNode[]): number {
    for (let i = blocks.length - 1; i > 0; i -= 1) {
      const start = lineStartOf(text, base + blocks[i]!.position!.start.offset!)
      // Until its first line is complete it may still turn out to belong to the block above.
      if (text.indexOf("\n", start) < 0) continue
      // Right below other text, or below an empty list item, the parser reads some lines differently.
      if (text.slice(lineStartOf(text, start - 1), start).trim() || lastBlock(blocks[i - 1]!).type === "listItem") continue
      // One try per read, so a long text that comes at once is not parsed again for each of its blocks.
      return shape(parseMarkdown(text.slice(start)).children!) === shape(blocks.slice(i)) ? start : base
    }
    return base
  }

  /** The first `length` characters in parts. */
  parts(length: number): StreamPart[] {
    if (!this.text.slice(0, length).trim()) return []
    if (this.whole) return [{ start: 0, text: this.text.slice(0, length) }]
    const parts = this.closed.filter((part) => part.start < length)
    const last = parts.at(-1)
    if (this.from < length) parts.push({ start: this.from, text: this.text.slice(this.from, length) })
    else if (last && last.start + last.text.length > length) parts[parts.length - 1] = { start: last.start, text: this.text.slice(last.start, length) }
    return parts
  }
}

/** All of a text in parts. */
export function splitStreamParts(text: string): StreamPart[] {
  const blocks = new StreamBlocks()
  blocks.read(text)
  return blocks.parts(text.length)
}
