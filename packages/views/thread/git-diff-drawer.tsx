import * as React from "react";
import {
  ChevronsDownUp,
  ChevronsUpDown,
  Columns2,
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
  type ThreadFolder,
} from "@ton618/core";
import {
  Button,
  NumberRoll,
  Pressable,
  SideSheet,
  SideSheetBack,
  Tooltip,
  TooltipContent,
  TooltipTrigger,
  cn,
  type SideSheetPresentation,
} from "@ton618/ui";
import { DiffFileRail, FileDiffCard } from "./git-diff-file-card";
import { buildReviewFiles, type ChangeScope } from "./git-diff-model";
import { computeGitChangeStats } from "./thread-metrics";
import {
  NoFolderState,
  WorkspaceFilesStateView,
  refreshInFolder,
} from "./workspace-files-availability";
import { resolveWorkspaceFilesState } from "./workspace-files-state";

export interface GitDiffDrawerProps {
  targetId?: string;
  folder: ThreadFolder;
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

export function GitDiffDrawer({
  targetId,
  folder,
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

  const gitQuery = useTargetGit(targetId, folder.cwd, {
    threadId: folder.threadId,
    enabled: Boolean(targetId && folder.cwd),
  });

  const data = gitQuery.data;
  const refresh = refreshInFolder(folder, gitQuery.refetch);
  const unavailable = resolveWorkspaceFilesState({
    isCloud: false,
    error: folder.error ?? (folder.byServer && !data ? gitQuery.error : null),
  });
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
                  onClick={refresh}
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
      {unavailable ? (
        <WorkspaceFilesStateView state={unavailable} subject="Changes" onRetry={refresh} />
      ) : folder.isLoading || gitQuery.isLoading ? (
        <div className="flex flex-1 items-center justify-center text-caption text-muted-foreground-2">
          Loading uncommitted changes…
        </div>
      ) : folder.byServer && !folder.cwd ? (
        <NoFolderState folder={folder} />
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
            <DiffFileRail
              items={visibleItems}
              reviewedMap={reviewedMap}
              reviewedCount={reviewedCount}
              activePath={activePath}
              onSelectFile={scrollToFile}
            />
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
