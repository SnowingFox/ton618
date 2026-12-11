"use client"

import * as React from "react"
import { Collapsible as CollapsiblePrimitive } from "@base-ui/react/collapsible"
import { ArrowUpRight, ChevronRight } from "lucide-react"

import { cn } from "../../lib/utils"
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

function splitDisplayPath(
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
 * - Collapsed by default into a single quiet 13px line (`Edited claude_tasks.go harness/ +131 −82`).
 * - Expands smoothly on click to reveal a compact, hairline-shadowed diff preview.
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
  const actionLabel = isStreaming
    ? "Editing"
    : counts.add > 0 && counts.del === 0 && parsedLines.every((l) => l.type !== "context")
      ? "Created"
      : "Edited"

  const headerRow = (
    <span className="flex min-w-0 items-baseline gap-1.5 truncate">
      {isStreaming ? (
        <TextShimmer tone="secondary" className="shrink-0 font-medium">
          {actionLabel}
        </TextShimmer>
      ) : (
        <span className="shrink-0 font-medium text-muted-foreground-2 transition-colors group-hover/step:text-muted-foreground-1">
          {actionLabel}
        </span>
      )}
      <span
        title={relPath}
        className="truncate font-mono text-[12.5px] font-medium text-foreground/90"
      >
        {fileName}
      </span>
      {dirHint && (
        <span className="hidden truncate font-mono text-[11.5px] text-muted-foreground-3 sm:inline">
          {dirHint}
        </span>
      )}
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
          <div className="overflow-hidden rounded-[var(--radius-card)] border-[0.5px] border-[var(--card-hairline)] bg-card shadow-[var(--sh-card)]">
            <div className="flex h-7 items-center justify-between gap-2 border-b-[0.5px] border-border-1 px-2.5 text-[11.5px]">
              <span
                title={relPath}
                className="min-w-0 truncate font-mono text-muted-foreground-2"
              >
                {relPath}
              </span>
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
            </div>
            <div
              data-slot="edit-diff-body"
              className="max-h-[260px] overflow-auto py-0.5 font-mono text-[11.5px] leading-[17px]"
            >
              {parsedLines.map((line, index) => {
                if (line.type === "hunk") {
                  return (
                    <div
                      key={index}
                      className="bg-section/60 px-2.5 py-0.5 text-[10.5px] text-muted-foreground-3 select-none"
                    >
                      {line.content}
                    </div>
                  )
                }

                const marker =
                  line.type === "add" ? "+" : line.type === "del" ? "−" : " "

                return (
                  <div
                    key={index}
                    className={cn(
                      "grid grid-cols-[1.75rem_1.75rem_0.9rem_minmax(0,1fr)] px-2",
                      line.type === "add" && "bg-diff-add-wash text-foreground",
                      line.type === "del" && "bg-diff-del-wash text-foreground",
                      line.type === "context" && "text-muted-foreground-2"
                    )}
                  >
                    <span className="pr-1.5 text-right text-[10.5px] text-muted-foreground-3 tabular-nums select-none">
                      {line.oldLine ?? ""}
                    </span>
                    <span className="pr-1.5 text-right text-[10.5px] text-muted-foreground-3 tabular-nums select-none">
                      {line.newLine ?? ""}
                    </span>
                    <span
                      className={cn(
                        "select-none",
                        line.type === "add" && "text-diff-add",
                        line.type === "del" && "text-diff-del",
                        line.type === "context" && "text-muted-foreground-3"
                      )}
                    >
                      {marker}
                    </span>
                    <span className="whitespace-pre-wrap break-all">{line.content}</span>
                  </div>
                )
              })}
            </div>
          </div>
        </div>
      </CollapsiblePrimitive.Panel>
    </CollapsiblePrimitive.Root>
  )
}
