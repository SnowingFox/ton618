import assert from "node:assert/strict";
import { describe, it } from "node:test";
import { QueryClient } from "@tanstack/react-query";
import type { ThreadDetail } from "../protocol/targets";
import type { QueuedMessage } from "../protocol/workstreams";
import { applyWorkspaceEventToQueryClient } from "./keys";
import { readWithNewestQueue } from "./thread-queue-during-read";

const message = (id: string): QueuedMessage => ({ id, threadId: "t", senderUserId: "me", message: id, createdAt: "2026-12-24T00:00:00Z" });
const detail = (...queue: string[]) => ({ thread: { id: "t" }, turns: [], blocks: [], latestSeq: 4, queuedMessages: queue.map(message) }) as unknown as ThreadDetail;
const ids = (d: ThreadDetail) => d.queuedMessages?.map((q) => q.id);

/** A read whose answer the test lets through. */
function slowRead(client: QueryClient, answer: ThreadDetail) {
  let open: (fail?: Error) => void = () => undefined;
  const gate = new Promise<void>((resolve, reject) => (open = (fail) => (fail ? reject(fail) : resolve())));
  return { done: readWithNewestQueue(client, "t", () => gate.then(() => answer)), open };
}
const event = (client: QueryClient, threadId: string, ...queue: string[]) =>
  applyWorkspaceEventToQueryClient(client, { type: "thread.queue", threadId, queue: queue.map(message) });

describe("a thread's queue that changes while the thread is read", () => {
  it("the queue of the socket wins, an empty one too, and the rest is the answer's", async () => {
    for (const queue of [["a", "b"], []]) {
      const client = new QueryClient();
      const read = slowRead(client, detail("a"));
      event(client, "t", "x");
      event(client, "t", ...queue);
      read.open();
      const got = await read.done;
      assert.deepEqual(ids(got), queue);
      assert.equal(got.latestSeq, 4);
    }
  });

  it("without a change meanwhile the answer counts: before the read, after it, of another thread or page", async () => {
    const client = new QueryClient();
    event(client, "t", "old");
    const read = slowRead(client, detail("a"));
    event(client, "other", "x");
    event(new QueryClient(), "t", "x");
    read.open();
    assert.deepEqual(ids(await read.done), ["a"]);
    event(client, "t", "later");
    assert.deepEqual(ids(await readWithNewestQueue(client, "t", async () => detail("a", "later"))), ["a", "later"]);
  });

  it("a failed read stays failed, and the next one starts afresh", async () => {
    const client = new QueryClient();
    const read = slowRead(client, detail("a"));
    event(client, "t", "b");
    read.open(new Error("offline"));
    await assert.rejects(read.done, /offline/);
    assert.deepEqual(ids(await readWithNewestQueue(client, "t", async () => detail("a"))), ["a"]);
  });
});
