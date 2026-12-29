import * as React from "react";
import { Copy, Download, FolderInput, FolderPlus, History, Link2, Pencil, Trash2, Upload } from "lucide-react";
import {
  DRIVE_LIST_MAX, buildDriveFilePath, isCaptainRefusal, useApi, useCreateDriveFolder, useDriveEntries, useMoveDriveEntry,
  type DriveEntry,
} from "@ton618/core";
import { Button, DropdownMenuItem, DropdownMenuSeparator, copyText, toast } from "@ton618/ui";
import { formatRelativeTime } from "../common/format";
import { FileTree, FileTreeSkeleton } from "../files/file-tree";
import { driveRows, foldersAbove, searchRows, searchTerms, type TreeItem, type TreeRow } from "../files/tree-rows-model";
import { useOpenFolders, useWayTo } from "../files/tree-view-memory";
import { useTreeDrop } from "../files/use-tree-drop";
import { DriveDeleteDialog, DriveMoveDialog } from "./drive-entry-dialogs";
import { OWNER_UPLOADS_DIR, driveMarkdownSnippet, formatDriveBytes } from "./drive-model";
import { DriveVersionsDialog } from "./drive-versions-dialog";
import { useDriveListings } from "./use-drive-listings";

/** What a page can ask of the tree from outside of it. */
export interface DriveTreeHandle {
  newFolder: (parent?: string) => void;
}

export interface DriveTreeProps {
  captainId: string;
  canEdit: boolean;
  /** Search words; empty shows the folders. */
  query: string;
  /** The words are still being typed. */
  typing?: boolean;
  scroller: React.RefObject<HTMLElement | null>;
  /** Guide lines before the first level: 1 below the name of a source, else 0. */
  base?: number;
  /** The open file, or a folder that should be seen. */
  selected?: string | null;
  onOpen: (path: string, keep: boolean) => void;
  /** Something got another path, or none. */
  onMoved: (from: string, to: string | null) => void;
  onUpload?: (files: File[], folder: string) => void;
  onPickFiles?: (folder: string) => void;
  /** Ends the search, because a folder should be seen in its place. */
  onLeaveSearch: () => void;
  handle?: React.Ref<DriveTreeHandle>;
}

const NONE: ReadonlySet<string> = new Set();
const HERE = { path: "" };

const describe = (entry: DriveEntry) =>
  [entry.version > 1 && entry.kind === "file" ? `v${entry.version}` : "", entry.kind === "file" ? formatDriveBytes(entry.sizeBytes) : "", entry.updatedAt ? formatRelativeTime(entry.updatedAt) : ""]
    .filter(Boolean).join(" · ");

/** The captain's Drive as a tree, the same one in Drive and in Files, with everything that can be done to a row. */
export function DriveTree({ captainId, canEdit, query, typing = false, scroller, base = 0, selected, onOpen, onMoved, onUpload, onPickFiles, onLeaveSearch, handle }: DriveTreeProps): React.JSX.Element {
  const api = useApi();
  const { open, toggle, add } = useOpenFolders(`drive:${captainId}`, NONE);
  useWayTo(selected, add);
  const { listings, root } = useDriveListings(captainId, open);
  const found = useDriveEntries(captainId, { ...HERE, recursive: true, q: searchTerms(query)[0], limit: DRIVE_LIST_MAX }, { enabled: Boolean(query), retry: false });
  const createFolder = useCreateDriveFolder();
  const moveEntry = useMoveDriveEntry();
  const [draftIn, setDraftIn] = React.useState<string | null>(null);
  /** The folder that was picked in a search. */
  const [folderHit, setFolderHit] = React.useState<{ path: string } | null>(null);
  const [renaming, setRenaming] = React.useState<string | null>(null);
  const [dialog, setDialog] = React.useState<{ kind: "move" | "delete" | "versions"; entry: DriveEntry } | null>(null);

  const newFolder = React.useCallback((parent = "") => {
    if (parent) add([...foldersAbove(parent), parent]);
    onLeaveSearch();
    setDraftIn(parent);
  }, [add, onLeaveSearch]);
  React.useImperativeHandle(handle, () => ({ newFolder }), [newFolder]);

  // Whoever lost access keeps no question about a file on screen either.
  const refused = isCaptainRefusal(root.error) || isCaptainRefusal(found.error);
  React.useLayoutEffect(() => { if (refused) { setDialog(null); setRenaming(null); setDraftIn(null); } }, [refused]);

  // A folder that was found opens in its place in the tree.
  const openHit = (path: string) => {
    add([...foldersAbove(path), path]);
    setFolderHit({ path });
    onLeaveSearch();
  };
  const closeDialog = (path: string) => setDialog((cur) => (cur?.entry.path === path ? null : cur));
  const move = (from: string, to: string) => {
    // The promise, not the callbacks of `mutate`: those are lost when the tree is left before the answer.
    moveEntry.mutateAsync({ captainId, from, to }).then(
      (moved) => { onMoved(from, moved.path); closeDialog(from); },
      (err: Error) => toast.error(err.message || "Couldn't move it"),
    );
  };
  const into = (folder: string, path: string) => `${folder ? `${folder}/` : ""}${path.slice(path.lastIndexOf("/") + 1)}`;
  const drop = useTreeDrop({
    onFiles: canEdit ? onUpload : undefined,
    onMove: canEdit ? (path, folder) => move(path, into(folder, path)) : undefined,
    onOpenFolder: (path) => add([path]),
  });
  const onNamed = (name: string | null, row: { path?: string; parent: string }) => {
    setDraftIn(null);
    setRenaming(null);
    if (!name) return;
    const path = row.parent ? `${row.parent}/${name}` : name;
    if (row.path) return move(row.path, path);
    createFolder.mutateAsync({ captainId, path }).catch((err: Error) => toast.error(err.message || "Couldn't make the folder"));
  };
  const copy = async (text: string, said: string) => { if (await copyText(text)) toast.success(said); };

  const menu = (item: TreeItem) => {
    const { entry, path } = item;
    if (!entry) return null;
    const fixed = path === OWNER_UPLOADS_DIR; // the server puts pasted files there
    const file = entry.kind === "file";
    return (
      <>
        {file && (
          <>
            <DropdownMenuItem onClick={() => void copy(buildDriveFilePath(captainId, path), "Copied link")}><Link2 /> Copy link</DropdownMenuItem>
            <DropdownMenuItem onClick={() => void copy(driveMarkdownSnippet(entry, buildDriveFilePath(captainId, path)), "Copied Markdown")}><Copy /> Copy Markdown</DropdownMenuItem>
            <DropdownMenuItem render={<a href={api.driveFileUrl(captainId, path, { download: true })} download={entry.name} />}><Download /> Download</DropdownMenuItem>
            <DropdownMenuItem onClick={() => setDialog({ kind: "versions", entry })}><History /> Versions</DropdownMenuItem>
          </>
        )}
        {!file && canEdit && (
          <>
            <DropdownMenuItem onClick={() => newFolder(path)}><FolderPlus /> New folder</DropdownMenuItem>
            {onPickFiles && <DropdownMenuItem onClick={() => { add([path]); onPickFiles(path); }}><Upload /> Upload here</DropdownMenuItem>}
          </>
        )}
        {!file && <DropdownMenuItem onClick={() => void copy(path, "Copied path")}><Copy /> Copy path</DropdownMenuItem>}
        {canEdit && !fixed && (
          <>
            <DropdownMenuSeparator />
            <DropdownMenuItem onClick={() => setRenaming(path)}><Pencil /> Rename</DropdownMenuItem>
            <DropdownMenuItem onClick={() => setDialog({ kind: "move", entry })}><FolderInput /> Move to…</DropdownMenuItem>
            <DropdownMenuItem variant="destructive" onClick={() => setDialog({ kind: "delete", entry })}><Trash2 /> Delete</DropdownMenuItem>
          </>
        )}
      </>
    );
  };

  const failed = query ? found.error : root.error;
  let content: React.ReactNode;
  if (failed) {
    content = (
      <div data-slot="drive-error-state" className="flex h-7 items-center gap-1 px-2 text-[12.5px] text-muted-foreground-2">
        <span className="min-w-0 truncate" title={failed.message}>Couldn't load Drive. {failed.message}</span>
        <Button variant="ghost" size="xs" onClick={() => void (query ? found : root).refetch()}>Retry</Button>
      </div>
    );
  } else if (query ? typing || found.isLoading : root.isLoading) {
    content = <FileTreeSkeleton depth={base} />;
  } else {
    let rows: TreeRow[];
    if (query) {
      const items = (found.data?.entries ?? []) as DriveEntry[];
      rows = searchRows(items, query, base, (entry) => ({ isDir: entry.kind === "folder", entry, meta: entry.kind === "file" ? formatDriveBytes(entry.sizeBytes) : "" }));
      if (items.length >= DRIVE_LIST_MAX) rows.push({ type: "note", key: "more", depth: base, text: "More files match. Type more of the name." });
      if (rows.length === 0) rows = [{ type: "note", key: "none", depth: base, text: "No matches" }];
    } else {
      rows = driveRows({ listings, expanded: open, base, full: DRIVE_LIST_MAX, describe, draftIn });
    }
    content = (
      <FileTree
        label="Drive"
        rows={rows}
        scroller={scroller}
        selected={selected}
        onToggle={query ? openHit : toggle}
        show={query ? null : folderHit}
        onOpen={onOpen}
        menu={menu}
        renaming={renaming}
        onNamed={onNamed}
        drop={drop}
      />
    );
  }

  return (
    <div data-slot="drive-tree" onDragLeave={drop.leave} {...(failed ? {} : drop.zone(""))} className={drop.target === "" ? "min-h-full rounded-lg bg-secondary/60" : "min-h-full"}>
      {content}
      {dialog?.kind === "move" && <DriveMoveDialog captainId={captainId} entry={dialog.entry} busy={moveEntry.isPending} onClose={() => setDialog(null)} onMove={(folder) => move(dialog.entry.path, into(folder, dialog.entry.path))} />}
      {dialog?.kind === "delete" && <DriveDeleteDialog captainId={captainId} entry={dialog.entry} onClose={() => closeDialog(dialog.entry.path)} onDeleted={() => onMoved(dialog.entry.path, null)} />}
      {dialog?.kind === "versions" && <DriveVersionsDialog captainId={captainId} path={dialog.entry.path} canEdit={canEdit} onClose={() => setDialog(null)} />}
    </div>
  );
}
