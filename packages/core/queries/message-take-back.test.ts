import assert from "node:assert/strict";
import { afterEach, beforeEach, describe, it } from "node:test";
import { createMemoryStorage, setCoreStorageAdapter } from "../platform/storage";
import type { StreamEvent } from "../protocol/events";
import type { RewindTurnResult } from "../protocol/fleet";
import { useComposerStore } from "../stores/composer-store";
import { useThreadStreamStore } from "../stores/thread-stream-store";
import { takeBackAfterStop } from "./message-take-back";

const ID = "th1";
const image = { id: "i", kind: "image", name: "a.png" } as const;

/** What the page has of a stopped thread, and what it asks the server for. */
function page(answer: () => Promise<RewindTurnResult>) {
  const asked: string[] = [];
  const api = {
    takeBackMessage: (_thread: string, turn: string) => {
      asked.push(turn);
      return answer();
    },
  };
  return { asked, stop: () => takeBackAfterStop(api, ID) };
}

const back = (): Promise<RewindTurnResult> =>
  Promise.resolve({
    threadId: ID, turnId: "t1", removedTurnIds: [], filesRestored: false,
    userMessage: "the long plan", attachments: [image],
  });

let seq = 0;
const event = (ev: Record<string, unknown>) =>
  useThreadStreamStore.getState().applyEvent(ID, ++seq, "2026-12-30T00:00:00Z", ev as unknown as StreamEvent);
const settle = () => new Promise((r) => setTimeout(r, 5));
const draft = () => useComposerStore.getState().draftsByThread[ID] ?? "";

describe("a message that was stopped before the agent read it (TON-635)", () => {
  beforeEach(() => {
    setCoreStorageAdapter(createMemoryStorage());
    useThreadStreamStore.getState().reset();
    useComposerStore.getState().clearDraft(ID);
    useComposerStore.getState().clearAttachments(ID);
    seq = 0;
    event({ type: "turn_started", turnId: "t1", userMessage: "the long plan" });
  });
  afterEach(() => useThreadStreamStore.getState().reset());

  it("goes back in the composer with its files, and its turn says so", async () => {
    const p = page(back);
    p.stop();
    assert.deepEqual(p.asked, []); // the turn has not ended yet
    event({ type: "turn_cancelled", turnId: "t1", reason: "cancelled", unread: true });
    await settle();
    assert.deepEqual(p.asked, ["t1"]);
    assert.equal(draft(), "the long plan");
    assert.deepEqual(useComposerStore.getState().attachmentsByThread[ID]?.map((a) => a.id), ["i"]);
    assert.equal(useThreadStreamStore.getState().threads[ID]?.turnsById.t1?.delivery, "withdrawn");
  });

  it("stays where it is when the agent has it", async () => {
    const p = page(back);
    p.stop();
    event({ type: "turn_cancelled", turnId: "t1", reason: "cancelled" });
    await settle();
    assert.deepEqual(p.asked, []);
    assert.equal(draft(), "");
  });

  it("never mixes with what somebody writes there: the next turn takes it along", async () => {
    const p = page(back);
    p.stop();
    useComposerStore.getState().setDraft(ID, "resume");
    event({ type: "turn_cancelled", turnId: "t1", reason: "cancelled", unread: true });
    await settle();
    assert.deepEqual(p.asked, []);
    assert.equal(draft(), "resume");
    const delivery = () => useThreadStreamStore.getState().threads[ID]?.turnsById.t1?.delivery;
    assert.equal(delivery(), "pending");
    event({ type: "turn_started", turnId: "t2", userMessage: "resume" });
    event({ type: "turn_completed", turnId: "t2", readTurnIds: ["t1"] });
    assert.equal(delivery(), "delivered");
  });

  it("is not here when another page has it", async () => {
    const p = page(() => Promise.reject(new Error("the agent already has this message")));
    p.stop();
    event({ type: "turn_cancelled", turnId: "t1", reason: "cancelled", unread: true });
    await settle();
    assert.equal(draft(), "");
    assert.equal(useThreadStreamStore.getState().threads[ID]?.turnsById.t1?.delivery, "pending");
  });

  it("a server update that ended the turn is no Stop: Retry sends it again", async () => {
    const p = page(back);
    p.stop();
    event({ type: "turn_cancelled", turnId: "t1", reason: "server_restarted", code: "server_restarted", unread: true });
    await settle();
    assert.deepEqual(p.asked, []);
  });
});
