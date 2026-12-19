import { describe, expect, test } from "bun:test";
import { Ton618ApiClient, type ClipboardPaste, type TurnAttachment } from "@ton618/core";
import {
  createAttachmentIntake,
  mergeComposerAttachmentItems,
  type DragEventLike,
  type OptimisticAttachmentRecord,
  type PasteEventLike,
} from "./attachment-intake";
import {
  MAX_ATTACHMENTS_PER_MESSAGE,
  type AcceptedAttachmentFile,
  type ProcessSingleAttachmentOptions,
} from "./attachments";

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

function textFile(name = "notes.txt", body = "hello"): File {
  return new File([body], name, { type: "text/plain" });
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

interface DeferredJob {
  entry: AcceptedAttachmentFile;
  options: ProcessSingleAttachmentOptions;
  resolve: (att?: TurnAttachment) => void;
  reject: (err: Error) => void;
}

function createControlledProcessor() {
  const jobs: DeferredJob[] = [];
  const processFile = (
    entry: AcceptedAttachmentFile,
    options: ProcessSingleAttachmentOptions = {},
  ): Promise<TurnAttachment> =>
    new Promise<TurnAttachment>((resolve, reject) => {
      jobs.push({
        entry,
        options,
        resolve: (att) =>
          resolve(
            att ?? {
              id: entry.id,
              kind: entry.kind,
              name: entry.name,
              mimeType: entry.mimeType,
              dataUrl: `data:${entry.mimeType};base64,QUFB`,
              size: entry.size,
            },
          ),
        reject,
      });
    });
  return { jobs, processFile };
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

  test("inserts optimistic image preview and file chip synchronously before async compression resolves", async () => {
    const { jobs, processFile } = createControlledProcessor();
    const snapshots: Array<readonly OptimisticAttachmentRecord[]> = [];
    const added: TurnAttachment[] = [];
    let urlSeq = 0;

    const intake = createAttachmentIntake({
      getCount: () => added.length,
      onAdd: (att) => added.push(att),
      onError: () => undefined,
      onStateChange: (pending) => snapshots.push(pending),
      processFile,
      createPreviewUrl: () => `blob:preview-${++urlSeq}`,
      revokePreviewUrl: () => undefined,
    });

    const promise = intake.paste(pasteEvent([png("retina.png"), textFile("spec.md")]));

    // Synchronously visible BEFORE any microtask or compression resolves!
    expect(added).toHaveLength(0);
    expect(intake.hasProcessing()).toBe(true);
    const pending = intake.getPending();
    expect(pending).toHaveLength(2);
    expect(pending[0]?.name).toBe("retina.png");
    expect(pending[0]?.status).toBe("processing");
    expect(pending[0]?.previewUrl).toBe("blob:preview-1");
    expect(pending[0]?.progress).toBeGreaterThan(0);
    expect(pending[1]?.name).toBe("spec.md");
    expect(pending[1]?.status).toBe("processing");
    expect(pending[1]?.previewUrl).toBeUndefined();

    // Progress updates flow smoothly to the pending item.
    jobs[0]!.options.onProgress?.(0.55, "resizing");
    expect(intake.getPending()[0]?.progress).toBe(0.55);
    expect(intake.getPending()[0]?.stage).toBe("resizing");

    // Resolve both jobs -> ready items added, pending cleared.
    jobs[0]!.resolve();
    jobs[1]!.resolve();
    await promise;

    expect(intake.hasProcessing()).toBe(false);
    expect(intake.getPending()).toHaveLength(0);
    expect(added.map((a) => a.name)).toEqual(["retina.png", "spec.md"]);
    // Ready image keeps its lightweight blob previewUrl while still attached in composer.
    expect(intake.getPreviewUrl(added[0]!.id)).toBe("blob:preview-1");
    expect(snapshots.length).toBeGreaterThanOrEqual(3);
  });

  test("processes multiple files in parallel and keeps insertion order stable on out-of-order completion", async () => {
    const { jobs, processFile } = createControlledProcessor();
    const added: TurnAttachment[] = [];
    let urlSeq = 0;

    const intake = createAttachmentIntake({
      getCount: () => added.length,
      onAdd: (att) => added.push(att),
      onError: () => undefined,
      processFile,
      createPreviewUrl: () => `blob:parallel-${++urlSeq}`,
      revokePreviewUrl: () => undefined,
    });

    const batchPromise = intake.drop(
      dragEvent([png("huge-1.png"), png("tiny-2.png"), png("mid-3.png")]),
    );

    // All 3 files started processing concurrently before any resolved!
    expect(jobs).toHaveLength(3);
    expect(jobs.map((j) => j.entry.name)).toEqual(["huge-1.png", "tiny-2.png", "mid-3.png"]);

    // Second file finishes FIRST.
    jobs[1]!.resolve();
    await Promise.resolve();
    await Promise.resolve();

    const mergedMidFlight = mergeComposerAttachmentItems({
      attachments: added,
      pending: intake.getPending(),
      getPreviewUrl: intake.getPreviewUrl,
      getOrder: intake.getOrder,
    });
    expect(mergedMidFlight.map((i) => [i.name, i.status])).toEqual([
      ["huge-1.png", "processing"],
      ["tiny-2.png", "ready"],
      ["mid-3.png", "processing"],
    ]);

    // Finish remaining files out of order (3rd, then 1st).
    jobs[2]!.resolve();
    jobs[0]!.resolve();
    await batchPromise;

    const mergedFinal = mergeComposerAttachmentItems({
      attachments: added,
      pending: intake.getPending(),
      getPreviewUrl: intake.getPreviewUrl,
      getOrder: intake.getOrder,
    });
    expect(mergedFinal.map((i) => [i.name, i.status])).toEqual([
      ["huge-1.png", "ready"],
      ["tiny-2.png", "ready"],
      ["mid-3.png", "ready"],
    ]);
  });

  test("send waits for all pending processing attachments and auto-submits once ready", async () => {
    const { jobs, processFile } = createControlledProcessor();
    const added: TurnAttachment[] = [];
    const waitingHistory: boolean[] = [];
    let deferredSendCount = 0;
    let attachmentsAtSend: string[] = [];

    const intake = createAttachmentIntake({
      getCount: () => added.length,
      onAdd: (att) => added.push(att),
      onError: () => undefined,
      onWaitingToSendChange: (w) => waitingHistory.push(w),
      onDeferredSend: () => {
        deferredSendCount += 1;
        attachmentsAtSend = added.map((a) => a.name);
      },
      processFile,
      createPreviewUrl: () => "blob:send-wait",
      revokePreviewUrl: () => undefined,
    });

    const batchPromise = intake.addFiles([png("one.png"), png("two.png")]);

    // User clicks Send while both files are still processing.
    expect(intake.queueSend()).toBe("queued");
    expect(intake.isWaitingToSend()).toBe(true);
    expect(deferredSendCount).toBe(0);

    // First file finishes — still waiting for second file.
    jobs[0]!.resolve();
    await Promise.resolve();
    await Promise.resolve();
    expect(intake.isWaitingToSend()).toBe(true);
    expect(deferredSendCount).toBe(0);

    // Second file finishes — automatically submits with BOTH attachments ready!
    jobs[1]!.resolve();
    await batchPromise;
    expect(intake.isWaitingToSend()).toBe(false);
    expect(deferredSendCount).toBe(1);
    expect(attachmentsAtSend).toEqual(["one.png", "two.png"]);
    expect(waitingHistory).toEqual([true, false]);
  });

  test("removing a processing attachment aborts it, revokes its object URL, and cancels queued send", async () => {
    const { jobs, processFile } = createControlledProcessor();
    const added: TurnAttachment[] = [];
    const revoked: string[] = [];
    let deferredSendCount = 0;

    const intake = createAttachmentIntake({
      getCount: () => added.length,
      onAdd: (att) => added.push(att),
      onError: () => undefined,
      onDeferredSend: () => {
        deferredSendCount += 1;
      },
      processFile,
      createPreviewUrl: () => "blob:to-abort",
      revokePreviewUrl: (url) => {
        if (url) revoked.push(url);
      },
    });

    const batchPromise = intake.addFiles([png("cancel-me.png")]);
    const pendingId = intake.getPending()[0]!.id;

    expect(intake.queueSend()).toBe("queued");
    expect(intake.isWaitingToSend()).toBe(true);

    // User removes the attachment while it is still processing.
    const removed = intake.removePending(pendingId);
    expect(removed).toEqual({ removed: true, wasProcessing: true });
    expect(jobs[0]!.options.signal?.aborted).toBe(true);
    expect(revoked).toEqual(["blob:to-abort"]);
    expect(intake.isWaitingToSend()).toBe(false);
    expect(intake.getPending()).toHaveLength(0);

    // Even if the underlying processor later resolves, it is ignored and never sent.
    jobs[0]!.resolve();
    await batchPromise;
    expect(added).toHaveLength(0);
    expect(deferredSendCount).toBe(0);
  });

  test("marks tile as error on failure, cancels queued send, and supports retry", async () => {
    const { jobs, processFile } = createControlledProcessor();
    const added: TurnAttachment[] = [];
    const errors: string[] = [];
    const revoked: string[] = [];
    let deferredSendCount = 0;

    const intake = createAttachmentIntake({
      getCount: () => added.length,
      onAdd: (att) => added.push(att),
      onError: (msg) => errors.push(msg),
      onDeferredSend: () => {
        deferredSendCount += 1;
      },
      processFile,
      createPreviewUrl: () => "blob:retryable",
      revokePreviewUrl: (url) => {
        if (url) revoked.push(url);
      },
    });

    const firstAttempt = intake.addFiles([png("flaky.png")]);
    const id = intake.getPending()[0]!.id;
    intake.queueSend();
    expect(intake.isWaitingToSend()).toBe(true);

    // First attempt fails.
    jobs[0]!.reject(new Error("disk read failed"));
    const firstResult = await firstAttempt;

    expect(firstResult?.attachments).toHaveLength(0);
    expect(errors).toEqual(['Couldn\'t read "flaky.png".']);
    expect(intake.isWaitingToSend()).toBe(false);
    expect(deferredSendCount).toBe(0);
    expect(intake.getPending()).toHaveLength(1);
    expect(intake.getPending()[0]?.status).toBe("error");
    expect(intake.getPending()[0]?.error).toBe('Couldn\'t read "flaky.png".');
    // Preview URL stays alive so the error tile can show it and retry cleanly.
    expect(revoked).toEqual([]);

    // Retry succeeds!
    const retryPromise = intake.retry(id);
    expect(intake.getPending()[0]?.status).toBe("processing");
    expect(jobs).toHaveLength(2);
    jobs[1]!.resolve();
    const retried = await retryPromise;

    expect(retried?.name).toBe("flaky.png");
    expect(added).toHaveLength(1);
    expect(intake.getPending()).toHaveLength(0);
  });

  test("revokes object URLs cleanly on remove, send/clear (syncReadyIds), and reset (unmount/switch)", async () => {
    const { jobs, processFile } = createControlledProcessor();
    const added: TurnAttachment[] = [];
    const revoked: string[] = [];
    let seq = 0;

    const intake = createAttachmentIntake({
      getCount: () => added.length,
      onAdd: (att) => added.push(att),
      onError: () => undefined,
      processFile,
      createPreviewUrl: () => `blob:life-${++seq}`,
      revokePreviewUrl: (url) => {
        if (url) revoked.push(url);
      },
    });

    // 1. Add two images, finish them, then remove one and "send" (clear) the other.
    const p1 = intake.addFiles([png("a.png"), png("b.png")]);
    jobs[0]!.resolve();
    jobs[1]!.resolve();
    await p1;

    expect(revoked).toEqual([]);
    const [attA, attB] = added;

    // Removing a ready item revokes its preview URL immediately.
    intake.revokeForId(attA!.id);
    expect(revoked).toEqual(["blob:life-1"]);

    // Sending clears ready attachments -> syncReadyIds(empty) revokes remaining preview URLs.
    intake.syncReadyIds(new Set());
    expect(revoked).toEqual(["blob:life-1", "blob:life-2"]);

    // 2. Unmount / thread switch calls reset(): aborts in-flight jobs & revokes URLs,
    // and keeps the intake reusable (React StrictMode safe).
    const p2 = intake.addFiles([png("in-flight.png")]);
    expect(intake.getPending()).toHaveLength(1);
    intake.reset();
    expect(jobs[2]!.options.signal?.aborted).toBe(true);
    expect(revoked).toEqual(["blob:life-1", "blob:life-2", "blob:life-3"]);
    expect(intake.getPending()).toHaveLength(0);
    jobs[2]!.resolve();
    await p2;

    // Still usable after reset()!
    const p3 = intake.addFiles([png("after-reset.png")]);
    jobs[3]!.resolve();
    await p3;
    expect(added.at(-1)?.name).toBe("after-reset.png");
    intake.reset();
    expect(revoked.at(-1)).toBe("blob:life-4");
  });

  test("streams large files via XHR uploadAttachment with real progress and aborts XHR immediately on remove", async () => {
    class MockXHR {
      method = "";
      url = "";
      withCredentials = false;
      headers: Record<string, string> = {};
      status = 0;
      responseText = "";
      aborted = false;
      sentBody: unknown = null;
      upload: { onprogress: ((ev: ProgressEvent) => void) | null } = { onprogress: null };
      onload: (() => void) | null = null;
      onerror: (() => void) | null = null;
      onabort: (() => void) | null = null;

      open(method: string, url: string) {
        this.method = method;
        this.url = url;
      }
      setRequestHeader(k: string, v: string) {
        this.headers[k] = v;
      }
      send(body: unknown) {
        this.sentBody = body;
      }
      abort() {
        this.aborted = true;
        this.onabort?.();
      }
      emitProgress(loaded: number, total: number) {
        this.upload.onprogress?.({
          lengthComputable: true,
          loaded,
          total,
        } as ProgressEvent);
      }
      emitSuccess(body: object, status = 201) {
        this.status = status;
        this.responseText = JSON.stringify(body);
        this.onload?.();
      }
    }

    const xhrs: MockXHR[] = [];
    const client = new Ton618ApiClient({
      baseUrl: "http://127.0.0.1:8618",
      getAuthToken: () => "tok-secret",
    });

    const added: TurnAttachment[] = [];
    const errors: string[] = [];
    const snapshots: Array<{ stage: string; progress: number }> = [];
    let deferredSends = 0;

    const intake = createAttachmentIntake({
      getCount: () => added.length,
      onAdd: (att) => added.push(att),
      onError: (msg) => errors.push(msg),
      onDeferredSend: () => {
        deferredSends += 1;
      },
      onStateChange: (pending) => {
        const first = pending[0];
        if (first) snapshots.push({ stage: first.stage, progress: first.progress });
      },
      uploadBlob: (blob, meta) =>
        client.uploadAttachment(blob, {
          ...meta,
          createXHR: () => {
            const x = new MockXHR();
            xhrs.push(x);
            return x as unknown as XMLHttpRequest;
          },
        }),
    });

    // 1. Add a large file — immediately starts uploading at 0% with XHR headers set.
    const dmg = new File([new Uint8Array(64)], "Aside-2.0.14-universal-arm64.dmg", {
      type: "application/x-apple-diskimage",
    });
    const p1 = intake.addFiles([dmg]);
    expect(intake.getPending()[0]?.stage).toBe("uploading");
    expect(intake.getPending()[0]?.progress).toBe(0);
    expect(xhrs).toHaveLength(1);
    expect(xhrs[0]!.method).toBe("POST");
    expect(xhrs[0]!.url).toBe("http://127.0.0.1:8618/api/attachments/upload");
    expect(xhrs[0]!.withCredentials).toBe(true);
    expect(xhrs[0]!.headers["X-Requested-With"]).toBe("XMLHttpRequest");
    expect(xhrs[0]!.headers.Authorization).toBe("Bearer tok-secret");

    // Emit real upload progress and queue send while uploading.
    xhrs[0]!.emitProgress(48, 100);
    expect(intake.getPending()[0]?.progress).toBeCloseTo(0.48, 2);
    expect(intake.queueSend()).toBe("queued");
    expect(deferredSends).toBe(0);

    // Complete upload — auto-sends with blobId reference and ZERO inline Base64.
    xhrs[0]!.emitSuccess({
      id: "att-srv-dmg",
      blobId: "att-srv-dmg",
      kind: "file",
      name: "Aside-2.0.14-universal-arm64.dmg",
      mimeType: "application/x-apple-diskimage",
      size: 64,
      url: "/api/attachments/att-srv-dmg",
    });
    await p1;
    expect(errors).toEqual([]);
    expect(deferredSends).toBe(1);
    expect(added).toHaveLength(1);
    expect(added[0]?.blobId).toBe("att-srv-dmg");
    expect(added[0]?.dataUrl).toBeUndefined();
    expect(snapshots[0]).toEqual({ stage: "uploading", progress: 0 });
    expect(snapshots.some((s) => s.stage === "uploading" && Math.round(s.progress * 100) === 48)).toBe(true);

    // 2. Clicking × during an in-flight upload immediately aborts the XHR with zero error toasts.
    const p2 = intake.addFiles([textFile("cancel-upload.bin", "payload")]);
    expect(xhrs).toHaveLength(2);
    const pendingId = intake.getPending()[0]!.id;
    intake.removePending(pendingId);
    expect(xhrs[1]!.aborted).toBe(true);
    await p2;
    expect(errors).toEqual([]);
    expect(added).toHaveLength(1);
    expect(intake.getPending()).toHaveLength(0);
  });

  test("maps raw Cloudflare edge 413 HTML page to clean non-retryable error state while keeping 5xx/network retryable", async () => {
    class MockErrorXHR {
      headers: Record<string, string> = {};
      status = 0;
      responseText = "";
      upload: { onprogress: ((ev: ProgressEvent) => void) | null } = { onprogress: null };
      onload: (() => void) | null = null;
      onerror: (() => void) | null = null;
      onabort: (() => void) | null = null;
      open() {}
      setRequestHeader(k: string, v: string) {
        this.headers[k] = v;
      }
      send() {}
      abort() {
        this.onabort?.();
      }
      emitRawStatus(status: number, rawBody: string) {
        this.status = status;
        this.responseText = rawBody;
        this.onload?.();
      }
      emitNetworkError() {
        this.onerror?.();
      }
    }

    const xhrs: MockErrorXHR[] = [];
    const client = new Ton618ApiClient({ baseUrl: "https://ton618.ai-skills.sh" });
    const added: TurnAttachment[] = [];
    const errors: string[] = [];

    const intake = createAttachmentIntake({
      getCount: () => added.length,
      onAdd: (att) => added.push(att),
      onError: (msg) => errors.push(msg),
      uploadBlob: (blob, meta) =>
        client.uploadAttachment(blob, {
          ...meta,
          createXHR: () => {
            const x = new MockErrorXHR();
            xhrs.push(x);
            return x as unknown as XMLHttpRequest;
          },
        }),
    });

    // 1. Cloudflare edge returns raw 413 HTML page -> clean error message, retryable === false!
    const p413 = intake.addFiles([textFile("edge-huge.dmg", "payload")]);
    expect(xhrs).toHaveLength(1);
    xhrs[0]!.emitRawStatus(
      413,
      "<html><head><title>413 Request Entity Too Large</title></head><body><center>cloudflare</center></body></html>",
    );
    await p413;

    const rec413 = intake.getPending()[0]!;
    expect(rec413.status).toBe("error");
    expect(rec413.retryable).toBe(false);
    expect(rec413.error).toContain("95 MB");
    expect(rec413.error).not.toContain("<html");
    // Programmatic retry on a non-retryable validation error is a safe no-op.
    expect(await intake.retry(rec413.id)).toBeNull();
    expect(xhrs).toHaveLength(1);
    intake.removePending(rec413.id);

    // 2. Transient 502 Bad Gateway from edge -> retryable === true and retry succeeds!
    const p502 = intake.addFiles([textFile("transient.bin", "payload")]);
    expect(xhrs).toHaveLength(2);
    xhrs[1]!.emitRawStatus(502, "<html><body>502 Bad Gateway</body></html>");
    await p502;

    const rec502 = intake.getPending()[0]!;
    expect(rec502.status).toBe("error");
    expect(rec502.retryable).toBe(true);

    const pRetry = intake.retry(rec502.id);
    expect(xhrs).toHaveLength(3);
    xhrs[2]!.emitRawStatus(
      201,
      JSON.stringify({
        id: "att-ok",
        blobId: "att-ok",
        kind: "file",
        name: "transient.bin",
        mimeType: "application/octet-stream",
        size: 7,
      }),
    );
    const recovered = await pRetry;
    expect(recovered?.blobId).toBe("att-ok");
    expect(added).toHaveLength(1);

    // 3. Network drop (xhr.onerror) -> retryable === true
    const pNet = intake.addFiles([textFile("offline.bin", "payload")]);
    expect(xhrs).toHaveLength(4);
    xhrs[3]!.emitNetworkError();
    await pNet;
    expect(intake.getPending()[0]?.status).toBe("error");
    expect(intake.getPending()[0]?.retryable).toBe(true);
  });
});

describe("createAttachmentIntake large-text paste collapse (TON-220)", () => {
  test("short plain-text paste stays inline; >= 5 lines and >= 500-char 1-line pastes collapse", () => {
    const added: TurnAttachment[] = [];
    const pastes: ClipboardPaste[] = [];
    const intake = createAttachmentIntake({
      getCount: () => added.length,
      onAdd: (att) => added.push(att),
      onLargeTextPaste: (paste) => pastes.push(paste),
    });

    const shortEv = pasteEvent([], "one\ntwo\nthree\nfour");
    expect(intake.paste(shortEv)).toBeNull();
    expect(shortEv.prevented).toBe(false);
    expect(pastes).toHaveLength(0);

    const fiveLineText = "line1\nline2\nline3\nline4\nline5";
    const multiEv = pasteEvent([], fiveLineText);
    expect(intake.paste(multiEv)).toBeNull();
    expect(multiEv.prevented).toBe(true);
    expect(pastes).toHaveLength(1);
    expect(pastes[0]?.lineCount).toBe(5);
    expect(pastes[0]?.text).toBe(fiveLineText);

    const oneBigLine = `{"json":"${"k".repeat(600)}"}`;
    const oneLineEv = pasteEvent([], oneBigLine);
    expect(intake.paste(oneLineEv)).toBeNull();
    expect(oneLineEv.prevented).toBe(true);
    expect(pastes).toHaveLength(2);
    expect(pastes[1]?.lineCount).toBe(1);
    expect(pastes[1]?.text).toBe(oneBigLine);
  });

  test("raw-paste bypass lets large text paste inline once and resets for the next paste", () => {
    const pastes: ClipboardPaste[] = [];
    let bypass = true;
    const intake = createAttachmentIntake({
      getCount: () => 0,
      onLargeTextPaste: (paste) => pastes.push(paste),
      shouldBypassLargeTextPaste: () => {
        const res = bypass;
        bypass = false;
        return res;
      },
    });

    const bigText = "1\n2\n3\n4\n5\n6";
    const bypassedEv = pasteEvent([], bigText);
    intake.paste(bypassedEv);
    expect(bypassedEv.prevented).toBe(false);
    expect(pastes).toHaveLength(0);

    const normalEv = pasteEvent([], bigText);
    intake.paste(normalEv);
    expect(normalEv.prevented).toBe(true);
    expect(pastes).toHaveLength(1);
  });

  test("image/file paste regression: files without large text attach normally, OS filename lists do not spawn chips", async () => {
    const added: TurnAttachment[] = [];
    const pastes: ClipboardPaste[] = [];
    const intake = createAttachmentIntake({
      getCount: () => added.length,
      onAdd: (att) => added.push(att),
      onLargeTextPaste: (paste) => pastes.push(paste),
    });

    // Image only -> attaches image, no clipboard chip.
    const imgEv = pasteEvent([png("screen.png")]);
    await intake.paste(imgEv);
    expect(imgEv.prevented).toBe(true);
    expect(added).toHaveLength(1);
    expect(pastes).toHaveLength(0);

    // 5 files copied from Finder whose text/plain is only their 5 filenames -> attaches files, no bogus chip.
    const finderFiles = [1, 2, 3, 4, 5].map((n) => textFile(`doc-${n}.txt`, `body-${n}`));
    const finderEv = pasteEvent(finderFiles, finderFiles.map((f) => f.name).join("\n"));
    await intake.paste(finderEv);
    expect(finderEv.prevented).toBe(true);
    expect(added).toHaveLength(6);
    expect(pastes).toHaveLength(0);

    // Rich paste carrying both an image and genuine multi-line text -> attaches image AND collapses text.
    const richText = "a\nb\nc\nd\ne\nf";
    const richEv = pasteEvent([png("rich.png")], richText);
    await intake.paste(richEv);
    expect(richEv.prevented).toBe(true);
    expect(added).toHaveLength(7);
    expect(pastes).toHaveLength(1);
    expect(pastes[0]?.text).toBe(richText);

    // Even when file uploads are disabled (no onAdd), pasting 5 files with OS filenames does not create a bogus chip.
    const textOnlyPastes: ClipboardPaste[] = [];
    const textOnlyIntake = createAttachmentIntake({
      getCount: () => 0,
      onLargeTextPaste: (paste) => textOnlyPastes.push(paste),
    });
    const textOnlyFinderEv = pasteEvent(finderFiles, finderFiles.map((f) => `/tmp/${f.name}`).join("\n"));
    expect(textOnlyIntake.paste(textOnlyFinderEv)).toBeNull();
    expect(textOnlyPastes).toHaveLength(0);
  });
});

