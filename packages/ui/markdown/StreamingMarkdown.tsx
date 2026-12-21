"use client"

import * as React from "react"
import { cn } from "../lib/utils"
import { Markdown, type MarkdownFileClickHandler, type RenderMode } from "./Markdown"
import { advanceStreamFade, type StreamFadeMarks, type StreamFadeState } from "./stream-fade"

export interface StreamingMarkdownProps {
  content: string
  isStreaming: boolean
  mode?: RenderMode
  className?: string
  onUrlClick?: (url: string) => void
  onFileClick?: MarkdownFileClickHandler
}

interface MarkdownBlock {
  content: string
  isCodeBlock: boolean
}

function splitIntoBlocks(content: string): MarkdownBlock[] {
  const blocks: MarkdownBlock[] = []
  const lines = content.split("\n")
  let current = ""
  let inCodeBlock = false

  for (const line of lines) {
    if (line.startsWith("```")) {
      if (!inCodeBlock) {
        if (current.trim()) {
          blocks.push({ content: current.trim(), isCodeBlock: false })
          current = ""
        }
        inCodeBlock = true
        current = `${line}\n`
      } else {
        current += line
        blocks.push({ content: current, isCodeBlock: true })
        current = ""
        inCodeBlock = false
      }
    } else if (inCodeBlock) {
      current += `${line}\n`
    } else if (line === "") {
      if (current.trim()) {
        blocks.push({ content: current.trim(), isCodeBlock: false })
        current = ""
      }
    } else {
      current = current ? `${current}\n${line}` : line
    }
  }

  if (current) {
    blocks.push({
      content: inCodeBlock ? current : current.trim(),
      isCodeBlock: inCodeBlock,
    })
  }

  return blocks
}

function prefersReducedMotion(): boolean {
  return (
    typeof window !== "undefined" &&
    typeof window.matchMedia === "function" &&
    window.matchMedia("(prefers-reduced-motion: reduce)").matches
  )
}

/**
 * Smoothly paces incoming bursty text deltas at 60fps without adding noticeable
 * lag (~60–110ms catch-up). Existing text mounted mid-stream appears immediately;
 * finishing the stream snaps to 100% on the same render.
 *
 * Every case that shows the whole text (not streaming, reduced motion, text replaced by a
 * shorter one) is derived during render, never set from the effect: the effect re-runs on
 * every delta, and a synchronous setState there chains one nested update per streamed
 * event until React throws "Maximum update depth exceeded" (TON-95). Only the paced rAF
 * steps set state, and those run outside React's commit.
 */
export function useSmoothedStreamingText(content: string, isStreaming: boolean): string {
  const [displayedLen, setDisplayedLen] = React.useState(() => content.length)
  const targetRef = React.useRef(content.length)
  targetRef.current = content.length
  const paced = isStreaming && !prefersReducedMotion()
  // Text shown in full while pacing was off stays shown when pacing resumes.
  const unpacedLenRef = React.useRef(content.length)
  if (!paced) unpacedLenRef.current = content.length
  // Where pacing starts from: never past the text (it can be replaced by a shorter one), and
  // the whole text whenever pacing is off, so it resumes from what is on screen.
  const shownLen = paced
    ? Math.min(Math.max(displayedLen, unpacedLenRef.current), content.length)
    : content.length
  const shownRef = React.useRef(shownLen)
  shownRef.current = shownLen

  // One pacing loop at a time, kept running across deltas (TON-43): cancelling and
  // re-scheduling it on every delta starved it whenever deltas came faster than frames.
  const rafRef = React.useRef(0)
  React.useEffect(() => {
    if (!paced || content.length === shownRef.current || rafRef.current) return

    const step = () => {
      rafRef.current = 0
      const target = targetRef.current
      const cur = shownRef.current
      const remaining = target - cur
      if (remaining <= 0) return

      // Snap if far behind (e.g. tab backgrounded), otherwise ease smoothly.
      let advance: number
      if (remaining > 320) {
        advance = Math.ceil(remaining * 0.45)
      } else if (remaining <= 3) {
        advance = remaining
      } else {
        advance = Math.max(2, Math.ceil(remaining * 0.28))
      }

      const next = Math.min(target, cur + advance)
      shownRef.current = next
      setDisplayedLen(next)

      if (next < target) {
        rafRef.current = window.requestAnimationFrame(step)
      }
    }

    rafRef.current = window.requestAnimationFrame(step)
  }, [content.length, paced])
  // Pacing off (stream ended, reduced motion) or unmounted: stop the loop.
  React.useEffect(() => {
    if (paced) return
    window.cancelAnimationFrame(rafRef.current)
    rafRef.current = 0
  }, [paced])
  React.useEffect(
    () => () => {
      window.cancelAnimationFrame(rafRef.current)
      rafRef.current = 0
    },
    []
  )

  if (!paced || shownLen >= content.length) return content
  return content.slice(0, shownLen)
}

const NO_MARKS: StreamFadeMarks = []

/**
 * Fade windows for the growing (last) block (TON-335). Derived during render from a ref, never
 * set from an effect (TON-95); the marks array keeps its identity until a window opens, so the
 * block only re-parses for text it already re-parses for. Off under reduced motion.
 */
function useStreamFadeMarks(blocks: readonly MarkdownBlock[], isStreaming: boolean): StreamFadeMarks {
  const stateRef = React.useRef<StreamFadeState | null>(null)
  if (!isStreaming || prefersReducedMotion() || blocks.length === 0) {
    stateRef.current = null
    return NO_MARKS
  }
  const lastIndex = blocks.length - 1
  const next = advanceStreamFade(stateRef.current, lastIndex, blocks[lastIndex]!.content.length, Date.now())
  stateRef.current = next
  return next.marks.length > 0 ? next.marks : NO_MARKS
}

// Default prop comparison, callbacks included (TON-45): Markdown only re-parses when its text
// changes, so a new onUrlClick / onFileClick is cheap and never left stale.
const MemoizedBlock = React.memo(
  function Block({
    content,
    mode,
    className,
    onUrlClick,
    onFileClick,
    fadeMarks,
  }: {
    content: string
    mode: RenderMode
    className?: string
    onUrlClick?: (url: string) => void
    onFileClick?: MarkdownFileClickHandler
    fadeMarks?: StreamFadeMarks
  }) {
    return (
      <Markdown
        mode={mode}
        className={className}
        onUrlClick={onUrlClick}
        onFileClick={onFileClick}
        fadeMarks={fadeMarks}
      >
        {content}
      </Markdown>
    )
  }
)
MemoizedBlock.displayName = "MemoizedBlock"

/**
 * Streaming-optimized Markdown renderer that paces bursty chunks smoothly at 60fps,
 * splits into memoized content blocks, and eases newly appearing blocks in via
 * `.sd-block-in` (`180ms ease-out-quint`).
 */
export function StreamingMarkdown({
  content,
  isStreaming,
  mode = "minimal",
  className,
  onUrlClick,
  onFileClick,
}: StreamingMarkdownProps): React.JSX.Element {
  const visibleContent = useSmoothedStreamingText(content, isStreaming)
  const blocks = React.useMemo(
    () => (isStreaming ? splitIntoBlocks(visibleContent) : []),
    [visibleContent, isStreaming]
  )
  const fadeMarks = useStreamFadeMarks(blocks, isStreaming)

  if (!isStreaming) {
    return (
      <Markdown
        mode={mode}
        className={className}
        onUrlClick={onUrlClick}
        onFileClick={onFileClick}
      >
        {content}
      </Markdown>
    )
  }

  if (blocks.length === 0) {
    return <></>
  }

  return (
    <div className="space-y-2">
      {blocks.map((block, index) => {
        const isLast = index === blocks.length - 1
        // Keyed by position (TON-43): the growing block keeps its element when the next one
        // starts, instead of remounting and re-parsing under a content-hash key. Blocks never
        // reorder while a stream appends, and a block's text only changes while it is last.
        return (
          <div key={`block-${index}`} className={cn(isLast && "sd-block-in")}>
            <MemoizedBlock
              content={block.content}
              mode={mode}
              className={className}
              onUrlClick={onUrlClick}
              onFileClick={onFileClick}
              fadeMarks={isLast && !block.isCodeBlock ? fadeMarks : undefined}
            />
          </div>
        )
      })}
    </div>
  )
}
