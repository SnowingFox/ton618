import assert from "node:assert/strict";
import { afterEach, beforeEach, describe, it } from "node:test";
import { QueryClient } from "@tanstack/react-query";
import { closePersonStorage, openPersonStorage, personStorage } from "../platform/person-storage";
import { createMemoryStorage, setCoreStorageAdapter } from "../platform/storage";
import { COMPOSER_STORAGE_KEY, draftAt, useComposerStore } from "../stores/composer-store";
import { isIncomplete, messageOf, pasteInDraft } from "../stores/pasted-parts";
import { useThreadInteractionStore } from "../stores/thread-interaction-store";
import { useWorkspaceStore } from "../stores/workspace-store";
import { onAnswer, returnMessage } from "./message-return";
import { resetClientStateForAuthChange } from "./session-isolation";

const P = "    a\n    b\n    c\n    d\n    e";
const QUEUE_KEY = "ton618.thread-interactions";
const draft = (id: string) => draftAt(useComposerStore.getState(), id);
/** What a reload does: nothing is left in memory. */
const reload = () => {
  closePersonStorage();
  openPersonStorage("u-1", "u-1");
};
const write = (id: string, typed: string, pasted: string) => {
  useComposerStore.getState().setDraft(id, typed);
  useComposerStore.getState().editDraft(id, (d) => pasteInDraft(d, typed.length, pasted));
};

describe("drafts and messages with pasted text (TON-220)", () => {
  beforeEach(() => {
    setCoreStorageAdapter(createMemoryStorage());
    closePersonStorage();
    useWorkspaceStore.getState().clear();
    openPersonStorage("u-1", null);
  });
  afterEach(() => closePersonStorage());

  it("a draft is stored whole and comes back with its card; too much text is marked as missing", () => {
    write("t1", "Why?", P);
    write("t2", "Big", "x".repeat(1_100_000));
    const stored = personStorage.getItem(COMPOSER_STORAGE_KEY)!;
    assert.ok(stored.length < 10_000);
    assert.equal(draft("t2").text.length, 1_100_003);
    reload();
    assert.equal(messageOf(draft("t1")).text, `Why?\n\n${P}`);
    assert.equal(draft("t1").pasted.length, 1);
    assert.equal(isIncomplete(draft("t2").pasted), true);
    assert.match(draft("t2").text, /^Big\[A pasted text of 1,100,000 characters was not kept\]$/);
  });

  it("when room runs out, what is stored stays, and only the new pasted text is missing", () => {
    write("home", "", "o".repeat(10));
    write("t1", "old", "x".repeat(600_000));
    useComposerStore.getState().setDraft("home", "");
    write("home", "new", "y".repeat(600_000));
    reload();
    assert.deepEqual([isIncomplete(draft("home").pasted), isIncomplete(draft("t1").pasted)], [true, false]);
  });

  it("a cleared or replaced draft leaves no marks behind", () => {
    write("t1", "Why?", P);
    useComposerStore.getState().clearDraft("t1");
    assert.deepEqual(useComposerStore.getState().pastedByThread, {});
    write("t1", "Why?", P);
    useComposerStore.getState().setDraft("t1", "new");
    assert.deepEqual(useComposerStore.getState().pastedByThread, {});
  });

  it("queued messages stay under the limit however often the page is loaded again", async () => {
    for (const n of [1, 2, 3]) {
      const text = `label ${n}\n\n${"x".repeat(180_000)}`;
      useThreadInteractionStore.getState().enqueueSteer("t1", {
        id: `q${n}`, text, pasted: [{ id: `p${n}`, start: 9, length: 180_000 }],
        turnId: "turn-1", baseline: 0, steerId: `st-${n}`, status: "queued", createdAt: Date.now(),
      });
      await useThreadInteractionStore.persist.rehydrate();
      assert.ok(personStorage.getItem(QUEUE_KEY)!.length < 502_000);
    }
    const queue = useThreadInteractionStore.getState().steerQueueByThread.t1!;
    assert.deepEqual(queue.map((q) => isIncomplete(q.pasted)), [true, false, false]);
    assert.match(queue[0]!.text, /^label 1\n\n\[A pasted text of 180,000 characters/);
  });

  it("an answer is handled without its view, and not at all once somebody else signed in", async () => {
    const seen: string[] = [];
    const on = { onSuccess: () => seen.push("ok"), onError: (e: Error) => seen.push(e.message) };
    useWorkspaceStore.getState().setLastUserId("u-1");
    onAnswer(Promise.resolve(1), on);
    onAnswer(Promise.reject(new Error("down")), on);
    await new Promise((r) => setTimeout(r));
    let fail: (e: Error) => void = () => undefined;
    onAnswer(new Promise<void>((_, reject) => (fail = reject)), on);
    resetClientStateForAuthChange({ queryClient: new QueryClient() });
    fail(new Error("late"));
    await new Promise((r) => setTimeout(r));
    assert.deepEqual(seen, ["ok", "down"]);
  });

  it("a message comes back with its uploads and quote, but never over a newer quote", () => {
    const quote = (turnId: string) => ({ turnId, messageKey: "assistant", senderName: "Ada", preview: "hi" });
    const image = { id: "i", kind: "image", name: "a.png" } as const;
    const skill = { id: "s", kind: "skill", name: "tdd" } as const;
    returnMessage("t1", { text: "Why?" }, [image, skill], quote("x"));
    returnMessage("t1", { text: "And?" }, undefined, quote("y"));
    const state = useComposerStore.getState();
    assert.equal(state.draftsByThread.t1, "And?\n\nWhy?");
    assert.deepEqual(state.attachmentsByThread.t1?.map((a) => a.id), ["i"]);
    assert.equal(state.replyToByThread.t1?.turnId, "x");
  });

  it("a card pasted before the server said who this is comes behind the saved draft", () => {
    write("t1", "saved", P);
    closePersonStorage();
    write("t1", "meanwhile", P); // the server is away
    openPersonStorage("u-1", "u-1");
    assert.equal(messageOf(draft("t1")).text, `saved\n\n${P}\n\nmeanwhile\n\n${P}`);
    assert.equal(draft("t1").pasted.length, 2);
  });
});
