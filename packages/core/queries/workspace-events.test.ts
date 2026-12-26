import assert from "node:assert/strict";
import { describe, it } from "node:test";
import { QueryClient } from "@tanstack/react-query";
import { WorkspaceWSClient } from "../api/ws-client";
import type { CloudProjectSnapshots, CloudSandbox, CloudSnapshot } from "../protocol/cloud";
import type { ThreadDetail } from "../protocol/targets";
import { writeCloudSandbox } from "./cloud";
import { applyWorkspaceEventToQueryClient, queryKeys } from "./keys";
import { dropRefusedThread } from "./thread-access-loss";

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

  it("reads the thread's sandbox again after a new use: it can be another thread's first one (TON-430)", () => {
    const client = new QueryClient();
    const key = queryKeys.cloud.thread("th-1");
    client.setQueryData(key, makeSandbox({ useCount: 2 }));
    const send = (useCount: number) => applyWorkspaceEventToQueryClient(client, { type: "cloud_sandbox.updated", threadId: "th-1", sandbox: makeSandbox({ useCount, busy: true }) });
    send(2);
    assert.equal(client.getQueryState(key)?.isInvalidated, false);
    send(3);
    assert.equal(client.getQueryState(key)?.isInvalidated, true);
  });

  it("a full answer replaces the other threads of a shared sandbox, in each of its threads (TON-430)", () => {
    const client = new QueryClient();
    const shared = makeSandbox({ sharedWith: [{ id: "th-2", title: "Prices" }] });
    for (const id of ["th-1", "th-2"]) client.setQueryData(queryKeys.cloud.thread(id), shared);
    client.setQueryData(queryKeys.cloud.thread("th-7"), makeSandbox({ id: "sb-7", threadId: "th-7" }));
    writeCloudSandbox(client, makeSandbox({ sharedHidden: 1 }));
    for (const id of ["th-1", "th-2"]) {
      const now = client.getQueryData<CloudSandbox>(queryKeys.cloud.thread(id));
      assert.deepEqual([now?.sharedWith, now?.sharedHidden], [undefined, 1]);
    }
    assert.equal(client.getQueryData<CloudSandbox>(queryKeys.cloud.thread("th-7"))?.id, "sb-7");
  });

  it("a full answer of a sandbox that no thread uses any more leaves it in none of them (TON-430)", () => {
    const client = new QueryClient();
    const shared = makeSandbox({ sharedWith: [{ id: "th-2", title: "Prices" }] });
    for (const id of ["th-1", "th-2"]) client.setQueryData(queryKeys.cloud.thread(id), shared);
    client.setQueryData(queryKeys.cloud.threadUsage("th-2"), { sandboxes: 1, runs: 1, runSeconds: 0, costMicros: 0, latest: shared });
    writeCloudSandbox(client, makeSandbox({ threadId: undefined, noThread: true, wasShared: true }));
    for (const id of ["th-1", "th-2"]) assert.equal(client.getQueryData(queryKeys.cloud.thread(id)), null);
    assert.equal(JSON.stringify(client.getQueryData(queryKeys.cloud.threadUsage("th-2"))).includes("Prices"), false);
  });

  it("reads the sandbox again in every other thread that shows it (TON-430)", () => {
    const client = new QueryClient();
    client.setQueryData(queryKeys.cloud.thread("th-2"), makeSandbox({ sharedWith: [{ id: "th-2", title: "Prices" }] }));
    client.setQueryData(queryKeys.cloud.thread("th-7"), makeSandbox({ id: "sb-7", threadId: "th-7" }));
    applyWorkspaceEventToQueryClient(client, { type: "cloud_sandbox.updated", threadId: "th-1", sandbox: makeSandbox() });
    assert.equal(client.getQueryState(queryKeys.cloud.thread("th-2"))?.isInvalidated, true);
    assert.equal(client.getQueryState(queryKeys.cloud.thread("th-7"))?.isInvalidated, false);
  });

  it("a thread that is refused on its first read leaves the Cloud answers that name it, and only those (TON-430)", () => {
    const client = new QueryClient();
    const shared = makeSandbox({ sharedWith: [{ id: "th-refused", title: "Prices" }] });
    client.setQueryData(queryKeys.cloud.memory(), { usedMb: 1, allowedMb: 0, sandboxes: [shared] });
    client.setQueryData(queryKeys.cloud.thread("th-1"), shared);
    client.setQueryData(queryKeys.cloud.thread("th-7"), makeSandbox({ id: "sb-7", threadId: "th-7" }));
    client.setQueryData(queryKeys.threads.detail("th-7"), { thread: { id: "th-7" } });
    dropRefusedThread(client, { status: 404 }, client.getQueryCache().build(client, { queryKey: queryKeys.threads.detail("th-refused") as readonly unknown[] }));
    assert.equal(client.getQueryData(queryKeys.cloud.memory()), undefined);
    assert.equal(client.getQueryData(queryKeys.cloud.thread("th-1")), undefined);
    assert.equal(client.getQueryData<CloudSandbox>(queryKeys.cloud.thread("th-7"))?.id, "sb-7");
    assert.notEqual(client.getQueryData(queryKeys.threads.detail("th-7")), undefined);
  });
});

describe("a computer that goes offline", () => {
  it("is asked about again in the list of places to run, and nothing else about computers is", () => {
    const client = new QueryClient();
    const branches = queryKeys.targets.branches("tgt-mac", "/w");
    client.setQueryData(queryKeys.targets.all, []);
    client.setQueryData(branches, { branches: [] });
    applyWorkspaceEventToQueryClient(client, { type: "node.status", nodeId: "mac", status: "offline" });
    assert.equal(client.getQueryState(queryKeys.targets.all)?.isInvalidated, true);
    assert.equal(client.getQueryState(branches)?.isInvalidated, false);
    client.clear();
  });
});

describe("computer subscription visibility", () => {
  for (const event of [
    { type: "providers.updated", providerId: "chatgpt" },
    { type: "devices.changed" },
    { type: "node.status", nodeId: "mac", status: "offline" },
  ] as const) {
    it(`invalidates the computers list on ${event.type}`, () => {
      const client = new QueryClient();
      const key = queryKeys.modelConnections.computers;
      client.setQueryData(key, []);
      applyWorkspaceEventToQueryClient(client, event);
      assert.equal(client.getQueryState(key)?.isInvalidated, true);
      client.clear();
    });
  }
});
