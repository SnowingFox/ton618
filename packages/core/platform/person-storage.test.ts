import assert from "node:assert/strict";
import { afterEach, beforeEach, describe, it } from "node:test";
import { QueryClient } from "@tanstack/react-query";
import type { AuthMe } from "../protocol/auth";
import { resetClientStateForAuthChange, resetClientStateForSignOut, syncAuthIdentityToClientState } from "../queries/session-isolation";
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
  closePersonStorage();
  useWorkspaceStore.getState().clear();
  setCoreStorageAdapter(saved);
  await useWorkspaceStore.persist.rehydrate();
}
/** `undefined`: a caller that is no user. */
const serverSays = (userId: string | undefined) =>
  syncAuthIdentityToClientState({ kind: "user", userId, signedIn: true } as AuthMe, new QueryClient());
/** The answer to a sign-out that `userId` asked for. */
const signedOut = (userId: string) => resetClientStateForSignOut(userId, { queryClient: new QueryClient() });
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
    closePersonStorage();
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

  it("comes behind the saved draft exactly as it was typed", async () => {
    serverSays("ana");
    write("saved before");
    await freshPage();
    write("    return example  \n");
    serverSays("ana");
    assert.equal(draft(), "saved before\n\n    return example  \n");
    await freshPage();
    serverSays("ana");
    assert.equal(draft(), "saved before\n\n    return example  \n");
  });

  it("shows only to its person, however often the account changes", async () => {
    serverSays("ana");
    write("ana's words");
    serverSays("ben");
    assert.equal(draft(), undefined);
    write("ben's words");
    await freshPage(); // the session ran out while the browser was closed
    resetClientStateForAuthChange({ queryClient: new QueryClient(), nextSession: { userId: "ana" } });
    assert.equal(draft(), "ana's words");
    resetClientStateForAuthChange({ queryClient: new QueryClient() }); // it ended by itself
    assert.equal(draft(), undefined);
    serverSays("ben");
    assert.equal(draft(), "ben's words");
  });

  it("goes when its person asks to sign out, and nobody else's goes with it", () => {
    serverSays("ana:x");
    write("of ana:x");
    serverSays("ana");
    write("of ana");
    personStorage.setItem("needs-you:a", "an answer of ana");
    signedOut("ana");
    assert.ok(!everything().includes("of ana\"") && !everything().includes("an answer of ana"));
    assert.deepEqual(disk.keys().filter((key) => key.startsWith("ton618.person-used:")), ["ton618.person-used:ana%3Ax"]);
    serverSays("ana:x");
    assert.equal(draft(), "of ana:x");
  });

  it("a late answer to a sign-out removes only what that person wrote, whoever is here by then", () => {
    serverSays("ana");
    write("of ana");
    serverSays("ben");
    write("of ben");
    signedOut("ana");
    assert.equal(draft(), "of ben");
    assert.equal(useWorkspaceStore.getState().lastUserId, "ben");
    assert.ok(!everything().includes("of ana") && everything().includes("of ben"));
    // The session check was faster than the answer: nobody is here any more.
    resetClientStateForAuthChange({ queryClient: new QueryClient() });
    signedOut("ben");
    assert.ok(!everything().includes("of ben"));
  });

  it("a late answer for the last person removes nothing of the new one", async () => {
    serverSays("ana");
    await freshPage(); // it has asked who this is, and the answer says Ana
    disk.setItem("ton618.person:ben:ton618.composer", "ben's words");
    serverSays("ana");
    assert.equal(disk.getItem("ton618.person:ben:ton618.composer"), "ben's words");
  });

  it("a caller that is no user sees and saves nothing", () => {
    serverSays("ana");
    write("ana's words");
    serverSays(undefined);
    assert.equal(draft(), undefined);
    write("nobody's words");
    serverSays(undefined);
    assert.equal(draft(), "nobody's words");
    assert.ok(!everything().includes("nobody's words"));
    serverSays("ana");
    assert.equal(draft(), "ana's words\n\nnobody's words");
  });

  it("goes when nobody used it for 30 days", async () => {
    const day = 24 * 60 * 60 * 1000;
    serverSays("ana");
    write("ana's words");
    for (const [days, kept] of [[29, true], [31, false]] as const) {
      disk.setItem("ton618.person-used:ana", String(Date.now() - days * day));
      await freshPage();
      serverSays("ben");
      assert.equal(everything().includes("ana's words"), kept);
    }
    assert.equal(disk.getItem("ton618.person-used:ana"), null);
    // Also when they come back themselves.
    write("ben's words");
    disk.setItem("ton618.person-used:ben", String(Date.now() - 31 * day));
    await freshPage();
    serverSays("ben");
    assert.equal(draft(), undefined);
  });

  it("text saved by a tab that missed the sign-out in another tab is cleaned up later too", () => {
    serverSays("ana");
    for (const key of disk.keys().filter((k) => k.includes("ana"))) disk.removeItem(key); // the other tab
    write("ana's words");
    assert.ok(Number(disk.getItem("ton618.person-used:ana")) > 0);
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
