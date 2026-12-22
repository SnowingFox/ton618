import assert from "node:assert/strict";
import { beforeEach, describe, it } from "node:test";
import type { TurnAttachment } from "../protocol/targets";
import {
  NEW_THREAD_DRAFT_KEY,
  newThreadDraftKey,
  useComposerStore,
} from "./composer-store";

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

describe("new-thread draft per workspace (F8)", () => {
  beforeEach(() => {
    useComposerStore.getState().reset();
  });

  it("keys the home composer draft by workspace", () => {
    const a = newThreadDraftKey("ws-a");
    const b = newThreadDraftKey("ws-b");
    assert.notEqual(a, b);
    assert.equal(newThreadDraftKey(null), NEW_THREAD_DRAFT_KEY);
    const store = useComposerStore.getState();
    store.setDraft(a, "draft typed in Mock Team");
    store.addAttachment(makeAttachment("in-a"), a);
    assert.equal(useComposerStore.getState().draftsByThread[b], undefined);
    assert.equal(useComposerStore.getState().attachmentsByThread[b], undefined);
  });

  it("hands a legacy global draft to the first workspace that opens, once", () => {
    const store = useComposerStore.getState();
    store.setDraft(NEW_THREAD_DRAFT_KEY, "old draft");
    store.claimLegacyNewThreadDraft(newThreadDraftKey("ws-a"));
    store.claimLegacyNewThreadDraft(newThreadDraftKey("ws-b"));
    const drafts = useComposerStore.getState().draftsByThread;
    assert.equal(drafts[newThreadDraftKey("ws-a")], "old draft");
    assert.equal(drafts[newThreadDraftKey("ws-b")], undefined);
    assert.equal(drafts[NEW_THREAD_DRAFT_KEY], undefined);
  });
});

describe("restoreDraft", () => {
  beforeEach(() => {
    useComposerStore.getState().reset();
  });

  it("puts a message in front of the current draft and attachments", () => {
    const store = useComposerStore.getState();
    store.setDraft("t1", "typed meanwhile");
    store.addAttachment(makeAttachment("current"), "t1");
    store.restoreDraft("t1", "the rewound prompt", [makeAttachment("restored")]);
    const state = useComposerStore.getState();
    assert.equal(state.draftsByThread.t1, "the rewound prompt\n\ntyped meanwhile");
    assert.deepEqual(
      state.attachmentsByThread.t1?.map((a) => a.id),
      ["restored", "current"],
    );
  });

  it("never duplicates text already in the composer", () => {
    const restored = (text: string, current: string) => {
      useComposerStore.getState().setDraft("t1", current);
      useComposerStore.getState().restoreDraft("t1", text);
      return useComposerStore.getState().draftsByThread.t1;
    };
    assert.equal(restored("hello", ""), "hello");
    assert.equal(restored("hello", "hello"), "hello");
    assert.equal(restored("hello", "hello\n\nmore"), "hello\n\nmore");
    assert.equal(restored("", "kept"), "kept");
  });
});

describe("useComposerStore replyToByThread isolation (TON-316)", () => {
  beforeEach(() => {
    useComposerStore.getState().reset();
  });

  it("scopes replyTo per thread and cleans up on clearReplyTo, null, and reset", () => {
    const store = useComposerStore.getState();
    const refA = { turnId: "t-a", messageKey: "assistant", senderName: "aaa", preview: "smoke passed" };
    const refB = { turnId: "t-b", messageKey: "user", senderName: "Ben", preview: "ship it" };

    store.setReplyTo("thread-a", refA);
    store.setReplyTo("thread-b", refB);
    assert.deepEqual(useComposerStore.getState().replyToByThread["thread-a"], refA);
    assert.deepEqual(useComposerStore.getState().replyToByThread["thread-b"], refB);

    store.clearReplyTo("thread-a");
    assert.equal(useComposerStore.getState().replyToByThread["thread-a"], undefined);
    assert.deepEqual(useComposerStore.getState().replyToByThread["thread-b"], refB);

    store.setReplyTo("thread-b", null);
    assert.equal(useComposerStore.getState().replyToByThread["thread-b"], undefined);

    store.setReplyTo("thread-a", refA);
    store.reset();
    assert.deepEqual(useComposerStore.getState().replyToByThread, {});
  });
});
