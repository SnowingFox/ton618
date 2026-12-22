import assert from "node:assert/strict";
import { afterEach, beforeEach, describe, it } from "node:test";
import { closePersonStorage, openPersonStorage, personStorage } from "../platform/person-storage";
import { createMemoryStorage, getCoreStorageAdapter, setCoreStorageAdapter } from "../platform/storage";
import { draftAt, useComposerStore } from "./composer-store";
import { useDraftSaving } from "./draft-saving";
import { isIncomplete, pasteInDraft } from "./pasted-parts";

const original = getCoreStorageAdapter();
const store = () => useComposerStore.getState();
const paste = (id: string, text: string) => store().editDraft(id, (d) => pasteInDraft(d, d.text.length, text));
const unsaved = () => [...useDraftSaving.getState().refused];
/** How much longer than what is saved now a value may be. */
let free = Infinity;
const savedText = (id: string): string | undefined =>
  JSON.parse(personStorage.getItem("ton618.composer") ?? "{}").state?.draftsByThread?.[id];

/** What another tab, or this one after a reload, finds. */
function reload(): void {
  closePersonStorage();
  openPersonStorage("ana", "ana");
}

describe("drafts the browser refuses to save (TON-220)", () => {
  beforeEach(() => {
    free = Infinity;
    const memory = createMemoryStorage();
    const fits = (key: string, value: string) => value.length <= (memory.getItem(key)?.length ?? 0) + free;
    setCoreStorageAdapter({ ...memory, setItem: (key, value) => fits(key, value) && memory.setItem(key, value) });
    reload();
  });
  afterEach(() => {
    closePersonStorage();
    setCoreStorageAdapter(original);
  });

  it("the refused draft is known and nothing of it stays saved; the others do", () => {
    store().setDraft("t1", "another draft");
    store().setDraft("t2", "summarize this");
    free = 1_000;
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
    free = 1_000;
    paste("t1", "x".repeat(5_000));
    assert.deepEqual(unsaved(), ["t1"]);
    store().setDraft("t1", "short");
    assert.deepEqual(unsaved(), []);
    reload();
    assert.equal(store().draftsByThread.t1, "short");
  });

  it("when nothing can be saved, no older copy is left", () => {
    store().setDraft("t1", "the question");
    free = -Infinity;
    paste("t1", "x".repeat(5_000));
    assert.deepEqual(unsaved(), ["t1"]);
    reload();
    assert.deepEqual(store().draftsByThread, {});
  });

  it("a refused draft takes nothing away from what was saved of the others", () => {
    paste("t1", "a".repeat(500_000));
    free = 50_000;
    paste("t2", "b".repeat(300_000));
    assert.deepEqual(unsaved(), ["t2"]);
    assert.deepEqual([savedText("t1")?.length, savedText("t2")], [500_000, undefined]);
    // Over the common limit it is not even tried, and the card says so.
    paste("t3", "c".repeat(800_000));
    assert.deepEqual([unsaved(), savedText("t1")?.length], [["t2"], 500_000]);
    assert.match(savedText("t3")!, /800,000 characters was not kept/);
  });

  it("choosing another model with a full storage leaves the saved drafts alone", () => {
    store().setDraft("t1", "the question");
    free = 0;
    store().setModelKey("a-much-longer-model-name");
    assert.deepEqual([unsaved(), savedText("t1")], [[], "the question"]);
    reload();
    store().setModelKey("another-longer-model-name");
    assert.deepEqual([unsaved(), savedText("t1")], [[], "the question"]);
  });

  it("a small draft stays saved when a large one could take the room of the refused one", () => {
    store().setDraft("small", "a short question");
    paste("large", "a".repeat(900_000));
    paste("t1", "b".repeat(150_000));
    free = 0;
    store().editDraft("t1", (d) => ({ ...d, text: `${d.text}!` }));
    assert.deepEqual(unsaved(), ["t1"]);
    assert.equal(savedText("small"), "a short question");
    // And it can still be written, as long as that needs no more room.
    store().setDraft("small", "a short answer");
    assert.equal(savedText("small"), "a short answer");
  });

  it("a refused draft that fits now is saved, also while another one still does not", () => {
    free = 1_000;
    for (const id of ["t1", "t2"]) paste(id, "x".repeat(5_000));
    assert.deepEqual(unsaved().sort(), ["t1", "t2"]);
    store().setDraft("t1", "short");
    assert.deepEqual([unsaved(), savedText("t1")], [["t2"], "short"]);
  });

  it("a card is said to be lost exactly when what is stored leaves it out", () => {
    paste("t1", "a".repeat(600_000));
    paste("t2", "b".repeat(300_000));
    paste("t2", "c".repeat(300_000));
    const ids = (id: string) => draftAt(store(), id).pasted.map((part) => part.id);
    assert.deepEqual([...useDraftSaving.getState().lost], [ids("t2")[1]]);
    const t2 = ids("t2");
    // The first draft goes out: now there is room.
    store().clearDraft("t1");
    assert.deepEqual([[...useDraftSaving.getState().lost], [...useDraftSaving.getState().stored]], [[], t2]);
    paste("t1", "a".repeat(600_000));
    reload();
    assert.deepEqual([isIncomplete(draftAt(store(), "t1").pasted), isIncomplete(draftAt(store(), "t2").pasted)], [true, false]);
  });
});
