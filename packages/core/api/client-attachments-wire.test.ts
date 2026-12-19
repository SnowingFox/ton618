import assert from "node:assert/strict";
import { describe, it } from "node:test";
import type { TurnAttachment } from "../protocol/targets";
import {
  GalaxiaApiClient,
  blobIdFromAttachmentUrl,
  isInlineAttachmentData,
  toWireAttachments,
} from "./client";

// TON-87: the server decoded a compact attachment URL as base64 ("illegal base64 data at input
// byte 21"). The client must never send a `blob:` or `/api/...` URL as image `dataUrl`; uploaded
// attachments travel as `blobId`, stored ones by `id`.

const THREAD = "187211d8-0368-4878-8c48-c4449ed9c2eb";
const uploaded: TurnAttachment = {
  id: "att-client-1",
  blobId: "att-blob-1",
  kind: "image",
  name: "image.png",
  mimeType: "image/png",
  dataUrl: "http://127.0.0.1:8618/api/attachments/att-blob-1",
  size: 348,
};
const stored: TurnAttachment = {
  id: "att-client-1",
  kind: "image",
  name: "image.png",
  mimeType: "image/png",
  dataUrl: `http://127.0.0.1:8618/api/threads/${THREAD}/attachments/att-client-1`,
};
const inline: TurnAttachment = {
  id: "att-inline",
  kind: "image",
  name: "inline.png",
  mimeType: "image/png",
  dataUrl: "data:image/png;base64,iVBORw0KGgo=",
};
const preview: TurnAttachment = {
  id: "att-preview",
  kind: "image",
  name: "image.png",
  mimeType: "image/png",
  dataUrl: "blob:http://127.0.0.1:5178/3f2a9c1b-1234",
};

const assertNoUrlData = (atts: TurnAttachment[] | undefined) => {
  for (const a of atts ?? []) {
    if (a.dataUrl !== undefined) {
      assert.ok(isInlineAttachmentData(a.dataUrl), `non-inline dataUrl sent: ${a.dataUrl}`);
    }
  }
};

describe("toWireAttachments", () => {
  it("sends uploads as blobId only and keeps inline data URLs", () => {
    const wire = toWireAttachments([uploaded, stored, inline, preview])!;
    assert.deepEqual(wire[0], {
      id: "att-client-1",
      blobId: "att-blob-1",
      kind: "image",
      name: "image.png",
      mimeType: "image/png",
      size: 348,
    });
    // A stored compact URL is dropped; the server resolves the attachment by its id.
    assert.equal(wire[1]!.dataUrl, undefined);
    assert.equal(wire[1]!.id, "att-client-1");
    assert.equal(wire[2]!.dataUrl, inline.dataUrl);
    assert.equal(wire[3]!.dataUrl, undefined, "a browser blob: URL is never sent");
    assertNoUrlData(wire);
  });

  it("recovers a lost blobId from an /api/attachments/{id} URL", () => {
    const { blobId: _b, ...noBlob } = uploaded;
    const wire = toWireAttachments([noBlob])!;
    assert.equal(wire[0]!.blobId, "att-blob-1");
    assert.equal(wire[0]!.dataUrl, undefined);
    assert.equal(blobIdFromAttachmentUrl("/api/attachments/upload"), undefined);
    assert.equal(blobIdFromAttachmentUrl(stored.dataUrl), undefined);
  });
});

describe("api client sends attachment references, never URLs as data", () => {
  const recording = () => {
    const bodies: Record<string, unknown> = {};
    const client = new GalaxiaApiClient({
      baseUrl: "http://ton.test",
      fetch: (async (input: string | URL | Request, init?: RequestInit) => {
        const url = new URL(typeof input === "string" ? input : input.toString());
        bodies[url.pathname] = init?.body ? JSON.parse(String(init.body)) : undefined;
        const res = url.pathname.endsWith("/btw")
          ? { id: "b", threadId: THREAD, question: "q", answer: "a", createdAt: "t" }
          : url.pathname === "/api/threads"
            ? { id: THREAD }
            : { id: "turn-1", threadId: THREAD, attachments: [] };
        return new Response(JSON.stringify(res), { status: 200 });
      }) as typeof fetch,
    });
    return { client, bodies };
  };

  it("on send, steer, edit, side chat, thread messages and new threads", async () => {
    const { client, bodies } = recording();
    const atts = [uploaded, stored, preview, inline];
    await client.sendTurn(THREAD, { message: "m", attachments: atts });
    await client.steerTurn(THREAD, "s", atts);
    await client.editTurn(THREAD, "turn-1", { message: "e", attachments: atts });
    await client.askBtw(THREAD, { question: "q", attachments: atts });
    await client.tellThread(THREAD, { message: "t", attachments: atts });
    await client.createThread({ initialMessage: "n", attachments: atts });
    const paths = [
      `/api/threads/${THREAD}/turns`,
      `/api/threads/${THREAD}/steer`,
      `/api/threads/${THREAD}/turns/turn-1/edit`,
      `/api/threads/${THREAD}/btw`,
      `/api/threads/${THREAD}/messages`,
      "/api/threads",
    ];
    for (const p of paths) {
      const body = bodies[p] as { attachments?: TurnAttachment[] } | undefined;
      assert.ok(body?.attachments, `${p} sent attachments`);
      assert.equal(body.attachments.length, 4, `${p} kept every attachment`);
      assertNoUrlData(body.attachments);
      assert.equal(body.attachments[0]!.blobId, "att-blob-1", `${p} sends blobId`);
    }
  });
});
