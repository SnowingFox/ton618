import * as React from "react";
import { parentOf } from "./tree-rows-model";

/** Marks a row of this tree that is dragged. Its path is known here, so nothing else can read it. */
const ROW_TYPE = "application/x-ton618-tree-row";
/** How long something rests on a closed folder before it opens. */
const OPEN_FOLDER_MS = 650;

export interface TreeDropActions {
  /** Files from the computer, into a folder ("" is the top). */
  onFiles?: (files: File[], folder: string) => void;
  onMove?: (path: string, folder: string) => void;
  onOpenFolder: (path: string) => void;
}

/** Whether `path` may go into `folder`: not where it is already, and not into itself. */
export function canMoveInto(path: string, folder: string): boolean {
  return folder !== parentOf(path) && folder !== path && !folder.startsWith(`${path}/`);
}

/** Drop on a folder or on the space around the rows: files from the computer are uploaded there, rows move there. */
export function useTreeDrop({ onFiles, onMove, onOpenFolder }: TreeDropActions) {
  const dragged = React.useRef<string | null>(null);
  const opening = React.useRef<{ folder: string; timer: number } | null>(null);
  /** The folder something is held over; null while nothing is. */
  const [target, setTarget] = React.useState<string | null>(null);

  const hold = (folder: string | null) => {
    setTarget(folder);
    if (opening.current?.folder === folder) return;
    if (opening.current) window.clearTimeout(opening.current.timer);
    opening.current = folder ? { folder, timer: window.setTimeout(() => onOpenFolder(folder), OPEN_FOLDER_MS) } : null;
  };
  React.useEffect(() => () => { if (opening.current) window.clearTimeout(opening.current.timer); }, []);

  const accepts = (event: React.DragEvent, folder: string) => {
    const { types } = event.dataTransfer;
    if (types.includes(ROW_TYPE)) return Boolean(onMove && dragged.current && canMoveInto(dragged.current, folder));
    return Boolean(onFiles) && types.includes("Files");
  };
  const zone = (folder: string) => ({
    onDragOver: (event: React.DragEvent) => {
      event.stopPropagation();
      if (!accepts(event, folder)) return hold(null);
      event.preventDefault();
      event.dataTransfer.dropEffect = event.dataTransfer.types.includes(ROW_TYPE) ? "move" : "copy";
      hold(folder);
    },
    onDrop: (event: React.DragEvent) => {
      event.stopPropagation();
      const ok = accepts(event, folder);
      hold(null);
      if (!ok) return;
      event.preventDefault();
      const path = dragged.current;
      if (event.dataTransfer.types.includes(ROW_TYPE)) { if (path) onMove?.(path, folder); }
      else onFiles?.([...event.dataTransfer.files], folder);
    },
  });
  return {
    target,
    zone,
    /** Around everything: leaving it ends the mark. */
    leave: (event: React.DragEvent) => {
      if (!(event.relatedTarget instanceof Node) || !event.currentTarget.contains(event.relatedTarget)) hold(null);
    },
    row: (path: string) => onMove ? {
      draggable: true,
      onDragStart: (event: React.DragEvent) => {
        dragged.current = path;
        event.dataTransfer.effectAllowed = "move";
        event.dataTransfer.setData(ROW_TYPE, "row");
      },
      onDragEnd: () => { dragged.current = null; hold(null); },
    } : {},
  };
}
