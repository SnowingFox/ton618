import * as React from "react";
import {
  DiffCodeLine,
  cn,
  computeInlineHighlights,
  parseUnifiedDiff,
  useHighlightedDiffLines,
} from "@ton618/ui";
import { toSplitRows } from "./git-diff-model";

export interface DiffPatchViewerProps {
  filePath: string;
  patch: string;
  mode: "unified" | "split";
  wrap: boolean;
}

export function DiffPatchViewer({
  filePath,
  patch,
  mode,
  wrap,
}: DiffPatchViewerProps): React.JSX.Element {
  const lines = React.useMemo(() => parseUnifiedDiff(patch || ""), [patch]);
  const splitRows = React.useMemo(
    () => (mode === "split" ? toSplitRows(lines) : []),
    [lines, mode],
  );
  const tokenLines = useHighlightedDiffLines(lines, filePath, lines.length > 0);
  const inlineHighlights = React.useMemo(
    () => computeInlineHighlights(lines),
    [lines],
  );

  if (lines.length === 0) {
    return (
      <div className="px-4 py-3 text-caption text-muted-foreground-2">
        No textual diff available for this file.
      </div>
    );
  }

  const lineTextClass = wrap
    ? "whitespace-pre-wrap break-words"
    : "whitespace-pre";

  if (mode === "split") {
    return (
      <div
        className="overflow-x-auto font-mono leading-[20px]"
        style={{ fontSize: "var(--code-font-size, 12px)" }}
      >
        {splitRows.map((row, idx) => {
          if (row.hunk) {
            return (
              <div
                key={idx}
                className="border-y border-sky-500/12 bg-sky-500/[0.06] px-3 py-1 text-[11px] text-sky-700/85 select-none first:border-t-0 dark:bg-sky-400/[0.08] dark:text-sky-300/85"
              >
                {row.hunk}
              </div>
            );
          }
          const leftTokens =
            row.leftIndex !== undefined ? tokenLines?.[row.leftIndex] : undefined;
          const rightTokens =
            row.rightIndex !== undefined ? tokenLines?.[row.rightIndex] : undefined;
          const leftEmphasis =
            row.leftIndex !== undefined
              ? inlineHighlights.get(row.leftIndex)
              : undefined;
          const rightEmphasis =
            row.rightIndex !== undefined
              ? inlineHighlights.get(row.rightIndex)
              : undefined;
          return (
            <div
              key={idx}
              className="grid grid-cols-2 divide-x divide-border-1"
            >
              <div
                className={cn(
                  "grid grid-cols-[2.5rem_1rem_minmax(0,1fr)] border-l-2 pr-2 py-px",
                  row.left?.type === "del"
                    ? "border-l-diff-del/70 bg-diff-del-wash text-foreground"
                    : "border-l-transparent text-foreground/80",
                )}
              >
                <span
                  className={cn(
                    "pr-2 text-right text-[11px] tabular-nums select-none",
                    row.left?.type === "del"
                      ? "bg-diff-del/[0.08] text-diff-del/75"
                      : "text-muted-foreground-3/85",
                  )}
                >
                  {row.left?.oldLine ?? ""}
                </span>
                <span
                  className={cn(
                    "text-center font-medium select-none",
                    row.left?.type === "del"
                      ? "text-diff-del"
                      : "text-muted-foreground-3/40",
                  )}
                >
                  {row.left?.type === "del" ? "−" : " "}
                </span>
                {row.left ? (
                  <DiffCodeLine
                    content={row.left.content}
                    tokens={leftTokens}
                    emphasisRange={leftEmphasis}
                    emphasisClassName={
                      row.left.type === "del" ? "bg-diff-del-emphasis" : undefined
                    }
                    className={lineTextClass}
                  />
                ) : (
                  <span />
                )}
              </div>
              <div
                className={cn(
                  "grid grid-cols-[2.5rem_1rem_minmax(0,1fr)] border-l-2 pr-2 py-px",
                  row.right?.type === "add"
                    ? "border-l-diff-add/70 bg-diff-add-wash text-foreground"
                    : "border-l-transparent text-foreground/80",
                )}
              >
                <span
                  className={cn(
                    "pr-2 text-right text-[11px] tabular-nums select-none",
                    row.right?.type === "add"
                      ? "bg-diff-add/[0.08] text-diff-add/75"
                      : "text-muted-foreground-3/85",
                  )}
                >
                  {row.right?.newLine ?? ""}
                </span>
                <span
                  className={cn(
                    "text-center font-medium select-none",
                    row.right?.type === "add"
                      ? "text-diff-add"
                      : "text-muted-foreground-3/40",
                  )}
                >
                  {row.right?.type === "add" ? "+" : " "}
                </span>
                {row.right ? (
                  <DiffCodeLine
                    content={row.right.content}
                    tokens={rightTokens}
                    emphasisRange={rightEmphasis}
                    emphasisClassName={
                      row.right.type === "add" ? "bg-diff-add-emphasis" : undefined
                    }
                    className={lineTextClass}
                  />
                ) : (
                  <span />
                )}
              </div>
            </div>
          );
        })}
      </div>
    );
  }

  return (
    <div
      className="overflow-x-auto font-mono leading-[20px]"
      style={{ fontSize: "var(--code-font-size, 12px)" }}
    >
      {lines.map((line, idx) => {
        if (line.type === "hunk") {
          return (
            <div
              key={idx}
              className="border-y border-sky-500/12 bg-sky-500/[0.06] px-3 py-1 text-[11px] text-sky-700/85 select-none first:border-t-0 dark:bg-sky-400/[0.08] dark:text-sky-300/85"
            >
              {line.content}
            </div>
          );
        }
        const marker =
          line.type === "add" ? "+" : line.type === "del" ? "−" : " ";
        const lineTokens = tokenLines?.[idx];
        const emphasisRange = inlineHighlights.get(idx);
        return (
          <div
            key={idx}
            className={cn(
              "grid grid-cols-[2.5rem_2.5rem_1.15rem_minmax(0,1fr)] border-l-2 pr-2 py-px",
              line.type === "add" && "border-l-diff-add/70 bg-diff-add-wash text-foreground",
              line.type === "del" && "border-l-diff-del/70 bg-diff-del-wash text-foreground",
              line.type === "context" && "border-l-transparent text-foreground/80",
            )}
          >
            <span
              className={cn(
                "pr-2 text-right text-[11px] tabular-nums select-none",
                line.type === "del"
                  ? "bg-diff-del/[0.08] text-diff-del/75"
                  : line.type === "add"
                    ? "bg-diff-add/[0.08] text-muted-foreground-3/60"
                    : "text-muted-foreground-3/85",
              )}
            >
              {line.oldLine ?? ""}
            </span>
            <span
              className={cn(
                "pr-2 text-right text-[11px] tabular-nums select-none",
                line.type === "add"
                  ? "bg-diff-add/[0.08] text-diff-add/75"
                  : line.type === "del"
                    ? "bg-diff-del/[0.08] text-muted-foreground-3/60"
                    : "text-muted-foreground-3/85",
              )}
            >
              {line.newLine ?? ""}
            </span>
            <span
              className={cn(
                "text-center font-medium select-none",
                line.type === "add" && "text-diff-add",
                line.type === "del" && "text-diff-del",
                line.type === "context" && "text-muted-foreground-3/45",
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
              className={cn("pl-0.5", lineTextClass)}
            />
          </div>
        );
      })}
    </div>
  );
}
