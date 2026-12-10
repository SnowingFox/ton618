import assert from "node:assert/strict";
import { beforeEach, describe, it } from "node:test";
import type { TurnAttachment } from "../protocol/targets";
import { NEW_THREAD_DRAFT_KEY, useComposerStore } from "./composer-store";

function makeAttachment(id: string): TurnAttachment {
  return {
    id,
    kind: "image",
    name: `${id}.png`,
    mimeType: "image/png",
    size: 128,
    dataUrl: "data:image/png;base64,iVBORw0KGgo=",
  };
}

describe("useComposerStore attachments isolation", () => {
  beforeEach(() => {
    useComposerStore.getState().reset();
  });

  it("scopes attachments per thread so Thread A screenshots never leak to Thread B or /new", () => {
    const store = useComposerStore.getState();
    const imgA = makeAttachment("shot-a");
    const imgB = makeAttachment("shot-b");
    const imgNew = makeAttachment("shot-new");

    store.addAttachment(imgA, "thread-a");
    assert.deepEqual(useComposerStore.getState().attachmentsByThread["thread-a"], [imgA]);
    assert.equal(useComposerStore.getState().attachmentsByThread["thread-b"], undefined);
    assert.equal(useComposerStore.getState().attachmentsByThread[NEW_THREAD_DRAFT_KEY], undefined);

    store.addAttachment(imgB, "thread-b");
    store.addAttachment(imgNew, NEW_THREAD_DRAFT_KEY);

    assert.deepEqual(useComposerStore.getState().attachmentsByThread["thread-a"], [imgA]);
    assert.deepEqual(useComposerStore.getState().attachmentsByThread["thread-b"], [imgB]);
    assert.deepEqual(useComposerStore.getState().attachmentsByThread[NEW_THREAD_DRAFT_KEY], [imgNew]);

    // Clearing Thread A must leave Thread B and /new intact
    store.clearAttachments("thread-a");
    assert.equal(useComposerStore.getState().attachmentsByThread["thread-a"], undefined);
    assert.deepEqual(useComposerStore.getState().attachmentsByThread["thread-b"], [imgB]);
    assert.deepEqual(useComposerStore.getState().attachmentsByThread[NEW_THREAD_DRAFT_KEY], [imgNew]);

    // Removing from Thread B leaves /new intact
    store.removeAttachment("shot-b", "thread-b");
    assert.equal(useComposerStore.getState().attachmentsByThread["thread-b"], undefined);
    assert.deepEqual(useComposerStore.getState().attachmentsByThread[NEW_THREAD_DRAFT_KEY], [imgNew]);
  });

  it("defaults omitted threadId to NEW_THREAD_DRAFT_KEY", () => {
    const store = useComposerStore.getState();
    const img = makeAttachment("default-new");

    store.addAttachment(img);
    assert.deepEqual(useComposerStore.getState().attachmentsByThread[NEW_THREAD_DRAFT_KEY], [img]);
    assert.deepEqual(useComposerStore.getState().attachments, [img]);

    store.clearAttachments();
    assert.equal(useComposerStore.getState().attachmentsByThread[NEW_THREAD_DRAFT_KEY], undefined);
    assert.deepEqual(useComposerStore.getState().attachments, []);
  });
});
