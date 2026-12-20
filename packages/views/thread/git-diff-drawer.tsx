import * as React from "react";
import {
  Check,
  CheckCircle2,
  ChevronDown,
  ChevronRight,
  ChevronsDownUp,
  ChevronsUpDown,
  Circle,
  Columns2,
  Copy,
  FileDiff,
  GitBranch,
  ListTree,
  Maximize2,
  Minimize2,
  RefreshCw,
  Rows2,
  WrapText,
  X,
} from "lucide-react";
import {
  useTargetGit,
  useThemeStore,
  useUpdatePreferences,
  type DiffFileSummary,
  type GitFileChange,
  type GitFileStatus,
} from "@ton618/core";
import { Pressable,
  Button,
  DiffCodeLine,
  NumberRoll,
  SideSheet,
  SideSheetBack,
  Tooltip,
  TooltipContent,
  TooltipTrigger,
  cn,
  computeInlineHighlights,
  copyText,
  parseUnifiedDiff,
  toast,
  useHighlightedDiffLines,
  type DiffLine,
  type SideSheetPresentation,
} from "@ton618/ui";
import {
  computeGitChangeStats,
  countPairedModifiedLines,
} from "./thread-metrics";

export interface GitDiffDrawerProps {
  targetId?: string;
  cwd?: string;
  focusedFile?: string | null;
  onSelectFile?: (path: string | null) => void;
  onClose: () => void;
  /** When true, renders full-width inside the main thread pane. */
  expanded?: boolean;
  onToggleExpanded?: () => void;
  className?: string;
  /** Docked beside the transcript, over it (tablets), or full screen (phones). */
  presentation?: SideSheetPresentation;
}

type ChangeScope = "all" | "unstaged" | "staged";

function fileStatusBadge(status: GitFileStatus | string): {
  letter: string;
  label: string;
  className: string;
} {
  switch (status) {
    case "added":
      return {
        letter: "A",
        label: "Added",
        className: "border-diff-add/25 bg-diff-add-wash text-diff-add",
      };
    case "deleted":
      return {
        letter: "D",
        label: "Deleted",
        className: "border-diff-del/25 bg-diff-del-wash text-diff-del",
      };
    case "renamed":
      return {
        letter: "R",
        label: "Renamed",
        className: "border-primary/25 bg-primary-soft text-primary-ink",
      };
    case "untracked":
      return {
        letter: "?",
        label: "Untracked",
        className: "border-border-2 bg-secondary text-muted-foreground-1",
      };
    case "conflicted":
      return {
        letter: "!",
        label: "Conflicted",
        className: "border-destructive/30 bg-destructive-soft text-destructive",
      };
    case "modified":
    default:
      return {
        letter: "M",
        label: "Modified",
        className: "border-warning-fg/25 bg-warning-subtle text-warning-fg",
      };
  }
}

function splitFilePath(fullPath: string): { dir: string; name: string } {
  const idx = fullPath.lastIndexOf("/");
  if (idx === -1) return { dir: "", name: fullPath };
  return { dir: fullPath.slice(0, idx + 1), name: fullPath.slice(idx + 1) };
}

interface SplitRow {
  left?: DiffLine;
  leftIndex?: number;
  right?: DiffLine;
  rightIndex?: number;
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
      rows.push({ left: cur, leftIndex: i, right: cur, rightIndex: i });
      i += 1;
      continue;
    }
    const dels: { line: DiffLine; index: number }[] = [];
    const adds: { line: DiffLine; index: number }[] = [];
    while (i < lines.length && lines[i]?.type === "del") {
      dels.push({ line: lines[i]!, index: i });
      i += 1;
    }
    while (i < lines.length && lines[i]?.type === "add") {
      adds.push({ line: lines[i]!, index: i });
      i += 1;
    }
    const maxLen = Math.max(dels.length, adds.length);
    for (let j = 0; j < maxLen; j++) {
      rows.push({
        left: dels[j]?.line,
        leftIndex: dels[j]?.index,
        right: adds[j]?.line,
        rightIndex: adds[j]?.index,
      });
    }
  }
  return rows;
}

function DiffPatchViewer({
  filePath,
  patch,
  mode,
  wrap,
}: {
  filePath: string;
  patch: string;
  mode: "unified" | "split";
  wrap: boolean;
}): React.JSX.Element {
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

interface ReviewFileItem {
  path: string;
  oldPath?: string;
  status: GitFileStatus | string;
  staged: boolean;
  additions: number;
  deletions: number;
  modified: number;
  patch: string;
}

function buildReviewFiles(
  files: readonly GitFileChange[],
  diffs: readonly DiffFileSummary[],
): ReviewFileItem[] {
  const diffByPath = new Map(diffs.map((d) => [d.path, d]));
  const seen = new Set<string>();
  const out: ReviewFileItem[] = [];

  for (const file of files) {
    seen.add(file.path);
    const diff = diffByPath.get(file.path);
    const patch = diff?.patch ?? "";
    out.push({
      path: file.path,
      oldPath: file.oldPath ?? diff?.oldPath,
      status: file.status,
      staged: Boolean(file.staged),
      additions: diff?.additions ?? file.additions ?? 0,
      deletions: diff?.deletions ?? file.deletions ?? 0,
      modified: countPairedModifiedLines(patch),
      patch,
    });
  }

  for (const diff of diffs) {
    if (seen.has(diff.path)) continue;
    out.push({
      path: diff.path,
      oldPath: diff.oldPath,
      status: diff.status,
      staged: false,
      additions: diff.additions ?? 0,
      deletions: diff.deletions ?? 0,
      modified: countPairedModifiedLines(diff.patch),
      patch: diff.patch ?? "",
    });
  }

  return out;
}

interface FileDiffCardProps {
  item: ReviewFileItem;
  collapsed: boolean;
  reviewed: boolean;
  highlighted: boolean;
  mode: "unified" | "split";
  wrap: boolean;
  onToggleCollapse: () => void;
  onToggleReviewed: () => void;
  cardRef?: (el: HTMLDivElement | null) => void;
}

function FileDiffCard({
  item,
  collapsed,
  reviewed,
  highlighted,
  mode,
  wrap,
  onToggleCollapse,
  onToggleReviewed,
  cardRef,
}: FileDiffCardProps): React.JSX.Element {
  const badge = fileStatusBadge(item.status);
  const { dir, name } = splitFilePath(item.path);
  const [copied, setCopied] = React.useState(false);

  const handleCopyPath = async (e: React.MouseEvent) => {
    e.stopPropagation();
    if (await copyText(item.path)) {
      setCopied(true);
      toast.success("Copied file path");
      window.setTimeout(() => setCopied(false), 1400);
    }
  };

  return (
    <div
      ref={cardRef}
      data-slot="review-file-card"
      data-file-path={item.path}
      className={cn(
        "overflow-hidden rounded-[var(--radius-card)] border-[0.5px] bg-card shadow-card transition-colors",
        highlighted
          ? "border-ring/50 ring-1 ring-ring/20"
          : "border-card-hairline",
        reviewed && "opacity-75",
      )}
    >
      {/* Sticky file header */}
      <div className="sticky top-0 z-[2] flex h-9 items-center justify-between gap-2 border-b-[0.5px] border-border-1 bg-card/95 px-2.5 backdrop-blur-xs">
        <Pressable
          type="button"
          onClick={onToggleCollapse}
          aria-expanded={!collapsed}
          className="flex min-w-0 flex-1 cursor-pointer items-center gap-1.5 text-left outline-none"
        >
          {collapsed ? (
            <ChevronRight className="size-3.5 shrink-0 text-muted-foreground-3" />
          ) : (
            <ChevronDown className="size-3.5 shrink-0 text-muted-foreground-3" />
          )}
          <span className="min-w-0 truncate font-mono text-[12.5px]">
            {item.oldPath && (
              <span className="text-muted-foreground-3">
                {item.oldPath} →{" "}
              </span>
            )}
            {dir && <span className="text-muted-foreground-2">{dir}</span>}
            <span className="font-semibold text-foreground">{name}</span>
          </span>
        </Pressable>

        <div className="flex shrink-0 items-center gap-2">
          {/* +add -del ~mod stats */}
          <span className="inline-flex items-center gap-1.5 font-mono text-[11.5px] font-normal tabular-nums">
            {item.additions > 0 && (
              <span className="text-diff-add/85">+{item.additions}</span>
            )}
            {item.deletions > 0 && (
              <span className="text-diff-del/85">-{item.deletions}</span>
            )}
            {item.modified > 0 && (
              <span className="text-warning-fg/85">~{item.modified}</span>
            )}
          </span>

          {/* Status letter box (M / A / D / R / ?) */}
          <span
            title={badge.label}
            className={cn(
              "inline-flex size-5 shrink-0 items-center justify-center rounded border font-mono text-[10.5px] font-semibold",
              badge.className,
            )}
          >
            {badge.letter}
          </span>

          {/* Copy path */}
          <Tooltip>
            <TooltipTrigger
              render={
                <Pressable
                  type="button"
                  onClick={handleCopyPath}
                  aria-label="Copy file path"
                  className="inline-flex size-6 cursor-pointer items-center justify-center rounded text-muted-foreground-3 transition-colors hover:bg-secondary hover:text-foreground"
                />
              }
            >
              {copied ? (
                <Check className="size-3 text-success" />
              ) : (
                <Copy className="size-3" />
              )}
            </TooltipTrigger>
            <TooltipContent side="top">Copy path</TooltipContent>
          </Tooltip>

          {/* Mark reviewed toggle */}
          <Tooltip>
            <TooltipTrigger
              render={
                <Pressable
                  type="button"
                  onClick={(e) => {
                    e.stopPropagation();
                    onToggleReviewed();
                  }}
                  aria-pressed={reviewed}
                  aria-label={reviewed ? "Mark unreviewed" : "Mark reviewed"}
                  className={cn(
                    "inline-flex size-6 cursor-pointer items-center justify-center rounded transition-colors hover:bg-secondary",
                    reviewed
                      ? "text-success"
                      : "text-muted-foreground-3 hover:text-foreground",
                  )}
                />
              }
            >
              {reviewed ? (
                <CheckCircle2 className="size-3.5" />
              ) : (
                <Circle className="size-3.5" />
              )}
            </TooltipTrigger>
            <TooltipContent side="top">
              {reviewed ? "Reviewed (click to unmark)" : "Mark as reviewed"}
            </TooltipContent>
          </Tooltip>
        </div>
      </div>

      {/* Patch body */}
      {!collapsed && (
        <div className="bg-background/40">
          {item.patch ? (
            <DiffPatchViewer
              filePath={item.path}
              patch={item.patch}
              mode={mode}
              wrap={wrap}
            />
          ) : (
            <div className="px-4 py-3 text-caption text-muted-foreground-2">
              {item.status === "untracked"
                ? "Untracked file — stage or open in editor to inspect full contents."
                : "No textual diff available for this file."}
            </div>
          )}
        </div>
      )}
    </div>
  );
}

export function GitDiffDrawer({
  targetId,
  cwd,
  focusedFile,
  onSelectFile,
  onClose,
  expanded = false,
  onToggleExpanded,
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
  const allItems = React.useMemo(
    () => buildReviewFiles(data?.files ?? [], data?.diffs ?? []),
    [data?.files, data?.diffs],
  );
  const stats = React.useMemo(() => computeGitChangeStats(data), [data]);

  const [scope, setScope] = React.useState<ChangeScope>("all");
  const [wrap, setWrap] = React.useState(true);
  const [showFileRail, setShowFileRail] = React.useState(expanded);
  const [collapsedMap, setCollapsedMap] = React.useState<Record<string, boolean>>({});
  const [reviewedMap, setReviewedMap] = React.useState<Record<string, boolean>>({});
  const [activePath, setActivePath] = React.useState<string | null>(
    focusedFile ?? null,
  );
  const cardRefs = React.useRef<Map<string, HTMLDivElement>>(new Map());

  React.useEffect(() => {
    setShowFileRail(expanded && allItems.length > 1);
  }, [expanded, allItems.length]);

  const hasStaged = allItems.some((item) => item.staged);
  const hasUnstaged = allItems.some((item) => !item.staged);

  const visibleItems = React.useMemo(() => {
    if (scope === "staged") return allItems.filter((item) => item.staged);
    if (scope === "unstaged") return allItems.filter((item) => !item.staged);
    return allItems;
  }, [allItems, scope]);

  const scrollToFile = React.useCallback(
    (path: string) => {
      setActivePath(path);
      onSelectFile?.(path);
      setCollapsedMap((prev) => ({ ...prev, [path]: false }));
      window.requestAnimationFrame(() => {
        cardRefs.current
          .get(path)
          ?.scrollIntoView({ behavior: "smooth", block: "start" });
      });
    },
    [onSelectFile],
  );

  React.useEffect(() => {
    if (focusedFile) {
      scrollToFile(focusedFile);
    }
  }, [focusedFile, scrollToFile]);

  const reviewedCount = visibleItems.filter((i) => reviewedMap[i.path]).length;
  const allCollapsed =
    visibleItems.length > 0 && visibleItems.every((i) => collapsedMap[i.path]);

  const toggleAllCollapsed = () => {
    if (allCollapsed) {
      setCollapsedMap({});
    } else {
      const next: Record<string, boolean> = {};
      for (const item of visibleItems) next[item.path] = true;
      setCollapsedMap(next);
    }
  };

  const toggleDiffMode = () => {
    const next = diffView === "unified" ? "split" : "unified";
    setDiffView(next);
    updatePrefs.mutate({ diffView: next });
  };

  const scopeHeaderLabel = React.useMemo(() => {
    const branchLabel = (data?.branch || "HEAD").toUpperCase();
    const stateLabel =
      scope === "staged"
        ? "STAGED"
        : scope === "unstaged"
          ? "UNSTAGED"
          : hasStaged && hasUnstaged
            ? "STAGED & UNSTAGED"
            : hasStaged
              ? "STAGED"
              : "UNSTAGED";
    return `${branchLabel} · ${stateLabel}`;
  }, [data?.branch, scope, hasStaged, hasUnstaged]);

  const content = (
    <div
      data-slot="changes-review-panel"
      className="flex min-h-0 flex-1 flex-col bg-panel"
    >
      {/* Top Action & View Controls Bar */}
      <div className="flex h-11 shrink-0 items-center justify-between gap-2 border-b border-border-1 px-3">
        <div className="flex min-w-0 items-center gap-1.5">
          {!expanded && <SideSheetBack className="-ml-1" />}
          <span className="inline-flex items-center gap-1.5 text-caption font-medium text-foreground">
            <GitBranch className="size-3.5 shrink-0 text-muted-foreground-2" />
            <span>Uncommitted</span>
          </span>

          {hasStaged && hasUnstaged && (
            <div className="ml-1 hidden items-center rounded-md border border-border-1 bg-section/60 p-0.5 text-[11px] sm:inline-flex">
              {(["all", "unstaged", "staged"] as const).map((s) => (
                <Pressable
                  key={s}
                  type="button"
                  onClick={() => setScope(s)}
                  className={cn(
                    "cursor-pointer rounded px-2 py-0.5 capitalize transition-colors",
                    scope === s
                      ? "bg-card font-medium text-foreground shadow-plate"
                      : "text-muted-foreground-2 hover:text-foreground",
                  )}
                >
                  {s}
                </Pressable>
              ))}
            </div>
          )}

          {visibleItems.length > 1 && (
            <Tooltip>
              <TooltipTrigger
                render={
                  <Pressable
                    type="button"
                    onClick={() => setShowFileRail((v) => !v)}
                    aria-pressed={showFileRail}
                    className={cn(
                      "ml-1 inline-flex h-6 cursor-pointer items-center gap-1 rounded-md px-1.5 text-micro transition-colors",
                      showFileRail
                        ? "bg-secondary text-foreground"
                        : "text-muted-foreground-2 hover:bg-secondary/70 hover:text-foreground",
                    )}
                  />
                }
              >
                <ListTree className="size-3.5" />
                <span className="tabular-nums">{visibleItems.length}</span>
              </TooltipTrigger>
              <TooltipContent side="bottom">
                {showFileRail ? "Hide file list" : "Show file list"}
              </TooltipContent>
            </Tooltip>
          )}
        </div>

        <div className="flex shrink-0 items-center gap-1">
          {stats.hasChanges && (
            <span className="mr-1.5 inline-flex items-center gap-1.5 font-mono text-[11.5px] font-normal tabular-nums">
              {stats.additions > 0 && (
                <NumberRoll
                  value={stats.additions}
                  prefix="+"
                  className="text-diff-add/85"
                />
              )}
              {stats.deletions > 0 && (
                <NumberRoll
                  value={stats.deletions}
                  prefix="-"
                  className="text-diff-del/85"
                />
              )}
              {stats.modified > 0 && (
                <span className="text-warning-fg/85">~{stats.modified}</span>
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
              Switch to {diffView === "unified" ? "split" : "unified"} view
            </TooltipContent>
          </Tooltip>

          <Tooltip>
            <TooltipTrigger
              render={
                <Button
                  type="button"
                  variant="ghost"
                  size="icon-xs"
                  onClick={() => setWrap((w) => !w)}
                  aria-pressed={wrap}
                  aria-label="Toggle word wrap"
                  className={wrap ? "bg-secondary/70 text-foreground" : undefined}
                />
              }
            >
              <WrapText className="size-3.5" />
            </TooltipTrigger>
            <TooltipContent side="bottom">
              {wrap ? "Disable line wrap" : "Enable line wrap"}
            </TooltipContent>
          </Tooltip>

          {visibleItems.length > 1 && (
            <Tooltip>
              <TooltipTrigger
                render={
                  <Button
                    type="button"
                    variant="ghost"
                    size="icon-xs"
                    onClick={toggleAllCollapsed}
                    aria-label={
                      allCollapsed ? "Expand all files" : "Collapse all files"
                    }
                  />
                }
              >
                {allCollapsed ? (
                  <ChevronsUpDown className="size-3.5" />
                ) : (
                  <ChevronsDownUp className="size-3.5" />
                )}
              </TooltipTrigger>
              <TooltipContent side="bottom">
                {allCollapsed ? "Expand all files" : "Collapse all files"}
              </TooltipContent>
            </Tooltip>
          )}

          <Tooltip>
            <TooltipTrigger
              render={
                <Button
                  type="button"
                  variant="ghost"
                  size="icon-xs"
                  onClick={() => void gitQuery.refetch()}
                  aria-label="Refresh git diff"
                />
              }
            >
              <RefreshCw
                className={cn(
                  "size-3.5",
                  gitQuery.isFetching && "animate-spin",
                )}
              />
            </TooltipTrigger>
            <TooltipContent side="bottom">Refresh changes</TooltipContent>
          </Tooltip>

          {onToggleExpanded && presentation !== "fullscreen" && (
            <Tooltip>
              <TooltipTrigger
                render={
                  <Button
                    type="button"
                    variant="ghost"
                    size="icon-xs"
                    onClick={onToggleExpanded}
                    aria-label={
                      expanded
                        ? "Dock changes beside thread"
                        : "Expand changes full width"
                    }
                  />
                }
              >
                {expanded ? (
                  <Minimize2 className="size-3.5" />
                ) : (
                  <Maximize2 className="size-3.5" />
                )}
              </TooltipTrigger>
              <TooltipContent side="bottom">
                {expanded ? "Dock beside thread" : "Expand full width"}
              </TooltipContent>
            </Tooltip>
          )}

          <Button
            type="button"
            variant="ghost"
            size="icon-xs"
            onClick={onClose}
            aria-label="Close changes review"
            className={
              !expanded && presentation === "fullscreen" ? "hidden" : undefined
            }
          >
            <X className="size-3.5" />
          </Button>
        </div>
      </div>

      {/* Body */}
      {gitQuery.isLoading ? (
        <div className="flex flex-1 items-center justify-center text-caption text-muted-foreground-2">
          Loading uncommitted changes…
        </div>
      ) : !data?.isRepo ? (
        <div className="flex flex-1 flex-col items-center justify-center gap-1.5 px-6 text-center text-caption text-muted-foreground-2">
          <FileDiff className="size-6 opacity-40" />
          <span>Working directory is not a git repository.</span>
        </div>
      ) : visibleItems.length === 0 ? (
        <div className="flex flex-1 flex-col items-center justify-center gap-1.5 px-6 text-center text-caption text-muted-foreground-2">
          <FileDiff className="size-6 opacity-40" />
          <span>
            {allItems.length === 0
              ? "Working tree clean"
              : `No ${scope} changes`}
          </span>
        </div>
      ) : (
        <div className="flex min-h-0 flex-1 overflow-hidden">
          {/* Optional jump rail */}
          {showFileRail && visibleItems.length > 1 && (
            <div className="flex w-56 shrink-0 flex-col border-r-[0.5px] border-border-1">
              <div className="flex items-center justify-between border-b-[0.5px] border-border-1 px-3 py-2 text-[11px] font-medium text-muted-foreground-2">
                <span>Files ({visibleItems.length})</span>
                <span className="tabular-nums text-muted-foreground-3">
                  {reviewedCount}/{visibleItems.length}
                </span>
              </div>
              <div className="min-h-0 flex-1 overflow-y-auto p-1.5">
                {visibleItems.map((item) => {
                  const badge = fileStatusBadge(item.status);
                  const { name } = splitFilePath(item.path);
                  const isReviewed = Boolean(reviewedMap[item.path]);
                  const isActive = activePath === item.path;
                  return (
                    <Pressable
                      key={item.path}
                      type="button"
                      title={item.path}
                      onClick={() => scrollToFile(item.path)}
                      className={cn(
                        "flex w-full cursor-pointer items-center gap-1.5 rounded-md px-2 py-1 text-left text-[12px] transition-colors",
                        isActive
                          ? "bg-row-active text-foreground"
                          : "text-foreground/85 hover:bg-row-hover",
                        isReviewed && "opacity-60",
                      )}
                    >
                      <span
                        className={cn(
                          "inline-flex size-4 shrink-0 items-center justify-center rounded border font-mono text-[9.5px] font-semibold",
                          badge.className,
                        )}
                      >
                        {badge.letter}
                      </span>
                      <span className="min-w-0 flex-1 truncate font-mono text-[11.5px]">
                        {name}
                      </span>
                      {isReviewed ? (
                        <CheckCircle2 className="size-3 shrink-0 text-success" />
                      ) : (
                        <span className="flex shrink-0 items-center gap-1 font-mono text-[10.5px] tabular-nums">
                          {item.additions > 0 && (
                            <span className="text-diff-add">
                              +{item.additions}
                            </span>
                          )}
                          {item.deletions > 0 && (
                            <span className="text-diff-del">
                              -{item.deletions}
                            </span>
                          )}
                        </span>
                      )}
                    </Pressable>
                  );
                })}
              </div>
            </div>
          )}

          {/* Scrollable all-files diff cards stream */}
          <div className="min-h-0 flex-1 overflow-y-auto px-4 py-3">
            <div
              className={cn(
                "mx-auto flex w-full flex-col gap-3",
                expanded ? "max-w-[1160px]" : "max-w-full",
              )}
            >
              {/* Sub-header row: DEV · UNSTAGED + reviewed counter */}
              <div className="flex items-center justify-between px-0.5 text-[11px] font-medium tracking-wider text-muted-foreground-3 uppercase">
                <span>{scopeHeaderLabel}</span>
                <span className="tabular-nums">
                  {reviewedCount} / {visibleItems.length} reviewed
                </span>
              </div>

              {visibleItems.map((item) => {
                const isCollapsed = Boolean(collapsedMap[item.path]);
                const isReviewed = Boolean(reviewedMap[item.path]);
                return (
                  <FileDiffCard
                    key={item.path}
                    item={item}
                    collapsed={isCollapsed}
                    reviewed={isReviewed}
                    highlighted={activePath === item.path}
                    mode={diffView}
                    wrap={wrap}
                    onToggleCollapse={() =>
                      setCollapsedMap((prev) => ({
                        ...prev,
                        [item.path]: !prev[item.path],
                      }))
                    }
                    onToggleReviewed={() => {
                      const nextReviewed = !isReviewed;
                      setReviewedMap((prev) => ({
                        ...prev,
                        [item.path]: nextReviewed,
                      }));
                      // Auto-collapse on mark-reviewed for swift review flow
                      if (nextReviewed) {
                        setCollapsedMap((prev) => ({
                          ...prev,
                          [item.path]: true,
                        }));
                      }
                    }}
                    cardRef={(el) => {
                      if (el) cardRefs.current.set(item.path, el);
                      else cardRefs.current.delete(item.path);
                    }}
                  />
                );
              })}
            </div>
          </div>
        </div>
      )}
    </div>
  );

  if (expanded) {
    return (
      <div
        data-slot="git-diff-drawer"
        data-expanded="true"
        className={cn("flex min-h-0 flex-1 flex-col overflow-hidden", className)}
      >
        {content}
      </div>
    );
  }

  return (
    <SideSheet
      data-slot="git-diff-drawer"
      label="Changes"
      onClose={onClose}
      presentation={presentation}
      className={className}
    >
      {content}
    </SideSheet>
  );
}
