import * as React from "react";
import {
  ArrowUpRight,
  Check,
  ChevronDown,
  ChevronRight,
  ChevronsDownUp,
  Copy,
  File,
  FileCode2,
  FileJson,
  FileText,
  Folder,
  FolderOpen,
  FolderTree,
  Image as ImageIcon,
  MessageSquarePlus,
  PanelRight,
  RefreshCw,
  Search,
  Terminal,
  WrapText,
  X,
} from "lucide-react";
import {
  usePlatform,
  useTargetFile,
  useTargetFiles,
  useTargetGit,
  type GitFileStatus,
} from "@ton618/core";
import {
  Button,
  CodeViewer,
  Markdown,
  Skeleton,
  Tooltip,
  TooltipContent,
  TooltipTrigger,
  cn,
  copyText,
  getSvgTitle,
  sanitizeSvg,
  toast,
  type LineHighlightRange,
} from "@ton618/ui";
import { detectCodeLanguage, formatFileSize } from "../projects/project-ui";
import {
  buildFileTree,
  filterFileTree,
  flattenVisibleTree,
  pickInitialExpandedDirs,
  type FileTreeNode,
  type FlatTreeRow,
} from "./file-tree-model";
import { extractFileLineChanges } from "./workspace-tabs";

export function fileIconForName(name: string, sizeClass = "size-3.5"): React.JSX.Element {
  const lower = name.toLowerCase();
  const ext = lower.includes(".") ? lower.split(".").pop() ?? "" : "";

  if (["ts", "tsx", "mts", "cts"].includes(ext)) {
    return (
      <FileCode2
        className={cn(sizeClass, "shrink-0 text-sky-600/80 dark:text-sky-400/80")}
      />
    );
  }
  if (["js", "jsx", "mjs", "cjs"].includes(ext)) {
    return (
      <FileCode2
        className={cn(sizeClass, "shrink-0 text-amber-600/80 dark:text-amber-400/80")}
      />
    );
  }
  if (ext === "go") {
    return (
      <FileCode2
        className={cn(sizeClass, "shrink-0 text-cyan-600/80 dark:text-cyan-400/80")}
      />
    );
  }
  if (["rs", "c", "cpp", "h", "hpp"].includes(ext)) {
    return (
      <FileCode2
        className={cn(
          sizeClass,
          "shrink-0 text-orange-600/80 dark:text-orange-400/80",
        )}
      />
    );
  }
  if (ext === "py") {
    return (
      <FileCode2
        className={cn(
          sizeClass,
          "shrink-0 text-emerald-600/80 dark:text-emerald-400/80",
        )}
      />
    );
  }
  if (["json", "jsonc", "yaml", "yml", "toml"].includes(ext)) {
    return <FileJson className={cn(sizeClass, "shrink-0 text-muted-foreground-2")} />;
  }
  if (["md", "mdx", "markdown", "txt"].includes(ext)) {
    return <FileText className={cn(sizeClass, "shrink-0 text-muted-foreground-2")} />;
  }
  if (
    ["sh", "bash", "zsh"].includes(ext) ||
    lower === "makefile" ||
    lower.startsWith("dockerfile")
  ) {
    return <Terminal className={cn(sizeClass, "shrink-0 text-muted-foreground-2")} />;
  }
  if (["png", "jpg", "jpeg", "gif", "webp", "svg", "ico"].includes(ext)) {
    return <ImageIcon className={cn(sizeClass, "shrink-0 text-muted-foreground-2")} />;
  }
  return <File className={cn(sizeClass, "shrink-0 text-muted-foreground-3")} />;
}

function gitStatusMeta(status: GitFileStatus | string | undefined): {
  letter: string;
  label: string;
  textClass: string;
} | null {
  switch (status) {
    case "added":
      return { letter: "A", label: "Added", textClass: "text-diff-add/85" };
    case "deleted":
      return { letter: "D", label: "Deleted", textClass: "text-diff-del/85" };
    case "renamed":
      return { letter: "R", label: "Renamed", textClass: "text-primary-ink/85" };
    case "untracked":
      return { letter: "U", label: "Untracked", textClass: "text-diff-add/75" };
    case "conflicted":
      return { letter: "!", label: "Conflicted", textClass: "text-destructive" };
    case "modified":
      return {
        letter: "M",
        label: "Modified",
        textClass: "text-warning-fg/85",
      };
    default:
      return null;
  }
}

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

const SVG_CHECKER_STYLE: React.CSSProperties = {
  backgroundImage:
    "linear-gradient(45deg, var(--border-1) 25%, transparent 25%), linear-gradient(-45deg, var(--border-1) 25%, transparent 25%), linear-gradient(45deg, transparent 75%, var(--border-1) 75%), linear-gradient(-45deg, transparent 75%, var(--border-1) 75%)",
  backgroundSize: "16px 16px",
  backgroundPosition: "0 0, 0 8px, 8px -8px, -8px 0",
};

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

  const filesQuery = useTargetFiles(targetId, cwd, undefined, {
    limit: 2000,
    staleTime: 30_000,
  });
  const gitQuery = useTargetGit(targetId, cwd, {
    enabled: Boolean(targetId && cwd),
  });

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
            <input
              ref={filterInputRef}
              type="text"
              value={filter}
              onChange={(e) => setFilter(e.target.value)}
              placeholder={compact ? "Filter files…" : "Filter files by name or path…"}
              aria-label="Filter workspace files"
              className="h-7 w-full rounded-md border-[0.5px] border-border-2 bg-field-bg pr-6 pl-7 text-caption text-foreground outline-none placeholder:text-muted-foreground-3 focus:border-ring"
            />
            {filter && (
              <button
                type="button"
                onClick={() => setFilter("")}
                aria-label="Clear filter"
                className="absolute top-1/2 right-1.5 inline-flex size-4 -translate-y-1/2 cursor-pointer items-center justify-center rounded text-muted-foreground-3 hover:text-foreground"
              >
                <X className="size-3" />
              </button>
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
              <button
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
              </button>
              <button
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
              </button>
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
          "min-h-0 flex-1 overflow-y-auto",
          compact ? "px-1.5 py-1.5" : "px-3 py-2",
        )}
      >
        {filesQuery.isLoading ? (
          <div className="flex flex-col gap-2 p-2">
            <Skeleton className="h-5 w-3/4" />
            <Skeleton className="h-5 w-2/3" />
            <Skeleton className="h-5 w-4/5" />
            <Skeleton className="h-5 w-1/2" />
          </div>
        ) : filesQuery.error ? (
          <div className="p-4 text-caption text-destructive">
            {filesQuery.error.message}
          </div>
        ) : visibleRows.length === 0 ? (
          <div className="py-10 text-center text-caption text-muted-foreground-3">
            {filter
              ? `No files match "${filter}"`
              : changedOnly
                ? "No modified files"
                : "No files found"}
          </div>
        ) : (
          <div className="flex flex-col gap-px">
            {visibleRows.map((row, idx) => {
              const { node, depth, isExpanded } = row;
              const isSelected = !node.isDir && selectedPath === node.path;
              const status = !node.isDir ? gitStatusMeta(node.gitStatus) : null;
              const indentPx = 8 + depth * 16;

              return (
                <button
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
                      {isExpanded ? (
                        <FolderOpen className="size-3.5 shrink-0 text-muted-foreground-2" />
                      ) : (
                        <Folder className="size-3.5 shrink-0 text-muted-foreground-2" />
                      )}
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
                </button>
              );
            })}
          </div>
        )}
      </div>
    </div>
  );
}

export interface WorkspaceFilesBrowserProps {
  targetId?: string;
  cwd?: string;
  onOpenFileTab: (path: string) => void;
  onReferenceInChat?: (reference: string) => void;
  focusFilterNonce?: number;
  initialDir?: string | null;
  initialDirNonce?: number;
}

/**
 * Split-pane `Files` workspace tab: file viewer on the left, interactive file tree on the right.
 * Clicking a file previews it immediately on the left; double-clicking (or clicking "Open in tab")
 * pins it into its own top-bar file tab.
 */
export function WorkspaceFilesBrowser({
  targetId,
  cwd,
  onOpenFileTab,
  onReferenceInChat,
  focusFilterNonce,
  initialDir,
  initialDirNonce,
}: WorkspaceFilesBrowserProps): React.JSX.Element {
  const [selectedPath, setSelectedPath] = React.useState<string | null>(null);
  const [treeRailOpen, setTreeRailOpen] = React.useState(true);

  const filesQuery = useTargetFiles(targetId, cwd, undefined, {
    limit: 2000,
    staleTime: 30_000,
    enabled: Boolean(targetId && cwd),
  });

  const workspaceKey = `${targetId ?? ""}:${cwd ?? ""}`;
  const prevWorkspaceRef = React.useRef(workspaceKey);
  React.useEffect(() => {
    if (prevWorkspaceRef.current !== workspaceKey) {
      prevWorkspaceRef.current = workspaceKey;
      setSelectedPath(null);
    }
  }, [workspaceKey]);

  // Auto-select README.md (or the first file) once the listing arrives so the left pane isn't blank.
  React.useEffect(() => {
    const entries = filesQuery.data;
    if (!entries || entries.length === 0) return;
    if (selectedPath && entries.some((e) => e.path === selectedPath)) return;
    const readme = entries.find((e) => /^readme\.md$/i.test(e.path));
    setSelectedPath(readme?.path ?? entries[0]!.path);
  }, [filesQuery.data, selectedPath]);

  // Focusing the filter (e.g. via `+` tab shortcut) ensures the right-side tree rail is visible.
  React.useEffect(() => {
    if (focusFilterNonce && focusFilterNonce > 0) {
      setTreeRailOpen(true);
    }
  }, [focusFilterNonce]);

  // Focusing a directory (e.g. clicking a folder link in chat) ensures the file tree rail is visible.
  React.useEffect(() => {
    if (initialDir?.trim()) {
      setTreeRailOpen(true);
    }
  }, [initialDir, initialDirNonce]);

  if (!targetId || !cwd) {
    return (
      <div className="flex flex-1 flex-col items-center justify-center gap-2 px-6 text-center text-caption text-muted-foreground-2">
        <FolderTree className="size-7 opacity-40" />
        <span>No working directory associated with this thread.</span>
      </div>
    );
  }

  return (
    <div
      data-slot="workspace-files-browser"
      className="flex min-h-0 flex-1 flex-col overflow-hidden bg-panel md:flex-row"
    >
      {/* Left: File View area */}
      {selectedPath ? (
        <FileViewerColumn
          targetId={targetId}
          cwd={cwd}
          filePath={selectedPath}
          treeRailOpen={treeRailOpen}
          onToggleTreeRail={() => setTreeRailOpen((v) => !v)}
          onOpenInTab={() => onOpenFileTab(selectedPath)}
          onReferenceInChat={onReferenceInChat}
        />
      ) : (
        <div className="flex min-h-0 min-w-0 flex-1 flex-col overflow-hidden">
          <div className="flex h-9 shrink-0 items-center justify-between gap-2 border-b-[0.5px] border-border-1 px-3">
            <span className="text-caption text-muted-foreground-2">Files</span>
            <Tooltip>
              <TooltipTrigger
                render={
                  <Button
                    type="button"
                    variant="ghost"
                    size="icon-xs"
                    onClick={() => setTreeRailOpen((v) => !v)}
                    aria-pressed={treeRailOpen}
                    aria-label="Toggle file tree sidebar"
                    className={treeRailOpen ? "bg-secondary text-foreground" : undefined}
                  />
                }
              >
                <PanelRight className="size-3.5" />
              </TooltipTrigger>
              <TooltipContent side="bottom">
                {treeRailOpen ? "Hide file tree" : "Show file tree"}
              </TooltipContent>
            </Tooltip>
          </div>
          <div className="flex flex-1 flex-col items-center justify-center gap-2 px-6 text-center text-caption text-muted-foreground-3">
            {filesQuery.isLoading ? (
              <div className="flex w-full max-w-md flex-col gap-2">
                <Skeleton className="h-4 w-2/3" />
                <Skeleton className="h-4 w-full" />
                <Skeleton className="h-4 w-4/5" />
              </div>
            ) : (
              <>
                <FileText className="size-6 opacity-40" />
                <span>Select a file from the tree on the right to inspect.</span>
              </>
            )}
          </div>
        </div>
      )}

      {/* Right: File Tree sidebar */}
      {treeRailOpen && (
        <aside
          aria-label="Workspace file tree"
          className="flex h-[42%] shrink-0 flex-col border-t-[0.5px] border-border-1 md:h-auto md:w-72 md:border-t-0 md:border-l-[0.5px] lg:w-80"
        >
          <WorkspaceTreeList
            targetId={targetId}
            cwd={cwd}
            selectedPath={selectedPath}
            onSelectFile={setSelectedPath}
            onDoubleClickFile={onOpenFileTab}
            focusFilterNonce={focusFilterNonce}
            initialDir={initialDir}
            initialDirNonce={initialDirNonce}
            compact
          />
        </aside>
      )}
    </div>
  );
}

export interface WorkspaceFileTabViewProps {
  targetId?: string;
  cwd?: string;
  filePath: string;
  onOpenFileTab: (path: string) => void;
  onReferenceInChat?: (reference: string) => void;
}

/**
 * Full-canvas file viewer rendered inside an opened file tab (`docker-compose.yml ×`),
 * paired with a collapsible file tree on the right.
 */
export function WorkspaceFileTabView({
  targetId,
  cwd,
  filePath,
  onOpenFileTab,
  onReferenceInChat,
}: WorkspaceFileTabViewProps): React.JSX.Element {
  const [treeRailOpen, setTreeRailOpen] = React.useState(() =>
    typeof window === "undefined" ? true : window.innerWidth >= 900,
  );

  return (
    <div
      data-slot="workspace-file-view"
      className="flex min-h-0 flex-1 flex-col overflow-hidden bg-panel md:flex-row"
    >
      {/* Left: File View area */}
      <FileViewerColumn
        targetId={targetId}
        cwd={cwd}
        filePath={filePath}
        treeRailOpen={treeRailOpen}
        onToggleTreeRail={() => setTreeRailOpen((v) => !v)}
        onReferenceInChat={onReferenceInChat}
      />

      {/* Right: Collapsible File Tree rail */}
      {treeRailOpen && (
        <aside
          aria-label="Workspace file tree"
          className="flex h-[42%] shrink-0 flex-col border-t-[0.5px] border-border-1 md:h-auto md:w-72 md:border-t-0 md:border-l-[0.5px] lg:w-80"
        >
          <WorkspaceTreeList
            targetId={targetId}
            cwd={cwd}
            selectedPath={filePath}
            onSelectFile={onOpenFileTab}
            compact
          />
        </aside>
      )}
    </div>
  );
}

interface FileViewerColumnProps {
  targetId?: string;
  cwd?: string;
  filePath: string;
  treeRailOpen: boolean;
  onToggleTreeRail: () => void;
  onOpenInTab?: () => void;
  onReferenceInChat?: (reference: string) => void;
}

function FileViewerColumn({
  targetId,
  cwd,
  filePath,
  treeRailOpen,
  onToggleTreeRail,
  onOpenInTab,
  onReferenceInChat,
}: FileViewerColumnProps): React.JSX.Element {
  const platform = usePlatform();
  const svgIdSeed = React.useId();
  const [wrap, setWrap] = React.useState(false);
  const [showSource, setShowSource] = React.useState(false);
  const [findOpen, setFindOpen] = React.useState(false);
  const [findQuery, setFindQuery] = React.useState("");
  const [activeMatchIndex, setActiveMatchIndex] = React.useState(0);
  const [highlightRange, setHighlightRange] =
    React.useState<LineHighlightRange | null>(null);
  const [copiedPath, setCopiedPath] = React.useState(false);
  const [copiedContent, setCopiedContent] = React.useState(false);
  const findInputRef = React.useRef<HTMLInputElement>(null);

  const fileQuery = useTargetFile(targetId, cwd, filePath, {
    enabled: Boolean(targetId && cwd && filePath),
  });
  const gitQuery = useTargetGit(targetId, cwd, {
    enabled: Boolean(targetId && cwd),
  });

  // Reset per-file viewer state when switching between files
  React.useEffect(() => {
    setHighlightRange(null);
    setShowSource(false);
    setFindQuery("");
    setActiveMatchIndex(0);
  }, [filePath]);

  const fileData = fileQuery.data;
  const isMarkdown = /\.(md|mdx|markdown)$/i.test(filePath);
  const isSvg = /\.svg$/i.test(filePath);
  const isHtml = /\.html?$/i.test(filePath);
  const isPreviewable = isMarkdown || isSvg || isHtml;
  const isShowingSource = !isPreviewable || showSource;
  const language = detectCodeLanguage(filePath) ?? (isSvg ? "xml" : undefined);

  // Cmd/Ctrl+F opens in-file search highlight bar when viewing source code
  React.useEffect(() => {
    const onKeyDown = (e: KeyboardEvent) => {
      if ((e.metaKey || e.ctrlKey) && e.key.toLowerCase() === "f" && isShowingSource) {
        e.preventDefault();
        setFindOpen(true);
        window.requestAnimationFrame(() => findInputRef.current?.focus());
      } else if (e.key === "Escape" && findOpen) {
        setFindOpen(false);
        setFindQuery("");
      }
    };
    window.addEventListener("keydown", onKeyDown);
    return () => window.removeEventListener("keydown", onKeyDown);
  }, [findOpen, isShowingSource]);

  const sanitizedSvg = React.useMemo(() => {
    if (!isSvg || showSource || !fileData || fileData.binary) return null;
    const prefix = `file-svg-${svgIdSeed.replace(/[^A-Za-z0-9_-]/g, "")}-`;
    return sanitizeSvg(fileData.content, prefix);
  }, [isSvg, showSource, fileData, svgIdSeed]);

  const fileDiff = React.useMemo(
    () => gitQuery.data?.diffs?.find((d) => d.path === filePath),
    [gitQuery.data?.diffs, filePath],
  );
  const lineChanges = React.useMemo(
    () => extractFileLineChanges(fileDiff),
    [fileDiff],
  );
  const gitStatus = React.useMemo(
    () => gitQuery.data?.files?.find((f) => f.path === filePath)?.status,
    [gitQuery.data?.files, filePath],
  );
  const statusMeta = gitStatusMeta(gitStatus);

  const lines = React.useMemo(() => {
    if (!fileData || fileData.binary) return [];
    return fileData.content.length === 0 ? [""] : fileData.content.split("\n");
  }, [fileData]);

  // 1-indexed line numbers containing `findQuery`
  const matchingLines = React.useMemo(() => {
    const q = findQuery.trim().toLowerCase();
    if (!q || lines.length === 0) return [];
    const hits: number[] = [];
    for (let i = 0; i < lines.length; i += 1) {
      if (lines[i]!.toLowerCase().includes(q)) hits.push(i + 1);
    }
    return hits;
  }, [findQuery, lines]);

  React.useEffect(() => {
    setActiveMatchIndex(0);
  }, [findQuery]);

  const scrollToLine =
    matchingLines.length > 0
      ? (matchingLines[activeMatchIndex % matchingLines.length] ?? null)
      : null;

  const handleLineClick = React.useCallback(
    (lineNumber: number, shiftKey: boolean) => {
      setHighlightRange((prev) => {
        if (shiftKey && prev) {
          return {
            start: Math.min(prev.start, lineNumber),
            end: Math.max(prev.end, lineNumber),
          };
        }
        if (prev && prev.start === lineNumber && prev.end === lineNumber) {
          return null;
        }
        return { start: lineNumber, end: lineNumber };
      });
    },
    [],
  );

  const rangeLabel = highlightRange
    ? highlightRange.start === highlightRange.end
      ? `L${highlightRange.start}`
      : `L${highlightRange.start}–L${highlightRange.end}`
    : null;

  const handleCopyPath = async () => {
    const ref = rangeLabel ? `${filePath}:${rangeLabel}` : filePath;
    if (await copyText(ref)) {
      setCopiedPath(true);
      toast.success(`Copied ${ref}`);
      window.setTimeout(() => setCopiedPath(false), 1400);
    }
  };

  const handleCopySelectionOrFile = async () => {
    if (!fileData?.content) return;
    const text = highlightRange
      ? lines.slice(highlightRange.start - 1, highlightRange.end).join("\n")
      : fileData.content;
    if (await copyText(text)) {
      setCopiedContent(true);
      toast.success(
        highlightRange ? `Copied ${rangeLabel}` : "Copied file content",
      );
      window.setTimeout(() => setCopiedContent(false), 1400);
    }
  };

  const is404 = Boolean(
    fileQuery.error && /404|not found/i.test(fileQuery.error.message),
  );

  return (
    <div className="flex min-h-0 min-w-0 flex-1 flex-col overflow-hidden">
      {/* Quiet file header bar */}
      <div className="flex h-9 shrink-0 items-center justify-between gap-2 border-b-[0.5px] border-border-1 px-3">
        <div className="flex min-w-0 items-center gap-1.5">
          {fileIconForName(filePath.split("/").pop() ?? filePath)}
          <span
            title={filePath}
            className="truncate font-mono text-[12px] text-foreground"
          >
            {filePath}
          </span>

          {statusMeta && (
            <span
              title={statusMeta.label}
              className={cn(
                "shrink-0 rounded border-[0.5px] border-border-1 bg-card px-1 font-mono text-[10px] font-medium",
                statusMeta.textClass,
              )}
            >
              {statusMeta.letter}
            </span>
          )}

          {fileData && !fileData.binary && (
            <span className="hidden shrink-0 text-[11px] text-muted-foreground-3 tabular-nums sm:inline">
              · {lines.length} lines · {formatFileSize(fileData.size)}
            </span>
          )}
        </div>

        <div className="flex shrink-0 items-center gap-1">
          {/* Active highlighted line range actions */}
          {highlightRange && (
            <div className="mr-1 inline-flex h-6 items-center gap-1 rounded-md border-[0.5px] border-border-2 bg-card px-1.5 text-[11px] text-foreground shadow-plate">
                <span className="font-mono text-muted-foreground-1">
                  {rangeLabel}
                </span>
                {onReferenceInChat && (
                  <button
                    type="button"
                    onClick={() =>
                      onReferenceInChat(
                        `@${filePath}:${rangeLabel?.replace("–", "-")}`,
                      )
                    }
                    className="inline-flex cursor-pointer items-center gap-1 rounded px-1 py-0.5 text-[11px] font-medium text-foreground transition-colors hover:bg-secondary"
                  >
                    <MessageSquarePlus className="size-3" />
                    <span>Ask</span>
                  </button>
                )}
                <button
                  type="button"
                  onClick={() => setHighlightRange(null)}
                  aria-label="Clear line highlight"
                  className="inline-flex size-4 cursor-pointer items-center justify-center rounded text-muted-foreground-3 hover:bg-secondary hover:text-foreground"
                >
                  <X className="size-2.5" />
                </button>
              </div>
            )}

            {/* In-file search toggle */}
            {isShowingSource && fileData && !fileData.binary && (
              <Tooltip>
                <TooltipTrigger
                  render={
                    <Button
                      type="button"
                      variant="ghost"
                      size="icon-xs"
                      onClick={() => {
                        setFindOpen((v) => {
                          const next = !v;
                          if (next) {
                            window.requestAnimationFrame(() =>
                              findInputRef.current?.focus(),
                            );
                          } else {
                            setFindQuery("");
                          }
                          return next;
                        });
                      }}
                      aria-pressed={findOpen}
                      aria-label="Find in file"
                      className={findOpen ? "bg-secondary text-foreground" : undefined}
                    />
                  }
                >
                  <Search className="size-3.5" />
                </TooltipTrigger>
                <TooltipContent side="bottom">Find in file (⌘F)</TooltipContent>
              </Tooltip>
            )}

            {isPreviewable && fileData && !fileData.binary && (
              <Button
                type="button"
                variant="ghost"
                size="xs"
                data-slot="file-preview-toggle"
                onClick={() => setShowSource((v) => !v)}
              >
                {showSource ? "Preview" : "Source"}
              </Button>
            )}

            {isShowingSource && fileData && !fileData.binary && (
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
                      className={wrap ? "bg-secondary text-foreground" : undefined}
                    />
                  }
                >
                  <WrapText className="size-3.5" />
                </TooltipTrigger>
                <TooltipContent side="bottom">
                  {wrap ? "Disable wrap" : "Wrap lines"}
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
                    onClick={handleCopyPath}
                    aria-label="Copy path"
                  />
                }
              >
                {copiedPath ? (
                  <Check className="size-3.5 text-success" />
                ) : (
                  <Copy className="size-3.5" />
                )}
              </TooltipTrigger>
              <TooltipContent side="bottom">
                {rangeLabel ? `Copy path (${rangeLabel})` : "Copy relative path"}
              </TooltipContent>
            </Tooltip>

            {fileData && !fileData.binary && fileData.content && (
              <Button
                type="button"
                variant="ghost"
                size="xs"
                onClick={handleCopySelectionOrFile}
              >
                {copiedContent
                  ? "Copied"
                  : highlightRange
                    ? "Copy lines"
                    : "Copy"}
              </Button>
            )}

            <Tooltip>
              <TooltipTrigger
                render={
                  <Button
                    type="button"
                    variant="ghost"
                    size="icon-xs"
                    onClick={() => void fileQuery.refetch()}
                    aria-label="Reload file"
                  />
                }
              >
                <RefreshCw
                  className={cn(
                    "size-3.5",
                    fileQuery.isFetching && "animate-spin",
                  )}
                />
              </TooltipTrigger>
              <TooltipContent side="bottom">Reload file</TooltipContent>
            </Tooltip>

            {onOpenInTab && (
              <Tooltip>
                <TooltipTrigger
                  render={
                    <Button
                      type="button"
                      variant="ghost"
                      size="icon-xs"
                      onClick={onOpenInTab}
                      aria-label="Open in tab"
                    />
                  }
                >
                  <ArrowUpRight className="size-3.5" />
                </TooltipTrigger>
                <TooltipContent side="bottom">Open in tab</TooltipContent>
              </Tooltip>
            )}

            <Tooltip>
              <TooltipTrigger
                render={
                  <Button
                    type="button"
                    variant="ghost"
                    size="icon-xs"
                    onClick={onToggleTreeRail}
                    aria-pressed={treeRailOpen}
                    aria-label="Toggle file tree sidebar"
                    className={treeRailOpen ? "bg-secondary text-foreground" : undefined}
                  />
                }
              >
                <PanelRight className="size-3.5" />
              </TooltipTrigger>
              <TooltipContent side="bottom">
                {treeRailOpen ? "Hide file tree" : "Show file tree"}
              </TooltipContent>
            </Tooltip>
          </div>
        </div>

        {/* Inline find bar */}
        {findOpen && isShowingSource && (
          <div className="flex items-center gap-2 border-b-[0.5px] border-border-1 px-3 py-1.5">
            <Search className="size-3.5 shrink-0 text-muted-foreground-3" />
            <input
              ref={findInputRef}
              type="text"
              value={findQuery}
              onChange={(e) => setFindQuery(e.target.value)}
              onKeyDown={(e) => {
                if (e.key === "Enter" && matchingLines.length > 0) {
                  e.preventDefault();
                  setActiveMatchIndex((idx) =>
                    e.shiftKey
                      ? (idx - 1 + matchingLines.length) % matchingLines.length
                      : (idx + 1) % matchingLines.length,
                  );
                }
              }}
              placeholder="Find in file…"
              className="h-6 min-w-0 flex-1 bg-transparent text-caption text-foreground outline-none placeholder:text-muted-foreground-3"
            />
            {findQuery.trim() && (
              <span className="shrink-0 text-micro text-muted-foreground-3 tabular-nums">
                {matchingLines.length === 0
                  ? "No matches"
                  : `${(activeMatchIndex % matchingLines.length) + 1} / ${matchingLines.length} lines`}
              </span>
            )}
            <button
              type="button"
              onClick={() => {
                setFindOpen(false);
                setFindQuery("");
              }}
              aria-label="Close find"
              className="inline-flex size-5 cursor-pointer items-center justify-center rounded text-muted-foreground-3 hover:bg-secondary hover:text-foreground"
            >
              <X className="size-3" />
            </button>
          </div>
        )}

        {/* File canvas */}
        <div
          className={cn(
            "min-h-0 flex-1",
            isHtml && !showSource && fileData && !fileData.binary
              ? "flex flex-col overflow-hidden"
              : "overflow-auto",
          )}
        >
          {fileQuery.isLoading ? (
            <div className="flex flex-col gap-2 p-6">
              <Skeleton className="h-4 w-2/3" />
              <Skeleton className="h-4 w-5/6" />
              <Skeleton className="h-4 w-3/4" />
              <Skeleton className="h-4 w-4/5" />
            </div>
          ) : fileQuery.error ? (
            <div className="mx-auto flex max-w-md flex-col items-center justify-center gap-2 px-6 py-16 text-center">
              <FileCode2 className="size-7 text-muted-foreground-3 opacity-60" />
              <p className="text-caption font-medium text-destructive">
                {fileQuery.error.message}
              </p>
              {is404 && (
                <p className="text-micro text-muted-foreground-2">
                  If you recently updated ton618, restart{" "}
                  <code className="font-mono">ton618-server</code> so the new{" "}
                  <code className="font-mono">/api/targets/:id/file</code>{" "}
                  endpoint is active.
                </p>
              )}
              <Button
                type="button"
                variant="outline"
                size="xs"
                onClick={() => void fileQuery.refetch()}
              >
                Retry
              </Button>
            </div>
          ) : fileData?.binary ? (
            <div className="flex h-full flex-col items-center justify-center gap-1.5 px-6 text-center text-caption text-muted-foreground-2">
              <File className="size-6 opacity-40" />
              <span>
                Binary file ({formatFileSize(fileData.size)}) — text preview
                unavailable.
              </span>
            </div>
          ) : fileData ? (
            <div
              className={cn(
                "flex flex-col",
                isHtml && !showSource ? "min-h-0 flex-1" : "min-h-full",
              )}
            >
              {fileData.truncated && (
                <div className="border-b-[0.5px] border-border-1 px-4 py-1.5 text-micro text-muted-foreground-2">
                  Showing first 256 KB of {formatFileSize(fileData.size)}.
                </div>
              )}
              {isMarkdown && !showSource ? (
                <div className="mx-auto w-full max-w-3xl px-6 py-5">
                  <Markdown
                    mode="full"
                    onUrlClick={(url) => void platform.openExternal(url)}
                  >
                    {fileData.content}
                  </Markdown>
                </div>
              ) : isSvg && !showSource ? (
                sanitizedSvg && "svg" in sanitizedSvg ? (
                  <div
                    data-slot="file-svg-preview"
                    className="flex flex-1 items-center justify-center p-6"
                  >
                    <div
                      style={SVG_CHECKER_STYLE}
                      className="flex max-h-full max-w-full items-center justify-center overflow-auto rounded-[var(--radius-card)] border-[0.5px] border-border-1 bg-card p-6 shadow-plate"
                    >
                      <div
                        role="img"
                        aria-label={getSvgTitle(sanitizedSvg.svg) ?? filePath}
                        className="flex items-center justify-center [&>svg]:h-auto [&>svg]:max-h-[70dvh] [&>svg]:max-w-full"
                        dangerouslySetInnerHTML={{ __html: sanitizedSvg.svg }}
                      />
                    </div>
                  </div>
                ) : (
                  <div
                    data-slot="file-svg-preview-error"
                    className="mx-auto flex max-w-md flex-1 flex-col items-center justify-center gap-2 px-6 py-16 text-center"
                  >
                    <ImageIcon className="size-6 text-muted-foreground-3 opacity-60" />
                    <p className="text-caption text-muted-foreground-1">
                      SVG preview unavailable
                      {sanitizedSvg && "error" in sanitizedSvg
                        ? ` (${sanitizedSvg.error})`
                        : ""}
                      .
                    </p>
                    <Button
                      type="button"
                      variant="outline"
                      size="xs"
                      onClick={() => setShowSource(true)}
                    >
                      View source
                    </Button>
                  </div>
                )
              ) : isHtml && !showSource ? (
                <div
                  data-slot="file-html-preview"
                  className="min-h-0 flex-1"
                >
                  <iframe
                    sandbox=""
                    title={filePath}
                    srcDoc={fileData.content}
                    className="h-full w-full bg-white"
                  />
                </div>
              ) : (
                <CodeViewer
                  code={fileData.content}
                  language={language}
                  wrap={wrap}
                  lineChanges={lineChanges}
                  highlightRange={highlightRange}
                  searchQuery={findQuery}
                  scrollToLine={scrollToLine}
                  onLineClick={handleLineClick}
                />
              )}
            </div>
          ) : null}
        </div>
      </div>
  );
}
