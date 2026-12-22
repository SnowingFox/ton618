"use client"

import * as React from "react"
import { Markdown, MarkdownFrame, MarkdownPart, type MarkdownFileClickHandler, type RenderMode } from "./Markdown"
import { closeEmphasis } from "./stream-cut"
import type { StreamPiece } from "./stream-fade"
import { needsWholeParse, splitStreamParts, type StreamPart } from "./stream-parts"
import { useFreshBlocks } from "./use-fresh-blocks"
import { useStreamedText } from "./use-streamed-text"

export interface StreamingMarkdownProps {
  content: string
  isStreaming: boolean
  /** The message began just now, in front of the reader: its first words fade in too. */
  fresh?: boolean
  mode?: RenderMode
  className?: string
  onUrlClick?: (url: string) => void
  onFileClick?: MarkdownFileClickHandler
}

const NO_PIECES: readonly StreamPiece[] = []

function samePieces(a: readonly StreamPiece[], b: readonly StreamPiece[]): boolean {
  return a === b || (a.length === b.length && a[0]?.start === b[0]?.start && a.at(-1)?.start === b.at(-1)?.start)
}

/** Parses again only when its own text or its own fading pieces change. */
const Part = React.memo(MarkdownPart, (a, b) => a.text === b.text && a.mode === b.mode && a.offset === b.offset && samePieces(a.pieces ?? NO_PIECES, b.pieces ?? NO_PIECES))

/** The pieces that reach into a part, or the shared empty list. */
function piecesIn(pieces: readonly StreamPiece[], part: StreamPart, next: StreamPart | undefined): readonly StreamPiece[] {
  const end = next?.start ?? Number.POSITIVE_INFINITY
  const first = pieces.findIndex((piece, i) => piece.start < end && (pieces[i + 1]?.start ?? Number.POSITIVE_INFINITY) > part.start)
  if (first < 0) return NO_PIECES
  const from = pieces.slice(first)
  return from.filter((piece) => piece.start < end)
}

/**
 * Markdown that may still be streaming. New text fades in piece by piece and the end of the stream
 * finishes the same way (TON-389). A message that streamed keeps its elements when it is done: the
 * parts look exactly like the settled document, so nothing on screen changes. One that never
 * streamed is a plain `Markdown`.
 */
export function StreamingMarkdown({
  content,
  isStreaming,
  fresh,
  mode = "minimal",
  className,
  onUrlClick,
  onFileClick,
}: StreamingMarkdownProps): React.JSX.Element {
  const [streamed, setStreamed] = React.useState(isStreaming)
  if (isStreaming && !streamed) setStreamed(true)
  if (!streamed) {
    return (
      <Markdown mode={mode} className={className} onUrlClick={onUrlClick} onFileClick={onFileClick}>
        {content}
      </Markdown>
    )
  }
  return (
    <StreamedMarkdown content={content} isStreaming={isStreaming} fresh={fresh} mode={mode} className={className} onUrlClick={onUrlClick} onFileClick={onFileClick} />
  )
}

function StreamedMarkdown({ content, isStreaming, fresh, mode = "minimal", ...frame }: StreamingMarkdownProps): React.JSX.Element | null {
  const frameRef = React.useRef<HTMLDivElement>(null)
  const { text, pieces, growing } = useStreamedText(content, isStreaming, { fresh, frame: frameRef })
  useFreshBlocks(frameRef, growing || pieces.length > 0)
  const parts = React.useMemo(() => (needsWholeParse(text) ? [{ start: 0, text }] : splitStreamParts(text)), [text])
  if (parts.length === 0) return null
  return (
    <MarkdownFrame mode={mode} frameRef={frameRef} {...frame}>
      {parts.map((part, i) => (
        // By position (TON-43): parts never reorder, and only the last one's text changes.
        <React.Fragment key={i}>
          {i > 0 && "\n"}
          <Part
            text={growing && i === parts.length - 1 ? closeEmphasis(part.text) : part.text}
            mode={mode}
            offset={part.start}
            pieces={piecesIn(pieces, part, parts[i + 1])}
          />
        </React.Fragment>
      ))}
    </MarkdownFrame>
  )
}
