import * as React from "react";
import { useApi, type ClipboardPaste, type TurnAttachment } from "@ton618/core";
import { toast } from "@ton618/ui";
import {
  createPreviewObjectUrl,
  extractClipboardFiles,
  isAbortError,
  isRetryableAttachmentError,
  processSingleAttachmentFile,
  revokePreviewObjectUrl,
  toReadyAttachmentItem,
  validateAttachmentBatch,
  type AcceptedAttachmentFile,
  type AttachmentBlobUploader,
  type AttachmentProcessingStage,
  type ComposerAttachmentItem,
  type ProcessFilesResult,
  type ProcessSingleAttachmentOptions,
} from "./attachments";
import {
  createClipboardPaste,
  isOnlyPastedFileNames,
  shouldCollapsePastedText,
} from "./clipboard-pastes";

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

export interface OptimisticAttachmentRecord {
  id: string;
  file: File;
  entry: AcceptedAttachmentFile;
  kind: "image" | "file";
  name: string;
  mimeType: string;
  size: number;
  previewUrl?: string;
  status: "processing" | "error";
  progress: number;
  stage: AttachmentProcessingStage;
  error?: string;
  retryable?: boolean;
  order: number;
}

export interface AttachmentIntakeOptions {
  /** Ready attachments already on the message, so the per-message cap holds across batches. */
  getCount: () => number;
  /** Receives each accepted attachment once processing completes. Without it the intake ignores every event. */
  onAdd?: (attachment: TurnAttachment) => void;
  /** Receives collapsed large plain-text pastes (`>= 5` lines or `>= 500` chars). */
  onLargeTextPaste?: (paste: ClipboardPaste) => void;
  /** Return true to keep the next large text paste inline (e.g. `Cmd/Ctrl+Shift+V`). */
  shouldBypassLargeTextPaste?: () => boolean;
  /** Receives validation or processing errors. Defaults to an error toast. */
  onError?: (message: string) => void;
  /** Called when the drag-over state flips, for the drop overlay. */
  onDraggingChange?: (dragging: boolean) => void;
  /** Called synchronously whenever optimistic pending/error attachments change. */
  onStateChange?: (pending: readonly OptimisticAttachmentRecord[]) => void;
  /** Called whenever the send-wait state flips (`true` while waiting for processing to finish). */
  onWaitingToSendChange?: (waiting: boolean) => void;
  /**
   * Called automatically when `queueSend()` was requested and the last processing
   * attachment finishes (unless `deferAutoSend` is true, in which case the React
   * hook flushes after commit via `consumeQueuedSend()`).
   */
  onDeferredSend?: () => void;
  /** Hold auto-flushing `onDeferredSend` so React can invoke it after committing the new `attachments` prop. */
  deferAutoSend?: boolean;
  /** Injectable per-file processor (defaults to `processSingleAttachmentFile`). */
  processFile?: (
    entry: AcceptedAttachmentFile,
    options?: ProcessSingleAttachmentOptions,
  ) => Promise<TurnAttachment>;
  /**
   * Background blob uploader (`POST /api/attachments/upload`). When supplied, files stream
   * directly to blobstore via XHR with real upload progress instead of Base64 JSON encoding.
   */
  uploadBlob?: AttachmentBlobUploader;
  /** Injectable preview URL creator (defaults to `createPreviewObjectUrl`). */
  createPreviewUrl?: (blob: Blob) => string | undefined;
  /** Injectable preview URL revoker (defaults to `revokePreviewObjectUrl`). */
  revokePreviewUrl?: (url: string | undefined) => void;
}

export interface RemovePendingResult {
  removed: boolean;
  wasProcessing: boolean;
}

export interface AttachmentIntake {
  addFiles: (files: readonly File[]) => Promise<ProcessFilesResult | null>;
  paste: (event: PasteEventLike) => Promise<ProcessFilesResult | null> | null;
  dragEnter: (event: DragEventLike) => void;
  dragOver: (event: DragEventLike) => void;
  dragLeave: (event: DragEventLike) => void;
  drop: (event: DragEventLike) => Promise<ProcessFilesResult | null> | null;
  getPending: () => readonly OptimisticAttachmentRecord[];
  getPreviewUrl: (id: string) => string | undefined;
  getOrder: (id: string) => number | undefined;
  hasProcessing: () => boolean;
  isWaitingToSend: () => boolean;
  /**
   * Request send. If attachments are still processing, enters the waiting state and
   * returns `"queued"`; otherwise invokes `onDeferredSend` immediately (unless
   * `deferAutoSend` is set) and returns `"ready"`.
   */
  queueSend: () => "queued" | "ready";
  cancelQueuedSend: () => void;
  /** Consume a completed queued send (used by React after committing ready attachments). */
  consumeQueuedSend: () => boolean;
  removePending: (id: string) => RemovePendingResult;
  revokeForId: (id: string) => void;
  syncReadyIds: (readyIds: ReadonlySet<string>) => void;
  retry: (id: string) => Promise<TurnAttachment | null>;
  /** Abort all in-flight tasks, revoke all object URLs, and clear pending items (remains reusable). */
  reset: () => void;
}

function hasFiles(event: DragEventLike): boolean {
  const types = event.dataTransfer.types;
  return Array.prototype.includes.call(types, "Files");
}

/**
 * Merge ready attachments with optimistic processing/error records in stable
 * insertion order so out-of-order parallel completion never jumps thumbnails.
 */
export function mergeComposerAttachmentItems(params: {
  attachments: readonly TurnAttachment[];
  pending: readonly OptimisticAttachmentRecord[];
  handoff?: ReadonlyMap<string, TurnAttachment>;
  getPreviewUrl: (id: string) => string | undefined;
  getOrder: (id: string) => number | undefined;
}): readonly ComposerAttachmentItem[] {
  const { attachments, pending, handoff, getPreviewUrl, getOrder } = params;
  const entries: Array<{ order: number; item: ComposerAttachmentItem }> = [];
  const seen = new Set<string>();

  attachments.forEach((att, idx) => {
    seen.add(att.id);
    const order = getOrder(att.id) ?? idx - 100_000;
    entries.push({
      order,
      item: toReadyAttachmentItem(att, getPreviewUrl(att.id)),
    });
  });

  if (handoff) {
    for (const [id, att] of handoff.entries()) {
      if (seen.has(id)) continue;
      seen.add(id);
      const order = getOrder(id) ?? 0;
      entries.push({
        order,
        item: toReadyAttachmentItem(att, getPreviewUrl(id)),
      });
    }
  }

  for (const rec of pending) {
    if (seen.has(rec.id)) continue;
    seen.add(rec.id);
    entries.push({
      order: rec.order,
      item: {
        id: rec.id,
        kind: rec.kind,
        name: rec.name,
        mimeType: rec.mimeType,
        size: rec.size,
        previewUrl: rec.previewUrl,
        status: rec.status,
        progress: rec.progress,
        stage: rec.stage,
        error: rec.error,
        retryable: rec.retryable,
      },
    });
  }

  entries.sort((a, b) => a.order - b.order);
  return entries.map((e) => e.item);
}

/**
 * Paste, drag-and-drop and picker handling shared by every composer that takes
 * images or files. Inserts optimistic previews synchronously (<16ms), then
 * processes accepted files in parallel off the main thread.
 */
export function createAttachmentIntake(options: AttachmentIntakeOptions): AttachmentIntake {
  let dragDepth = 0;
  let epoch = 0;
  let nextOrder = 1;
  let waitingToSend = false;

  const pending = new Map<string, OptimisticAttachmentRecord>();
  const controllers = new Map<string, AbortController>();
  const previewUrls = new Map<string, string>();
  const orderById = new Map<string, number>();

  const report = options.onError ?? ((message: string) => toast.error(message));
  const setDragging = (dragging: boolean) => options.onDraggingChange?.(dragging);
  const processFile = options.processFile ?? processSingleAttachmentFile;
  const makePreviewUrl = options.createPreviewUrl ?? createPreviewObjectUrl;
  const freePreviewUrl = options.revokePreviewUrl ?? revokePreviewObjectUrl;

  const emit = () => {
    options.onStateChange?.(Array.from(pending.values()));
  };

  const setWaiting = (next: boolean) => {
    if (waitingToSend === next) return;
    waitingToSend = next;
    options.onWaitingToSendChange?.(next);
  };

  const countProcessing = (): number => {
    let count = 0;
    for (const rec of pending.values()) {
      if (rec.status === "processing") count += 1;
    }
    return count;
  };

  const revokeUrlFor = (id: string) => {
    const url = previewUrls.get(id);
    if (url) {
      previewUrls.delete(id);
      freePreviewUrl(url);
    }
  };

  const runRecord = async (
    rec: OptimisticAttachmentRecord,
    runEpoch: number,
  ): Promise<{ attachment?: TurnAttachment; error?: string }> => {
    const controller = new AbortController();
    controllers.set(rec.id, controller);

    try {
      const attachment = await processFile(rec.entry, {
        signal: controller.signal,
        previewUrl: rec.previewUrl,
        uploadBlob: options.uploadBlob,
        onProgress: (progress, stage) => {
          if (runEpoch !== epoch || controller.signal.aborted) return;
          const current = pending.get(rec.id);
          if (!current || current.status !== "processing") return;
          const enteringUpload = stage === "uploading" && current.stage !== "uploading";
          const clamped = enteringUpload
            ? Math.max(0, Math.min(1, progress))
            : Math.max(current.progress, Math.min(1, progress));
          if (clamped === current.progress && stage === current.stage) return;
          pending.set(rec.id, { ...current, progress: clamped, stage });
          emit();
        },
      });

      controllers.delete(rec.id);
      if (runEpoch !== epoch || controller.signal.aborted || !pending.has(rec.id)) {
        return {};
      }

      pending.delete(rec.id);
      // Hand off to parent store/state first so React batches it with the pending removal.
      options.onAdd?.(attachment);
      emit();

      if (waitingToSend && countProcessing() === 0 && !options.deferAutoSend) {
        setWaiting(false);
        options.onDeferredSend?.();
      }
      return { attachment };
    } catch (err) {
      controllers.delete(rec.id);
      if (
        runEpoch !== epoch ||
        controller.signal.aborted ||
        isAbortError(err) ||
        !pending.has(rec.id)
      ) {
        return {};
      }

      const rawMsg = err instanceof Error ? err.message.trim() : "";
      const message = options.uploadBlob
        ? rawMsg || `Couldn't upload "${rec.name || "file"}".`
        : `Couldn't read "${rec.name || "file"}".`;
      const retryable = isRetryableAttachmentError(err);
      const current = pending.get(rec.id);
      if (current) {
        pending.set(rec.id, {
          ...current,
          status: "error",
          progress: 0,
          error: message,
          retryable,
        });
      }
      // Never silently submit when an in-flight attachment failed.
      setWaiting(false);
      report(message);
      emit();
      return { error: message };
    }
  };

  const addFiles = async (files: readonly File[]): Promise<ProcessFilesResult | null> => {
    if (!options.onAdd || files.length === 0) return null;

    const runEpoch = epoch;
    const { accepted, errors: validationErrors } = validateAttachmentBatch(
      files,
      options.getCount() + countProcessing(),
    );

    for (const msg of validationErrors) report(msg);

    if (accepted.length === 0) {
      return { attachments: [], errors: validationErrors };
    }

    // Synchronous optimistic insertion (<16ms): previews appear immediately before any await.
    const batchRecords: OptimisticAttachmentRecord[] = [];
    for (const entry of accepted) {
      const previewUrl = entry.kind === "image" ? makePreviewUrl(entry.file) : undefined;
      if (previewUrl) previewUrls.set(entry.id, previewUrl);
      const order = nextOrder;
      nextOrder += 1;
      orderById.set(entry.id, order);

      const initialStage: AttachmentProcessingStage =
        options.uploadBlob && entry.kind === "file" ? "uploading" : "reading";
      const initialProgress = options.uploadBlob ? 0 : 0.08;
      const rec: OptimisticAttachmentRecord = {
        id: entry.id,
        file: entry.file,
        entry,
        kind: entry.kind,
        name: entry.name,
        mimeType: entry.mimeType,
        size: entry.size,
        previewUrl,
        status: "processing",
        progress: initialProgress,
        stage: initialStage,
        order,
      };
      pending.set(entry.id, rec);
      batchRecords.push(rec);
    }
    emit();

    // Process every accepted file concurrently.
    const settled = await Promise.all(
      batchRecords.map((rec) => runRecord(rec, runEpoch)),
    );

    const attachments: TurnAttachment[] = [];
    const errors = [...validationErrors];
    for (const item of settled) {
      if (item.attachment) attachments.push(item.attachment);
      if (item.error) errors.push(item.error);
    }
    return { attachments, errors };
  };

  const retry = async (id: string): Promise<TurnAttachment | null> => {
    const current = pending.get(id);
    if (!current || current.status !== "error" || current.retryable === false || !options.onAdd) {
      return null;
    }
    const nextRec: OptimisticAttachmentRecord = {
      ...current,
      status: "processing",
      progress: options.uploadBlob ? 0 : 0.08,
      stage: options.uploadBlob && current.kind === "file" ? "uploading" : "reading",
      error: undefined,
      retryable: undefined,
    };
    pending.set(id, nextRec);
    emit();
    const res = await runRecord(nextRec, epoch);
    return res.attachment ?? null;
  };

  const removePending = (id: string): RemovePendingResult => {
    const controller = controllers.get(id);
    if (controller) {
      controllers.delete(id);
      controller.abort();
    }
    const existing = pending.get(id);
    pending.delete(id);
    revokeUrlFor(id);
    orderById.delete(id);
    if (existing) {
      if (existing.status === "processing") {
        setWaiting(false);
      }
      emit();
      return { removed: true, wasProcessing: existing.status === "processing" };
    }
    return { removed: false, wasProcessing: false };
  };

  const revokeForId = (id: string) => {
    revokeUrlFor(id);
    orderById.delete(id);
  };

  const syncReadyIds = (readyIds: ReadonlySet<string>) => {
    for (const [id, url] of previewUrls.entries()) {
      if (!pending.has(id) && !readyIds.has(id)) {
        previewUrls.delete(id);
        freePreviewUrl(url);
      }
    }
    for (const id of orderById.keys()) {
      if (!pending.has(id) && !readyIds.has(id)) {
        orderById.delete(id);
      }
    }
  };

  const queueSend = (): "queued" | "ready" => {
    if (countProcessing() > 0) {
      setWaiting(true);
      return "queued";
    }
    if (!options.deferAutoSend) {
      options.onDeferredSend?.();
    }
    return "ready";
  };

  const cancelQueuedSend = () => {
    setWaiting(false);
  };

  const consumeQueuedSend = (): boolean => {
    if (!waitingToSend || countProcessing() > 0) return false;
    setWaiting(false);
    return true;
  };

  const reset = () => {
    epoch += 1;
    dragDepth = 0;
    setWaiting(false);
    for (const controller of controllers.values()) {
      controller.abort();
    }
    controllers.clear();
    for (const url of previewUrls.values()) {
      freePreviewUrl(url);
    }
    previewUrls.clear();
    orderById.clear();
    const hadPending = pending.size > 0;
    pending.clear();
    if (hadPending) emit();
  };

  return {
    addFiles,
    paste(event) {
      // Always inspect clipboard files first so OS-synthesized filename lists never turn into
      // bogus Clipboard chips even in composers that disable file attachments.
      const files = extractClipboardFiles(event.clipboardData);
      const plainText = event.clipboardData?.getData("text/plain") ?? "";
      const onlyFileNames = isOnlyPastedFileNames(plainText, files);
      const bypassText = options.onLargeTextPaste
        ? Boolean(options.shouldBypassLargeTextPaste?.())
        : false;
      const collapseText =
        Boolean(options.onLargeTextPaste) &&
        !bypassText &&
        !onlyFileNames &&
        shouldCollapsePastedText(plainText);
      if (collapseText) {
        event.preventDefault();
        options.onLargeTextPaste?.(createClipboardPaste(plainText));
      }
      if (!options.onAdd || files.length === 0) return null;
      // Keep the text when the clipboard carries both (e.g. copied from a web page),
      // unless it was only OS-generated filenames or already collapsed above.
      if (!plainText || onlyFileNames) event.preventDefault();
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
    getPending: () => Array.from(pending.values()),
    getPreviewUrl: (id) => previewUrls.get(id),
    getOrder: (id) => orderById.get(id),
    hasProcessing: () => countProcessing() > 0,
    isWaitingToSend: () => waitingToSend,
    queueSend,
    cancelQueuedSend,
    consumeQueuedSend,
    removePending,
    revokeForId,
    syncReadyIds,
    retry,
    reset,
  };
}

export interface UseAttachmentIntakeOptions {
  attachments: readonly TurnAttachment[];
  onAdd?: (attachment: TurnAttachment) => void;
  onRemove?: (id: string) => void;
  /** Receives collapsed large plain-text pastes (`>= 5` lines or `>= 500` chars). */
  onLargeTextPaste?: (paste: ClipboardPaste) => void;
  /** Return true to keep the next large text paste inline (e.g. `Cmd/Ctrl+Shift+V`). */
  shouldBypassLargeTextPaste?: () => boolean;
  /** Invoked automatically once all processing attachments finish after `queueSend()`. */
  onDeferredSend?: () => void;
  /** Return focus to the text box after a drop or a pick. */
  focusInput?: () => void;
  /**
   * Scope identity (e.g. `threadId` or `${threadId}:${sideId}`). When it changes,
   * in-flight tasks are aborted, preview object URLs are revoked, and any queued send cancels.
   */
  scopeKey?: string | null;
  /** Injectable overrides for unit tests. */
  processFile?: AttachmentIntakeOptions["processFile"];
  uploadBlob?: AttachmentBlobUploader;
  deleteUploadedBlob?: (blobId: string) => void | Promise<void>;
  createPreviewUrl?: AttachmentIntakeOptions["createPreviewUrl"];
  revokePreviewUrl?: AttachmentIntakeOptions["revokePreviewUrl"];
}

/**
 * React wiring for `createAttachmentIntake`: optimistic attachment items, real background
 * blob upload with XHR progress, error/retry, object URL lifecycle cleanup, and send-safety deferral.
 */
export function useAttachmentIntake({
  attachments,
  onAdd,
  onRemove,
  onLargeTextPaste,
  shouldBypassLargeTextPaste,
  onDeferredSend,
  focusInput,
  scopeKey,
  processFile,
  uploadBlob: uploadBlobProp,
  deleteUploadedBlob: deleteUploadedBlobProp,
  createPreviewUrl,
  revokePreviewUrl,
}: UseAttachmentIntakeOptions) {
  const api = useApi();
  const defaultUploadBlob = React.useCallback<AttachmentBlobUploader>(
    (blob, meta) => api.uploadAttachment(blob, meta),
    [api],
  );
  const uploadBlob = uploadBlobProp ?? defaultUploadBlob;

  const [isDraggingFiles, setIsDraggingFiles] = React.useState(false);
  const [pendingRecords, setPendingRecords] = React.useState<readonly OptimisticAttachmentRecord[]>([]);
  const [isWaitingToSend, setIsWaitingToSend] = React.useState(false);
  const [handoffVersion, setHandoffVersion] = React.useState(0);
  const fileInputRef = React.useRef<HTMLInputElement>(null);
  const handoffRef = React.useRef<Map<string, TurnAttachment>>(new Map());

  const latest = React.useRef({
    count: attachments.length,
    attachments,
    hasProcessing: false,
    onAdd,
    onRemove,
    onLargeTextPaste,
    shouldBypassLargeTextPaste,
    onDeferredSend,
    focusInput,
    deleteUploadedBlob: deleteUploadedBlobProp,
    api,
  });
  latest.current = {
    count: attachments.length,
    attachments,
    hasProcessing: latest.current.hasProcessing,
    onAdd,
    onRemove,
    onLargeTextPaste,
    shouldBypassLargeTextPaste,
    onDeferredSend,
    focusInput,
    deleteUploadedBlob: deleteUploadedBlobProp,
    api,
  };

  const enabled = Boolean(onAdd);
  const hasLargeTextPaste = Boolean(onLargeTextPaste);

  const intake = React.useMemo(
    () =>
      createAttachmentIntake({
        getCount: () => latest.current.count,
        onAdd: enabled
          ? (att) => {
              handoffRef.current.set(att.id, att);
              setHandoffVersion((v) => v + 1);
              latest.current.onAdd?.(att);
            }
          : undefined,
        onLargeTextPaste: hasLargeTextPaste
          ? (paste) => latest.current.onLargeTextPaste?.(paste)
          : undefined,
        shouldBypassLargeTextPaste: hasLargeTextPaste
          ? () => Boolean(latest.current.shouldBypassLargeTextPaste?.())
          : undefined,
        onDraggingChange: setIsDraggingFiles,
        onStateChange: (next) => setPendingRecords(next),
        onWaitingToSendChange: setIsWaitingToSend,
        deferAutoSend: true,
        processFile,
        uploadBlob,
        createPreviewUrl,
        revokePreviewUrl,
      }),
    [enabled, hasLargeTextPaste, processFile, uploadBlob, createPreviewUrl, revokePreviewUrl],
  );

  // Reset in-flight jobs and revoke object URLs on unmount or thread/side-chat switch.
  // Safe under React StrictMode because `intake.reset()` leaves the instance reusable.
  React.useEffect(() => {
    return () => {
      handoffRef.current.clear();
      intake.reset();
      setPendingRecords([]);
      setIsWaitingToSend(false);
      setIsDraggingFiles(false);
    };
  }, [intake, scopeKey]);

  const readyIdSet = React.useMemo(
    () => new Set(attachments.map((att) => att.id)),
    [attachments],
  );

  // Reconcile handoff IDs and revoke preview object URLs once attachments are removed/sent/cleared.
  React.useEffect(() => {
    let handoffChanged = false;
    for (const id of Array.from(handoffRef.current.keys())) {
      if (readyIdSet.has(id)) {
        handoffRef.current.delete(id);
        handoffChanged = true;
      }
    }
    const activeIds = new Set(readyIdSet);
    for (const id of handoffRef.current.keys()) activeIds.add(id);
    intake.syncReadyIds(activeIds);
    if (handoffChanged) setHandoffVersion((v) => v + 1);
  }, [readyIdSet, pendingRecords, intake]);

  const activeHandoffCount = React.useMemo(() => {
    void handoffVersion;
    let count = 0;
    for (const id of handoffRef.current.keys()) {
      if (!readyIdSet.has(id)) count += 1;
    }
    return count;
  }, [readyIdSet, handoffVersion]);

  // Safety valve: if a parent `onAdd` ever ignores a completed attachment, don't hold handoff forever.
  React.useEffect(() => {
    if (activeHandoffCount === 0) return;
    const timer = window.setTimeout(() => {
      let cleared = false;
      for (const id of Array.from(handoffRef.current.keys())) {
        if (!readyIdSet.has(id)) {
          handoffRef.current.delete(id);
          cleared = true;
        }
      }
      if (cleared) setHandoffVersion((v) => v + 1);
    }, 60);
    return () => window.clearTimeout(timer);
  }, [activeHandoffCount, readyIdSet]);

  const hasProcessing = React.useMemo(
    () =>
      pendingRecords.some((rec) => rec.status === "processing") ||
      activeHandoffCount > 0,
    [pendingRecords, activeHandoffCount],
  );
  latest.current.hasProcessing = hasProcessing;

  // Auto-submit after React commits the render containing all completed `attachments`.
  React.useEffect(() => {
    if (!isWaitingToSend || hasProcessing) return;
    intake.consumeQueuedSend();
    setIsWaitingToSend(false);
    latest.current.onDeferredSend?.();
  }, [isWaitingToSend, hasProcessing, attachments, intake]);

  // Unified, insertion-order-stable item list for ComposerAttachmentStrip.
  const items = React.useMemo<readonly ComposerAttachmentItem[]>(() => {
    void handoffVersion;
    return mergeComposerAttachmentItems({
      attachments,
      pending: pendingRecords,
      handoff: handoffRef.current,
      getPreviewUrl: intake.getPreviewUrl,
      getOrder: intake.getOrder,
    });
  }, [attachments, pendingRecords, handoffVersion, intake]);

  const remove = React.useCallback(
    (id: string) => {
      const handoffAtt = handoffRef.current.get(id);
      const hadHandoff = handoffRef.current.delete(id);
      if (hadHandoff) {
        setHandoffVersion((v) => v + 1);
        intake.cancelQueuedSend();
      }
      const { removed } = intake.removePending(id);
      if (!removed) {
        const readyAtt =
          handoffAtt ?? latest.current.attachments.find((att) => att.id === id);
        if (readyAtt?.blobId) {
          const cleanup = latest.current.deleteUploadedBlob;
          if (cleanup) {
            void Promise.resolve(cleanup(readyAtt.blobId)).catch(() => undefined);
          } else {
            void latest.current.api
              .deleteUploadedAttachment(readyAtt.blobId)
              .catch(() => undefined);
          }
        }
        intake.revokeForId(id);
        latest.current.onRemove?.(id);
      }
    },
    [intake],
  );

  const retry = React.useCallback(
    (id: string) => {
      void intake.retry(id);
    },
    [intake],
  );

  const clear = React.useCallback(() => {
    handoffRef.current.clear();
    setHandoffVersion((v) => v + 1);
    intake.reset();
  }, [intake]);

  const queueSend = React.useCallback(() => {
    if (intake.hasProcessing() || latest.current.hasProcessing) {
      if (intake.queueSend() === "ready") {
        // Still waiting on parent prop handoff
        setIsWaitingToSend(true);
      }
      return;
    }
    latest.current.onDeferredSend?.();
  }, [intake]);

  const cancelQueuedSend = React.useCallback(() => {
    intake.cancelQueuedSend();
    setIsWaitingToSend(false);
  }, [intake]);

  return {
    enabled,
    isDraggingFiles,
    fileInputRef,
    items,
    hasProcessing,
    isWaitingToSend,
    openFilePicker: () => fileInputRef.current?.click(),
    addFiles: (files: readonly File[]) =>
      latest.current.onAdd ? intake.addFiles(files) : Promise.resolve(null),
    remove,
    retry,
    clear,
    queueSend,
    cancelQueuedSend,
    onPaste: (event: React.ClipboardEvent<HTMLElement>) => {
      if (enabled || hasLargeTextPaste) void intake.paste(event);
    },
    onFileInputChange: (event: React.ChangeEvent<HTMLInputElement>) => {
      const files = event.target.files ? Array.from(event.target.files) : [];
      event.target.value = "";
      if (enabled && files.length > 0) void intake.addFiles(files);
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
