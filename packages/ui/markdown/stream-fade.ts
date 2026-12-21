/**
 * Fade for freshly streamed text (TON-335). While a message streams, the text that arrived in
 * each short window is wrapped in its own `<span class="sd-fade-in">`, so it eases in over
 * 150ms instead of popping. Earlier windows keep their spans (same keys, nothing re-animates)
 * and new windows only ever append, so React mounts just the newest span. Code, inline code and
 * links are left alone. Only the streaming block uses this; finished text renders as before.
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

const SKIP_TAGS = new Set(["pre", "code", "a", "svg"])

/** Start offsets of the fade windows, ascending; text before the first one renders plain. */
export type StreamFadeMarks = readonly number[]

function fadeSpan(value: string): HastNode {
  return {
    type: "element",
    tagName: "span",
    properties: { className: ["sd-fade-in"] },
    children: [{ type: "text", value }],
  }
}

/** Splits one text node at the fade windows it crosses. Returns null when nothing changes. */
function splitText(node: HastNode, marks: StreamFadeMarks): HastNode[] | null {
  const value = node.value ?? ""
  const start = node.position?.start.offset
  const end = node.position?.end.offset
  const first = marks[0]
  if (!value || start === undefined || end === undefined || first === undefined) return null
  if (end <= first) return null
  // Escapes or entities make the source longer than the text: fade the node as one piece.
  if (end - start !== value.length) return start >= first ? [fadeSpan(value)] : null
  const cuts = marks.filter((m) => m > start && m < end)
  const pieces: HastNode[] = []
  let from = start
  for (const cut of [...cuts, end]) {
    const text = value.slice(from - start, cut - start)
    if (text) pieces.push(from >= first ? fadeSpan(text) : { type: "text", value: text })
    from = cut
  }
  return pieces
}

function walk(node: HastNode, marks: StreamFadeMarks): void {
  const children = node.children
  if (!children) return
  for (let i = 0; i < children.length; i += 1) {
    const child = children[i]!
    if (child.type === "text") {
      const pieces = splitText(child, marks)
      if (pieces) {
        children.splice(i, 1, ...pieces)
        i += pieces.length - 1
      }
    } else if (child.type === "element" && !SKIP_TAGS.has(child.tagName ?? "")) {
      walk(child, marks)
    }
  }
}

/** Rehype plugin: wraps text from each fade window in a fading span. */
export function rehypeStreamFade(options: { marks: StreamFadeMarks }) {
  return (tree: HastNode) => {
    if (options.marks.length > 0) walk(tree, options.marks)
  }
}

/** Shortest window per span: ~4 spans a second at most, so a long paragraph stays light. */
export const STREAM_FADE_WINDOW_MS = 240

export interface StreamFadeState {
  block: number
  marks: number[]
  lastLen: number
  openedAt: number
}

/**
 * Advances the fade windows for the streaming block. A new window opens at the previous length
 * once the current one is at least `STREAM_FADE_WINDOW_MS` old. Idempotent for a repeated render.
 */
export function advanceStreamFade(
  state: StreamFadeState | null,
  block: number,
  length: number,
  now: number,
): StreamFadeState {
  // A block that just mounted fades as a whole (`.sd-block-in`); windows start after it.
  if (!state || state.block !== block || length < state.lastLen) {
    return { block, marks: [], lastLen: length, openedAt: now }
  }
  if (length === state.lastLen) return state
  if (state.marks.length === 0 || now - state.openedAt >= STREAM_FADE_WINDOW_MS) {
    return { block, marks: [...state.marks, state.lastLen], lastLen: length, openedAt: now }
  }
  return { ...state, lastLen: length }
}
