import type { TurnAttachment } from "@ton618/core";

export const ALLOWED_IMAGE_MIME_TYPES = new Set([
  "image/png",
  "image/jpeg",
  "image/gif",
  "image/webp",
]);

export const MAX_ATTACHMENT_BYTES = 10 * 1024 * 1024; // 10 MB
export const MAX_ATTACHMENTS_PER_MESSAGE = 10;
export const MAX_IMAGE_LONG_EDGE_PX = 2048;
export const DOWNSCALE_JPEG_QUALITY = 0.9;

export type AttachmentProcessingStage = "reading" | "resizing" | "encoding" | "ready";
export type AttachmentStatus = "processing" | "ready" | "error";

/** UI-facing composer attachment item (covers ready, optimistic processing, and error tiles). */
export interface ComposerAttachmentItem {
  id: string;
  kind: TurnAttachment["kind"];
  name: string;
  mimeType?: string;
  size?: number;
  /** Lightweight `blob:` URL for instant rendering without diffing multi-MB base64 strings. */
  previewUrl?: string;
  /** Final base64 data URL once processing finishes (or for pre-existing ready attachments). */
  dataUrl?: string;
  status: AttachmentStatus;
  /** Normalized progress in `[0, 1]` while `status === "processing"`. */
  progress: number;
  stage?: AttachmentProcessingStage;
  error?: string;
  /** Underlying wire-ready TurnAttachment when `status === "ready"`. */
  attachment?: TurnAttachment;
}

export interface AcceptedAttachmentFile {
  id: string;
  file: File;
  kind: "image" | "file";
  name: string;
  /** True when `file.name` had a non-empty user filename (false for unnamed clipboard pastes). */
  hasOriginalName: boolean;
  mimeType: string;
  size: number;
}

export interface ValidateBatchResult {
  accepted: AcceptedAttachmentFile[];
  errors: string[];
}

export interface ProcessSingleAttachmentOptions {
  onProgress?: (progress: number, stage: AttachmentProcessingStage) => void;
  signal?: AbortSignal;
  /** Reuse an already-created object URL if fallback `Image` decoding is needed. */
  previewUrl?: string;
}

const IMAGE_EXTENSIONS: Record<string, string> = {
  png: "image/png",
  jpg: "image/jpeg",
  jpeg: "image/jpeg",
  gif: "image/gif",
  webp: "image/webp",
};

const UNSUPPORTED_IMAGE_EXTENSIONS = new Set([
  "bmp",
  "svg",
  "tif",
  "tiff",
  "ico",
  "heic",
  "heif",
  "avif",
]);

export function formatFileSize(bytes?: number): string {
  if (bytes === undefined || bytes === null || Number.isNaN(bytes) || bytes < 0) {
    return "";
  }
  if (bytes < 1024) return `${bytes} B`;
  if (bytes < 1024 * 1024) return `${(bytes / 1024).toFixed(bytes < 10 * 1024 ? 1 : 0)} KB`;
  return `${(bytes / (1024 * 1024)).toFixed(1)} MB`;
}

export function inferMimeType(file: Pick<File, "name" | "type">): string {
  if (file.type) {
    return file.type === "image/jpg" ? "image/jpeg" : file.type.toLowerCase();
  }
  const ext = file.name.split(".").pop()?.toLowerCase() ?? "";
  return IMAGE_EXTENSIONS[ext] ?? "";
}

export function isImageCandidate(file: Pick<File, "name" | "type">): boolean {
  const mime = inferMimeType(file);
  if (mime.startsWith("image/")) return true;
  const ext = file.name.split(".").pop()?.toLowerCase() ?? "";
  return ext in IMAGE_EXTENSIONS || UNSUPPORTED_IMAGE_EXTENSIONS.has(ext);
}

export type FileValidationResult =
  | { ok: true; kind: "image" | "file"; mimeType: string }
  | { ok: false; reason: string };

export function validateAttachmentFile(
  file: Pick<File, "name" | "type" | "size">,
): FileValidationResult {
  const mime = inferMimeType(file);
  const imageLike = isImageCandidate(file);

  if (imageLike) {
    if (!ALLOWED_IMAGE_MIME_TYPES.has(mime)) {
      return {
        ok: false,
        reason: `"${file.name || "Image"}" is not a supported format. Use PNG, JPEG, GIF, or WebP.`,
      };
    }
    if (file.size > MAX_ATTACHMENT_BYTES) {
      return {
        ok: false,
        reason: `"${file.name || "Image"}" exceeds the 10 MB limit.`,
      };
    }
    return { ok: true, kind: "image", mimeType: mime };
  }

  if (file.size > MAX_ATTACHMENT_BYTES) {
    return {
      ok: false,
      reason: `"${file.name || "File"}" exceeds the 10 MB limit.`,
    };
  }
  return {
    ok: true,
    kind: "file",
    mimeType: mime || "application/octet-stream",
  };
}

/**
 * Compute target dimensions when downscaling an image whose long edge exceeds
 * `maxLongEdge`. Returns `null` when no downscaling is needed.
 */
export function computeDownscaledDimensions(
  width: number,
  height: number,
  maxLongEdge: number = MAX_IMAGE_LONG_EDGE_PX,
): { width: number; height: number } | null {
  if (width <= 0 || height <= 0) return null;
  const longEdge = Math.max(width, height);
  if (longEdge <= maxLongEdge) return null;
  const scale = maxLongEdge / longEdge;
  return {
    width: Math.max(1, Math.round(width * scale)),
    height: Math.max(1, Math.round(height * scale)),
  };
}

export function estimateDataUrlByteSize(dataUrl: string): number {
  const comma = dataUrl.indexOf(",");
  if (comma === -1) return dataUrl.length;
  const base64 = dataUrl.slice(comma + 1);
  const padding = base64.endsWith("==") ? 2 : base64.endsWith("=") ? 1 : 0;
  return Math.max(0, Math.floor((base64.length * 3) / 4) - padding);
}

export function toReadyAttachmentItem(
  att: TurnAttachment,
  previewUrl?: string,
): ComposerAttachmentItem {
  return {
    id: att.id,
    kind: att.kind,
    name: att.name,
    mimeType: att.mimeType,
    size: att.size,
    previewUrl: previewUrl ?? att.dataUrl,
    dataUrl: att.dataUrl,
    status: "ready",
    progress: 1,
    stage: "ready",
    attachment: att,
  };
}

export function createPreviewObjectUrl(blob: Blob): string | undefined {
  if (typeof URL === "undefined" || typeof URL.createObjectURL !== "function") {
    return undefined;
  }
  try {
    return URL.createObjectURL(blob);
  } catch {
    return undefined;
  }
}

export function revokePreviewObjectUrl(url: string | undefined): void {
  if (!url) return;
  if (typeof URL === "undefined" || typeof URL.revokeObjectURL !== "function") {
    return;
  }
  try {
    URL.revokeObjectURL(url);
  } catch {
    // Ignore revoke failures on already-released or stubbed URLs.
  }
}

function generateAttachmentId(): string {
  if (typeof crypto !== "undefined" && typeof crypto.randomUUID === "function") {
    return `att-${crypto.randomUUID()}`;
  }
  return `att-${Date.now()}-${Math.random().toString(36).slice(2, 9)}`;
}

function defaultImageName(mimeType: string): string {
  const ext = mimeType.split("/")[1]?.replace("jpeg", "jpg") || "png";
  return `image-${new Date().toISOString().slice(11, 19).replace(/:/g, "")}.${ext}`;
}

function createAbortError(): Error {
  const err = new Error("Attachment processing aborted");
  err.name = "AbortError";
  return err;
}

export function isAbortError(err: unknown): boolean {
  return err instanceof Error && err.name === "AbortError";
}

function checkAborted(signal?: AbortSignal): void {
  if (signal?.aborted) throw createAbortError();
}

/**
 * Synchronously validate a batch of files against count, size, and type limits
 * so accepted files can be inserted into the composer immediately (<16ms).
 */
export function validateAttachmentBatch(
  files: readonly File[],
  existingCount: number,
): ValidateBatchResult {
  const accepted: AcceptedAttachmentFile[] = [];
  const errors: string[] = [];
  let remaining = Math.max(0, MAX_ATTACHMENTS_PER_MESSAGE - existingCount);

  if (remaining === 0 && files.length > 0) {
    errors.push(`Up to ${MAX_ATTACHMENTS_PER_MESSAGE} attachments per message.`);
    return { accepted, errors };
  }

  let limitHit = false;
  for (const file of files) {
    if (remaining <= 0) {
      limitHit = true;
      break;
    }
    const validation = validateAttachmentFile(file);
    if (!validation.ok) {
      errors.push(validation.reason);
      continue;
    }
    const trimmedName = file.name?.trim() ?? "";
    const hasOriginalName = trimmedName.length > 0;
    const name = hasOriginalName
      ? file.name
      : validation.kind === "image"
        ? defaultImageName(validation.mimeType)
        : "attachment";

    accepted.push({
      id: generateAttachmentId(),
      file,
      kind: validation.kind,
      name,
      hasOriginalName,
      mimeType: validation.mimeType,
      size: file.size,
    });
    remaining -= 1;
  }

  if (limitHit) {
    errors.push(`Up to ${MAX_ATTACHMENTS_PER_MESSAGE} attachments per message.`);
  }

  return { accepted, errors };
}

function bytesToBase64(bytes: Uint8Array): string {
  if (typeof Buffer !== "undefined") {
    return Buffer.from(bytes.buffer, bytes.byteOffset, bytes.byteLength).toString("base64");
  }
  const chunkSize = 0x8000;
  const parts: string[] = [];
  for (let i = 0; i < bytes.length; i += chunkSize) {
    const slice = bytes.subarray(i, i + chunkSize);
    parts.push(String.fromCharCode(...slice));
  }
  return btoa(parts.join(""));
}

async function readBlobAsDataUrl(
  blob: Blob,
  options?: {
    expectedMime?: string;
    onProgress?: (fraction: number) => void;
    signal?: AbortSignal;
  },
): Promise<string> {
  const { expectedMime, onProgress, signal } = options ?? {};
  checkAborted(signal);

  if (typeof FileReader !== "undefined") {
    return new Promise((resolve, reject) => {
      const reader = new FileReader();
      const handleAbort = () => {
        try {
          reader.abort();
        } catch {
          // Ignore abort errors if already completed.
        }
        reject(createAbortError());
      };
      const cleanup = () => {
        signal?.removeEventListener("abort", handleAbort);
      };
      signal?.addEventListener("abort", handleAbort, { once: true });

      reader.onprogress = (ev) => {
        if (ev.lengthComputable && ev.total > 0) {
          onProgress?.(Math.min(1, Math.max(0, ev.loaded / ev.total)));
        }
      };
      reader.onload = () => {
        cleanup();
        if (typeof reader.result === "string") {
          let result = reader.result;
          if (
            expectedMime &&
            expectedMime !== "application/octet-stream" &&
            result.startsWith("data:application/octet-stream;base64,")
          ) {
            result = `data:${expectedMime};base64,${result.slice("data:application/octet-stream;base64,".length)}`;
          }
          onProgress?.(1);
          resolve(result);
        } else {
          reject(new Error("Could not read file"));
        }
      };
      reader.onerror = () => {
        cleanup();
        reject(reader.error ?? new Error("Could not read file"));
      };
      reader.onabort = () => {
        cleanup();
        reject(createAbortError());
      };
      reader.readAsDataURL(blob);
    });
  }

  const buffer = await blob.arrayBuffer();
  checkAborted(signal);
  const bytes = new Uint8Array(buffer);
  const base64 = bytesToBase64(bytes);
  onProgress?.(1);
  const mime = blob.type || expectedMime || "application/octet-stream";
  return `data:${mime};base64,${base64}`;
}

function canvasToBlobAsync(
  canvas: HTMLCanvasElement,
  mimeType: string,
  quality: number,
): Promise<Blob | null> {
  return new Promise((resolve) => {
    if (typeof canvas.toBlob !== "function") {
      resolve(null);
      return;
    }
    canvas.toBlob((blob) => resolve(blob), mimeType, quality);
  });
}

async function renderDownscaledBlob(
  source: CanvasImageSource,
  width: number,
  height: number,
  signal?: AbortSignal,
): Promise<Blob | null> {
  checkAborted(signal);

  if (typeof OffscreenCanvas !== "undefined") {
    const canvas = new OffscreenCanvas(width, height);
    const ctx = canvas.getContext("2d");
    if (ctx && typeof canvas.convertToBlob === "function") {
      ctx.drawImage(source, 0, 0, width, height);
      checkAborted(signal);
      return canvas.convertToBlob({
        type: "image/jpeg",
        quality: DOWNSCALE_JPEG_QUALITY,
      });
    }
  }

  if (typeof document !== "undefined") {
    const canvas = document.createElement("canvas");
    canvas.width = width;
    canvas.height = height;
    const ctx = canvas.getContext("2d");
    if (ctx) {
      ctx.drawImage(source, 0, 0, width, height);
      checkAborted(signal);
      return canvasToBlobAsync(canvas, "image/jpeg", DOWNSCALE_JPEG_QUALITY);
    }
  }

  return null;
}

function loadImageElement(src: string, signal?: AbortSignal): Promise<HTMLImageElement> {
  return new Promise((resolve, reject) => {
    if (signal?.aborted) {
      reject(createAbortError());
      return;
    }
    const img = new Image();
    const handleAbort = () => {
      img.onload = null;
      img.onerror = null;
      reject(createAbortError());
    };
    const cleanup = () => {
      signal?.removeEventListener("abort", handleAbort);
    };
    signal?.addEventListener("abort", handleAbort, { once: true });
    img.onload = () => {
      cleanup();
      resolve(img);
    };
    img.onerror = () => {
      cleanup();
      reject(new Error("Could not decode image"));
    };
    img.src = src;
  });
}

async function tryDownscaleImageBlob(
  file: File,
  options?: ProcessSingleAttachmentOptions,
): Promise<{ blob: Blob; mimeType: string } | null> {
  const { onProgress, signal, previewUrl } = options ?? {};
  checkAborted(signal);

  if (typeof createImageBitmap === "function") {
    let bitmap: ImageBitmap | null = null;
    try {
      bitmap = await createImageBitmap(file);
      checkAborted(signal);
      const resized = computeDownscaledDimensions(
        bitmap.width,
        bitmap.height,
        MAX_IMAGE_LONG_EDGE_PX,
      );
      if (!resized) return null;
      onProgress?.(0.45, "resizing");
      const blob = await renderDownscaledBlob(bitmap, resized.width, resized.height, signal);
      if (!blob) return null;
      return { blob, mimeType: "image/jpeg" };
    } catch (err) {
      if (isAbortError(err)) throw err;
      // Keep original file blob if bitmap decoding/canvas fails (e.g. headless stub).
      return null;
    } finally {
      try {
        bitmap?.close?.();
      } catch {
        // Ignore close errors.
      }
    }
  }

  if (typeof document !== "undefined" && typeof Image !== "undefined") {
    const tempUrl = previewUrl ? undefined : createPreviewObjectUrl(file);
    const src = previewUrl ?? tempUrl;
    if (!src) return null;
    try {
      const img = await loadImageElement(src, signal);
      checkAborted(signal);
      const resized = computeDownscaledDimensions(
        img.naturalWidth,
        img.naturalHeight,
        MAX_IMAGE_LONG_EDGE_PX,
      );
      if (!resized) return null;
      onProgress?.(0.45, "resizing");
      const blob = await renderDownscaledBlob(img, resized.width, resized.height, signal);
      if (!blob) return null;
      return { blob, mimeType: "image/jpeg" };
    } catch (err) {
      if (isAbortError(err)) throw err;
      return null;
    } finally {
      if (tempUrl) revokePreviewObjectUrl(tempUrl);
    }
  }

  return null;
}

/**
 * Non-blocking per-file processing pipeline:
 * - Images decode via `createImageBitmap(file)` and downscale via `OffscreenCanvas.convertToBlob`
 *   (falling back to async `canvas.toBlob`, never synchronous `canvas.toDataURL`).
 * - Generic files read asynchronously via `FileReader` with progress updates.
 */
export async function processSingleAttachmentFile(
  entry: AcceptedAttachmentFile,
  options?: ProcessSingleAttachmentOptions,
): Promise<TurnAttachment> {
  const { onProgress, signal } = options ?? {};
  checkAborted(signal);
  onProgress?.(0.15, "reading");

  if (entry.kind === "image") {
    let outputBlob: Blob = entry.file;
    let finalMime = entry.mimeType;
    let finalName = entry.name;

    const downscaled = await tryDownscaleImageBlob(entry.file, options);
    checkAborted(signal);

    if (downscaled) {
      outputBlob = downscaled.blob;
      finalMime = downscaled.mimeType;
      if (!entry.hasOriginalName) {
        finalName = entry.name.replace(/\.[^.]+$/, ".jpg");
      }
    }

    onProgress?.(0.75, "encoding");
    const dataUrl = await readBlobAsDataUrl(outputBlob, {
      expectedMime: finalMime,
      signal,
      onProgress: (frac) => onProgress?.(0.75 + frac * 0.22, "encoding"),
    });
    checkAborted(signal);

    const finalSize = outputBlob.size > 0 ? outputBlob.size : estimateDataUrlByteSize(dataUrl);
    onProgress?.(1, "ready");

    return {
      id: entry.id,
      kind: "image",
      name: finalName,
      mimeType: finalMime,
      dataUrl,
      size: finalSize,
    };
  }

  const dataUrl = await readBlobAsDataUrl(entry.file, {
    expectedMime: entry.mimeType,
    signal,
    onProgress: (frac) => onProgress?.(0.15 + frac * 0.82, "reading"),
  });
  checkAborted(signal);
  onProgress?.(1, "ready");

  return {
    id: entry.id,
    kind: "file",
    name: entry.name,
    mimeType: entry.mimeType,
    dataUrl,
    size: entry.file.size,
  };
}

export interface ProcessFilesResult {
  attachments: TurnAttachment[];
  errors: string[];
}

/**
 * Validate and prepare a batch of dropped, pasted, or picked files in parallel
 * against the current attachment count.
 */
export async function processAttachmentFiles(
  files: readonly File[],
  existingCount: number,
): Promise<ProcessFilesResult> {
  const { accepted, errors } = validateAttachmentBatch(files, existingCount);
  if (accepted.length === 0) {
    return { attachments: [], errors };
  }

  const settled = await Promise.allSettled(
    accepted.map((entry) => processSingleAttachmentFile(entry)),
  );

  const attachments: TurnAttachment[] = [];
  for (let i = 0; i < settled.length; i += 1) {
    const res = settled[i]!;
    if (res.status === "fulfilled") {
      attachments.push(res.value);
    } else {
      const file = accepted[i]!.file;
      errors.push(`Couldn't read "${file.name || "file"}".`);
    }
  }

  return { attachments, errors };
}

/** Extract files from a paste event's clipboard data. */
export function extractClipboardFiles(clipboard: DataTransfer | null): File[] {
  if (!clipboard) return [];
  const collected: File[] = [];
  if (clipboard.items && clipboard.items.length > 0) {
    for (let i = 0; i < clipboard.items.length; i += 1) {
      const item = clipboard.items[i];
      if (item && item.kind === "file") {
        const file = item.getAsFile();
        if (file) collected.push(file);
      }
    }
  }
  if (collected.length === 0 && clipboard.files && clipboard.files.length > 0) {
    for (let i = 0; i < clipboard.files.length; i += 1) {
      const file = clipboard.files[i];
      if (file) collected.push(file);
    }
  }
  return collected;
}
