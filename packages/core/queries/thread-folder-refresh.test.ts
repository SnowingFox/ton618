import assert from "node:assert/strict";
import { describe, it } from "node:test";
import { QueryClient, QueryObserver } from "@tanstack/react-query";
import type { WorkspaceEvent } from "../protocol/events";
import { applyWorkspaceEventToQueryClient, queryKeys } from "./keys";
import { readThreadFolder, refreshThreadFolders, threadFolderKey } from "./thread-folder-refresh";

const here = threadFolderKey({ id: "t1", targetId: "laptop", projectId: "p1", cwd: "/d" });
const other = threadFolderKey({ id: "t2", targetId: "studio", projectId: "p1", cwd: "/d" });

/** Which of the two open threads' folders are asked for again after `event`. */
function askedAgain(event: WorkspaceEvent): string[] {
  const client = new QueryClient();
  for (const key of [here, other, queryKeys.threads.git("t1")]) client.setQueryData(key, { effectiveCwd: "" });
  applyWorkspaceEventToQueryClient(client, event);
  const stale = (key: readonly unknown[]) => client.getQueryState(key)?.isInvalidated === true;
  return [...(stale(here) ? ["t1"] : []), ...(stale(other) ? ["t2"] : [])];
}

describe("where a thread works is asked again when the answer can change (TON-367)", () => {
  it("a device that comes back", () => {
    assert.deepEqual(askedAgain({ type: "node.status", nodeId: "n1", status: "online" }), ["t1", "t2"]);
    assert.deepEqual(askedAgain({ type: "node.status", nodeId: "n1", status: "offline" }), []);
  });
  it("a changed device, only for its own threads", () => {
    assert.deepEqual(askedAgain({ type: "target.status", targetId: "laptop", status: "online" }), ["t1"]);
  });
  it("a project connected on another machine", () => {
    assert.deepEqual(askedAgain({ type: "projects.updated" }), ["t1", "t2"]);
  });
  it("a clone that finished, not one that is running", () => {
    const checkout = (phase: "cloning" | "ready"): WorkspaceEvent => ({
      type: "thread.checkout", threadId: "t1", checkout: { phase, updatedAt: "2026-12-22T10:00:00Z" },
    });
    assert.deepEqual(askedAgain(checkout("ready")), ["t1"]);
    assert.deepEqual(askedAgain(checkout("cloning")), []);
  });
});

describe("a change during a read of the folder", () => {
  /** An open view of the folder whose reads are answered by hand. */
  function open() {
    const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    const reads: { answer: (cwd: string) => void; fail: (why?: string) => void; signal: AbortSignal }[] = [];
    const shown: unknown[] = [];
    const observer = new QueryObserver(client, {
      queryKey: here,
      queryFn: (context) =>
        readThreadFolder(context, (signal) =>
          new Promise<string>((resolve, reject) => {
            const fail = () => reject(new Error("offline"));
            signal.addEventListener("abort", fail);
            reads.push({ answer: resolve, fail, signal });
          }),
        ),
    });
    const close = observer.subscribe((r) => {
      const now = r.error ? r.error.message : r.data;
      if (now !== undefined && now !== shown.at(-1)) shown.push(now);
    });
    return { client, reads, shown, close };
  }
  const settle = () => new Promise((resolve) => setTimeout(resolve, 10));

  it("one more read after the first one, and the old answer or error is never shown", async () => {
    for (const old of ["answer", "fail"] as const) {
      const v = open();
      refreshThreadFolders(v.client);
      refreshThreadFolders(v.client, { targetId: "laptop" });
      assert.equal(v.reads.length, 1);
      v.reads[0]![old]("/old");
      await settle();
      assert.equal(v.reads.length, 2);
      assert.deepEqual(v.shown, []);
      v.reads[1]!.answer("/new");
      await settle();
      assert.deepEqual([v.reads.length, v.shown], [2, ["/new"]]);
      v.close();
    }
  });

  it("the same for a later read, which isn't cancelled", async () => {
    const v = open();
    v.reads[0]!.answer("/first");
    await settle();
    refreshThreadFolders(v.client);
    refreshThreadFolders(v.client, { threadId: "t1" });
    assert.equal(v.reads.length, 2);
    assert.equal(v.reads[1]!.signal.aborted, false);
    v.reads[1]!.answer("/old");
    await settle();
    assert.equal(v.reads.length, 3);
    v.reads[2]!.answer("/new");
    await settle();
    assert.deepEqual([v.reads.length, v.shown], [3, ["/first", "/new"]]);
    v.close();
  });

  it("a change elsewhere, or none, adds no read", async () => {
    const v = open();
    refreshThreadFolders(v.client, { targetId: "studio" });
    refreshThreadFolders(v.client, { threadId: "t2" });
    v.reads[0]!.fail();
    await settle();
    assert.deepEqual([v.reads.length, v.shown], [1, ["offline"]]);
    v.close();
  });

  it("a view that closed reads no more", async () => {
    const v = open();
    refreshThreadFolders(v.client);
    v.close();
    await settle();
    assert.equal(v.reads[0]!.signal.aborted, true);
    assert.equal(v.reads.length, 1);
  });
});
