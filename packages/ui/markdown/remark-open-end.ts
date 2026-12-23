import { lastBlock, parseMarkdown, type MdastNode, type MdastPoint } from "./stream-parts"

/**
 * Draws text whose end has not come yet as it will look then (TON-389): bold and struck text, inline
 * code, a link's label, the first row of a table. It changes the parsed tree and never the text, and only
 * the paragraph, heading or cell the text ends in: a code block is not touched, whatever is in it.
 */

const TYPES: Record<string, string> = { "**": "strong", __: "strong", "~~": "delete" }
const OPENING_RE = /`+|\*\*|__|~~/g
const PUNCTUATION_RE = /[\p{P}\p{S}]/u
const isSpace = (c: string | undefined): boolean => c === undefined || /\s/.test(c)

/** The rule for a mark that can open: text follows it, and it does not stand inside a word. */
function opens(mark: string, before: string | undefined, after: string | undefined): boolean {
  if (isSpace(after)) return false
  if (mark === "__" && before !== undefined && /\w/.test(before)) return false
  return !PUNCTUATION_RE.test(after!) || isSpace(before) || PUNCTUATION_RE.test(before!)
}

/** An odd number of backslashes before it: the character is only itself. */
function isEscaped(source: string, at: number): boolean {
  let from = at
  while (source[from - 1] === "\\") from -= 1
  return (at - from) % 2 === 1
}

/** Where the text after a mark starts in the source, or -1 when the mark is not one there (an escape). */
function afterMark(node: MdastNode, index: number, mark: string, source: string): number {
  const end = node.position?.end.offset
  if (end === undefined) return -1
  const rest = node.value!.slice(index)
  const same = end - rest.length
  if (source.slice(same, end) === rest) return isEscaped(source, same) ? -1 : same + mark.length
  // An escape or entity behind it makes the source longer: the parser says which mark it is.
  const inside = rest.slice(mark.length)
  let tries = 0
  for (let at = source.lastIndexOf(mark, end - 1); at >= node.position!.start.offset! && tries < 8; at = source.lastIndexOf(mark, at - 1)) {
    if (isEscaped(source, at)) continue
    tries += 1
    const [block, ...more] = parseMarkdown(source.slice(at + mark.length, end)).children!
    if (more.length === 0 && block?.children?.length === 1 && block.children[0]!.value === inside) return at + mark.length
    if (at === 0) break
  }
  return -1
}

/** Puts what follows the mark at `index` of child `i` into a node of its own. */
function wrap(parent: MdastNode, i: number, index: number, mark: string, source: string, make: (children: MdastNode[], from: number) => MdastNode): MdastNode | null {
  const node = parent.children![i]!
  const from = afterMark(node, index, mark, source)
  if (from < 0) return null
  const { start, end } = node.position!
  const place = (offset: number): MdastPoint => ({ line: end.line, column: Math.max(1, end.column - (end.offset! - offset)), offset })
  const before: MdastNode = { type: "text", value: node.value!.slice(0, index), position: { start, end: place(from - mark.length) } }
  const inside: MdastNode = { type: "text", value: node.value!.slice(index + mark.length), position: { start: place(from), end } }
  const made = { ...make([inside, ...parent.children!.slice(i + 1)].filter((child) => child.value !== ""), from), position: { start: place(from), end: parent.position!.end } }
  parent.children = [...parent.children!.slice(0, i), ...(before.value ? [before] : []), made]
  return made
}

function closeMarks(parent: MdastNode, source: string): void {
  // Marks that have both their ends are nodes already: what is left in the text is open.
  for (const [i, node] of parent.children!.entries()) {
    if (node.type !== "text") continue
    for (const { 0: mark, index } of node.value!.matchAll(OPENING_RE)) {
      if (mark[0] === "`") {
        // Everything after it is literal, so it comes from the source. With other nodes behind it, it stays as it is.
        if (i !== parent.children!.length - 1 || node.value!.length === index + mark.length) return
        const end = node.position?.end.offset
        if (wrap(parent, i, index, mark, source, (_, from) => ({ type: "inlineCode", value: source.slice(from, end) }))) return
        continue
      }
      if (!opens(mark, node.value![index - 1], node.value![index + mark.length])) continue
      const made = wrap(parent, i, index, mark, source, (children) => ({ type: TYPES[mark]!, children }))
      if (!made) continue
      closeMarks(made, source)
      return
    }
  }
}

function closeLabel(parent: MdastNode, source: string): void {
  const i = parent.children!.findLastIndex((node) => node.type === "text" && node.value!.includes("["))
  if (i < 0) return
  wrap(parent, i, parent.children![i]!.value!.lastIndexOf("["), "[", source, (children) => ({ type: "link", url: "", children }))
}

/** Moves a tree that was parsed on its own to its place in the source. */
function moveTo(node: MdastNode, place: MdastPoint): void {
  const move = (point: MdastPoint): MdastPoint => ({ line: place.line, column: place.column + point.column - 1, offset: place.offset! + point.offset! })
  if (node.position) node.position = { start: move(node.position.start), end: move(node.position.end) }
  for (const child of node.children ?? []) moveTo(child, place)
}

/**
 * A line that starts with a bar is the first row of a table. The parser reads it as one, with the line
 * that makes a table behind it. Returns its last cell, or null when it is no table: then nothing changes.
 */
function toTable(row: MdastNode, source: string): MdastNode | null {
  const { start, end } = row.position!
  const line = source.slice(start.offset, end.offset)
  // As a row of another table the parser tells how many cells it has.
  const cells = parseMarkdown(`| a |\n| - |\n${line}`).children![0]?.children?.[1]?.children?.length ?? 0
  if (cells === 0) return null
  const table = parseMarkdown(`${line}\n|${" - |".repeat(cells)}`).children![0]
  const last = table?.children?.[0]?.children?.at(-1)
  if (table?.type !== "table" || !last) return null
  moveTo(table, start)
  Object.assign(row, { type: "table", align: table.align, children: [table.children![0]] })
  return last
}

/** Remark plugin. `label`: the text ends with a link's label, and its address is still coming. */
export function remarkOpenEnd({ label }: { label: boolean }) {
  return (tree: MdastNode, file: { toString: () => string }) => {
    const source = String(file)
    let last = lastBlock(tree)
    if (last.type !== "paragraph" && last.type !== "heading" && last.type !== "tableCell") return
    const { start, end } = last.position!
    if (last.type === "paragraph" && source[start.offset!] === "|" && start.line === end.line) last = toTable(last, source) ?? last
    if (label) closeLabel(last, source)
    closeMarks(last, source)
  }
}

/**
 * Remark plugin: line breaks inside a paragraph as nodes, like `remark-breaks`, but every line keeps its
 * place in the source. The fading pieces are found by it, also behind the marks of a quote or a list.
 */
export function remarkPlacedBreaks() {
  const split = (node: MdastNode, source: string): MdastNode[] => {
    let at = node.position?.start.offset ?? 0
    return node.value!.split("\n").flatMap((line, i) => {
      const found = line ? source.indexOf(line, at) : -1
      // Only the offsets are read. Without a line and a column the position would be dropped on the way.
      const place = found < 0 ? undefined : { start: { line: 1, column: 1, offset: found }, end: { line: 1, column: 1, offset: found + line.length } }
      at = source.indexOf("\n", found < 0 ? at : found + line.length) + 1 || at
      return [...(i > 0 ? [{ type: "break" }] : []), ...(line ? [{ type: "text", value: line, position: place }] : [])]
    })
  }
  const walk = (node: MdastNode, source: string): void => {
    node.children = node.children?.flatMap((child) => {
      if (child.type === "text" && child.value!.includes("\n")) return split(child, source)
      walk(child, source)
      return [child]
    })
  }
  return (tree: MdastNode, file: { toString: () => string }) => walk(tree, String(file))
}
