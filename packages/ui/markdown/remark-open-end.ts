import { lastBlock, type MdastNode, type MdastPoint } from "./stream-parts"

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

/** Cuts a text node in two at `index`, or null when it is not in the source as it is here (an escape). */
function cut(node: MdastNode, index: number, skip: number, source: string): [MdastNode, MdastNode] | null {
  const end = node.position?.end
  const rest = node.value!.slice(index)
  if (end?.offset === undefined || source.slice(end.offset - rest.length, end.offset) !== rest) return null
  const point = (offset: number): MdastPoint => ({ line: end.line, column: end.column - (end.offset! - offset), offset })
  const at = end.offset - rest.length
  return [
    { type: "text", value: node.value!.slice(0, index), position: { start: node.position!.start, end: point(at) } },
    { type: "text", value: rest.slice(skip), position: { start: point(at + skip), end } },
  ]
}

/** Puts what follows from `index` in child `i` into a node of its own. */
function wrap(parent: MdastNode, i: number, index: number, skip: number, source: string, make: (children: MdastNode[]) => MdastNode): MdastNode | null {
  const halves = cut(parent.children![i]!, index, skip, source)
  if (!halves) return null
  const inside = [halves[1], ...parent.children!.slice(i + 1)].filter((node) => node.value !== "")
  const made = { ...make(inside), position: { start: halves[1].position!.start, end: parent.position!.end } }
  parent.children = [...parent.children!.slice(0, i), ...(halves[0].value ? [halves[0]] : []), made]
  return made
}

function closeMarks(parent: MdastNode, source: string): void {
  // Marks that have both their ends are nodes already: what is left in the text is open.
  for (const [i, node] of parent.children!.entries()) {
    if (node.type !== "text") continue
    for (const { 0: mark, index } of node.value!.matchAll(OPENING_RE)) {
      if (mark[0] === "`") {
        // Everything after it is literal. With other nodes behind it, it stays as it is.
        if (i === parent.children!.length - 1 && node.value!.length > index + mark.length) {
          wrap(parent, i, index, mark.length, source, ([text]) => ({ type: "inlineCode", value: text!.value }))
        }
        return
      }
      if (!opens(mark, node.value![index - 1], node.value![index + mark.length])) continue
      const made = wrap(parent, i, index, mark.length, source, (children) => ({ type: TYPES[mark]!, children }))
      if (made) closeMarks(made, source)
      return
    }
  }
}

function closeLabel(parent: MdastNode, source: string): void {
  const i = parent.children!.findLastIndex((node) => node.type === "text" && node.value!.includes("["))
  if (i < 0) return
  const index = parent.children![i]!.value!.lastIndexOf("[")
  wrap(parent, i, index, 1, source, (children) => ({ type: "link", url: "", children }))
}

/** A line that starts with a bar is the first row of a table. */
function toTable(row: MdastNode, source: string): MdastNode {
  const cells: MdastNode[] = []
  const add = (node: MdastNode): void => void cells.at(-1)?.children!.push(node)
  for (const child of row.children!) {
    if (child.type !== "text") {
      add(child)
      continue
    }
    let rest = child
    for (let bar = rest.value!.indexOf("|"); bar >= 0; bar = rest.value!.indexOf("|")) {
      const halves = cut(rest, bar, 1, source)
      if (!halves) break
      if (halves[0].value!.trim()) add(halves[0])
      cells.push({ type: "tableCell", children: [], position: { start: halves[1].position!.start, end: row.position!.end } })
      rest = halves[1]
    }
    if (rest.value!.trim()) add(rest)
  }
  if (cells.length > 1 && cells.at(-1)!.children!.length === 0) cells.pop()
  row.type = "table"
  row.children = [{ type: "tableRow", children: cells, position: row.position }]
  return cells.at(-1)!
}

/** Remark plugin. `label`: the text ends with a link's label, and its address is still coming. */
export function remarkOpenEnd({ label }: { label: boolean }) {
  return (tree: MdastNode, file: { toString: () => string }) => {
    const source = String(file)
    let last = lastBlock(tree)
    if (last.type !== "paragraph" && last.type !== "heading" && last.type !== "tableCell") return
    const { start, end } = last.position!
    if (last.type === "paragraph" && source[start.offset!] === "|" && start.line === end.line) last = toTable(last, source)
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
