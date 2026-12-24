import assert from "node:assert/strict";
import { afterEach, beforeEach, describe, it } from "node:test";
import { QueryClient, QueryObserver } from "@tanstack/react-query";
import { closePersonStorage, openPersonStorage } from "../platform/person-storage";
import { createMemoryStorage, setCoreStorageAdapter } from "../platform/storage";
import { useComposerStore } from "../stores/composer-store";
import { useShellStore } from "../stores/shell-store";
import { useThreadInteractionStore } from "../stores/thread-interaction-store";
import { useThreadStreamStore } from "../stores/thread-stream-store";
import { useWorkspaceStore } from "../stores/workspace-store";
import {
  isCloudThreadManuallySlept,
  markCloudThreadManuallySlept,
  resetCloudManualSleepState,
} from "./cloud-manual-sleep";
import { queryKeys } from "./keys";
import {
  isWorkspaceScopedQuery,
  registerClientStateResetListener,
  resetClientStateForAuthChange,
  resetClientStateForSignOut,
  resetClientStateForWorkspaceSwitch,
  syncAuthIdentityToClientState,
  type ClientStateResetScope,
} from "./session-isolation";

function fakeWs(initialStatus: "idle" | "connected" | "closed" = "connected") {
  let status = initialStatus;
  let closed = 0;
  let reconnected = 0;
  return {
    getStatus: () => status,
    close: () => {
      closed += 1;
      status = "closed";
    },
    reconnect: () => {
      reconnected += 1;
      status = "connected";
    },
    get closed() {
      return closed;
    },
    get reconnected() {
      return reconnected;
    },
  };
}

describe("Client state isolation on auth change and workspace switch (TON-292)", () => {
  const storage = createMemoryStorage();

  beforeEach(() => {
    setCoreStorageAdapter(storage);
    closePersonStorage();
    useComposerStore.getState().reset();
    useThreadInteractionStore.getState().reset();
    useShellStore.getState().reset();
    useThreadStreamStore.getState().reset();
    useWorkspaceStore.getState().clear();
    resetCloudManualSleepState();
  });

  afterEach(() => {
    useWorkspaceStore.getState().clear();
    useThreadStreamStore.getState().reset();
  });

  it("resetClientStateForAuthChange cancels & clears QueryClient, resets all stores, closes WS, and notifies view listeners", async () => {
    const queryClient = new QueryClient();
    const ws = fakeWs("connected");
    const scopes: ClientStateResetScope[] = [];
    const unsub = registerClientStateResetListener((s) => scopes.push(s));

    try {
      // Seed User A's state across every cache and store.
      queryClient.setQueryData(queryKeys.auth.me(), { userId: "u-alice", signedIn: true });
      queryClient.setQueryData(queryKeys.drive.summary("cap-1"), { files: 4 });
      queryClient.setQueryData(queryKeys.cloud.lists(), { sandboxes: [{ id: "sb-a" }] });
      queryClient.setQueryData(queryKeys.outcomes.all, [{ id: "out-a" }]);
      queryClient.setQueryData(queryKeys.workstreams.all, [{ id: "ws-a" }]);
      queryClient.setQueryData(queryKeys.automations.all, [{ id: "auto-a" }]);
      queryClient.setQueryData(queryKeys.flows.all, [{ id: "flow-a" }]);

      // Start an in-flight query to verify AbortSignal cancellation.
      let aborted = false;
      const inFlight = queryClient
        .fetchQuery({
          queryKey: queryKeys.threads.detail("th-alice"),
          queryFn: ({ signal }) =>
            new Promise((_resolve, reject) => {
              signal.addEventListener("abort", () => {
                aborted = true;
                reject(new Error("aborted"));
              });
            }),
        })
        .catch(() => undefined);

      // Mounted observer should drop Alice's data synchronously.
      const meObserver = new QueryObserver(queryClient, {
        queryKey: queryKeys.auth.me(),
        queryFn: async () => ({ userId: "u-alice" }),
        enabled: false,
      });
      const unsubObs = meObserver.subscribe(() => {});
      assert.equal(
        (meObserver.getCurrentResult().data as { userId?: string } | undefined)?.userId,
        "u-alice",
      );

      useWorkspaceStore.getState().setActiveWorkspaceId("ws-alice");
      useWorkspaceStore.getState().setCsrfToken("csrf-alice");
      useWorkspaceStore.getState().setLastUserId("u-alice");
      useComposerStore.getState().setDraft("th-alice", "secret draft");
      useComposerStore.getState().setSelectedProjectId("proj-alice");
      useThreadInteractionStore.getState().enqueueSteer("th-alice", {
        id: "st-1",
        text: "secret steer",
        turnId: "t-1",
        baseline: 0,
        status: "queued",
        createdAt: Date.now(),
      });
      useShellStore.getState().openRightPanel({ kind: "tasks", threadId: "th-alice", tab: "all" });
      useThreadStreamStore.getState().addOptimisticTurn("th-alice", {
        id: "optimistic-1",
        threadId: "th-alice",
        userMessage: "secret prompt",
        harness: "claude-code",
        modelKey: "m",
        routeId: "r",
        status: "running",
        startedAt: "2026-12-20T10:00:00Z",
      });
      markCloudThreadManuallySlept("th-alice");
      storage.setItem("ton618.workspace-panel", JSON.stringify({ state: { byThread: { "th-alice": {} } } }));
      storage.setItem("ton618.side-chats", JSON.stringify({ state: { byThread: { "th-alice": [] } } }));

      resetClientStateForSignOut("u-alice", { queryClient, workspaceWs: ws });
      await inFlight;
      unsubObs();

      assert.equal(ws.closed, 1);
      assert.equal(aborted, true, "in-flight fetch aborted on logout");
      assert.equal(queryClient.getQueryCache().getAll().length, 0);
      assert.equal(meObserver.getCurrentResult().data, undefined);
      assert.equal(useWorkspaceStore.getState().activeWorkspaceId, null);
      assert.equal(useWorkspaceStore.getState().csrfToken, null);
      assert.equal(useWorkspaceStore.getState().lastUserId, null);
      assert.deepEqual(useComposerStore.getState().draftsByThread, {});
      assert.equal(useComposerStore.getState().selectedProjectId, null);
      assert.deepEqual(useThreadInteractionStore.getState().steerQueueByThread, {});
      assert.equal(useShellStore.getState().rightPanel, null);
      assert.deepEqual(useThreadStreamStore.getState().threads, {});
      assert.equal(isCloudThreadManuallySlept("th-alice"), false);
      assert.equal(storage.getItem("ton618.workspace-panel"), null);
      assert.equal(storage.getItem("ton618.side-chats"), null);
      assert.deepEqual(scopes, ["auth"]);
    } finally {
      unsub();
    }
  });

  it("resetClientStateForAuthChange with nextSession wipes prior user state before applying new user session", () => {
    const queryClient = new QueryClient();
    const ws = fakeWs("connected");
    queryClient.setQueryData(queryKeys.projects.all, [{ id: "proj-alice" }]);
    useComposerStore.getState().setDraft("th-alice", "alice draft");
    useWorkspaceStore.getState().setActiveWorkspaceId("ws-alice");
    useWorkspaceStore.getState().setCsrfToken("csrf-alice");
    useWorkspaceStore.getState().setLastUserId("u-alice");

    resetClientStateForAuthChange({
      queryClient,
      workspaceWs: ws,
      nextSession: {
        csrfToken: "csrf-bob",
        workspaceId: "ws-bob",
        userId: "u-bob",
      },
    });

    assert.equal(queryClient.getQueryCache().getAll().length, 0);
    assert.deepEqual(useComposerStore.getState().draftsByThread, {});
    assert.equal(useWorkspaceStore.getState().csrfToken, "csrf-bob");
    assert.equal(useWorkspaceStore.getState().activeWorkspaceId, "ws-bob");
    assert.equal(useWorkspaceStore.getState().lastUserId, "u-bob");
  });

  it("resetClientStateForWorkspaceSwitch cancels + removes workspace queries, resets active observers & stream store, and reconnects WS", async () => {
    const queryClient = new QueryClient({
      defaultOptions: { queries: { staleTime: 60_000 } },
    });
    const ws = fakeWs("connected");
    const scopes: ClientStateResetScope[] = [];
    const unsub = registerClientStateResetListener((s) => scopes.push(s));

    try {
      let currentWs = "ws-a";
      useWorkspaceStore.getState().setActiveWorkspaceId("ws-a");

      // Active workspace query (mounted Sidebar list).
      const activeThreads = new QueryObserver(queryClient, {
        queryKey: queryKeys.threads.list(),
        queryFn: async () => [{ id: `thread-${currentWs}` }],
      });
      const unsubObs = activeThreads.subscribe(() => {});
      await activeThreads.refetch();
      assert.deepEqual(activeThreads.getCurrentResult().data, [{ id: "thread-ws-a" }]);

      // Inactive workspace-scoped queries (previously visited pages in ws-a).
      queryClient.setQueryData(queryKeys.drive.summary("cap-a"), { files: 3 });
      queryClient.setQueryData(queryKeys.cloud.lists(), { sandboxes: [{ id: "sb-a" }] });
      queryClient.setQueryData(queryKeys.outcomes.all, [{ id: "out-a" }]);
      queryClient.setQueryData(queryKeys.workstreams.all, [{ id: "wstream-a" }]);
      queryClient.setQueryData(queryKeys.automations.all, [{ id: "auto-a" }]);
      queryClient.setQueryData(queryKeys.flows.all, [{ id: "flow-a" }]);
      queryClient.setQueryData(["workspaces", "ws-a", "members"], [{ userId: "u-1" }]);

      // Non-workspace queries that should survive (health, auth.providers, auth.me, workspaces list).
      queryClient.setQueryData(queryKeys.health(), { status: "ok" });
      queryClient.setQueryData(queryKeys.auth.me(), { userId: "u-1", activeWorkspaceId: "ws-a" });
      queryClient.setQueryData(["workspaces"], [{ id: "ws-a" }, { id: "ws-b" }]);

      // In-flight query for ws-a that must be aborted on switch.
      let aborted = false;
      const inFlight = queryClient
        .fetchQuery({
          queryKey: queryKeys.projects.all,
          queryFn: ({ signal }) =>
            new Promise((_resolve, reject) => {
              signal.addEventListener("abort", () => {
                aborted = true;
                reject(new Error("aborted"));
              });
            }),
        })
        .catch(() => undefined);

      useThreadStreamStore.getState().addOptimisticTurn("th-a", {
        id: "optimistic-a",
        threadId: "th-a",
        userMessage: "ws-a message",
        harness: "claude-code",
        modelKey: "m",
        routeId: "r",
        status: "running",
        startedAt: "2026-12-20T10:00:00Z",
      });
      useComposerStore.getState().setSelectedProjectId("proj-a");
      useComposerStore.getState().setSelectedTargetId("target-a");
      useComposerStore.getState().setSelectedBranch("feat/a");
      useShellStore.getState().openRightPanel({ kind: "tasks", threadId: "th-a", tab: "all" });

      // Perform workspace switch to ws-b.
      currentWs = "ws-b";
      resetClientStateForWorkspaceSwitch({
        queryClient,
        workspaceWs: ws,
        nextWorkspaceId: "ws-b",
      });

      // Synchronously: ws-a data is gone (never flashed while ws-b loads).
      assert.equal(useWorkspaceStore.getState().activeWorkspaceId, "ws-b");
      assert.equal(ws.reconnected, 1);
      assert.equal(activeThreads.getCurrentResult().data, undefined);
      assert.equal(queryClient.getQueryData(queryKeys.drive.summary("cap-a")), undefined);
      assert.equal(queryClient.getQueryData(queryKeys.cloud.lists()), undefined);
      assert.equal(queryClient.getQueryData(queryKeys.outcomes.all), undefined);
      assert.equal(queryClient.getQueryData(queryKeys.workstreams.all), undefined);
      assert.equal(queryClient.getQueryData(queryKeys.automations.all), undefined);
      assert.equal(queryClient.getQueryData(queryKeys.flows.all), undefined);
      assert.equal(queryClient.getQueryData(["workspaces", "ws-a", "members"]), undefined);
      assert.deepEqual(useThreadStreamStore.getState().threads, {});
      assert.equal(useComposerStore.getState().selectedProjectId, null);
      assert.equal(useComposerStore.getState().selectedTargetId, null);
      assert.equal(useComposerStore.getState().selectedBranch, null);
      assert.equal(useShellStore.getState().rightPanel, null);
      assert.deepEqual(scopes, ["workspace"]);

      // Non-workspace queries preserved, auth.me optimistically updated & invalidated.
      assert.deepEqual(queryClient.getQueryData(queryKeys.health()), { status: "ok" });
      assert.equal(
        (queryClient.getQueryData(queryKeys.auth.me()) as { activeWorkspaceId?: string })
          ?.activeWorkspaceId,
        "ws-b",
      );
      assert.equal(queryClient.getQueryState(queryKeys.auth.me())?.isInvalidated, true);
      assert.equal(queryClient.getQueryState(["workspaces"])?.isInvalidated, true);

      await inFlight;
      await new Promise((r) => setTimeout(r, 20));
      assert.equal(aborted, true, "in-flight ws-a request aborted");
      assert.deepEqual(activeThreads.getCurrentResult().data, [{ id: "thread-ws-b" }]);
      unsubObs();
    } finally {
      unsub();
    }
  });

  it("syncAuthIdentityToClientState wipes previous user's persisted stores when auth.me returns a different userId", () => {
    const queryClient = new QueryClient();
    const ws = fakeWs("connected");
    const scopes: ClientStateResetScope[] = [];
    const unsub = registerClientStateResetListener((s) => scopes.push(s));

    try {
      useWorkspaceStore.getState().setLastUserId("u-alice");
      openPersonStorage("u-alice", null);
      useWorkspaceStore.getState().setActiveWorkspaceId("ws-alice");
      useComposerStore.getState().setDraft("th-alice", "alice private draft");
      queryClient.setQueryData(queryKeys.drive.summary("cap-alice"), { files: 9 });

      syncAuthIdentityToClientState(
        {
          signedIn: true,
          userId: "u-bob",
          activeWorkspaceId: "ws-bob",
          csrfToken: "csrf-bob",
          workspaces: [{ id: "ws-bob", name: "Bob", slug: "bob", kind: "personal", role: "owner" }],
        } as never,
        queryClient,
        ws,
      );

      assert.deepEqual(useComposerStore.getState().draftsByThread, {});
      assert.equal(queryClient.getQueryData(queryKeys.drive.summary("cap-alice")), undefined);
      assert.equal(useWorkspaceStore.getState().lastUserId, "u-bob");
      assert.equal(useWorkspaceStore.getState().activeWorkspaceId, "ws-bob");
      assert.equal(useWorkspaceStore.getState().csrfToken, "csrf-bob");
      assert.equal(ws.reconnected, 1);
      assert.deepEqual(scopes, ["auth"]);
    } finally {
      unsub();
    }
  });

  it("a change of person empties a disabled query that a page still shows", () => {
    const queryClient = new QueryClient();
    const queryKey = queryKeys.cloud.sharedWork();
    useWorkspaceStore.getState().setLastUserId("u-alice");
    const observer = new QueryObserver<string>(queryClient, { queryKey, queryFn: () => Promise.reject(new Error("only written")), enabled: false });
    const stop = observer.subscribe(() => undefined);
    try {
      queryClient.setQueryData(queryKey, "alice.pem is not saved");
      assert.equal(observer.getCurrentResult().data, "alice.pem is not saved");
      syncAuthIdentityToClientState({ signedIn: true, userId: "u-bob", activeWorkspaceId: "ws-bob" } as never, queryClient);
      assert.equal(observer.getCurrentResult().data, undefined);
    } finally {
      stop();
    }
  });

  it("isWorkspaceScopedQuery classifies drive/cloud/outcomes/workstreams/automations/flows as workspace-scoped", () => {
    assert.equal(isWorkspaceScopedQuery({ queryKey: queryKeys.drive.summary("c1") }), true);
    assert.equal(isWorkspaceScopedQuery({ queryKey: queryKeys.cloud.lists() }), true);
    assert.equal(isWorkspaceScopedQuery({ queryKey: queryKeys.outcomes.all }), true);
    assert.equal(isWorkspaceScopedQuery({ queryKey: queryKeys.workstreams.all }), true);
    assert.equal(isWorkspaceScopedQuery({ queryKey: queryKeys.automations.all }), true);
    assert.equal(isWorkspaceScopedQuery({ queryKey: queryKeys.flows.all }), true);
    assert.equal(isWorkspaceScopedQuery({ queryKey: ["workspaces", "ws-1", "members"] }), true);
    assert.equal(isWorkspaceScopedQuery({ queryKey: ["workspaces"] }), false);
    assert.equal(isWorkspaceScopedQuery({ queryKey: queryKeys.health() }), false);
    assert.equal(isWorkspaceScopedQuery({ queryKey: queryKeys.auth.me() }), false);
    assert.equal(isWorkspaceScopedQuery({ queryKey: queryKeys.auth.whoami() }), true);
  });
});
