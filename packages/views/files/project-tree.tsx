import * as React from "react";
import { Copy, FileDiff, SquareArrowOutUpRight } from "lucide-react";
import type { ThreadFolder } from "@ton618/core";
import { DropdownMenuItem, copyText, toast } from "@ton618/ui";
import { NoFolderState, WorkspaceFilesStateView, type useWorkspaceFilesState } from "../thread/workspace-files-availability";
import { FileTree, FileTreeSkeleton } from "./file-tree";
import { foldersToOpenFirst, listedRows, projectTree, searchRows, type TreeItem, type TreeRow } from "./tree-rows-model";
import { useOpenFolders, useWayTo } from "./tree-view-memory";

/** Most files the server lists for one folder. */
export const PROJECT_LIST_MAX = 5000;

export interface ProjectTreeProps {
  files: ReturnType<typeof useWorkspaceFilesState>;
  folder: ThreadFolder;
  /** Names the tree whose open folders are remembered. */
  viewKey: string;
  query: string;
  typing: boolean;
  changedOnly: boolean;
  scroller: React.RefObject<HTMLElement | null>;
  selected?: string | null;
  /** A folder that should be in sight. */
  show?: string | null;
  onOpen: (path: string, keep: boolean) => void;
  onOpenChanges: (path: string) => void;
}

const NO_STATUS: ReadonlyMap<string, string> = new Map();

/** The files of the thread's folder, with what changed in them. */
export function ProjectTree({ files, folder, viewKey, query, typing, changedOnly, scroller, selected, show, onOpen, onOpenChanges }: ProjectTreeProps): React.JSX.Element {
  const { data: git } = files.gitQuery;
  const status = React.useMemo(() => (git ? new Map(git.files.map((f) => [f.path, String(f.status)])) : NO_STATUS), [git]);
  const listed = files.filesQuery.data;
  // A deleted file is in no listing, but it is a change.
  const entries = React.useMemo(() => {
    if (!changedOnly) return listed ?? [];
    return [...status.keys()].map((path) => ({ path, name: path.slice(path.lastIndexOf("/") + 1), isDir: path.endsWith("/") }));
  }, [listed, status, changedOnly]);
  const tree = React.useMemo(() => projectTree(entries, status), [entries, status]);
  const first = React.useMemo(() => foldersToOpenFirst(status.keys()), [status]);
  const { open, toggle, add } = useOpenFolders(changedOnly ? `${viewKey}:changed` : viewKey, first);
  useWayTo(selected, add);
  useWayTo(show ? `${show}/.` : null, add);

  const rows = React.useMemo<TreeRow[]>(() => {
    if (query) {
      const found = searchRows(entries.filter((e) => !e.isDir), query, 1, (e) => ({ status: status.get(e.path) }));
      return found.length > 0 ? found : [{ type: "note", key: "none", depth: 1, text: "No matches" }];
    }
    const all: TreeRow[] = listedRows(tree, open, 1);
    if (all.length === 0) all.push({ type: "note", key: "none", depth: 1, text: changedOnly ? "No changes" : "No files yet" });
    if (!changedOnly && entries.length >= PROJECT_LIST_MAX) all.push({ type: "note", key: "more", depth: 1, text: "First 5,000 files shown. Search finds the rest." });
    return all;
  }, [entries, query, status, tree, open, changedOnly]);

  if (files.noFolder) return <NoFolderState folder={folder} size="sm" />;
  if (files.unavailable) return <WorkspaceFilesStateView state={files.unavailable} machine={files.machine} onRetry={files.retry} size="sm" />;
  if (files.isLoading || typing) return <FileTreeSkeleton depth={1} />;

  const menu = (item: TreeItem) => (
    <>
      {!item.isDir && <DropdownMenuItem onClick={() => onOpen(item.path, true)}><SquareArrowOutUpRight /> Open in its own tab</DropdownMenuItem>}
      {item.status && <DropdownMenuItem onClick={() => onOpenChanges(item.path)}><FileDiff /> Show changes</DropdownMenuItem>}
      <DropdownMenuItem onClick={async () => { if (await copyText(item.path)) toast.success("Copied path"); }}><Copy /> Copy path</DropdownMenuItem>
    </>
  );
  return (
    <FileTree
      label="Files"
      rows={rows}
      scroller={scroller}
      selected={selected}
      onToggle={toggle}
      onOpen={(path, keep) => (status.get(path) === "deleted" ? onOpenChanges(path) : onOpen(path, keep))}
      menu={menu}
    />
  );
}
