"use client"

import * as React from "react"
import { cn } from "../lib/utils"
import { Markdown, type MarkdownFileClickHandler, type RenderMode } from "./Markdown"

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

function simpleHash(str: string): string {
  let hash = 5381
  for (let i = 0; i < str.length; i++) {
    hash = ((hash << 5) + hash) ^ str.charCodeAt(i)
  }
  return (hash >>> 0).toString(36)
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

  React.useEffect(() => {
    if (!paced || content.length === shownRef.current) return

    let rafId = 0
    const step = () => {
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
        rafId = window.requestAnimationFrame(step)
      }
    }

    rafId = window.requestAnimationFrame(step)
    return () => window.cancelAnimationFrame(rafId)
  }, [content.length, paced])

  if (!paced || shownLen >= content.length) return content
  return content.slice(0, shownLen)
}

const MemoizedBlock = React.memo(
  function Block({
    content,
    mode,
    className,
    onUrlClick,
    onFileClick,
  }: {
    content: string
    mode: RenderMode
    className?: string
    onUrlClick?: (url: string) => void
    onFileClick?: MarkdownFileClickHandler
  }) {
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
  },
  (prev, next) =>
    prev.content === next.content &&
    prev.mode === next.mode &&
    prev.className === next.className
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
        const key = isLast
          ? `active-${index}`
          : `block-${index}-${simpleHash(block.content)}`

        return (
          <div key={key} className={cn(isLast && "sd-block-in")}>
            <MemoizedBlock
              content={block.content}
              mode={mode}
              className={className}
              onUrlClick={onUrlClick}
              onFileClick={onFileClick}
            />
          </div>
        )
      })}
    </div>
  )
}
