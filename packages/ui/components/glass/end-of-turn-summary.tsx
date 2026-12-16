"use client"

import * as React from "react"
import { Collapsible as CollapsiblePrimitive } from "@base-ui/react/collapsible"
import { ArrowUpRight, ChevronRight } from "lucide-react"

import { cn } from "../../lib/utils"
import { NumberRoll } from "./number-roll"

export interface ChangedFileSummary {
  path: string
  additions: number
  deletions: number
  status?: "added" | "modified" | "deleted" | "renamed"
}

export interface EndOfTurnSummaryProps {
  files: readonly ChangedFileSummary[]
  /** Number of files shown before the "Show N more" toggle. Default: 4. */
  initialVisibleCount?: number
  defaultExpanded?: boolean
  onReview?: () => void
  onSelectFile?: (path: string) => void
  reviewLabel?: string
  className?: string
}

function splitPathParts(path: string): { name: string; dir?: string } {
  const clean = path.replace(/^\/+/, "")
  const slash = clean.lastIndexOf("/")
  if (slash === -1) return { name: clean }
  return {
    name: clean.slice(slash + 1),
    dir: clean.slice(0, slash + 1),
  }
}

/**
 * Restrained end-of-turn changed-files summary:
 * - Hairline card (`--card-hairline` + `--sh-card`, no heavy border or outdent).
 * - Compact 32px header with quiet sentence-case count, muted `+N −M` counters,
 *   and a subtle ghost `Review` action.
 * - Compact `filename  dir/` rows inside a smooth `@base-ui/react/collapsible`.
 */
export function EndOfTurnSummary({
  files,
  initialVisibleCount = 4,
  defaultExpanded = true,
  onReview,
  onSelectFile,
  reviewLabel = "Review",
  className,
}: EndOfTurnSummaryProps): React.JSX.Element | null {
  const [open, setOpen] = React.useState(defaultExpanded)
  const [showAll, setShowAll] = React.useState(false)

  const totals = React.useMemo(() => {
    let additions = 0
    let deletions = 0
    for (const file of files) {
      additions += file.additions
      deletions += file.deletions
    }
    return { additions, deletions }
  }, [files])

  if (files.length === 0) return null

  const visibleFiles = showAll ? files : files.slice(0, initialVisibleCount)
  const remainingCount = Math.max(0, files.length - visibleFiles.length)
  const fileCountLabel = `${files.length} ${files.length === 1 ? "file" : "files"} changed`

  return (
    <CollapsiblePrimitive.Root
      data-slot="end-of-turn-summary"
      open={open}
      onOpenChange={setOpen}
      className={cn(
        "overflow-hidden rounded-[var(--radius-card)] border-[0.5px] border-[var(--card-hairline)] bg-card/90 text-card-foreground shadow-[var(--sh-card)]",
        className
      )}
    >
      <div className="flex min-h-8 items-center justify-between gap-2 px-2.5 py-1">
        <CollapsiblePrimitive.Trigger
          className="group/eot flex min-w-0 flex-1 cursor-pointer items-center gap-1.5 text-left text-[12.5px] outline-none select-none"
        >
          <ChevronRight
            aria-hidden="true"
            className={cn(
              "size-3.5 shrink-0 text-muted-foreground-3 transition-transform duration-150 ease-out group-hover/eot:text-muted-foreground-1",
              open && "rotate-90"
            )}
          />
          <span className="truncate font-medium text-muted-foreground-1 transition-colors group-hover/eot:text-foreground">
            {fileCountLabel}
          </span>
          {(totals.additions > 0 || totals.deletions > 0) && (
            <span className="inline-flex shrink-0 items-baseline gap-1.5 font-mono text-[11.5px] tabular-nums">
              {totals.additions > 0 && (
                <NumberRoll value={totals.additions} prefix="+" className="text-diff-add/85" />
              )}
              {totals.deletions > 0 && (
                <NumberRoll value={totals.deletions} prefix="−" className="text-diff-del/85" />
              )}
            </span>
          )}
        </CollapsiblePrimitive.Trigger>

        {onReview && (
          <button
            type="button"
            onClick={onReview}
            className="inline-flex h-6 shrink-0 cursor-pointer items-center gap-1 rounded-md px-2 text-[12px] font-medium text-muted-foreground-1 outline-none transition-colors hover:bg-secondary hover:text-foreground focus-visible:bg-secondary focus-visible:text-foreground"
          >
            <span>{reviewLabel}</span>
            <ArrowUpRight className="size-3 text-muted-foreground-3" />
          </button>
        )}
      </div>

      <CollapsiblePrimitive.Panel className="glass-collapsible-panel mx-0 px-0">
        <div className="border-t-[0.5px] border-border-1/70 px-1 py-1">
          {visibleFiles.map((file) => {
            const { name, dir } = splitPathParts(file.path)
            const statusChar =
              file.status === "added"
                ? "A"
                : file.status === "deleted"
                  ? "D"
                  : file.status === "renamed"
                    ? "R"
                    : undefined

            return (
              <button
                key={file.path}
                type="button"
                title={file.path}
                onClick={() => onSelectFile?.(file.path)}
                className={cn(
                  "flex min-h-[26px] w-full items-center justify-between gap-3 rounded-md px-2 py-0.5 text-left text-[12px] outline-none transition-colors",
                  onSelectFile
                    ? "cursor-pointer hover:bg-popover-hover focus-visible:bg-popover-hover"
                    : "cursor-default"
                )}
              >
                <span className="flex min-w-0 items-baseline gap-1.5 truncate font-mono">
                  <span className="shrink-0 font-medium text-foreground/90">{name}</span>
                  {dir && (
                    <span className="truncate text-[11px] text-muted-foreground-3">{dir}</span>
                  )}
                </span>
                <span className="flex shrink-0 items-center gap-1.5 font-mono text-[11px] tabular-nums">
                  {statusChar && (
                    <span className="text-[10px] text-muted-foreground-3">{statusChar}</span>
                  )}
                  {file.additions > 0 && (
                    <span className="text-diff-add/85">+{file.additions}</span>
                  )}
                  {file.deletions > 0 && (
                    <span className="text-diff-del/85">−{file.deletions}</span>
                  )}
                </span>
              </button>
            )
          })}

          {remainingCount > 0 && (
            <button
              type="button"
              onClick={() => setShowAll(true)}
              className="mt-0.5 flex h-6 w-full cursor-pointer items-center rounded-md px-2 text-[11.5px] font-medium text-muted-foreground-2 transition-colors hover:bg-popover-hover hover:text-foreground"
            >
              Show {remainingCount} more
            </button>
          )}
        </div>
      </CollapsiblePrimitive.Panel>
    </CollapsiblePrimitive.Root>
  )
}
