import assert from "node:assert/strict";
import { beforeEach, describe, it } from "node:test";
import type { TurnAttachment } from "../protocol/targets";
import {
  EMPTY_CLIPBOARD_PASTES,
  NEW_THREAD_DRAFT_KEY,
  mergeRestoredDraft,
  newThreadDraftKey,
  useComposerStore,
  type ClipboardPaste,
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
    assert.equal(mergeRestoredDraft("hello", ""), "hello");
    assert.equal(mergeRestoredDraft("hello", "hello"), "hello");
    assert.equal(mergeRestoredDraft("hello", "hello\n\nmore"), "hello\n\nmore");
    assert.equal(mergeRestoredDraft("", "kept"), "kept");
  });
});

function makePaste(id: string, text = "a\nb\nc\nd\ne"): ClipboardPaste {
  return {
    id,
    text,
    lineCount: text.split("\n").length,
    charCount: text.length,
    byteSize: text.length,
  };
}

describe("useComposerStore clipboard pastes (TON-220)", () => {
  beforeEach(() => {
    useComposerStore.getState().reset();
  });

  it("scopes clipboard pastes per thread and clears them with clearDraft unless keepClipboardPastes is set", () => {
    const store = useComposerStore.getState();
    const pA = makePaste("clip-a", "1\n2\n3\n4\n5");
    const pB = makePaste("clip-b", "x".repeat(600));

    store.setDraft("thread-a", "/plan ");
    store.addClipboardPaste(pA, "thread-a");
    store.addClipboardPaste(pB, "thread-b");

    assert.deepEqual(useComposerStore.getState().clipboardPastesByThread["thread-a"], [pA]);
    assert.deepEqual(useComposerStore.getState().clipboardPastesByThread["thread-b"], [pB]);

    // Stripping a bare `/plan ` keeps clipboard pastes intact.
    store.clearDraft("thread-a", { keepClipboardPastes: true });
    assert.equal(useComposerStore.getState().draftsByThread["thread-a"], undefined);
    assert.deepEqual(useComposerStore.getState().clipboardPastesByThread["thread-a"], [pA]);

    // Full clearDraft clears both draft text and clipboard pastes for thread-a, leaving thread-b intact.
    store.clearDraft("thread-a");
    assert.equal(useComposerStore.getState().clipboardPastesByThread["thread-a"], undefined);
    assert.deepEqual(useComposerStore.getState().clipboardPastesByThread["thread-b"], [pB]);

    store.removeClipboardPaste("clip-b", "thread-b");
    assert.equal(useComposerStore.getState().clipboardPastesByThread["thread-b"], undefined);
    assert.deepEqual(EMPTY_CLIPBOARD_PASTES, []);
  });

  it("migrates legacy global clipboard pastes in claimLegacyNewThreadDraft", () => {
    const store = useComposerStore.getState();
    const legacyPaste = makePaste("clip-legacy");
    store.addClipboardPaste(legacyPaste, NEW_THREAD_DRAFT_KEY);
    store.claimLegacyNewThreadDraft(newThreadDraftKey("ws-1"));

    assert.equal(useComposerStore.getState().clipboardPastesByThread[NEW_THREAD_DRAFT_KEY], undefined);
    assert.deepEqual(
      useComposerStore.getState().clipboardPastesByThread[newThreadDraftKey("ws-1")],
      [legacyPaste],
    );
  });

  it("keeps the most recently updated thread keys last for bounded persistence priority", () => {
    const store = useComposerStore.getState();
    store.addClipboardPaste(makePaste("p1"), "thread-old");
    store.addClipboardPaste(makePaste("p2"), "thread-mid");
    store.addClipboardPaste(makePaste("p3"), "thread-old");
    assert.deepEqual(
      Object.keys(useComposerStore.getState().clipboardPastesByThread),
      ["thread-mid", "thread-old"],
    );
  });
});

