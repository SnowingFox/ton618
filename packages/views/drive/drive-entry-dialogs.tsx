import * as React from "react";
import { HardDrive } from "lucide-react";
import { DRIVE_LIST_MAX, useDeleteDriveEntry, type DriveEntry } from "@ton618/core";
import { Button, Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle, Pressable, cn, toast } from "@ton618/ui";
import { FileTree, FileTreeSkeleton } from "../files/file-tree";
import { driveRows, parentOf } from "../files/tree-rows-model";
import { canMoveInto } from "../files/use-tree-drop";
import { useDriveListings } from "./use-drive-listings";

/** Picks the folder something moves into, in the same tree. */
export function DriveMoveDialog({ captainId, entry, busy, onClose, onMove }: {
  captainId: string;
  entry: DriveEntry;
  busy: boolean;
  onClose: () => void;
  onMove: (folder: string) => void;
}): React.JSX.Element {
  const scroller = React.useRef<HTMLDivElement>(null);
  const [open, setOpen] = React.useState<ReadonlySet<string>>(() => new Set());
  const [folder, setFolder] = React.useState(parentOf(entry.path));
  const { listings, root } = useDriveListings(captainId, open);
  // Only folders, without the one that moves; a folder that is still loading shows its line.
  const rows = driveRows({ listings, expanded: open, base: 1, full: DRIVE_LIST_MAX, describe: () => "" }).filter((row) =>
    row.type === "item" ? row.isDir && row.path !== entry.path : !("text" in row) || Boolean(row.retry));
  const pick = (path: string) => {
    setFolder(path);
    setOpen((prev) => {
      const next = new Set(prev);
      if (!next.delete(path)) next.add(path);
      return next;
    });
  };
  return (
    <Dialog open onOpenChange={(next) => !next && onClose()}>
      <DialogContent className="sm:max-w-[400px]">
        <DialogHeader>
          <DialogTitle className="truncate">Move {entry.name}</DialogTitle>
          <DialogDescription className="sr-only">Pick the folder it goes into.</DialogDescription>
        </DialogHeader>
        <div ref={scroller} className="-mx-2 h-64 overflow-y-auto">
          <Pressable
            onClick={() => setFolder("")}
            aria-pressed={folder === ""}
            className={cn("flex h-7 w-full items-center gap-1.5 rounded-md px-2 text-left text-[12.5px] hover:bg-row-hover max-sm:h-9", folder === "" && "bg-secondary")}
          >
            <HardDrive aria-hidden="true" strokeWidth={1.6} className="size-3.5 text-muted-foreground-2" /> Drive
          </Pressable>
          {root.isLoading ? <FileTreeSkeleton depth={1} /> : <FileTree label="Folders" rows={rows} scroller={scroller} selected={folder} onToggle={pick} onOpen={() => undefined} />}
        </div>
        <DialogFooter>
          <Button size="sm" disabled={busy || !canMoveInto(entry.path, folder)} onClick={() => onMove(folder)}>Move</Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}

export function DriveDeleteDialog({ captainId, entry, onClose, onDeleted }: {
  captainId: string;
  entry: DriveEntry;
  onClose: () => void;
  onDeleted: () => void;
}): React.JSX.Element {
  const remove = useDeleteDriveEntry();
  const folder = entry.kind === "folder";
  return (
    <Dialog open onOpenChange={(next) => !next && onClose()}>
      <DialogContent className="sm:max-w-[380px]">
        <DialogHeader>
          <DialogTitle className="truncate">Delete {entry.name}?</DialogTitle>
          <DialogDescription>{folder ? "Everything in this folder goes too, with all versions." : "All its versions go too."}</DialogDescription>
        </DialogHeader>
        <DialogFooter>
          <Button
            variant="destructive"
            size="sm"
            autoFocus
            disabled={remove.isPending}
            // The promise: its tabs close also when this dialog is gone before the answer.
            onClick={() => void remove.mutateAsync({ captainId, path: entry.path, recursive: folder }).then(
              () => { onDeleted(); onClose(); },
              (err: Error) => toast.error(err.message || `Couldn't delete ${entry.name}`),
            )}
          >
            Delete
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}
