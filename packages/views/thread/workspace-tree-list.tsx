import * as React from "react";
import {
  ChevronDown,
  ChevronRight,
  ChevronsDownUp,
  RefreshCw,
  Search,
  X,
} from "lucide-react";
import type { GitFileStatus } from "@ton618/core";
import {
  Button,
  EmptyState,
  FolderTypeIcon,
  Input,
  Pressable,
  Skeleton,
  Tooltip,
  TooltipContent,
  TooltipTrigger,
  cn,
} from "@ton618/ui";
import {
  buildFileTree,
  filterFileTree,
  flattenVisibleTree,
  pickInitialExpandedDirs,
  type FileTreeNode,
  type FlatTreeRow,
} from "./file-tree-model";
import {
  WorkspaceFilesStateView,
  fileIconForName,
  gitStatusMeta,
  useWorkspaceFilesState,
} from "./workspace-files-availability";

function normalizeRelativeDirPath(raw: string, cwd?: string): string {
  let cleaned = raw.trim().replace(/\\/g, "/");
  if (!cleaned) return "";
  if (cwd) {
    const normCwd = cwd.trim().replace(/\\/g, "/").replace(/\/+$/, "");
    if (normCwd && (cleaned === normCwd || cleaned.startsWith(`${normCwd}/`))) {
      cleaned = cleaned.slice(normCwd.length);
    }
  }
  return cleaned
    .replace(/^\.\/+/, "")
    .replace(/^\/+/, "")
    .replace(/\/+$/, "");
}

function resolveDirFocus(
  nodes: readonly FileTreeNode[],
  targetDir: string,
): { dirsToExpand: string[]; targetNodePath: string | null } {
  const dirsToExpand = new Set<string>();
  const parts = targetDir.split("/").filter(Boolean);
  for (let i = 0; i < parts.length; i += 1) {
    dirsToExpand.add(parts.slice(0, i + 1).join("/"));
  }

  let targetNodePath: string | null = null;

  const walk = (list: readonly FileTreeNode[], ancestors: string[]): boolean => {
    for (const node of list) {
      if (!node.isDir) continue;
      if (node.path === targetDir || node.path.startsWith(`${targetDir}/`)) {
        for (const anc of ancestors) dirsToExpand.add(anc);
        dirsToExpand.add(node.path);
        targetNodePath = node.path;
        return true;
      }
      if (targetDir.startsWith(`${node.path}/`)) {
        dirsToExpand.add(node.path);
        if (node.children && walk(node.children, [...ancestors, node.path])) {
          return true;
        }
        // Best-effort fallback if the exact nested dir isn't in the truncated file list.
        if (!targetNodePath) {
          for (const anc of ancestors) dirsToExpand.add(anc);
          targetNodePath = node.path;
        }
        return true;
      }
    }
    return false;
  };

  walk(nodes, []);
  return { dirsToExpand: Array.from(dirsToExpand), targetNodePath };
}

export interface WorkspaceTreeListProps {
  targetId?: string;
  cwd?: string;
  selectedPath?: string | null;
  onSelectFile: (path: string) => void;
  onDoubleClickFile?: (path: string) => void;
  focusFilterNonce?: number;
  initialDir?: string | null;
  initialDirNonce?: number;
  compact?: boolean;
}

/**
 * Reusable interactive file tree rendered in the file explorer rail,
 * the WorkspacePanel Files tab, and the Overview file tree section.
 */
export function WorkspaceTreeList({
  targetId,
  cwd,
  selectedPath,
  onSelectFile,
  onDoubleClickFile,
  focusFilterNonce = 0,
  initialDir,
  initialDirNonce = 0,
  compact = false,
}: WorkspaceTreeListProps): React.JSX.Element {
  const [filter, setFilter] = React.useState("");
  const [changedOnly, setChangedOnly] = React.useState(false);
  const [expandedDirs, setExpandedDirs] = React.useState<Set<string>>(
    () => new Set(),
  );
  const [focusedPath, setFocusedPath] = React.useState<string | null>(null);
  const [pendingScrollTarget, setPendingScrollTarget] = React.useState<{
    path: string;
    key: string;
  } | null>(null);
  const initializedRef = React.useRef<string | null>(null);
  const appliedDirRequestRef = React.useRef<string | null>(null);
  const filterInputRef = React.useRef<HTMLInputElement>(null);
  const rowRefs = React.useRef<Map<string, HTMLButtonElement>>(new Map());

  const { filesQuery, gitQuery, machine, unavailable, isLoading, retry } =
    useWorkspaceFilesState(targetId, cwd, { limit: 2000, staleTime: 30_000 });

  const gitStatusByPath = React.useMemo(() => {
    const map = new Map<string, GitFileStatus | string>();
    for (const f of gitQuery.data?.files ?? []) {
      map.set(f.path, f.status);
    }
    return map;
  }, [gitQuery.data?.files]);

  const rawEntries = filesQuery.data ?? [];
  const entriesForTree = React.useMemo(() => {
    if (!changedOnly) return rawEntries;
    return rawEntries.filter((e) => gitStatusByPath.has(e.path));
  }, [rawEntries, changedOnly, gitStatusByPath]);

  const fullTree = React.useMemo<FileTreeNode[]>(
    () => buildFileTree(entriesForTree, gitStatusByPath),
    [entriesForTree, gitStatusByPath],
  );

  const workspaceKey = `${targetId ?? ""}:${cwd ?? ""}`;
  React.useEffect(() => {
    setFilter("");
    setChangedOnly(false);
    initializedRef.current = null;
    appliedDirRequestRef.current = null;
    setPendingScrollTarget(null);
  }, [workspaceKey]);

  React.useEffect(() => {
    if (fullTree.length === 0) return;
    if (initializedRef.current === workspaceKey) return;
    initializedRef.current = workspaceKey;
    setExpandedDirs(pickInitialExpandedDirs(fullTree, 2));
  }, [fullTree, workspaceKey]);

  const normalizedInitialDir = React.useMemo(
    () => (initialDir ? normalizeRelativeDirPath(initialDir, cwd) : ""),
    [initialDir, cwd],
  );

  React.useEffect(() => {
    if (!normalizedInitialDir) return;
    const reqKey = `${workspaceKey}::${normalizedInitialDir}::${initialDirNonce}`;
    if (appliedDirRequestRef.current === reqKey) return;
    if (filter) {
      setFilter("");
    }
    if (changedOnly) {
      setChangedOnly(false);
      return;
    }
    if (fullTree.length === 0) return;

    appliedDirRequestRef.current = reqKey;
    const { dirsToExpand, targetNodePath } = resolveDirFocus(
      fullTree,
      normalizedInitialDir,
    );
    if (dirsToExpand.length > 0) {
      setExpandedDirs((prev) => {
        const next = new Set(prev);
        for (const dir of dirsToExpand) next.add(dir);
        return next;
      });
    }
    if (targetNodePath) {
      setFocusedPath(targetNodePath);
      setPendingScrollTarget({ path: targetNodePath, key: reqKey });
    }
  }, [
    workspaceKey,
    normalizedInitialDir,
    initialDirNonce,
    fullTree,
    filter,
    changedOnly,
  ]);

  React.useEffect(() => {
    if (focusFilterNonce > 0) {
      window.requestAnimationFrame(() => filterInputRef.current?.focus());
    }
  }, [focusFilterNonce]);

  const filtered = React.useMemo(
    () => filterFileTree(fullTree, filter),
    [fullTree, filter],
  );
  const activeExpanded = React.useMemo(() => {
    if (filter.trim()) return filtered.expandedPaths;
    if (changedOnly) {
      const allDirs = new Set<string>();
      const walk = (nodes: readonly FileTreeNode[]) => {
        for (const n of nodes) {
          if (n.isDir) {
            allDirs.add(n.path);
            if (n.children) walk(n.children);
          }
        }
      };
      walk(fullTree);
      return allDirs;
    }
    return expandedDirs;
  }, [filter, filtered.expandedPaths, changedOnly, fullTree, expandedDirs]);

  const visibleRows = React.useMemo<FlatTreeRow[]>(
    () => flattenVisibleTree(filtered.nodes, activeExpanded),
    [filtered.nodes, activeExpanded],
  );

  React.useEffect(() => {
    if (!pendingScrollTarget) return;
    const el = rowRefs.current.get(pendingScrollTarget.path);
    if (!el) return;
    setPendingScrollTarget(null);
    window.requestAnimationFrame(() => {
      el.scrollIntoView?.({ block: "center", behavior: "smooth" });
    });
  }, [pendingScrollTarget, visibleRows]);

  const toggleDir = React.useCallback((dirPath: string) => {
    setExpandedDirs((prev) => {
      const next = new Set(prev);
      if (next.has(dirPath)) next.delete(dirPath);
      else next.add(dirPath);
      return next;
    });
  }, []);

  const focusRowAt = React.useCallback(
    (index: number) => {
      const target = visibleRows[index];
      if (!target) return;
      setFocusedPath(target.node.path);
      rowRefs.current.get(target.node.path)?.focus();
    },
    [visibleRows],
  );

  const handleRowKeyDown = (
    e: React.KeyboardEvent,
    row: FlatTreeRow,
    index: number,
  ) => {
    switch (e.key) {
      case "ArrowDown":
        e.preventDefault();
        focusRowAt(Math.min(visibleRows.length - 1, index + 1));
        break;
      case "ArrowUp":
        e.preventDefault();
        focusRowAt(Math.max(0, index - 1));
        break;
      case "ArrowRight":
        e.preventDefault();
        if (row.node.isDir) {
          if (!row.isExpanded) toggleDir(row.node.path);
          else focusRowAt(Math.min(visibleRows.length - 1, index + 1));
        }
        break;
      case "ArrowLeft":
        e.preventDefault();
        if (row.node.isDir && row.isExpanded) {
          toggleDir(row.node.path);
        } else if (row.parentPath) {
          const parentIdx = visibleRows.findIndex(
            (r) => r.node.path === row.parentPath,
          );
          if (parentIdx >= 0) focusRowAt(parentIdx);
        }
        break;
      case "Enter":
      case " ":
        e.preventDefault();
        if (row.node.isDir) toggleDir(row.node.path);
        else onSelectFile(row.node.path);
        break;
    }
  };

  const changedCount = gitStatusByPath.size;

  return (
    <div className="flex min-h-0 flex-1 flex-col">
      {/* Filter + controls */}
      <div
        className={cn(
          "flex flex-col gap-1.5 border-b-[0.5px] border-border-1",
          compact ? "px-2.5 py-2" : "px-4 py-2.5",
        )}
      >
        <div className="flex items-center gap-1">
          <div className="relative min-w-0 flex-1">
            <Search className="pointer-events-none absolute top-1/2 left-2.5 size-3 -translate-y-1/2 text-muted-foreground-3" />
            <Input
              ref={filterInputRef}
              type="text"
              value={filter}
              onChange={(e) => setFilter(e.target.value)}
              placeholder={compact ? "Filter files…" : "Filter files by name or path…"}
              aria-label="Filter workspace files"
              className="h-7 w-full rounded-md border-[0.5px] border-border-2 bg-field-bg py-0 pr-6 pl-7 text-caption text-foreground shadow-none outline-none placeholder:text-muted-foreground-3 focus:border-ring focus-visible:border-ring focus-visible:shadow-none focus-visible:ring-0"
            />
            {filter && (
              <Pressable
                type="button"
                onClick={() => setFilter("")}
                aria-label="Clear filter"
                className="absolute top-1/2 right-1.5 inline-flex size-4 -translate-y-1/2 cursor-pointer items-center justify-center rounded text-muted-foreground-3 hover:text-foreground focus-visible:ring-0"
              >
                <X className="size-3" />
              </Pressable>
            )}
          </div>

          <Tooltip>
            <TooltipTrigger
              render={
                <Button
                  type="button"
                  variant="ghost"
                  size="icon-xs"
                  onClick={() => setExpandedDirs(new Set())}
                  aria-label="Collapse all folders"
                />
              }
            >
              <ChevronsDownUp className="size-3.5" />
            </TooltipTrigger>
            <TooltipContent side="bottom">Collapse all folders</TooltipContent>
          </Tooltip>

          <Tooltip>
            <TooltipTrigger
              render={
                <Button
                  type="button"
                  variant="ghost"
                  size="icon-xs"
                  onClick={() => void filesQuery.refetch()}
                  aria-label="Refresh files"
                />
              }
            >
              <RefreshCw
                className={cn(
                  "size-3.5",
                  filesQuery.isFetching && "animate-spin",
                )}
              />
            </TooltipTrigger>
            <TooltipContent side="bottom">Refresh files</TooltipContent>
          </Tooltip>
        </div>

        {changedCount > 0 && (
          <div className="flex items-center justify-between gap-2">
            <div className="inline-flex rounded-md bg-secondary p-0.5">
              <Pressable
                type="button"
                aria-pressed={!changedOnly}
                onClick={() => setChangedOnly(false)}
                className={cn(
                  "inline-flex h-5 cursor-pointer items-center rounded-[calc(var(--radius-button)-2px)] px-2 text-micro font-medium transition-colors",
                  !changedOnly
                    ? "bg-card text-foreground shadow-plate"
                    : "text-muted-foreground-2 hover:text-foreground",
                )}
              >
                All
              </Pressable>
              <Pressable
                type="button"
                aria-pressed={changedOnly}
                onClick={() => setChangedOnly(true)}
                className={cn(
                  "inline-flex h-5 cursor-pointer items-center gap-1 rounded-[calc(var(--radius-button)-2px)] px-2 text-micro font-medium transition-colors",
                  changedOnly
                    ? "bg-card text-foreground shadow-plate"
                    : "text-muted-foreground-2 hover:text-foreground",
                )}
              >
                <span className="size-1.5 rounded-full bg-warning-fg/80" />
                <span>Changed</span>
                <span className="tabular-nums text-muted-foreground-3">
                  {changedCount}
                </span>
              </Pressable>
            </div>
            <span className="text-micro text-muted-foreground-3 tabular-nums">
              {entriesForTree.length}
            </span>
          </div>
        )}
      </div>

      {/* Scrollable tree */}
      <div
        role="tree"
        aria-label="Workspace files"
        className={cn(
          "flex min-h-0 flex-1 flex-col overflow-y-auto",
          compact ? "px-1.5 py-1.5" : "px-3 py-2",
        )}
      >
        {!targetId || !cwd ? (
          <EmptyState
            size="sm"
            illustration="folder-empty"
            title="No working directory"
            description="This thread has no folder to browse yet."
          />
        ) : unavailable ? (
          <WorkspaceFilesStateView
            size="sm"
            state={unavailable}
            machine={machine}
            onRetry={retry}
          />
        ) : isLoading ? (
          <div className="flex flex-col gap-2 p-2">
            <Skeleton className="h-5 w-3/4" />
            <Skeleton className="h-5 w-2/3" />
            <Skeleton className="h-5 w-4/5" />
            <Skeleton className="h-5 w-1/2" />
          </div>
        ) : visibleRows.length === 0 ? (
          filter ? (
            <EmptyState
              size="sm"
              illustration="magnifier"
              title="No matches"
              description={`No files match "${filter}".`}
            />
          ) : changedOnly ? (
            <EmptyState
              size="sm"
              illustration="folder-empty"
              title="No modified files"
            />
          ) : (
            <EmptyState
              size="sm"
              illustration="folder-empty"
              title="This folder is empty"
              description="Files the agent creates show up here."
            />
          )
        ) : (
          <div className="flex flex-col gap-px">
            {visibleRows.map((row, idx) => {
              const { node, depth, isExpanded } = row;
              const isSelected = !node.isDir && selectedPath === node.path;
              const status = !node.isDir ? gitStatusMeta(node.gitStatus) : null;
              const indentPx = 8 + depth * 16;

              return (
                <Pressable
                  key={node.path}
                  ref={(el) => {
                    if (el) rowRefs.current.set(node.path, el);
                    else rowRefs.current.delete(node.path);
                  }}
                  type="button"
                  role="treeitem"
                  aria-expanded={node.isDir ? isExpanded : undefined}
                  aria-selected={isSelected}
                  title={node.path}
                  onClick={() => {
                    setFocusedPath(node.path);
                    if (node.isDir) toggleDir(node.path);
                    else onSelectFile(node.path);
                  }}
                  onDoubleClick={() => {
                    if (!node.isDir && onDoubleClickFile) {
                      onDoubleClickFile(node.path);
                    }
                  }}
                  onKeyDown={(e) => handleRowKeyDown(e, row, idx)}
                  style={{ paddingLeft: `${indentPx}px` }}
                  className={cn(
                    "flex h-[28px] w-full cursor-pointer items-center gap-1.5 rounded-md pr-2.5 text-left text-[12.5px] outline-none transition-colors focus-visible:ring-1 focus-visible:ring-ring/40",
                    isSelected
                      ? "bg-row-active font-medium text-foreground"
                      : focusedPath === node.path
                        ? "bg-row-hover text-foreground"
                        : "text-foreground/85 hover:bg-row-hover",
                  )}
                >
                  {node.isDir ? (
                    <>
                      <span className="inline-flex size-3.5 shrink-0 items-center justify-center text-muted-foreground-3">
                        {isExpanded ? (
                          <ChevronDown className="size-3" />
                        ) : (
                          <ChevronRight className="size-3" />
                        )}
                      </span>
                      <FolderTypeIcon open={isExpanded} className="size-3.5" />
                      <span className="min-w-0 flex-1 truncate">
                        {node.name}
                      </span>
                      {node.hasChangedDescendants && (
                        <span
                          title="Contains modified files"
                          className="size-1.5 shrink-0 rounded-full bg-warning-fg/75"
                        />
                      )}
                      {!compact && node.fileCount !== undefined && (
                        <span className="shrink-0 text-[11px] text-muted-foreground-3 tabular-nums">
                          {node.fileCount}
                        </span>
                      )}
                    </>
                  ) : (
                    <>
                      <span className="size-3.5 shrink-0" aria-hidden="true" />
                      {fileIconForName(node.name)}
                      <span
                        className={cn(
                          "min-w-0 flex-1 truncate",
                          status?.textClass,
                        )}
                      >
                        {node.name}
                      </span>
                      {status && (
                        <span
                          title={status.label}
                          className={cn(
                            "shrink-0 font-mono text-[10.5px] font-medium",
                            status.textClass,
                          )}
                        >
                          {status.letter}
                        </span>
                      )}
                    </>
                  )}
                </Pressable>
              );
            })}
          </div>
        )}
      </div>
    </div>
  );
}
