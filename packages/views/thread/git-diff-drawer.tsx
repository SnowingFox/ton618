import * as React from "react";
import {
  Columns2,
  FileDiff,
  GitBranch,
  RefreshCw,
  Rows2,
  X,
} from "lucide-react";
import {
  useTargetGit,
  useThemeStore,
  useUpdatePreferences,
  type DiffFileSummary,
  type GitFileStatus,
} from "@ton618/core";
import {
  Button,
  NumberRoll,
  SideSheet,
  SideSheetBack,
  Tooltip,
  TooltipContent,
  TooltipTrigger,
  cn,
  parseUnifiedDiff,
  type DiffLine,
  type SideSheetPresentation,
} from "@ton618/ui";

export interface GitDiffDrawerProps {
  targetId?: string;
  cwd?: string;
  focusedFile?: string | null;
  onSelectFile?: (path: string | null) => void;
  onClose: () => void;
  className?: string;
  /** Docked beside the transcript, over it (tablets), or full screen (phones). */
  presentation?: SideSheetPresentation;
}

function fileStatusBadge(status: GitFileStatus | string): {
  letter: string;
  className: string;
} {
  switch (status) {
    case "added":
      return { letter: "A", className: "bg-diff-add-wash text-diff-add" };
    case "deleted":
      return { letter: "D", className: "bg-diff-del-wash text-diff-del" };
    case "renamed":
      return { letter: "R", className: "bg-primary-soft text-primary-ink" };
    case "untracked":
      return { letter: "?", className: "bg-secondary text-muted-foreground-1" };
    case "conflicted":
      return { letter: "!", className: "bg-destructive-soft text-destructive" };
    case "modified":
    default:
      return { letter: "M", className: "bg-foreground/[0.07] text-foreground" };
  }
}

interface SplitRow {
  left?: DiffLine;
  right?: DiffLine;
  hunk?: string;
}

function toSplitRows(lines: readonly DiffLine[]): SplitRow[] {
  const rows: SplitRow[] = [];
  let i = 0;
  while (i < lines.length) {
    const cur = lines[i];
    if (!cur) break;
    if (cur.type === "hunk") {
      rows.push({ hunk: cur.content });
      i += 1;
      continue;
    }
    if (cur.type === "context") {
      rows.push({ left: cur, right: cur });
      i += 1;
      continue;
    }
    // Pair consecutive deletions & additions side by side
    const dels: DiffLine[] = [];
    const adds: DiffLine[] = [];
    while (i < lines.length && lines[i]?.type === "del") {
      dels.push(lines[i]!);
      i += 1;
    }
    while (i < lines.length && lines[i]?.type === "add") {
      adds.push(lines[i]!);
      i += 1;
    }
    const maxLen = Math.max(dels.length, adds.length);
    for (let j = 0; j < maxLen; j++) {
      rows.push({ left: dels[j], right: adds[j] });
    }
  }
  return rows;
}

function DiffPatchViewer({
  diff,
  mode,
}: {
  diff: DiffFileSummary;
  mode: "unified" | "split";
}): React.JSX.Element {
  const lines = React.useMemo(
    () => parseUnifiedDiff(diff.patch || ""),
    [diff.patch],
  );
  const splitRows = React.useMemo(
    () => (mode === "split" ? toSplitRows(lines) : []),
    [lines, mode],
  );

  if (lines.length === 0) {
    return (
      <div className="px-3 py-4 text-caption text-muted-foreground-2">
        No textual diff available for this file.
      </div>
    );
  }

  if (mode === "split") {
    return (
      <div
        className="overflow-x-auto font-mono leading-[18px]"
        style={{ fontSize: "var(--code-font-size, 12px)" }}
      >
        {splitRows.map((row, idx) => {
          if (row.hunk) {
            return (
              <div
                key={idx}
                className="bg-section px-2.5 py-0.5 text-[11px] text-muted-foreground-2 select-none"
              >
                {row.hunk}
              </div>
            );
          }
          return (
            <div
              key={idx}
              className="grid grid-cols-2 divide-x divide-border-1"
            >
              <div
                className={cn(
                  "grid grid-cols-[2rem_minmax(0,1fr)] px-1.5",
                  row.left?.type === "del"
                    ? "bg-diff-del-wash text-foreground"
                    : "text-muted-foreground-1",
                )}
              >
                <span className="pr-1.5 text-right text-[10px] text-muted-foreground-3 tabular-nums select-none">
                  {row.left?.oldLine ?? ""}
                </span>
                <span className="whitespace-pre-wrap break-all">
                  {row.left?.content ?? ""}
                </span>
              </div>
              <div
                className={cn(
                  "grid grid-cols-[2rem_minmax(0,1fr)] px-1.5",
                  row.right?.type === "add"
                    ? "bg-diff-add-wash text-foreground"
                    : "text-muted-foreground-1",
                )}
              >
                <span className="pr-1.5 text-right text-[10px] text-muted-foreground-3 tabular-nums select-none">
                  {row.right?.newLine ?? ""}
                </span>
                <span className="whitespace-pre-wrap break-all">
                  {row.right?.content ?? ""}
                </span>
              </div>
            </div>
          );
        })}
      </div>
    );
  }

  return (
    <div
      className="overflow-x-auto font-mono leading-[18px]"
      style={{ fontSize: "var(--code-font-size, 12px)" }}
    >
      {lines.map((line, idx) => {
        if (line.type === "hunk") {
          return (
            <div
              key={idx}
              className="bg-section px-3 py-0.5 text-[11px] text-muted-foreground-2 select-none"
            >
              {line.content}
            </div>
          );
        }
        const marker =
          line.type === "add" ? "+" : line.type === "del" ? "-" : " ";
        return (
          <div
            key={idx}
            className={cn(
              "grid grid-cols-[2rem_2rem_0.9rem_minmax(0,1fr)] px-2",
              line.type === "add" && "bg-diff-add-wash text-foreground",
              line.type === "del" && "bg-diff-del-wash text-foreground",
              line.type === "context" && "text-muted-foreground-1",
            )}
          >
            <span className="pr-1.5 text-right text-[10px] text-muted-foreground-3 tabular-nums select-none">
              {line.oldLine ?? ""}
            </span>
            <span className="pr-1.5 text-right text-[10px] text-muted-foreground-3 tabular-nums select-none">
              {line.newLine ?? ""}
            </span>
            <span
              className={cn(
                "font-semibold select-none",
                line.type === "add" && "text-diff-add",
                line.type === "del" && "text-diff-del",
                line.type === "context" && "text-muted-foreground-3",
              )}
            >
              {marker}
            </span>
            <span className="whitespace-pre-wrap break-all">
              {line.content}
            </span>
          </div>
        );
      })}
    </div>
  );
}

export function GitDiffDrawer({
  targetId,
  cwd,
  focusedFile,
  onSelectFile,
  onClose,
  className,
  presentation = "docked",
}: GitDiffDrawerProps): React.JSX.Element {
  const diffView = useThemeStore((s) => s.diffView);
  const setDiffView = useThemeStore((s) => s.setDiffView);
  const updatePrefs = useUpdatePreferences();

  const gitQuery = useTargetGit(targetId, cwd, {
    enabled: Boolean(targetId && cwd),
  });

  const data = gitQuery.data;
  const files = data?.files ?? [];
  const diffs = data?.diffs ?? [];

  const [selectedPath, setSelectedPath] = React.useState<string | null>(
    focusedFile ?? null,
  );

  React.useEffect(() => {
    if (focusedFile) {
      setSelectedPath(focusedFile);
    }
  }, [focusedFile]);

  const effectivePath =
    selectedPath && (files.some((f) => f.path === selectedPath) || diffs.some((d) => d.path === selectedPath))
      ? selectedPath
      : (diffs[0]?.path ?? files[0]?.path ?? null);

  const activeDiff = diffs.find((d) => d.path === effectivePath);

  const toggleDiffMode = () => {
    const next = diffView === "unified" ? "split" : "unified";
    setDiffView(next);
    updatePrefs.mutate({ diffView: next });
  };

  return (
    <SideSheet
      data-slot="git-diff-drawer"
      label="Changes"
      onClose={onClose}
      presentation={presentation}
      className={className}
    >
      {/* Header */}
      <div className="flex h-11 shrink-0 items-center justify-between gap-2 border-b border-border-1 px-3">
        <div className="flex min-w-0 items-center gap-2">
          <SideSheetBack className="-ml-1" />
          <FileDiff className="size-4 shrink-0 text-muted-foreground-1" />
          <span className="truncate text-label font-medium text-foreground">
            Changes
          </span>
          {data?.branch && (
            <span className="inline-flex max-w-[130px] items-center gap-1 truncate rounded-sm bg-secondary px-1.5 py-0.5 font-mono text-micro text-muted-foreground-1">
              <GitBranch className="size-3 shrink-0" />
              <span className="truncate">{data.branch}</span>
            </span>
          )}
        </div>

        <div className="flex shrink-0 items-center gap-1">
          {data && (data.totalAdditions > 0 || data.totalDeletions > 0) && (
            <span className="mr-1 inline-flex items-center gap-1 font-mono text-micro tabular-nums">
              {data.totalAdditions > 0 && (
                <NumberRoll
                  value={data.totalAdditions}
                  prefix="+"
                  className="text-diff-add"
                />
              )}
              {data.totalDeletions > 0 && (
                <NumberRoll
                  value={data.totalDeletions}
                  prefix="-"
                  className="text-diff-del"
                />
              )}
            </span>
          )}

          <Tooltip>
            <TooltipTrigger
              render={
                <Button
                  type="button"
                  variant="ghost"
                  size="icon-xs"
                  onClick={toggleDiffMode}
                  aria-label="Toggle unified or split diff"
                />
              }
            >
              {diffView === "unified" ? (
                <Columns2 className="size-3.5" />
              ) : (
                <Rows2 className="size-3.5" />
              )}
            </TooltipTrigger>
            <TooltipContent side="bottom">
              Switch to {diffView === "unified" ? "split" : "unified"} diff
            </TooltipContent>
          </Tooltip>

          <Button
            type="button"
            variant="ghost"
            size="icon-xs"
            onClick={() => void gitQuery.refetch()}
            aria-label="Refresh git diff"
          >
            <RefreshCw
              className={cn("size-3.5", gitQuery.isFetching && "animate-spin")}
            />
          </Button>

          <Button
            type="button"
            variant="ghost"
            size="icon-xs"
            onClick={onClose}
            aria-label="Close diff drawer"
            className={presentation === "fullscreen" ? "hidden" : undefined}
          >
            <X className="size-3.5" />
          </Button>
        </div>
      </div>

      {/* Body */}
      {gitQuery.isLoading ? (
        <div className="flex flex-1 items-center justify-center text-caption text-muted-foreground-2">
          Loading git status…
        </div>
      ) : !data?.isRepo ? (
        <div className="flex flex-1 flex-col items-center justify-center gap-1 px-6 text-center text-caption text-muted-foreground-2">
          <FileDiff className="size-6 opacity-40" />
          <span>Working directory is not a git repository.</span>
        </div>
      ) : files.length === 0 && diffs.length === 0 ? (
        <div className="flex flex-1 flex-col items-center justify-center gap-1 px-6 text-center text-caption text-muted-foreground-2">
          <FileDiff className="size-6 opacity-40" />
          <span>Working tree clean</span>
        </div>
      ) : (
        <div className="flex min-h-0 flex-1 flex-col">
          {/* File list */}
          <div className="max-h-48 shrink-0 overflow-y-auto border-b border-border-1 p-1.5">
            {files.map((file) => {
              const badge = fileStatusBadge(file.status);
              const active = file.path === effectivePath;
              const diffMatch = diffs.find((d) => d.path === file.path);
              const adds = file.additions ?? diffMatch?.additions ?? 0;
              const dels = file.deletions ?? diffMatch?.deletions ?? 0;

              return (
                <button
                  key={file.path}
                  type="button"
                  onClick={() => {
                    setSelectedPath(file.path);
                    onSelectFile?.(file.path);
                  }}
                  className={cn(
                    "flex w-full cursor-pointer items-center gap-2 rounded-md px-2 py-1 text-left text-caption transition-colors",
                    active
                      ? "bg-secondary-hover text-foreground"
                      : "text-foreground/85 hover:bg-secondary",
                  )}
                >
                  <span
                    className={cn(
                      "inline-flex size-4 shrink-0 items-center justify-center rounded-xs font-mono text-[10px] font-semibold",
                      badge.className,
                    )}
                  >
                    {badge.letter}
                  </span>
                  <span className="min-w-0 flex-1 truncate font-mono text-[12px]">
                    {file.path}
                  </span>
                  <span className="flex shrink-0 items-center gap-1 font-mono text-micro tabular-nums">
                    {adds > 0 && <span className="text-diff-add">+{adds}</span>}
                    {dels > 0 && <span className="text-diff-del">-{dels}</span>}
                  </span>
                </button>
              );
            })}
          </div>

          {/* Active file patch */}
          <div className="flex min-h-0 flex-1 flex-col overflow-hidden">
            {effectivePath && (
              <div className="flex items-center justify-between gap-2 border-b border-border-1 bg-section/40 px-3 py-1.5 font-mono text-micro text-muted-foreground-1">
                <span className="truncate">{effectivePath}</span>
                {activeDiff && (
                  <span className="flex shrink-0 items-center gap-1.5 tabular-nums">
                    {activeDiff.additions > 0 && (
                      <span className="text-diff-add">
                        +{activeDiff.additions}
                      </span>
                    )}
                    {activeDiff.deletions > 0 && (
                      <span className="text-diff-del">
                        -{activeDiff.deletions}
                      </span>
                    )}
                  </span>
                )}
              </div>
            )}

            <div className="min-h-0 flex-1 overflow-auto">
              {activeDiff ? (
                <DiffPatchViewer diff={activeDiff} mode={diffView} />
              ) : (
                <div className="px-4 py-6 text-caption text-muted-foreground-2">
                  Select a modified file to inspect its patch.
                </div>
              )}
            </div>
          </div>
        </div>
      )}
    </SideSheet>
  );
}
