import * as React from "react";
import { FileText, PanelRight } from "lucide-react";
import { hasNoFolder, type ThreadFolder } from "@ton618/core";
import {
  Button,
  EmptyState,
  Skeleton,
  Tooltip,
  TooltipContent,
  TooltipTrigger,
} from "@ton618/ui";
import { FileViewerColumn } from "./workspace-file-viewer";
import {
  NoFolderState,
  WorkspaceFilesStateView,
  fileIconForName,
  useWorkspaceFilesState,
} from "./workspace-files-availability";
import { pathInFolder } from "./workspace-files-state";
import {
  WorkspaceTreeList,
  type WorkspaceTreeListProps,
} from "./workspace-tree-list";

export { fileIconForName, WorkspaceTreeList, type WorkspaceTreeListProps };

export interface WorkspaceFilesBrowserProps {
  targetId?: string;
  folder: ThreadFolder;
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
  folder,
  onOpenFileTab,
  onReferenceInChat,
  focusFilterNonce,
  initialDir,
  initialDirNonce,
}: WorkspaceFilesBrowserProps): React.JSX.Element {
  const [selectedPath, setSelectedPath] = React.useState<string | null>(null);
  const [treeRailOpen, setTreeRailOpen] = React.useState(true);

  const cwd = folder.cwd;
  const { filesQuery, machine, unavailable, noFolder, isLoading, retry } =
    useWorkspaceFilesState(targetId, folder, { limit: 2000, staleTime: 30_000 });

  const workspaceKey = `${folder.threadId ?? ""}:${targetId ?? ""}:${cwd ?? ""}`;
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

  if (noFolder) {
    return (
      <div
        data-slot="workspace-files-browser"
        className="flex min-h-0 flex-1 flex-col overflow-hidden bg-panel"
      >
        <NoFolderState folder={folder} />
      </div>
    );
  }

  // Machine asleep / waking / checkout missing / failed listing: one illustrated state
  // across the whole pane (the tree rail would only repeat it).
  if (unavailable) {
    return (
      <div
        data-slot="workspace-files-browser"
        data-state={unavailable.kind}
        className="flex min-h-0 flex-1 flex-col overflow-hidden bg-panel"
      >
        <WorkspaceFilesStateView
          state={unavailable}
          machine={machine}
          onRetry={retry}
        />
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
          folder={folder}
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
                    className={
                      treeRailOpen ? "bg-secondary text-foreground" : undefined
                    }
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
            {isLoading ? (
              <div className="flex w-full max-w-md flex-col gap-2">
                <Skeleton className="h-4 w-2/3" />
                <Skeleton className="h-4 w-full" />
                <Skeleton className="h-4 w-4/5" />
              </div>
            ) : filesQuery.data && filesQuery.data.length === 0 ? (
              <EmptyState
                illustration="folder-empty"
                title="This folder is empty"
                description="Files the agent creates show up here."
                detail={cwd}
              />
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
            folder={folder}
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
  folder: ThreadFolder;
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
  folder,
  filePath: openedPath,
  onOpenFileTab,
  onReferenceInChat,
}: WorkspaceFileTabViewProps): React.JSX.Element {
  const [treeRailOpen, setTreeRailOpen] = React.useState(() =>
    typeof window === "undefined" ? true : window.innerWidth >= 900,
  );
  const filePath = pathInFolder(openedPath, folder.cwd);

  if (folder.byServer && hasNoFolder(folder)) {
    return (
      <div
        data-slot="workspace-file-view"
        className="flex min-h-0 flex-1 flex-col overflow-hidden bg-panel"
      >
        <NoFolderState folder={folder} />
      </div>
    );
  }

  return (
    <div
      data-slot="workspace-file-view"
      className="flex min-h-0 flex-1 flex-col overflow-hidden bg-panel md:flex-row"
    >
      {/* Left: File View area */}
      <FileViewerColumn
        targetId={targetId}
        folder={folder}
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
            folder={folder}
            selectedPath={filePath}
            onSelectFile={onOpenFileTab}
            compact
          />
        </aside>
      )}
    </div>
  );
}
