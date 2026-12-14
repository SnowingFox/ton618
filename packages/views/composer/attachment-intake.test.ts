import { describe, expect, test } from "bun:test";
import type { TurnAttachment } from "@ton618/core";
import {
  createAttachmentIntake,
  type DragEventLike,
  type PasteEventLike,
} from "./attachment-intake";
import { MAX_ATTACHMENTS_PER_MESSAGE } from "./attachments";

// 1x1 PNG
const PNG_BYTES = Uint8Array.from(
  atob(
    "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNkYPhfDwAChwGA60e6kgAAAABJRU5ErkJggg==",
  ),
  (c) => c.charCodeAt(0),
);

function png(name = "shot.png"): File {
  return new File([PNG_BYTES], name, { type: "image/png" });
}

function clipboard(files: File[], text = ""): DataTransfer {
  return {
    items: files.map((f) => ({ kind: "file", getAsFile: () => f })),
    files,
    getData: (type: string) => (type === "text/plain" ? text : ""),
  } as unknown as DataTransfer;
}

function pasteEvent(files: File[], text = ""): PasteEventLike & { prevented: boolean } {
  const ev = {
    clipboardData: clipboard(files, text),
    prevented: false,
    preventDefault() {
      ev.prevented = true;
    },
  };
  return ev;
}

function dragEvent(files: File[], types = ["Files"]): DragEventLike & { prevented: boolean } {
  const ev = {
    dataTransfer: { types, files, dropEffect: "none" },
    prevented: false,
    preventDefault() {
      ev.prevented = true;
    },
  };
  return ev;
}

function setup(existing = 0) {
  const added: TurnAttachment[] = [];
  const errors: string[] = [];
  const dragging: boolean[] = [];
  const intake = createAttachmentIntake({
    getCount: () => existing + added.length,
    onAdd: (att) => added.push(att),
    onError: (msg) => errors.push(msg),
    onDraggingChange: (d) => dragging.push(d),
  });
  return { intake, added, errors, dragging };
}

describe("createAttachmentIntake", () => {
  test("paste of a clipboard image adds a data-URL image attachment and blocks the default paste", async () => {
    const { intake, added, errors } = setup();
    const ev = pasteEvent([png("")]);
    await intake.paste(ev);
    expect(ev.prevented).toBe(true);
    expect(errors).toEqual([]);
    expect(added).toHaveLength(1);
    expect(added[0]?.kind).toBe("image");
    expect(added[0]?.mimeType).toBe("image/png");
    expect(added[0]?.dataUrl?.startsWith("data:image/png;base64,")).toBe(true);
    // Unnamed clipboard images get a generated name.
    expect(added[0]?.name).toMatch(/^image-\d{6}\.png$/);
  });

  test("paste keeps the text when the clipboard also has plain text", async () => {
    const { intake, added } = setup();
    const ev = pasteEvent([png()], "caption");
    await intake.paste(ev);
    expect(ev.prevented).toBe(false);
    expect(added).toHaveLength(1);
  });

  test("plain-text paste is left alone", () => {
    const { intake, added } = setup();
    const ev = pasteEvent([], "hello");
    expect(intake.paste(ev)).toBeNull();
    expect(ev.prevented).toBe(false);
    expect(added).toHaveLength(0);
  });

  test("paste rejects unsupported and oversized images with the shared errors", async () => {
    const { intake, added, errors } = setup();
    const svg = new File(["<svg/>"], "icon.svg", { type: "image/svg+xml" });
    const huge = new File([new Uint8Array(10 * 1024 * 1024 + 1)], "huge.png", { type: "image/png" });
    await intake.paste(pasteEvent([svg, huge]));
    expect(added).toHaveLength(0);
    expect(errors).toEqual([
      '"icon.svg" is not a supported format. Use PNG, JPEG, GIF, or WebP.',
      '"huge.png" exceeds the 10 MB limit.',
    ]);
  });

  test("drag shows the overlay and drop adds the files", async () => {
    const { intake, added, dragging } = setup();
    const enter = dragEvent([]);
    intake.dragEnter(enter);
    intake.dragEnter(dragEvent([])); // nested element
    intake.dragLeave(dragEvent([]));
    expect(enter.prevented).toBe(true);
    expect(dragging).toEqual([true, true]);

    const over = dragEvent([]);
    intake.dragOver(over);
    expect(over.prevented).toBe(true);
    expect(over.dataTransfer.dropEffect).toBe("copy");

    const drop = dragEvent([png("a.png"), png("b.png")]);
    await intake.drop(drop);
    expect(drop.prevented).toBe(true);
    expect(dragging.at(-1)).toBe(false);
    expect(added.map((a) => a.name)).toEqual(["a.png", "b.png"]);
  });

  test("drags without files (text, links) are ignored", () => {
    const { intake, dragging } = setup();
    const ev = dragEvent([], ["text/plain"]);
    intake.dragEnter(ev);
    expect(intake.drop(ev)).toBeNull();
    expect(ev.prevented).toBe(false);
    expect(dragging).toEqual([]);
  });

  test("drop respects the per-message attachment cap", async () => {
    const { intake, added, errors } = setup(MAX_ATTACHMENTS_PER_MESSAGE - 1);
    await intake.drop(dragEvent([png("a.png"), png("b.png")]));
    expect(added).toHaveLength(1);
    expect(errors).toEqual([`Up to ${MAX_ATTACHMENTS_PER_MESSAGE} attachments per message.`]);
  });

  test("without onAdd the intake does nothing", () => {
    const intake = createAttachmentIntake({ getCount: () => 0 });
    const paste = pasteEvent([png()]);
    const drop = dragEvent([png()]);
    expect(intake.paste(paste)).toBeNull();
    expect(intake.drop(drop)).toBeNull();
    expect(paste.prevented).toBe(false);
    expect(drop.prevented).toBe(false);
  });
});
