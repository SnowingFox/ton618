import assert from "node:assert/strict";
import { describe, it as test } from "node:test";
import { QueryClient, QueryObserver } from "@tanstack/react-query";
import type { WorkspaceEvent } from "../protocol/events";
import type { Thread } from "../protocol/targets";
import type { ThreadDetail } from "../protocol/thread-detail";
import { queryKeys } from "./keys";
import { announceInvite, detailWithThread, listenForInvites } from "./only-viewer-cache";
import { applyWorkspaceEventToQueryClient } from "./workspace-event-patcher";

const detail = (id: string, thread: Partial<Thread> = {}): ThreadDetail =>
  ({ thread: { id, visibility: "workspace", createdByUserId: "me", status: "idle", ...thread }, turns: [], blocks: [], latestSeq: 0, onlyViewer: true }) as unknown as ThreadDetail;
const client = () => new QueryClient({ defaultOptions: { queries: { retry: false, gcTime: Infinity } } });
const cached = (c: QueryClient, id: string) => c.getQueryData<ThreadDetail>(queryKeys.threads.detail(id));

describe("detailWithThread", () => {
  const mine = detail("t", { visibility: "private" });
  test("a change of sharing makes the answer unknown", () => {
    for (const change of [{ visibility: "workspace" }, { editorUserIds: ["you"] }, { createdByUserId: "you" }] as Array<Partial<Thread>>) {
      assert.equal(detailWithThread(mine, { ...mine.thread, ...change }).onlyViewer, undefined, JSON.stringify(change));
    }
  });
  test("any other update keeps it", () => {
    assert.equal(detailWithThread(mine, { ...mine.thread, status: "running", title: "New", editorUserIds: [] }).onlyViewer, true);
  });
});

describe("thread.updated", () => {
  const update = (thread: Partial<Thread>) => ({ type: "thread.updated", threadId: "t", thread }) as unknown as WorkspaceEvent;
  test("opening a private thread to the workspace clears the answer before the refetch", () => {
    const c = client();
    c.setQueryData(queryKeys.threads.detail("t"), detail("t", { visibility: "private" }));
    applyWorkspaceEventToQueryClient(c, update({ status: "running" }));
    assert.equal(cached(c, "t")?.onlyViewer, true);
    applyWorkspaceEventToQueryClient(c, update({ visibility: "workspace" }));
    assert.equal(cached(c, "t")?.onlyViewer, undefined);
    assert.equal(cached(c, "t")?.thread.visibility, "workspace");
  });
});

describe("an invitation", () => {
  test("clears open threads at once and leaves private ones alone", () => {
    const c = client();
    c.setQueryData(queryKeys.threads.detail("open"), detail("open"));
    c.setQueryData(queryKeys.threads.detail("private"), detail("private", { visibility: "private" }));
    announceInvite(c);
    assert.equal(cached(c, "open")?.onlyViewer, undefined);
    assert.equal(cached(c, "private")?.onlyViewer, true);
  });

  test("an answer from before the invitation never comes back, on screen or prefetched", async () => {
    for (const onScreen of [true, false]) {
      const c = client();
      const queryKey = queryKeys.threads.detail("open");
      c.setQueryData(queryKey, detail("open"), { updatedAt: 1 });
      const replies: Array<(d: ThreadDetail) => void> = [];
      const queryFn = () => new Promise<ThreadDetail>((resolve) => replies.push(resolve));
      const stop = onScreen ? new QueryObserver(c, { queryKey, queryFn }).subscribe(() => {}) : () => {};
      if (!onScreen) void c.prefetchQuery({ queryKey, queryFn });
      assert.equal(replies.length, 1);
      announceInvite(c);
      replies[0]!(detail("open"));
      await new Promise((r) => setTimeout(r, 5));
      assert.equal(cached(c, "open")?.onlyViewer, undefined, `on screen: ${onScreen}`);
      if (onScreen) {
        assert.equal(replies.length, 2, "asks again");
        replies[1]!(detail("open"));
        await new Promise((r) => setTimeout(r, 5));
        assert.equal(cached(c, "open")?.onlyViewer, true, "the server's new answer counts");
      }
      stop();
      c.clear();
    }
  });

  test("made in another tab counts here too, until this tab stops listening", async () => {
    const here = client();
    here.setQueryData(queryKeys.threads.detail("open"), detail("open"));
    const stop = listenForInvites(here);
    const otherTab = new BroadcastChannel("ton618.invites");
    otherTab.postMessage("invited");
    await new Promise((r) => setTimeout(r, 30));
    assert.equal(cached(here, "open")?.onlyViewer, undefined);
    stop();
    otherTab.close();
  });
});
