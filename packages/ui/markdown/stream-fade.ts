import * as React from "react"
import { MOTION_TEXT_MS } from "../lib/motion"
import type { StreamPiece } from "./stream-plan"

/**
 * The fade of freshly streamed text (TON-389). Every piece of text gets a span with its own full
 * fade. Pieces become visible faster than one fades, so the end of the text is a soft gradient that
 * moves forward. Once a piece has faded in, it goes back to plain text.
 */

interface HastPoint {
  offset?: number
}

interface HastNode {
  type: string
  tagName?: string
  value?: string
  properties?: Record<string, unknown>
  children?: HastNode[]
  position?: { start: HastPoint; end: HastPoint }
}

const PIECE_TAG = "stream-piece-"
/** Drawn as one: a link chip or inline code needs its plain text, and it always arrives whole. */
const WHOLE_TAGS = new Set(["a", "code"])
/** Blocks and code lines fade by themselves (`StreamReveal`). */
const SKIP_TAGS = new Set(["pre", "img", "svg"])

function textLength(node: HastNode): number {
  return node.value?.length ?? (node.children ?? []).reduce((sum, child) => sum + textLength(child), 0)
}

/** Rehype plugin: wraps each piece's text. `offset` is where the parsed text starts in the whole one. */
export function rehypeStreamFade({ pieces, offset }: { pieces: readonly StreamPiece[]; offset: number }) {
  const first = pieces[0]?.start ?? Number.POSITIVE_INFINITY
  const pieceAt = (at: number) => pieces.findLast((piece) => piece.start <= at)
  // The tag carries the piece, because React keys come from it: a piece keeps its element, and with
  // it its running fade, when the ones before it turn into plain text.
  const wrap = (child: HastNode, piece: StreamPiece): HastNode => ({
    type: "element",
    tagName: `${PIECE_TAG}${piece.start}`,
    properties: { piece },
    children: [child],
  })

  const splitText = (value: string, end: number): HastNode[] | null => {
    // Counted from the end: an escape or entity makes the source longer, and new text is at the end.
    const start = end - value.length
    if (end <= first || !value.trim()) return null
    const cuts = [start, ...pieces.map((piece) => piece.start).filter((at) => at > start && at < end), end]
    return cuts.slice(0, -1).map((from, i) => {
      const node: HastNode = { type: "text", value: value.slice(from - start, cuts[i + 1]! - start) }
      const piece = pieceAt(from)
      return piece ? wrap(node, piece) : node
    })
  }

  const walk = (node: HastNode, from: number): number => {
    let at = from
    node.children = node.children?.flatMap((child) => {
      const start = child.position?.start.offset
      const end = child.position?.end.offset
      const childStart = start === undefined ? at : start + offset
      const childEnd = end === undefined ? childStart + textLength(child) : end + offset
      at = childEnd
      if (child.type === "text") return splitText(child.value ?? "", childEnd) ?? [child]
      if (child.type !== "element" || SKIP_TAGS.has(child.tagName ?? "")) return [child]
      if (WHOLE_TAGS.has(child.tagName ?? "")) {
        const piece = childEnd > first ? pieceAt(childStart) : undefined
        return [piece ? wrap(child, piece) : child]
      }
      walk(child, childStart)
      return [child]
    })
    return at
  }

  return (tree: HastNode) => {
    if (pieces.length > 0) walk(tree, offset)
  }
}

/**
 * The span of one piece. `StreamReveal` changes its class when it is its turn, so the class set here is
 * only the first one. When the text around it is parsed anew, a fade that already ran goes on.
 */
function StreamPieceSpan({ children, piece }: { children?: React.ReactNode; piece: StreamPiece }): React.ReactElement {
  const [first] = React.useState(() => {
    if (piece.begun === null) return { className: "sd-fade-wait" }
    const elapsed = Math.round(performance.now() - piece.begun)
    return { className: "sd-fade-in", style: elapsed > 24 ? { animationDelay: `${-Math.min(elapsed, MOTION_TEXT_MS)}ms` } : undefined }
  })
  const ref = React.useCallback(
    (el: HTMLSpanElement | null) => {
      if (!el) return
      piece.spans.add(el)
      return () => void piece.spans.delete(el)
    },
    [piece]
  )
  return React.createElement("span", { ref, ...first }, children)
}

/** The react-markdown components for the tags `rehypeStreamFade` adds. */
export function streamPieceComponents(pieces: readonly StreamPiece[]): Record<string, typeof StreamPieceSpan> {
  return Object.fromEntries(pieces.map((piece) => [`${PIECE_TAG}${piece.start}`, StreamPieceSpan]))
}
