import assert from "node:assert/strict";
import { describe, it } from "node:test";
import { QueryClient } from "@tanstack/react-query";
import { WorkspaceWSClient } from "../api/ws-client";
import type { CloudProjectSnapshots, CloudSandbox, CloudSnapshot } from "../protocol/cloud";
import type { ThreadDetail } from "../protocol/targets";
import { applyWorkspaceEventToQueryClient, queryKeys } from "./keys";

function makeControllableSocket() {
  const sockets: FakeSocket[] = [];
  class FakeSocket {
    readyState = 0;
    onopen: (() => void) | null = null;
    onmessage: ((event: MessageEvent) => void) | null = null;
    onerror: (() => void) | null = null;
    onclose: (() => void) | null = null;
    constructor(public url: string) {
      sockets.push(this);
    }
    send(): void {}
    close(): void {
      this.readyState = 3;
    }
    open(): void {
      this.readyState = 1;
      this.onopen?.();
    }
    frame(payload: unknown): void {
      this.onmessage?.({ data: JSON.stringify(payload) } as MessageEvent);
    }
  }
  return { sockets, WebSocketImpl: FakeSocket as unknown as typeof WebSocket };
}

function makeSandbox(patch: Partial<CloudSandbox> = {}): CloudSandbox {
  return {
    id: "sb-1",
    kind: "thread",
    threadId: "th-1",
    ownerUserId: "u-1",
    provider: "e2b",
    size: "large",
    vcpu: 4,
    memoryMb: 8192,
    diskMb: 40960,
    requestId: "req-1",
    state: "running",
    display: "running",
    requestedAt: "2026-12-20T10:00:00Z",
    runSeconds: 12,
    costMicros: 0,
    runs: 1,
    ...patch,
  };
}

function makeSnapshot(patch: Partial<CloudSnapshot> = {}): CloudSnapshot {
  return {
    id: "snap-1",
    repo: "github.com/acme/repo",
    branch: "main",
    isDefaultBranch: true,
    status: "ready",
    hasSnapshot: true,
    ...patch,
  };
}

describe("Workspace WS realtime delivery to QueryClient (TON-264)", () => {
  it("delivers all 5 server WS event payloads through WorkspaceWSClient into applyWorkspaceEventToQueryClient", () => {
    const queryClient = new QueryClient();
    const { sockets, WebSocketImpl } = makeControllableSocket();
    const wsClient = new WorkspaceWSClient({
      wsBaseUrl: "ws://127.0.0.1:8618",
      WebSocketImpl,
      getWorkspaceId: () => "ws-1",
    });
    wsClient.onEvent((event) => applyWorkspaceEventToQueryClient(queryClient, event));
    wsClient.connect();
    const sock = sockets[0]!;
    sock.open();

    // 1. cloud_sandbox.updated: patches live -> paused -> killed (clears live thread sandbox)
    const liveSb = makeSandbox({ state: "running", display: "running" });
    queryClient.setQueryData(queryKeys.cloud.thread("th-1"), liveSb);
    sock.frame({
      type: "cloud_sandbox.updated",
      threadId: "th-1",
      sandbox: makeSandbox({ state: "paused", display: "paused" }),
    });
    assert.equal(queryClient.getQueryData<CloudSandbox | null>(queryKeys.cloud.thread("th-1"))?.state, "paused");

    sock.frame({
      type: "cloud_sandbox.updated",
      threadId: "th-1",
      sandbox: makeSandbox({ state: "killed", display: "ended" }),
    });
    assert.equal(queryClient.getQueryData<CloudSandbox | null>(queryKeys.cloud.thread("th-1")), null);

    // 2. cloud_snapshot.updated: patches shared project snapshots and handles deleted=true
    const initialSnaps: CloudProjectSnapshots = {
      projectId: "proj-1",
      supported: true,
      enabled: true,
      expireAfterSeconds: 604_800,
      snapshots: [makeSnapshot({ id: "snap-1", status: "building" })],
    };
    queryClient.setQueryData(queryKeys.cloud.snapshots("proj-1"), initialSnaps);
    queryClient.setQueryData(queryKeys.cloud.snapshotLog("proj-1", "snap-1"), { log: "old" });

    sock.frame({
      type: "cloud_snapshot.updated",
      cloudSnapshot: makeSnapshot({ id: "snap-1", status: "ready" }),
      projectIds: ["proj-1"],
      deleted: false,
    });
    assert.equal(
      queryClient.getQueryData<CloudProjectSnapshots>(queryKeys.cloud.snapshots("proj-1"))?.snapshots[0]?.status,
      "ready",
    );
    assert.equal(
      queryClient.getQueryState(queryKeys.cloud.snapshotLog("proj-1", "snap-1"))?.isInvalidated,
      true,
    );

    sock.frame({
      type: "cloud_snapshot.updated",
      cloudSnapshot: makeSnapshot({ id: "snap-1", status: "ready" }),
      projectIds: ["proj-1"],
      deleted: true,
    });
    assert.deepEqual(
      queryClient.getQueryData<CloudProjectSnapshots>(queryKeys.cloud.snapshots("proj-1"))?.snapshots,
      [],
    );

    // 3. cloud_service.updated: server sends without cloudService payload -> invalidates admin & config
    queryClient.setQueryData(queryKeys.cloud.admin(), { providers: [] });
    queryClient.setQueryData(queryKeys.cloud.config(), { enabled: true });
    sock.frame({ type: "cloud_service.updated" });
    assert.equal(queryClient.getQueryState(queryKeys.cloud.admin())?.isInvalidated, true);
    assert.equal(queryClient.getQueryState(queryKeys.cloud.config())?.isInvalidated, true);

    // 4. thread.queue: patches queuedMessages in place on ThreadDetail
    queryClient.setQueryData<ThreadDetail>(queryKeys.threads.detail("th-ws"), {
      thread: { id: "th-ws" } as ThreadDetail["thread"],
      turns: [],
      blocks: [],
      latestSeq: 1,
      queuedMessages: [],
    });
    sock.frame({
      type: "thread.queue",
      threadId: "th-ws",
      queue: [
        {
          id: "qm-1",
          threadId: "th-ws",
          senderUserId: "u-2",
          message: "Follow up",
          createdAt: "2026-12-20T10:05:00Z",
        },
      ],
    });
    assert.equal(
      queryClient.getQueryData<ThreadDetail>(queryKeys.threads.detail("th-ws"))?.queuedMessages?.length,
      1,
    );
    assert.equal(
      queryClient.getQueryData<ThreadDetail>(queryKeys.threads.detail("th-ws"))?.queuedMessages?.[0]?.id,
      "qm-1",
    );

    // 5. turn.reaction: exact server payload `{ userId, messageKey, emoji }` invalidates reactions query
    queryClient.setQueryData(queryKeys.reactions.turn("th-ws", "turn-9"), { reactions: [] });
    sock.frame({
      type: "turn.reaction",
      threadId: "th-ws",
      turnId: "turn-9",
      reaction: { userId: "u-2", messageKey: "assistant", emoji: "👍" },
    });
    assert.equal(
      queryClient.getQueryState(queryKeys.reactions.turn("th-ws", "turn-9"))?.isInvalidated,
      true,
    );

    wsClient.close();
  });

  it("keeps the other threads of a shared sandbox, which the event leaves out, and reads them again (TON-430)", () => {
    const client = new QueryClient();
    const thread = (id: string) => ({ id, code: id.toUpperCase(), title: `Title of ${id}` });
    const shared = makeSandbox({ thread: thread("th-1"), sharedWith: [thread("th-2"), thread("th-3")], sharedHidden: 1 });
    client.setQueryData(queryKeys.cloud.thread("th-1"), shared);
    client.setQueryData(queryKeys.cloud.detail("sb-1"), { sandbox: shared, events: [], canManage: true });
    const send = (sandbox: CloudSandbox) => applyWorkspaceEventToQueryClient(client, { type: "cloud_sandbox.updated", threadId: sandbox.threadId, sandbox });
    const at = (id: string) => client.getQueryData<CloudSandbox | null>(queryKeys.cloud.thread(id));

    send(makeSandbox({ thread: thread("th-1"), busy: true }));
    assert.equal(at("th-1")?.busy, true);
    assert.deepEqual(at("th-1")?.sharedWith?.map((t) => t.id), ["th-2", "th-3"]);
    assert.equal(at("th-1")?.sharedHidden, 1);
    assert.equal(client.getQueryState(queryKeys.cloud.thread("th-1"))?.isInvalidated, true);

    // It passes to one of the others, which is then not beside itself.
    send(makeSandbox({ threadId: "th-2", thread: thread("th-2") }));
    const detail = client.getQueryData<{ sandbox: CloudSandbox }>(queryKeys.cloud.detail("sb-1"))?.sandbox;
    assert.equal(detail?.threadId, "th-2");
    assert.deepEqual(detail?.sharedWith?.map((t) => t.id), ["th-3"]);

    // One that was never shared stays as the event says, and is not read again.
    client.setQueryData(queryKeys.cloud.thread("th-9"), makeSandbox({ id: "sb-9", threadId: "th-9" }));
    send(makeSandbox({ id: "sb-9", threadId: "th-9", busy: true }));
    assert.equal(Object.keys(at("th-9") ?? {}).some((k) => k.startsWith("shared")), false);
    assert.equal(client.getQueryState(queryKeys.cloud.thread("th-9"))?.isInvalidated, false);
  });

  it("reads a thread's sandbox again when the event names only the thread (TON-430)", () => {
    const client = new QueryClient();
    client.setQueryData(queryKeys.cloud.thread("th-2"), makeSandbox());
    client.setQueryData(queryKeys.cloud.thread("th-7"), makeSandbox({ id: "sb-7" }));
    applyWorkspaceEventToQueryClient(client, { type: "cloud_sandbox.updated", threadId: "th-2" });
    assert.equal(client.getQueryState(queryKeys.cloud.thread("th-2"))?.isInvalidated, true);
    assert.equal(client.getQueryState(queryKeys.cloud.thread("th-7"))?.isInvalidated, false);
  });
});
