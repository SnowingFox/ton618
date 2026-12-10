import { describe, expect, test } from "bun:test";
import {
  MAX_ATTACHMENT_BYTES,
  MAX_ATTACHMENTS_PER_MESSAGE,
  computeDownscaledDimensions,
  estimateDataUrlByteSize,
  formatFileSize,
  processAttachmentFiles,
  validateAttachmentFile,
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

  test("accepts regular non-image files within size limit", () => {
    const res = validateAttachmentFile({
      name: "notes.txt",
      type: "text/plain",
      size: 2048,
    });
    expect(res).toEqual({ ok: true, kind: "file", mimeType: "text/plain" });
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

describe("processAttachmentFiles", () => {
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
});

describe("formatFileSize & estimateDataUrlByteSize", () => {
  test("formats human-readable byte sizes", () => {
    expect(formatFileSize(512)).toBe("512 B");
    expect(formatFileSize(2048)).toBe("2.0 KB");
    expect(formatFileSize(2 * 1024 * 1024)).toBe("2.0 MB");
  });

  test("estimates base64 dataUrl byte size", () => {
    // "hello" in base64 is "aGVsbG8=" (5 bytes)
    expect(estimateDataUrlByteSize("data:text/plain;base64,aGVsbG8=")).toBe(5);
  });
});
