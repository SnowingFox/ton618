"use client"

import * as React from "react"
import { Collapsible as CollapsiblePrimitive } from "@base-ui/react/collapsible"
import { ArrowUpRight, ChevronRight } from "lucide-react"

import { FileTypeIcon } from "../../icons/file-type-icons"
import { cn } from "../../lib/utils"
import { DiffCodeLine, computeInlineHighlights, useHighlightedDiffLines } from "./diff-syntax"
import { NumberRoll } from "./number-roll"
import { TextShimmer } from "./text-shimmer"

export interface DiffLine {
  type: "add" | "del" | "context" | "hunk"
  content: string
  oldLine?: number
  newLine?: number
}

export interface EditToolViewProps {
  filePath: string
  /** Optional workspace cwd stripped from the display path for cleaner labels. */
  cwd?: string
  /** Pre-parsed diff lines, or provide raw unified `diff` string below. */
  lines?: readonly DiffLine[]
  /** Raw unified diff text (parsed automatically when `lines` is omitted). */
  diff?: string
  /** Optional explicit additions count (inferred from diff if omitted). */
  additions?: number
  /** Optional explicit deletions count (inferred from diff if omitted). */
  deletions?: number
  isStreaming?: boolean
  defaultExpanded?: boolean
  onFileClick?: (filePath: string) => void
  className?: string
}

export function parseUnifiedDiff(diff: string): DiffLine[] {
  const result: DiffLine[] = []
  let oldNum = 0
  let newNum = 0

  for (const rawLine of diff.split("\n")) {
    if (
      rawLine.startsWith("diff --git") ||
      rawLine.startsWith("index ") ||
      rawLine.startsWith("--- ") ||
      rawLine.startsWith("+++ ")
    ) {
      continue
    }

    const hunk = /^@@\s+-(\d+)(?:,\d+)?\s+\+(\d+)(?:,\d+)?\s+@@(.*)$/.exec(rawLine)
    if (hunk) {
      oldNum = Number(hunk[1])
      newNum = Number(hunk[2])
      // Hide synthetic placeholder hunks (`@@ -1 +1 @@`) to keep inline diffs quiet
      if (rawLine.trim() !== "@@ -1 +1 @@") {
        result.push({ type: "hunk", content: rawLine })
      }
      continue
    }

    if (rawLine.startsWith("+")) {
      result.push({ type: "add", content: rawLine.slice(1), newLine: newNum++ })
    } else if (rawLine.startsWith("-")) {
      result.push({ type: "del", content: rawLine.slice(1), oldLine: oldNum++ })
    } else if (rawLine.startsWith(" ")) {
      result.push({
        type: "context",
        content: rawLine.slice(1),
        oldLine: oldNum++,
        newLine: newNum++,
      })
    } else if (rawLine.length > 0) {
      result.push({
        type: "context",
        content: rawLine,
        oldLine: oldNum > 0 ? oldNum++ : undefined,
        newLine: newNum > 0 ? newNum++ : undefined,
      })
    }
  }

  return result
}

/**
 * File name, a short parent-directory hint (`internal/turn`, `…/internal/turn`) and the
 * cwd-relative path of an edited file.
 */
export function splitDisplayPath(
  rawPath: string,
  cwd?: string
): { fileName: string; dirHint?: string; relPath: string } {
  let clean = rawPath.trim()
  if (cwd) {
    const normCwd = cwd.replace(/\/+$/, "")
    if (normCwd && clean.startsWith(`${normCwd}/`)) {
      clean = clean.slice(normCwd.length + 1)
    }
  }
  const parts = clean.split("/").filter(Boolean)
  if (parts.length === 0) return { fileName: rawPath, relPath: rawPath }
  const fileName = parts[parts.length - 1] ?? rawPath
  if (parts.length === 1) return { fileName, relPath: fileName }
  // Keep up to the last 2 parent segments so long paths stay calm & readable
  const parentParts = parts.slice(0, -1)
  const dirHint =
    parentParts.length > 2
      ? `…/${parentParts.slice(-2).join("/")}`
      : parentParts.join("/")
  return { fileName, dirHint, relPath: clean }
}

/**
 * Compact file-edit step row (`EditToolView`):
 * - Collapsed by default into a single quiet 13px line: `Edited <logo> claude_tasks.go +131 −82`.
 *   The file-type logo is the only colour besides the diff counts.
 * - Expands into a hairline card: `<logo> claude_tasks.go  …/internal/harness` with the
 *   counts and the `Diff ↗` action on the right, then the diff with line numbers and
 *   word-level highlights.
 */
export function EditToolView({
  filePath,
  cwd,
  lines,
  diff,
  additions,
  deletions,
  isStreaming = false,
  defaultExpanded = false,
  onFileClick,
  className,
}: EditToolViewProps): React.JSX.Element {
  const [open, setOpen] = React.useState(defaultExpanded)

  const parsedLines = React.useMemo(() => {
    if (lines) return lines
    if (diff) return parseUnifiedDiff(diff)
    return []
  }, [lines, diff])

  const counts = React.useMemo(() => {
    let add = 0
    let del = 0
    for (const line of parsedLines) {
      if (line.type === "add") add += 1
      else if (line.type === "del") del += 1
    }
    return {
      add: additions ?? add,
      del: deletions ?? del,
    }
  }, [parsedLines, additions, deletions])

  const hasDiff = parsedLines.length > 0
  const { fileName, dirHint, relPath } = React.useMemo(
    () => splitDisplayPath(filePath, cwd),
    [filePath, cwd]
  )
  const isCreated =
    !isStreaming &&
    counts.add > 0 &&
    counts.del === 0 &&
    parsedLines.every((l) => l.type !== "context")
  const actionLabel = isStreaming ? "Editing" : isCreated ? "Created" : "Edited"

  const headerRow = (
    <span className="flex min-w-0 items-baseline gap-1.5">
      {isStreaming ? (
        <TextShimmer tone="secondary" className="shrink-0 font-medium">
          {actionLabel}
        </TextShimmer>
      ) : (
        <span className="shrink-0 font-medium text-muted-foreground-2 transition-colors group-hover/step:text-muted-foreground-1">
          {actionLabel}
        </span>
      )}
      <span title={relPath} className="flex min-w-0 items-baseline gap-1">
        <FileTypeIcon
          name={fileName}
          className="size-3.5 self-center"
          data-slot="edit-file-logo"
        />
        <span className="truncate font-mono text-[12.5px] font-medium text-foreground/90">
          {fileName}
        </span>
      </span>
      {(counts.add > 0 || counts.del > 0) && (
        <span className="inline-flex shrink-0 items-baseline gap-1.5 font-mono text-[11.5px] tabular-nums">
          {counts.add > 0 && (
            <NumberRoll value={counts.add} prefix="+" className="text-diff-add/85" />
          )}
          {counts.del > 0 && (
            <NumberRoll value={counts.del} prefix="−" className="text-diff-del/85" />
          )}
        </span>
      )}
    </span>
  )

  if (!hasDiff) {
    return (
      <div
        data-slot="edit-tool-view"
        className={cn(
          "group/step flex min-h-6 items-center gap-1.5 text-[13px] leading-[18px]",
          className
        )}
      >
        {headerRow}
        {onFileClick && (
          <button
            type="button"
            onClick={() => onFileClick(filePath)}
            title="Open in diff drawer"
            className="inline-flex size-5 shrink-0 cursor-pointer items-center justify-center rounded-sm text-muted-foreground-3 opacity-0 transition-opacity group-hover/step:opacity-100 hover:bg-secondary hover:text-foreground focus-visible:opacity-100"
          >
            <ArrowUpRight className="size-3" />
          </button>
        )}
      </div>
    )
  }

  return (
    <CollapsiblePrimitive.Root
      data-slot="edit-tool-view"
      open={open}
      onOpenChange={setOpen}
      className={cn("group/step flex flex-col", className)}
    >
      <div className="flex min-h-6 items-center gap-1">
        <CollapsiblePrimitive.Trigger
          data-slot="edit-tool-trigger"
          className="flex min-h-6 w-fit max-w-full min-w-0 cursor-pointer items-center gap-1.5 py-0.5 text-left text-[13px] leading-[18px] outline-none select-none focus-visible:text-foreground"
        >
          {headerRow}
          <ChevronRight
            aria-hidden="true"
            className="glass-collapsible-chevron size-3.5 shrink-0 text-muted-foreground-2"
          />
        </CollapsiblePrimitive.Trigger>
        {onFileClick && (
          <button
            type="button"
            onClick={() => onFileClick(filePath)}
            title="Open in diff drawer"
            aria-label={`Open ${fileName} in diff drawer`}
            className="inline-flex size-5 shrink-0 cursor-pointer items-center justify-center rounded-sm text-muted-foreground-3 opacity-0 transition-opacity group-hover/step:opacity-100 hover:bg-secondary hover:text-foreground focus-visible:opacity-100"
          >
            <ArrowUpRight className="size-3" />
          </button>
        )}
      </div>

      <CollapsiblePrimitive.Panel
        data-slot="edit-tool-panel"
        className="glass-collapsible-panel"
      >
        <div className="pt-1 pb-1.5">
          {/* Built only while the panel is shown: a closed panel renders nothing, but its rows
              used to be created on every render of the transcript (TON-147) */}
          <EditDiffCard
            filePath={filePath}
            fileName={fileName}
            dirHint={dirHint}
            relPath={relPath}
            counts={counts}
            parsedLines={parsedLines}
            onFileClick={onFileClick}
          />
        </div>
      </CollapsiblePrimitive.Panel>
    </CollapsiblePrimitive.Root>
  )
}

/** Diffs with at least this many rows render their rows in skippable blocks. */
const DIFF_CHUNK_MIN_ROWS = 300
const DIFF_CHUNK_ROWS = 100

interface EditDiffCardProps {
  filePath: string
  fileName: string
  dirHint?: string
  relPath: string
  counts: { add: number; del: number }
  parsedLines: readonly DiffLine[]
  onFileClick?: (filePath: string) => void
}

/** The expanded card: header and the diff with line numbers, syntax colours and word emphasis. */
const EditDiffCard = React.memo(function EditDiffCard({
  filePath,
  fileName,
  dirHint,
  relPath,
  counts,
  parsedLines,
  onFileClick,
}: EditDiffCardProps): React.JSX.Element {
  const tokenLines = useHighlightedDiffLines(parsedLines, filePath, true)
  const inlineHighlights = React.useMemo(
    () => computeInlineHighlights(parsedLines),
    [parsedLines]
  )

  // Row blocks for long diffs; short ones render as before.
  const chunks = React.useMemo(() => {
    if (parsedLines.length < DIFF_CHUNK_MIN_ROWS) return null
    const out: { start: number; end: number }[] = []
    for (let start = 0; start < parsedLines.length; start += DIFF_CHUNK_ROWS) {
      out.push({ start, end: Math.min(parsedLines.length, start + DIFF_CHUNK_ROWS) })
    }
    return out
  }, [parsedLines])

  const renderRow = (line: DiffLine, index: number): React.ReactNode => {
    if (line.type === "hunk") {
      return (
        <div
          key={index}
          className={cn(
            "border-y border-sky-500/12 bg-sky-500/[0.06] px-2.5 py-0.5 text-[10.5px] text-sky-700/85 select-none dark:bg-sky-400/[0.08] dark:text-sky-300/85",
            // The diff's first row, also when long diffs render in blocks
            index === 0 && "first:border-t-0"
          )}
        >
          {line.content}
        </div>
      )
    }

    const marker =
      line.type === "add" ? "+" : line.type === "del" ? "−" : " "
    const lineTokens = tokenLines?.[index]
    const emphasisRange = inlineHighlights.get(index)

    return (
      <div
        key={index}
        className={cn(
          "grid grid-cols-[2rem_2rem_1rem_minmax(0,1fr)] border-l-2 pr-2.5",
          line.type === "add" && "border-l-diff-add/70 bg-diff-add-wash text-foreground",
          line.type === "del" && "border-l-diff-del/70 bg-diff-del-wash text-foreground",
          line.type === "context" && "border-l-transparent text-foreground/75"
        )}
      >
        <span
          className={cn(
            "pr-1.5 text-right text-[10.5px] tabular-nums select-none",
            line.type === "del"
              ? "bg-diff-del/[0.08] text-diff-del/75"
              : line.type === "add"
                ? "bg-diff-add/[0.08] text-muted-foreground-3/60"
                : "text-muted-foreground-3/80"
          )}
        >
          {line.oldLine ?? ""}
        </span>
        <span
          className={cn(
            "pr-1.5 text-right text-[10.5px] tabular-nums select-none",
            line.type === "add"
              ? "bg-diff-add/[0.08] text-diff-add/75"
              : line.type === "del"
                ? "bg-diff-del/[0.08] text-muted-foreground-3/60"
                : "text-muted-foreground-3/80"
          )}
        >
          {line.newLine ?? ""}
        </span>
        <span
          className={cn(
            "text-center font-medium select-none",
            line.type === "add" && "text-diff-add",
            line.type === "del" && "text-diff-del",
            line.type === "context" && "text-muted-foreground-3/50"
          )}
        >
          {marker}
        </span>
        <DiffCodeLine
          content={line.content}
          tokens={lineTokens}
          emphasisRange={emphasisRange}
          emphasisClassName={
            line.type === "add"
              ? "bg-diff-add-emphasis"
              : line.type === "del"
                ? "bg-diff-del-emphasis"
                : undefined
          }
          className="whitespace-pre-wrap break-all"
        />
      </div>
    )
  }

  return (
    <div className="overflow-hidden rounded-[10px] border-[0.5px] border-border-2/80 bg-card shadow-[var(--sh-plate)]">
      <div
        data-slot="edit-card-header"
        className="flex h-8 items-center justify-between gap-3 border-b-[0.5px] border-border-1 px-2.5 text-[11.5px]"
      >
        <span title={relPath} className="flex min-w-0 items-center gap-1.5 font-mono">
          <FileTypeIcon name={fileName} className="size-3.5" />
          <span className="min-w-0 truncate font-medium text-foreground">{fileName}</span>
          {dirHint && (
            // The directory gives way first; the file name only truncates once it is gone
            <span
              data-slot="edit-card-dir"
              className="min-w-0 shrink-[100] truncate text-muted-foreground-3"
            >
              {dirHint}
            </span>
          )}
        </span>
        <span className="flex shrink-0 items-center gap-2">
          {(counts.add > 0 || counts.del > 0) && (
            <span className="inline-flex items-center gap-1.5 font-mono text-[11px] font-medium tabular-nums">
              {counts.add > 0 && <span className="text-diff-add">+{counts.add}</span>}
              {counts.del > 0 && <span className="text-diff-del">−{counts.del}</span>}
            </span>
          )}
          {onFileClick && (
            <button
              type="button"
              onClick={() => onFileClick(filePath)}
              className="inline-flex shrink-0 cursor-pointer items-center gap-0.5 rounded-sm px-1.5 py-0.5 text-[11px] font-medium text-muted-foreground-2 transition-colors hover:bg-secondary hover:text-foreground"
            >
              <span>Diff</span>
              <ArrowUpRight className="size-3" />
            </button>
          )}
        </span>
      </div>
      <div
        data-slot="edit-diff-body"
        className="max-h-[280px] overflow-auto py-0.5 font-mono text-[11.5px] leading-[18px]"
      >
        {chunks
          ? chunks.map((chunk) => (
              // Long diffs (TON-147): rows in blocks with `content-visibility: auto`, so only
              // the rows in the 280px window get styled, laid out and painted.
              <div
                key={chunk.start}
                data-slot="edit-diff-chunk"
                style={
                  chunk.start === 0
                    ? // What opens on screen paints exactly as before (no containment)
                      undefined
                    : {
                        contentVisibility: "auto",
                        // Rows are 18px (`leading-[18px]`); hunk rows are a little taller,
                        // and the block's real size replaces this once it has been shown.
                        containIntrinsicSize: `auto ${(chunk.end - chunk.start) * 18}px`,
                      }
                }
              >
                {parsedLines
                  .slice(chunk.start, chunk.end)
                  .map((line, k) => renderRow(line, chunk.start + k))}
              </div>
            ))
          : parsedLines.map(renderRow)}
      </div>
    </div>
  )
})
