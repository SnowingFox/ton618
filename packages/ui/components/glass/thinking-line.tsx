"use client"

import * as React from "react"
import { formatDuration } from "../../lib/duration"
import { cn } from "../../lib/utils"
import { StreamingMarkdown } from "../../markdown/StreamingMarkdown"
import { CollapsibleStep } from "./collapsible-step"

export interface ParsedThinkingHeader {
  header?: string
  body: string
}

/**
 * Extract an optional leading `**Header**` or `# Header` line from reasoning text.
 */
export function parseThinkingHeader(content: string): ParsedThinkingHeader {
  const trimmed = content.trimStart()
  if (!trimmed) return { body: "" }

  // Leading markdown heading: # Heading
  const headingMatch = /^#{1,6}\s+([^\n]+)(?:\n+([\s\S]*))?$/.exec(trimmed)
  if (headingMatch?.[1]) {
    return {
      header: headingMatch[1].trim(),
      body: (headingMatch[2] ?? "").trim(),
    }
  }

  // Leading bold header on its own line: **Planning changes**
  const boldLineMatch = /^\*\*([^*\n]{2,120})\*\*(?:\s*\n+([\s\S]*))?$/.exec(trimmed)
  if (boldLineMatch?.[1]) {
    return {
      header: boldLineMatch[1].trim(),
      body: (boldLineMatch[2] ?? "").trim(),
    }
  }

  return { body: trimmed }
}

function formatDurationSeconds(ms?: number): string | undefined {
  if (ms === undefined || ms < 0) return undefined
  return formatDuration(ms)
}

export interface ThinkingLineProps {
  /** Streaming or completed reasoning markdown text. */
  content: string
  /** True while the model is still streaming thinking tokens. */
  loading?: boolean
  /** Optional explicit duration in ms; if omitted, measured live while `loading` is true. */
  durationMs?: number
  /** Override auto-collapse behavior. */
  defaultOpen?: boolean
  className?: string
}

/**
 * Collapsible `ThinkingLine`:
 * - Streams open at `opacity-50` muted markdown with chunk fade-in.
 * - Extracts leading `**Header**` or `# Header` if present.
 * - Auto-collapses cleanly when `loading` flips `true -> false` into `Thought 4s`
 *   (or the extracted header title).
 */
export const ThinkingLine = React.memo(function ThinkingLine({
  content,
  loading = false,
  durationMs,
  defaultOpen,
  className,
}: ThinkingLineProps): React.JSX.Element {
  const [open, setOpen] = React.useState<boolean>(
    defaultOpen !== undefined ? defaultOpen : loading
  )
  const prevLoadingRef = React.useRef<boolean>(loading)
  const startTimeRef = React.useRef<number | null>(loading ? Date.now() : null)
  const [measuredMs, setMeasuredMs] = React.useState<number | undefined>(durationMs)

  // Auto-open when streaming starts and auto-collapse when loading flips true -> false
  React.useEffect(() => {
    const wasLoading = prevLoadingRef.current
    prevLoadingRef.current = loading

    if (!wasLoading && loading) {
      startTimeRef.current = Date.now()
      setOpen(true)
    } else if (wasLoading && !loading) {
      if (durationMs === undefined && startTimeRef.current !== null) {
        setMeasuredMs(Date.now() - startTimeRef.current)
      }
      setOpen(false)
    }
  }, [loading, durationMs])

  React.useEffect(() => {
    if (durationMs !== undefined) {
      setMeasuredMs(durationMs)
    }
  }, [durationMs])

  const parsed = React.useMemo(() => parseThinkingHeader(content), [content])
  const effectiveDuration = formatDurationSeconds(durationMs ?? measuredMs)

  const actionLabel = loading
    ? parsed.header ?? "Thinking"
    : parsed.header
      ? parsed.header
      : effectiveDuration
        ? `Thought ${effectiveDuration}`
        : "Thought"

  const detailsLabel =
    !loading && parsed.header && effectiveDuration
      ? effectiveDuration
      : undefined

  const markdownBody = parsed.body || content

  return (
    <CollapsibleStep
      action={actionLabel}
      details={detailsLabel}
      loading={loading}
      tone="tertiary"
      open={open}
      onOpenChange={setOpen}
      collapsible={Boolean(markdownBody.trim())}
      triggerClassName="text-[12.5px]"
      className={cn("text-muted-foreground-2", className)}
    >
      {markdownBody.trim() ? (
        <div className="border-l border-border-1 pl-3 text-[13px] leading-relaxed text-foreground opacity-50 transition-opacity hover:opacity-75">
          <StreamingMarkdown
            content={markdownBody}
            isStreaming={loading}
            mode="minimal"
            className="text-[13px] leading-relaxed"
          />
        </div>
      ) : null}
    </CollapsibleStep>
  )
})
