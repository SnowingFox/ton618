import * as React from "react";
import type { TurnAttachment } from "@ton618/core";
import { toast } from "@ton618/ui";
import {
  extractClipboardFiles,
  processAttachmentFiles,
  type ProcessFilesResult,
} from "./attachments";

/** The parts of a React/DOM paste event the intake reads. */
export interface PasteEventLike {
  clipboardData: DataTransfer | null;
  preventDefault: () => void;
}

/** The parts of a React/DOM drag event the intake reads. */
export interface DragEventLike {
  dataTransfer: {
    types: readonly string[] | DOMStringList;
    files?: FileList | readonly File[] | null;
    dropEffect?: string;
  };
  preventDefault: () => void;
}

export interface AttachmentIntakeOptions {
  /** Attachments already on the message, so the per-message cap holds across batches. */
  getCount: () => number;
  /** Receives each accepted attachment. Without it the intake ignores every event. */
  onAdd?: (attachment: TurnAttachment) => void;
  /** Receives validation errors (size, type, count). Defaults to an error toast. */
  onError?: (message: string) => void;
  /** Called when the drag-over state flips, for the drop overlay. */
  onDraggingChange?: (dragging: boolean) => void;
}

export interface AttachmentIntake {
  addFiles: (files: readonly File[]) => Promise<ProcessFilesResult | null>;
  paste: (event: PasteEventLike) => Promise<ProcessFilesResult | null> | null;
  dragEnter: (event: DragEventLike) => void;
  dragOver: (event: DragEventLike) => void;
  dragLeave: (event: DragEventLike) => void;
  drop: (event: DragEventLike) => Promise<ProcessFilesResult | null> | null;
}

function hasFiles(event: DragEventLike): boolean {
  const types = event.dataTransfer.types;
  return Array.prototype.includes.call(types, "Files");
}

/**
 * Paste, drag-and-drop and picker handling shared by every composer that takes
 * images or files. Validation and limits come from `processAttachmentFiles`.
 */
export function createAttachmentIntake(options: AttachmentIntakeOptions): AttachmentIntake {
  let dragDepth = 0;
  const report = options.onError ?? ((message: string) => toast.error(message));
  const setDragging = (dragging: boolean) => options.onDraggingChange?.(dragging);

  const addFiles = async (files: readonly File[]): Promise<ProcessFilesResult | null> => {
    const onAdd = options.onAdd;
    if (!onAdd || files.length === 0) return null;
    const result = await processAttachmentFiles(files, options.getCount());
    for (const att of result.attachments) onAdd(att);
    for (const msg of result.errors) report(msg);
    return result;
  };

  return {
    addFiles,
    paste(event) {
      if (!options.onAdd) return null;
      const files = extractClipboardFiles(event.clipboardData);
      if (files.length === 0) return null;
      // Keep the text when the clipboard carries both (e.g. copied from a web page).
      if (!event.clipboardData?.getData("text/plain")) event.preventDefault();
      return addFiles(files);
    },
    dragEnter(event) {
      if (!options.onAdd || !hasFiles(event)) return;
      event.preventDefault();
      dragDepth += 1;
      setDragging(true);
    },
    dragOver(event) {
      if (!options.onAdd || !hasFiles(event)) return;
      event.preventDefault();
      event.dataTransfer.dropEffect = "copy";
    },
    dragLeave(event) {
      if (!options.onAdd || !hasFiles(event)) return;
      event.preventDefault();
      dragDepth = Math.max(0, dragDepth - 1);
      if (dragDepth === 0) setDragging(false);
    },
    drop(event) {
      if (!options.onAdd || !hasFiles(event)) return null;
      event.preventDefault();
      dragDepth = 0;
      setDragging(false);
      const files = Array.from(event.dataTransfer.files ?? []);
      return files.length > 0 ? addFiles(files) : null;
    },
  };
}

export interface UseAttachmentIntakeOptions {
  attachments: readonly TurnAttachment[];
  onAdd?: (attachment: TurnAttachment) => void;
  /** Return focus to the text box after a drop or a pick. */
  focusInput?: () => void;
}

/** React wiring for `createAttachmentIntake`: drop-zone props, paste handler and the hidden picker. */
export function useAttachmentIntake({ attachments, onAdd, focusInput }: UseAttachmentIntakeOptions) {
  const [isDraggingFiles, setIsDraggingFiles] = React.useState(false);
  const fileInputRef = React.useRef<HTMLInputElement>(null);
  const latest = React.useRef({ count: attachments.length, onAdd, focusInput });
  latest.current = { count: attachments.length, onAdd, focusInput };

  const intake = React.useMemo(
    () =>
      createAttachmentIntake({
        getCount: () => latest.current.count,
        onAdd: (att) => latest.current.onAdd?.(att),
        onDraggingChange: setIsDraggingFiles,
      }),
    [],
  );
  const enabled = Boolean(onAdd);

  return {
    enabled,
    isDraggingFiles,
    fileInputRef,
    openFilePicker: () => fileInputRef.current?.click(),
    onPaste: (event: React.ClipboardEvent<HTMLElement>) => {
      if (enabled) void intake.paste(event);
    },
    onFileInputChange: (event: React.ChangeEvent<HTMLInputElement>) => {
      const files = event.target.files ? Array.from(event.target.files) : [];
      event.target.value = "";
      if (files.length > 0) void intake.addFiles(files);
      latest.current.focusInput?.();
    },
    dropZoneProps: {
      onDragEnter: (event: React.DragEvent<HTMLElement>) => {
        if (enabled) intake.dragEnter(event);
      },
      onDragOver: (event: React.DragEvent<HTMLElement>) => {
        if (enabled) intake.dragOver(event);
      },
      onDragLeave: (event: React.DragEvent<HTMLElement>) => {
        if (enabled) intake.dragLeave(event);
      },
      onDrop: (event: React.DragEvent<HTMLElement>) => {
        if (!enabled || !hasFiles(event)) return;
        void intake.drop(event);
        latest.current.focusInput?.();
      },
    },
  };
}
