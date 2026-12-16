import assert from "node:assert/strict";
import { describe, it } from "node:test";
import { QueryClient } from "@tanstack/react-query";
import type { Thread } from "../protocol/targets";
import { applyWorkspaceEventToQueryClient, queryKeys } from "./keys";

const thread = (id: string, parentThreadId?: string): Thread =>
  ({
    id,
    targetId: "t",
    cwd: "/repo",
    title: id,
    harness: "claude-code",
    modelKey: "m",
    routeId: "r",
    effort: "high",
    status: "idle",
    lastActivityAt: "2026-12-16T00:00:00.000Z",
    createdAt: "2026-12-16T00:00:00.000Z",
    updatedAt: "2026-12-16T00:00:00.000Z",
    parentThreadId,
  }) as Thread;

// TON-163: side threads live in their parent's side panel, never in thread lists.
describe("thread.created for a side thread", () => {
  it("stays out of thread lists and refreshes the parent's side threads", async () => {
    const qc = new QueryClient();
    qc.setQueryData<Thread[]>(queryKeys.threads.list({}), [thread("main")]);
    qc.setQueryData<Thread[]>(queryKeys.threads.sideThreads("main"), []);

    applyWorkspaceEventToQueryClient(qc, {
      type: "thread.created",
      threadId: "side-1",
      thread: thread("side-1", "main"),
    } as never);

    assert.deepEqual(
      qc.getQueryData<Thread[]>(queryKeys.threads.list({}))?.map((t) => t.id),
      ["main"],
    );
    assert.equal(qc.getQueryState(queryKeys.threads.sideThreads("main"))?.isInvalidated, true);

    applyWorkspaceEventToQueryClient(qc, {
      type: "thread.created",
      threadId: "other",
      thread: thread("other"),
    } as never);
    assert.deepEqual(
      qc.getQueryData<Thread[]>(queryKeys.threads.list({}))?.map((t) => t.id),
      ["other", "main"],
    );
  });
});
