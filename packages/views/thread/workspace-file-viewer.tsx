import * as React from "react";
import {
  ArrowUpRight,
  Check,
  Copy,
  MessageSquarePlus,
  PanelRight,
  RefreshCw,
  Search,
  WrapText,
  X,
} from "lucide-react";
import { useTargetFile, useTargetGit, type ThreadFolder } from "@ton618/core";
import {
  Button,
  Input,
  Pressable,
  Tooltip,
  TooltipContent,
  TooltipTrigger,
  cn,
  copyText,
  toast,
  type LineHighlightRange,
} from "@ton618/ui";
import { detectCodeLanguage, formatFileSize } from "../projects/project-ui";
import { FileViewerCanvas } from "./workspace-file-preview";
import {
  canQueryTargetFiles,
  fileIconForName,
  gitStatusMeta,
  refreshInFolder,
  useWorkspaceMachine,
} from "./workspace-files-availability";
import {
  isMissingPathError,
  resolveWorkspaceFilesState,
} from "./workspace-files-state";
import { extractFileLineChanges } from "./workspace-tabs";

export interface FileViewerColumnProps {
  targetId?: string;
  folder: ThreadFolder;
  filePath: string;
  treeRailOpen: boolean;
  onToggleTreeRail: () => void;
  onOpenInTab?: () => void;
  onReferenceInChat?: (reference: string) => void;
}

export function FileViewerColumn({
  targetId,
  folder,
  filePath,
  treeRailOpen,
  onToggleTreeRail,
  onOpenInTab,
  onReferenceInChat,
}: FileViewerColumnProps): React.JSX.Element {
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

  const cwd = folder.cwd;
  const machine = useWorkspaceMachine(targetId);
  const queryable = canQueryTargetFiles(machine);
  const fileQuery = useTargetFile(targetId, cwd, filePath, {
    threadId: folder.threadId,
    enabled: Boolean(targetId && cwd && filePath) && queryable,
  });
  const gitQuery = useTargetGit(targetId, cwd, {
    threadId: folder.threadId,
    enabled: Boolean(targetId && cwd) && queryable,
  });
  const fileError = fileQuery.error;
  // When git says the folder itself is missing, the whole workspace is not ready; a single
  // missing file is its own state below. Asleep / waking / offline / other errors share the
  // Files panel's illustrated states.
  const cwdMissing = Boolean(
    fileError && gitQuery.error && isMissingPathError(gitQuery.error),
  );
  const fileMissing =
    Boolean(fileError && isMissingPathError(fileError)) && !cwdMissing;
  const fileUnavailable = fileMissing
    ? null
    : resolveWorkspaceFilesState({
        isCloud: machine.isCloud,
        machineStatus: machine.machineStatus,
        wakePending: machine.wakePending,
        error: folder.error ?? (cwdMissing ? gitQuery.error : fileError),
      });
  const { refetch: refetchFile } = fileQuery;
  const refreshFile = refreshInFolder(folder, refetchFile);
  const fileBackKey = `${queryable}:${machine.targetOnline ?? ""}`;
  const prevFileBackKey = React.useRef(fileBackKey);
  React.useEffect(() => {
    if (prevFileBackKey.current === fileBackKey) return;
    prevFileBackKey.current = fileBackKey;
    if (fileError && queryable && machine.targetOnline !== false) void refetchFile();
  }, [fileBackKey, fileError, queryable, machine.targetOnline, refetchFile]);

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
                <Pressable
                  type="button"
                  onClick={() =>
                    onReferenceInChat(
                      `@${filePath}:${rangeLabel?.replace("–", "-")}`,
                    )
                  }
                  className="inline-flex cursor-pointer items-center gap-1 rounded px-1 py-0.5 text-[11px] font-medium text-foreground transition-colors hover:bg-secondary focus-visible:ring-0"
                >
                  <MessageSquarePlus className="size-3" />
                  <span>Ask</span>
                </Pressable>
              )}
              <Pressable
                type="button"
                onClick={() => setHighlightRange(null)}
                aria-label="Clear line highlight"
                className="inline-flex size-4 cursor-pointer items-center justify-center rounded text-muted-foreground-3 hover:bg-secondary hover:text-foreground focus-visible:ring-0"
              >
                <X className="size-2.5" />
              </Pressable>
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
                  onClick={refreshFile}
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
          <Input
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
            className="h-6 min-w-0 flex-1 rounded-none border-0 bg-transparent px-0 py-0 text-caption text-foreground shadow-none outline-none focus-visible:border-0 focus-visible:shadow-none focus-visible:ring-0 placeholder:text-muted-foreground-3"
          />
          {findQuery.trim() && (
            <span className="shrink-0 text-micro text-muted-foreground-3 tabular-nums">
              {matchingLines.length === 0
                ? "No matches"
                : `${(activeMatchIndex % matchingLines.length) + 1} / ${matchingLines.length} lines`}
            </span>
          )}
          <Pressable
            type="button"
            onClick={() => {
              setFindOpen(false);
              setFindQuery("");
            }}
            aria-label="Close find"
            className="inline-flex size-5 cursor-pointer items-center justify-center rounded text-muted-foreground-3 hover:bg-secondary hover:text-foreground focus-visible:ring-0"
          >
            <X className="size-3" />
          </Pressable>
        </div>
      )}

      {/* File canvas */}
      <FileViewerCanvas
        filePath={filePath}
        fileData={fileData}
        fileLoading={folder.isLoading || fileQuery.isLoading}
        fileUnavailable={fileUnavailable}
        fileMissing={fileMissing}
        machine={machine}
        isMarkdown={isMarkdown}
        isSvg={isSvg}
        isHtml={isHtml}
        showSource={showSource}
        language={language}
        wrap={wrap}
        lineChanges={lineChanges}
        highlightRange={highlightRange}
        findQuery={findQuery}
        scrollToLine={scrollToLine}
        onLineClick={handleLineClick}
        onShowSource={() => setShowSource(true)}
        onRetry={refreshFile}
      />
    </div>
  );
}
