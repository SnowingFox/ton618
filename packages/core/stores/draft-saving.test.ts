import assert from "node:assert/strict";
import { afterEach, beforeEach, describe, it } from "node:test";
import { closePersonStorage, openPersonStorage } from "../platform/person-storage";
import { createMemoryStorage, getCoreStorageAdapter, setCoreStorageAdapter } from "../platform/storage";
import { draftAt, lostOnReload, storedDrafts, useComposerStore } from "./composer-store";
import { useUnsavedDrafts } from "./draft-saving";
import { isIncomplete, pasteInDraft } from "./pasted-parts";

const original = getCoreStorageAdapter();
const store = () => useComposerStore.getState();
const paste = (id: string, text: string) => store().editDraft(id, (d) => pasteInDraft(d, d.text.length, text));
const unsaved = () => [...useUnsavedDrafts.getState().keys];
/** The longest value the browser takes. */
let room = Infinity;

/** What another tab, or this one after a reload, finds. */
function reload(): void {
  closePersonStorage();
  openPersonStorage("ana", "ana");
}

describe("drafts the browser refuses to save (TON-220)", () => {
  beforeEach(() => {
    room = Infinity;
    const memory = createMemoryStorage();
    setCoreStorageAdapter({ ...memory, setItem: (key, value) => value.length <= room && memory.setItem(key, value) });
    reload();
  });
  afterEach(() => {
    closePersonStorage();
    setCoreStorageAdapter(original);
  });

  it("the refused draft is known and nothing of it stays saved; the others do", () => {
    store().setDraft("t1", "another draft");
    store().setDraft("t2", "summarize this");
    room = 2_000;
    paste("t2", "x".repeat(5_000));
    assert.deepEqual(unsaved(), ["t2"]);
    assert.equal(draftAt(store(), "t2").text.length, 5_014);
    // Written again elsewhere, the refused one stays refused and the other one is still saved.
    store().setDraft("t1", "another draft, longer");
    assert.deepEqual(unsaved(), ["t2"]);
    reload();
    assert.deepEqual([store().draftsByThread, store().pastedByThread], [{ t1: "another draft, longer" }, {}]);
  });

  it("is saved again as soon as it fits", () => {
    room = 2_000;
    paste("t1", "x".repeat(5_000));
    assert.deepEqual(unsaved(), ["t1"]);
    store().setDraft("t1", "short");
    assert.deepEqual(unsaved(), []);
    reload();
    assert.equal(store().draftsByThread.t1, "short");
  });

  it("when nothing can be saved, no older copy is left", () => {
    store().setDraft("t1", "the question");
    room = 10;
    paste("t1", "x".repeat(5_000));
    assert.deepEqual(unsaved(), ["t1"]);
    reload();
    assert.deepEqual(store().draftsByThread, {});
  });

  it("a card is said to be lost exactly when what is stored leaves it out", () => {
    paste("t1", "a".repeat(600_000));
    paste("t2", "b".repeat(300_000));
    paste("t2", "c".repeat(300_000));
    for (const id of ["t1", "t2"]) {
      const said = lostOnReload(store(), id);
      const stored = draftAt(storedDrafts(store()), id).pasted;
      assert.deepEqual(stored.filter((part) => part.lost).map((part) => part.id), said);
      assert.equal(isIncomplete(stored), id === "t1");
    }
  });
});
