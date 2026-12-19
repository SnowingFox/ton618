import { describe, expect, test } from "bun:test";
import { GalaxiaApiError } from "@galaxia/core";
import {
  MAX_ATTACHMENT_BYTES,
  MAX_ATTACHMENTS_PER_MESSAGE,
  MAX_FILE_ATTACHMENT_BYTES,
  computeDownscaledDimensions,
  estimateDataUrlByteSize,
  formatFileSize,
  formatMiddleEllipsisFilename,
  getFileTypeLabel,
  isAbortError,
  isRetryableAttachmentError,
  isRetryableErrorText,
  processAttachmentFiles,
  processSingleAttachmentFile,
  validateAttachmentBatch,
  validateAttachmentFile,
  type AttachmentProcessingStage,
} from "./attachments";

describe("validateAttachmentFile", () => {
  test("accepts png, jpeg, gif, webp up to 10MB", () => {
    for (const [name, type] of [
      ["a.png", "image/png"],
      ["b.jpg", "image/jpeg"],
      ["c.gif", "image/gif"],
      ["d.webp", "image/webp"],
    ] as const) {
      const res = validateAttachmentFile({ name, type, size: 1024 });
      expect(res).toEqual({ ok: true, kind: "image", mimeType: type });
    }
  });

  test("rejects unsupported image formats", () => {
    const svg = validateAttachmentFile({
      name: "icon.svg",
      type: "image/svg+xml",
      size: 512,
    });
    expect(svg.ok).toBe(false);

    const bmp = validateAttachmentFile({
      name: "photo.bmp",
      type: "image/bmp",
      size: 512,
    });
    expect(bmp.ok).toBe(false);
  });

  test("rejects images larger than 10MB", () => {
    const res = validateAttachmentFile({
      name: "huge.png",
      type: "image/png",
      size: MAX_ATTACHMENT_BYTES + 1,
    });
    expect(res.ok).toBe(false);
  });

  test("accepts regular non-image files up to 95MB (Cloudflare headroom) and rejects larger files", () => {
    expect(MAX_FILE_ATTACHMENT_BYTES).toBe(95 * 1024 * 1024);

    const okSmall = validateAttachmentFile({
      name: "notes.txt",
      type: "text/plain",
      size: 2048,
    });
    expect(okSmall).toEqual({ ok: true, kind: "file", mimeType: "text/plain" });

    const okLarge = validateAttachmentFile({
      name: "Aside-2.0.14-universal-arm64.dmg",
      type: "application/x-apple-diskimage",
      size: MAX_FILE_ATTACHMENT_BYTES,
    });
    expect(okLarge).toEqual({
      ok: true,
      kind: "file",
      mimeType: "application/x-apple-diskimage",
    });

    const tooLarge = validateAttachmentFile({
      name: "huge-installer.dmg",
      type: "application/x-apple-diskimage",
      size: MAX_FILE_ATTACHMENT_BYTES + 1,
    });
    expect(tooLarge.ok).toBe(false);
    if (!tooLarge.ok) {
      expect(tooLarge.reason).toContain("95 MB");
    }
  });

  test("classifies transient vs permanent validation errors for retryability", () => {
    // Transient errors -> retryable
    expect(isRetryableAttachmentError(new Error("Upload failed — check your connection."))).toBe(true);
    expect(isRetryableAttachmentError(new GalaxiaApiError("Bad Gateway", { status: 502 }))).toBe(true);
    expect(isRetryableAttachmentError(new GalaxiaApiError("Service Unavailable", { status: 503 }))).toBe(true);
    expect(isRetryableAttachmentError(new GalaxiaApiError("Timeout", { status: 408 }))).toBe(true);
    expect(isRetryableAttachmentError(new GalaxiaApiError("Rate limited", { status: 429 }))).toBe(true);

    // Permanent validation / client errors -> NOT retryable
    expect(
      isRetryableAttachmentError(
        new GalaxiaApiError("File exceeds the 95 MB upload limit.", {
          status: 413,
          code: "payload_too_large",
        }),
      ),
    ).toBe(false);
    expect(
      isRetryableAttachmentError(
        new GalaxiaApiError("unsupported image mimeType", {
          status: 400,
          code: "invalid_attachment",
        }),
      ),
    ).toBe(false);
    expect(isRetryableAttachmentError(new GalaxiaApiError("Unsupported Media Type", { status: 415 }))).toBe(false);
    expect(isRetryableErrorText("File exceeds the 95 MB upload limit.")).toBe(false);
    expect(isRetryableErrorText("icon.svg is not a supported format.")).toBe(false);
    expect(isRetryableErrorText("Up to 10 attachments per message.")).toBe(false);
    expect(isRetryableErrorText("Upload failed — check your connection.")).toBe(true);
  });
});

describe("computeDownscaledDimensions", () => {
  test("returns null when image fits within 2048px", () => {
    expect(computeDownscaledDimensions(1920, 1080)).toBeNull();
    expect(computeDownscaledDimensions(2048, 2048)).toBeNull();
  });

  test("scales landscape and portrait images proportionally to 2048px long edge", () => {
    expect(computeDownscaledDimensions(4096, 2048)).toEqual({
      width: 2048,
      height: 1024,
    });
    expect(computeDownscaledDimensions(1500, 3000)).toEqual({
      width: 1024,
      height: 2048,
    });
  });
});

describe("validateAttachmentBatch & processAttachmentFiles", () => {
  test("enforces max 10 attachments per message", async () => {
    const files = [
      new File([new Uint8Array([1, 2, 3])], "a.png", { type: "image/png" }),
      new File([new Uint8Array([1, 2, 3])], "b.png", { type: "image/png" }),
    ];
    const res = await processAttachmentFiles(files, MAX_ATTACHMENTS_PER_MESSAGE);
    expect(res.attachments).toHaveLength(0);
    expect(res.errors).toHaveLength(1);

    const partial = await processAttachmentFiles(
      files,
      MAX_ATTACHMENTS_PER_MESSAGE - 1,
    );
    expect(partial.attachments).toHaveLength(1);
    expect(partial.attachments[0]?.kind).toBe("image");
    expect(partial.errors).toHaveLength(1);
  });

  test("validates synchronously and preserves input order across multi-file parallel batch", async () => {
    const files = [
      new File(["first"], "first.txt", { type: "text/plain" }),
      new File(["second"], "second.txt", { type: "text/plain" }),
      new File(["third"], "third.txt", { type: "text/plain" }),
    ];
    const batch = validateAttachmentBatch(files, 0);
    expect(batch.accepted.map((a) => a.name)).toEqual(["first.txt", "second.txt", "third.txt"]);
    expect(batch.errors).toEqual([]);

    const res = await processAttachmentFiles(files, 0);
    expect(res.errors).toEqual([]);
    expect(res.attachments.map((a) => a.name)).toEqual(["first.txt", "second.txt", "third.txt"]);
    expect(res.attachments.every((a) => a.dataUrl?.startsWith("data:text/plain") && a.dataUrl.includes(";base64,"))).toBe(true);
  });
});

describe("processSingleAttachmentFile non-blocking downscale pipeline", () => {
  test("uses createImageBitmap + OffscreenCanvas.convertToBlob and reports progress stages", async () => {
    const origCreateImageBitmap = globalThis.createImageBitmap;
    const origOffscreenCanvas = globalThis.OffscreenCanvas;

    const recorded: {
      bitmapClosed: boolean;
      drawnDims: [number, number] | null;
      convertOpts: { type?: string; quality?: number } | null;
    } = {
      bitmapClosed: false,
      drawnDims: null,
      convertOpts: null,
    };

    globalThis.createImageBitmap = (async () => ({
      width: 4096,
      height: 2048,
      close() {
        recorded.bitmapClosed = true;
      },
    })) as unknown as typeof createImageBitmap;

    class MockOffscreenCanvas {
      width: number;
      height: number;
      constructor(width: number, height: number) {
        this.width = width;
        this.height = height;
      }
      getContext() {
        return {
          drawImage: (_src: unknown, _x: number, _y: number, w: number, h: number) => {
            recorded.drawnDims = [w, h];
          },
        };
      }
      async convertToBlob(opts?: { type?: string; quality?: number }) {
        recorded.convertOpts = opts ?? null;
        return new Blob([new Uint8Array([0xff, 0xd8, 0xff])], { type: "image/jpeg" });
      }
    }
    globalThis.OffscreenCanvas = MockOffscreenCanvas as unknown as typeof OffscreenCanvas;

    try {
      const file = new File([new Uint8Array([1, 2, 3, 4])], "", { type: "image/png" });
      const { accepted } = validateAttachmentBatch([file], 0);
      const stages: AttachmentProcessingStage[] = [];
      const progresses: number[] = [];

      const att = await processSingleAttachmentFile(accepted[0]!, {
        onProgress: (p, stage) => {
          progresses.push(p);
          if (stages.at(-1) !== stage) stages.push(stage);
        },
      });

      expect(recorded.bitmapClosed).toBe(true);
      expect(recorded.drawnDims).toEqual([2048, 1024]);
      expect(recorded.convertOpts).toEqual({ type: "image/jpeg", quality: 0.9 });
      expect(att.mimeType).toBe("image/jpeg");
      expect(att.size).toBe(3);
      expect(att.name).toMatch(/^image-\d{6}\.jpg$/);
      expect(att.dataUrl?.startsWith("data:image/jpeg;base64,")).toBe(true);
      expect(stages).toEqual(["reading", "resizing", "encoding", "ready"]);
      expect(progresses.at(-1)).toBe(1);
    } finally {
      globalThis.createImageBitmap = origCreateImageBitmap;
      globalThis.OffscreenCanvas = origOffscreenCanvas;
    }
  });

  test("falls back to async canvas.toBlob when OffscreenCanvas is absent and never calls toDataURL", async () => {
    const origCreateImageBitmap = globalThis.createImageBitmap;
    const origOffscreenCanvas = globalThis.OffscreenCanvas;
    const origDocument = globalThis.document;

    let toDataUrlCalled = false;
    let toBlobCalled = false;

    globalThis.createImageBitmap = (async () => ({
      width: 3000,
      height: 1500,
      close() {
        // closed
      },
    })) as unknown as typeof createImageBitmap;
    // @ts-expect-error testing fallback without OffscreenCanvas
    globalThis.OffscreenCanvas = undefined;
    globalThis.document = {
      createElement: () => ({
        width: 0,
        height: 0,
        getContext: () => ({
          drawImage: () => undefined,
        }),
        toDataURL: () => {
          toDataUrlCalled = true;
          throw new Error("synchronous canvas.toDataURL must never be called");
        },
        toBlob: (cb: (blob: Blob | null) => void, type?: string) => {
          toBlobCalled = true;
          queueMicrotask(() =>
            cb(new Blob([new Uint8Array([0xff, 0xd8])], { type: type ?? "image/jpeg" })),
          );
        },
      }),
    } as unknown as Document;

    try {
      const file = new File([new Uint8Array([9, 8, 7])], "retina.png", { type: "image/png" });
      const { accepted } = validateAttachmentBatch([file], 0);
      const att = await processSingleAttachmentFile(accepted[0]!);
      expect(toBlobCalled).toBe(true);
      expect(toDataUrlCalled).toBe(false);
      expect(att.mimeType).toBe("image/jpeg");
      expect(att.name).toBe("retina.png");
      expect(att.size).toBe(2);
    } finally {
      globalThis.createImageBitmap = origCreateImageBitmap;
      globalThis.OffscreenCanvas = origOffscreenCanvas;
      globalThis.document = origDocument;
    }
  });

  test("aborts cleanly via AbortSignal and closes bitmap", async () => {
    const origCreateImageBitmap = globalThis.createImageBitmap;
    let closed = false;
    let resolveBitmap!: (bm: { width: number; height: number; close: () => void }) => void;

    globalThis.createImageBitmap = (() =>
      new Promise((resolve) => {
        resolveBitmap = resolve;
      })) as unknown as typeof createImageBitmap;

    try {
      const file = new File([new Uint8Array([1, 2, 3])], "big.png", { type: "image/png" });
      const { accepted } = validateAttachmentBatch([file], 0);
      const controller = new AbortController();
      const promise = processSingleAttachmentFile(accepted[0]!, { signal: controller.signal });
      controller.abort();
      resolveBitmap({
        width: 4096,
        height: 4096,
        close() {
          closed = true;
        },
      });
      let caught: unknown;
      try {
        await promise;
      } catch (err) {
        caught = err;
      }
      expect(isAbortError(caught)).toBe(true);
      expect(closed).toBe(true);
    } finally {
      globalThis.createImageBitmap = origCreateImageBitmap;
    }
  });
});

describe("formatFileSize & estimateDataUrlByteSize", () => {
  test("formats human-readable byte sizes including large MB and GB", () => {
    expect(formatFileSize(512)).toBe("512 B");
    expect(formatFileSize(2048)).toBe("2.0 KB");
    expect(formatFileSize(2 * 1024 * 1024)).toBe("2.0 MB");
    expect(formatFileSize(153 * 1024 * 1024)).toBe("153 MB");
    expect(formatFileSize(1.5 * 1024 * 1024 * 1024)).toBe("1.5 GB");
  });

  test("estimates base64 dataUrl byte size", () => {
    // "hello" in base64 is "aGVsbG8=" (5 bytes)
    expect(estimateDataUrlByteSize("data:text/plain;base64,aGVsbG8=")).toBe(5);
  });
});

describe("formatMiddleEllipsisFilename & getFileTypeLabel", () => {
  test("keeps short filenames untouched", () => {
    expect(formatMiddleEllipsisFilename("report.pdf")).toBe("report.pdf");
    expect(formatMiddleEllipsisFilename("notes.txt", 21)).toBe("notes.txt");
  });

  test("truncates long filenames in the middle while preserving trailing stem and extension", () => {
    expect(formatMiddleEllipsisFilename("Aside-2.0.14-universal-arm64.dmg", 21)).toBe(
      "Aside-2.0.…-arm64.dmg",
    );
    const compound = formatMiddleEllipsisFilename(
      "production-database-snapshot-2026-12-14.tar.gz",
      24,
    );
    expect(compound.length).toBeLessThanOrEqual(24);
    expect(compound).toContain("…");
    expect(compound.endsWith(".tar.gz")).toBe(true);

    const noExt = formatMiddleEllipsisFilename("verylongfilenamewithoutanyextension123456", 18);
    expect(noExt.length).toBeLessThanOrEqual(18);
    expect(noExt).toContain("…");
    expect(noExt.startsWith("verylong")).toBe(true);
    expect(noExt.endsWith("123456")).toBe(true);
  });

  test("extracts clean uppercase file type labels", () => {
    expect(getFileTypeLabel("report.pdf")).toBe("PDF");
    expect(getFileTypeLabel("Aside-2.0.14-arm64.dmg")).toBe("DMG");
    expect(getFileTypeLabel("README")).toBeUndefined();
    expect(getFileTypeLabel("unnamed", "application/pdf")).toBe("PDF");
  });
});

describe("processSingleAttachmentFile with uploadBlob (zero Base64)", () => {
  test("streams generic files straight to uploadBlob with real progress and no Base64 dataUrl", async () => {
    const file = new File([new Uint8Array([1, 2, 3, 4, 5])], "Aside-2.0.14-universal-arm64.dmg", {
      type: "application/x-apple-diskimage",
    });
    const { accepted } = validateAttachmentBatch([file], 0);
    const events: Array<[number, AttachmentProcessingStage]> = [];
    const uploadedBlobs: Blob[] = [];

    const att = await processSingleAttachmentFile(accepted[0]!, {
      onProgress: (p, stage) => events.push([p, stage]),
      uploadBlob: async (blob, meta) => {
        uploadedBlobs.push(blob);
        meta.onProgress?.(0.25);
        meta.onProgress?.(0.64);
        meta.onProgress?.(1);
        return {
          id: "att-server-1",
          blobId: "att-server-1",
          kind: "file",
          name: meta.name,
          mimeType: meta.mimeType,
          size: blob.size,
          url: "/api/attachments/att-server-1",
        };
      },
    });

    expect(uploadedBlobs).toEqual([file]);
    expect(att.id).toBe(accepted[0]!.id);
    expect(att.blobId).toBe("att-server-1");
    expect(att.dataUrl).toBeUndefined();
    expect(att.kind).toBe("file");
    expect(att.size).toBe(5);
    expect(events[0]).toEqual([0, "uploading"]);
    expect(events).toContainEqual([0.64, "uploading"]);
    expect(events.at(-1)).toEqual([1, "ready"]);
  });
});
