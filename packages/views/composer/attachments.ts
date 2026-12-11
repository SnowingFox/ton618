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

function generateAttachmentId(): string {
  if (typeof crypto !== "undefined" && typeof crypto.randomUUID === "function") {
    return `att-${crypto.randomUUID()}`;
  }
  return `att-${Date.now()}-${Math.random().toString(36).slice(2, 9)}`;
}

async function readFileAsDataUrl(file: Blob): Promise<string> {
  if (typeof FileReader !== "undefined") {
    return new Promise((resolve, reject) => {
      const reader = new FileReader();
      reader.onload = () => {
        if (typeof reader.result === "string") resolve(reader.result);
        else reject(new Error("Could not read file"));
      };
      reader.onerror = () => reject(reader.error ?? new Error("Could not read file"));
      reader.readAsDataURL(file);
    });
  }
  const buffer = await file.arrayBuffer();
  const bytes = new Uint8Array(buffer);
  let binary = "";
  for (let i = 0; i < bytes.length; i += 1) {
    binary += String.fromCharCode(bytes[i]!);
  }
  const base64 = btoa(binary);
  const mime = file.type || "application/octet-stream";
  return `data:${mime};base64,${base64}`;
}

function loadImageDimensions(dataUrl: string): Promise<HTMLImageElement> {
  return new Promise((resolve, reject) => {
    const img = new Image();
    img.onload = () => resolve(img);
    img.onerror = () => reject(new Error("Could not decode image"));
    img.src = dataUrl;
  });
}

async function processImageFile(
  file: File,
  mimeType: string,
): Promise<TurnAttachment> {
  const rawDataUrl = await readFileAsDataUrl(file);
  let dataUrl = rawDataUrl;
  let finalMime = mimeType;
  let finalSize = file.size;

  if (typeof document !== "undefined" && typeof Image !== "undefined") {
    try {
      const img = await loadImageDimensions(rawDataUrl);
      const resized = computeDownscaledDimensions(
        img.naturalWidth,
        img.naturalHeight,
        MAX_IMAGE_LONG_EDGE_PX,
      );
      if (resized) {
        const canvas = document.createElement("canvas");
        canvas.width = resized.width;
        canvas.height = resized.height;
        const ctx = canvas.getContext("2d");
        if (ctx) {
          ctx.drawImage(img, 0, 0, resized.width, resized.height);
          dataUrl = canvas.toDataURL("image/jpeg", DOWNSCALE_JPEG_QUALITY);
          finalMime = "image/jpeg";
          finalSize = estimateDataUrlByteSize(dataUrl);
        }
      }
    } catch {
      // Keep original dataUrl if decoding/canvas fails (e.g. headless stub).
    }
  }

  const ext = finalMime.split("/")[1]?.replace("jpeg", "jpg") || "png";
  const name =
    file.name && file.name.trim().length > 0
      ? file.name
      : `image-${new Date().toISOString().slice(11, 19).replace(/:/g, "")}.${ext}`;

  return {
    id: generateAttachmentId(),
    kind: "image",
    name,
    mimeType: finalMime,
    dataUrl,
    size: finalSize,
  };
}

async function processGenericFile(
  file: File,
  mimeType: string,
): Promise<TurnAttachment> {
  const dataUrl = await readFileAsDataUrl(file);
  return {
    id: generateAttachmentId(),
    kind: "file",
    name: file.name || "attachment",
    mimeType,
    dataUrl,
    size: file.size,
  };
}

export interface ProcessFilesResult {
  attachments: TurnAttachment[];
  errors: string[];
}

/**
 * Validate and prepare a batch of dropped, pasted, or picked files against
 * the current attachment count.
 */
export async function processAttachmentFiles(
  files: readonly File[],
  existingCount: number,
): Promise<ProcessFilesResult> {
  const attachments: TurnAttachment[] = [];
  const errors: string[] = [];
  let remaining = Math.max(0, MAX_ATTACHMENTS_PER_MESSAGE - existingCount);

  if (remaining === 0 && files.length > 0) {
    errors.push(`Up to ${MAX_ATTACHMENTS_PER_MESSAGE} attachments per message.`);
    return { attachments, errors };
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
    try {
      const att =
        validation.kind === "image"
          ? await processImageFile(file, validation.mimeType)
          : await processGenericFile(file, validation.mimeType);
      attachments.push(att);
      remaining -= 1;
    } catch {
      errors.push(`Couldn't read "${file.name || "file"}".`);
    }
  }

  if (limitHit) {
    errors.push(`Up to ${MAX_ATTACHMENTS_PER_MESSAGE} attachments per message.`);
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
