import assert from "node:assert/strict";
import { afterEach, beforeEach, describe, it } from "node:test";
import { QueryClient } from "@tanstack/react-query";
import type { AuthMe } from "../protocol/auth";
import { resetClientStateForAuthChange, syncAuthIdentityToClientState } from "../queries/session-isolation";
import { useComposerStore } from "../stores/composer-store";
import { useThreadInteractionStore } from "../stores/thread-interaction-store";
import { useWorkspaceStore } from "../stores/workspace-store";
import { closePersonStorage, personStorage } from "./person-storage";
import { createMemoryStorage, getCoreStorageAdapter, setCoreStorageAdapter } from "./storage";
import type { StorageAdapter } from "./types";

const original = getCoreStorageAdapter();
let disk: StorageAdapter;

/** A page that just loaded: nothing in memory, the workspace store as it was saved. */
async function freshPage(): Promise<void> {
  const saved = disk;
  setCoreStorageAdapter(createMemoryStorage());
  closePersonStorage(null);
  useWorkspaceStore.getState().clear();
  setCoreStorageAdapter(saved);
  await useWorkspaceStore.persist.rehydrate();
}
const serverSays = (userId: string) =>
  syncAuthIdentityToClientState({ kind: "user", userId, signedIn: true } as AuthMe, new QueryClient());
const write = (text: string) => useComposerStore.getState().setDraft("t1", text);
const draft = () => useComposerStore.getState().draftsByThread.t1;
const everything = () => disk.keys().map((key) => `${key}=${disk.getItem(key)}`).join("\n");
/** What a version before TON-394 left behind. */
const oldDraft = (text: string) =>
  disk.setItem("ton618.composer", JSON.stringify({ version: 4, state: { draftsByThread: { t1: text } } }));
const lastHere = (userId: string) =>
  disk.setItem("ton618.activeWorkspaceId", JSON.stringify({ version: 0, state: { activeWorkspaceId: null, lastUserId: userId } }));

describe("what a person wrote belongs to them (TON-394)", () => {
  beforeEach(async () => {
    disk = createMemoryStorage();
    await freshPage();
  });
  afterEach(() => {
    closePersonStorage(null);
    useWorkspaceStore.getState().clear();
    setCoreStorageAdapter(original);
  });

  it("is neither shown nor saved until the server says who this is, and then nothing typed is lost", async () => {
    serverSays("ana");
    write("saved before");
    await freshPage();
    assert.equal(draft(), undefined);
    write("typed while the server was away");
    useThreadInteractionStore.getState().enqueueSteer("t1", {
      id: "q1", text: "queued meanwhile", turnId: null, baseline: 0, status: "queued", localOnly: true, createdAt: Date.now(),
    });
    assert.ok(!everything().includes("server was away"));
    serverSays("ana");
    assert.equal(draft(), "saved before\n\ntyped while the server was away");
    assert.deepEqual(useThreadInteractionStore.getState().steerQueueByThread.t1?.map((q) => q.text), ["queued meanwhile"]);
    assert.ok(everything().includes("server was away") && everything().includes("queued meanwhile"));
  });

  it("stays when the same person signs in again, and goes when somebody else does", async () => {
    serverSays("ana");
    write("ana's words");
    await freshPage(); // the session ran out while the browser was closed
    const signIn = (userId: string) => resetClientStateForAuthChange({ queryClient: new QueryClient(), nextSession: { userId } });
    signIn("ana");
    signIn("ana"); // the desktop app clears twice: once for the answer, once for its new session
    assert.equal(draft(), "ana's words");
    signIn("ben");
    assert.equal(draft(), undefined);
    assert.ok(!everything().includes("ana's words"));
  });

  it("goes when the person signs out, but not what somebody else is writing in another tab", async () => {
    serverSays("ana");
    write("ana's words");
    personStorage.setItem("needs-you:a", "ana's answer");
    disk.setItem("ton618.person:ben:ton618.composer", "ben's words");
    resetClientStateForAuthChange({ queryClient: new QueryClient() });
    assert.deepEqual(everything().includes("ana's"), false);
    assert.equal(disk.getItem("ton618.person:ben:ton618.composer"), "ben's words");
  });

  it("does not mix up people whose ids start alike", () => {
    serverSays("ana:x");
    write("of ana:x");
    serverSays("ana");
    assert.equal(draft(), undefined);
    assert.ok(!everything().includes("of ana:x"));
  });

  it("takes over what the version before left, once, for the person who was here last", async () => {
    lastHere("ana");
    oldDraft("from before");
    disk.setItem("needs-you:a", "an answer from before");
    await freshPage();
    serverSays("ana");
    assert.equal(draft(), "from before");
    assert.equal(personStorage.getItem("needs-you:a"), "an answer from before");
    assert.deepEqual([disk.getItem("ton618.composer"), disk.getItem("needs-you:a")], [null, null]);
    // A tab that still runs the old version writes again. Whose text that is, nobody can say.
    oldDraft("from an old tab");
    await freshPage();
    serverSays("ana");
    assert.equal(draft(), "from before");
    assert.ok(!everything().includes("from an old tab"));
  });

  it("removes what the version before left when somebody else, or nobody known, was here last", async () => {
    for (const last of ["ana", null]) {
      disk = createMemoryStorage();
      if (last) lastHere(last);
      oldDraft("from before");
      await freshPage();
      serverSays("ben");
      assert.equal(draft(), undefined);
      assert.ok(!everything().includes("from before"));
    }
  });
});
