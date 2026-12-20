import { afterEach, beforeEach, describe, expect, test } from "bun:test";
import * as React from "react";
import { flushSync } from "react-dom";
import { renderToStaticMarkup } from "react-dom/server";
import { MemoryRouter } from "react-router-dom";
import {
  CoreProvider,
  createDefaultQueryClient,
  createMemoryStorage,
  queryKeys,
  setCoreStorageAdapter,
  useComposerStore,
  useThreadInteractionStore,
  useThreadStreamStore,
  type BillingAccount,
  type ExecutionTarget,
  type PlatformAdapter,
  type QueuedMessage,
  type Thread,
  type ThreadDetail,
  type TurnAttachment,
  type TurnRecord,
} from "@ton618/core";
import { mountHeadless, useHeadlessReactRoot } from "@ton618/ui/lib/headless-react-root";
import { WebNavigationProvider } from "../navigation/web";
import { SideThreadView } from "../workspace-panel/side-thread-view";
import { useSideThreadSend } from "../workspace-panel/use-side-thread-send";
import { SteerQueue } from "./steer-queue";
import { useThreadSend } from "./use-thread-send";
import { useThreadSteerQueue } from "./use-thread-steer-queue";

useHeadlessReactRoot();

const PLATFORM: PlatformAdapter = {
  isDesktop: false,
  os: "web",
  apiBaseUrl: "http://127.0.0.1:1",
  wsBaseUrl: "ws://127.0.0.1:1",
  openExternal: () => undefined,
};

const origFetch = globalThis.fetch;

function jsonResponse(body: unknown, status = 200): Response {
  return new Response(JSON.stringify(body), {
    status,
    headers: { "Content-Type": "application/json" },
  });
}

function makeThread(patch: Partial<Thread> = {}): Thread {
  return {
    id: "th-1",
    code: "TH-1",
    title: "Test thread",
    targetId: "tgt-1",
    cwd: "/repo",
    harness: "claude-code",
    modelKey: "claude-sonnet-5-5",
    routeId: "official",
    effort: "high",
    status: "idle",
    lastActivityAt: "2026-12-20T10:00:00Z",
    createdAt: "2026-12-20T10:00:00Z",
    updatedAt: "2026-12-20T10:00:00Z",
    ...patch,
  } as Thread;
}

function makeDetail(thread: Thread, patch: Partial<ThreadDetail> = {}): ThreadDetail {
  return {
    thread,
    turns: [],
    blocks: [],
    latestSeq: 1,
    liveActive: false,
    ...patch,
  };
}

const wait = (ms: number) => new Promise((r) => setTimeout(r, ms));

describe("Send/steer UX regressions (TON-295, TON-293)", () => {
  const storage = createMemoryStorage();

  beforeEach(() => {
    setCoreStorageAdapter(storage);
    useComposerStore.getState().reset();
    useThreadInteractionStore.getState().reset();
    useThreadStreamStore.getState().reset();
  });

  afterEach(() => {
    globalThis.fetch = origFetch;
  });

  test("Workstream handleSteer preserves draft, attachments & planMode when funding gate blocks (TON-295)", () => {
    const requests: string[] = [];
    globalThis.fetch = (async (input: RequestInfo | URL) => {
      requests.push(String(input));
      return jsonResponse({});
    }) as typeof fetch;

    const queryClient = createDefaultQueryClient();
    const thread = makeThread({
      id: "th-ws",
      isCaptain: true,
      captainKind: "workstream",
      runOn: "cloud",
      status: "running",
    });
    const detail = makeDetail(thread, { liveActive: true, activeTurnId: "turn-other" });
    queryClient.setQueryData(queryKeys.threads.detail("th-ws"), detail);
    queryClient.setQueryData<BillingAccount>(queryKeys.billing.account(), {
      billingEnforced: true,
      stripeConfigured: true,
      outOfCredits: true,
      outOfCreditsPolicy: "block",
      balanceMicros: 0,
      planId: "free",
    } as BillingAccount);

    const img: TurnAttachment = { id: "img-1", kind: "image", name: "shot.png" };
    useComposerStore.getState().setModel("claude-sonnet-5-5", "official");
    useComposerStore.getState().setDraft("th-ws", "Don't lose my message");
    useComposerStore.getState().addAttachment(img, "th-ws");
    useComposerStore.getState().setPlanMode(true);

    let api: {
      handleSteer: ReturnType<typeof useThreadSteerQueue>["handleSteer"];
      fundingOpen: boolean;
    } | null = null;

    function Harness(): null {
      const send = useThreadSend({
        threadId: "th-ws",
        detail,
        targets: [] as ExecutionTarget[],
        activeTurnId: "turn-other",
        chatRoomViewerId: "u-me",
        questionRouting: { answerAsOther: false, submitText: () => false },
      });
      const steer = useThreadSteerQueue({
        threadId: "th-ws",
        detail,
        detailFetching: false,
        stream: undefined,
        activeTurnId: "turn-other",
        activeTurnOwner: "u-other",
        isStreaming: true,
        hasChatRoom: true,
        chatRoomViewerId: "u-me",
        questionRouting: { answerAsOther: false, submitText: () => false },
        sendMessage: send.sendMessage,
        restoreToComposer: send.restoreToComposer,
        enqueueLocalPending: send.enqueueLocalPending,
      });
      api = { handleSteer: steer.handleSteer, fundingOpen: send.fundingOpen };
      return null;
    }

    const root = mountHeadless(
      <CoreProvider
        platform={PLATFORM}
        storage={storage}
        queryClient={queryClient}
        autoConnectWorkspaceEvents={false}
      >
        <Harness />
      </CoreProvider>,
    );

    try {
      flushSync(() => {
        api!.handleSteer("Don't lose my message", {
          planMode: true,
          skills: [
            {
              name: "tdd",
              path: "/skills/tdd",
              description: "TDD skill",
              scope: "workspace",
              source: "local",
            },
          ],
        });
      });

      expect(api!.fundingOpen).toBe(true);
      expect(useComposerStore.getState().draftsByThread["th-ws"]).toBe("Don't lose my message");
      expect(useComposerStore.getState().attachmentsByThread["th-ws"]).toEqual([img]);
      expect(useComposerStore.getState().planMode).toBe(true);
      expect(requests.filter((u) => u.includes("/turns") || u.includes("/steer"))).toEqual([]);
    } finally {
      root.unmount();
    }
  });

  test("Workstream handleSteer passes upload + skill attachments once (no duplication) when funding passes (TON-295)", async () => {
    let sentBody: { message?: string; attachments?: TurnAttachment[] } | null = null;
    globalThis.fetch = (async (input: RequestInfo | URL, init?: RequestInit) => {
      const url = String(input);
      if (url.endsWith("/api/threads/th-ws/turns") && init?.method === "POST") {
        sentBody = JSON.parse(String(init.body));
        const queued: QueuedMessage = {
          id: "qm-1",
          threadId: "th-ws",
          senderUserId: "u-me",
          message: sentBody?.message ?? "",
          createdAt: "2026-12-20T10:01:00Z",
        };
        return jsonResponse({ queued }, 202);
      }
      return jsonResponse({});
    }) as typeof fetch;

    const queryClient = createDefaultQueryClient();
    const thread = makeThread({
      id: "th-ws",
      isCaptain: true,
      captainKind: "workstream",
      runOn: "cloud",
      status: "running",
    });
    const detail = makeDetail(thread, { liveActive: true, activeTurnId: "turn-other" });
    queryClient.setQueryData(queryKeys.threads.detail("th-ws"), detail);
    queryClient.setQueryData<BillingAccount>(queryKeys.billing.account(), {
      billingEnforced: false,
      outOfCredits: false,
      balanceMicros: 10_000_000,
      planId: "pro",
    } as BillingAccount);

    const img: TurnAttachment = { id: "img-1", kind: "image", name: "shot.png" };
    useComposerStore.getState().setModel("claude-sonnet-5-5", "official");
    useComposerStore.getState().setDraft("th-ws", "Queue this");
    useComposerStore.getState().addAttachment(img, "th-ws");

    let handleSteerFn: ReturnType<typeof useThreadSteerQueue>["handleSteer"] | null = null;
    function Harness(): null {
      const send = useThreadSend({
        threadId: "th-ws",
        detail,
        targets: [] as ExecutionTarget[],
        activeTurnId: "turn-other",
        chatRoomViewerId: "u-me",
        questionRouting: { answerAsOther: false, submitText: () => false },
      });
      const steer = useThreadSteerQueue({
        threadId: "th-ws",
        detail,
        detailFetching: false,
        stream: undefined,
        activeTurnId: "turn-other",
        activeTurnOwner: "u-other",
        isStreaming: true,
        hasChatRoom: true,
        chatRoomViewerId: "u-me",
        questionRouting: { answerAsOther: false, submitText: () => false },
        sendMessage: send.sendMessage,
        restoreToComposer: send.restoreToComposer,
        enqueueLocalPending: send.enqueueLocalPending,
      });
      handleSteerFn = steer.handleSteer;
      return null;
    }

    const root = mountHeadless(
      <CoreProvider
        platform={PLATFORM}
        storage={storage}
        queryClient={queryClient}
        autoConnectWorkspaceEvents={false}
      >
        <Harness />
      </CoreProvider>,
    );

    try {
      flushSync(() => {
        handleSteerFn!("Queue this", {
          planMode: false,
          skills: [
            {
              name: "tdd",
              path: "/skills/tdd",
              description: "TDD skill",
              scope: "workspace",
              source: "local",
            },
          ],
        });
      });
      await wait(40);

      expect(sentBody).not.toBeNull();
      expect(sentBody!.message).toBe("Queue this");
      expect(sentBody!.attachments?.map((a) => a.id)).toEqual(["img-1", "skill:tdd"]);
      expect(useComposerStore.getState().draftsByThread["th-ws"]).toBeUndefined();
      expect(useComposerStore.getState().attachmentsByThread["th-ws"]).toBeUndefined();
      expect(
        queryClient.getQueryData<ThreadDetail>(queryKeys.threads.detail("th-ws"))?.queuedMessages?.[0]?.id,
      ).toBe("qm-1");
    } finally {
      root.unmount();
    }
  });

  test("flushLocalQueued handles isQueuedSendResponse by recording queued message in ThreadDetail instead of dropping it (TON-295)", async () => {
    const serverQueued: QueuedMessage = {
      id: "qm-flushed",
      threadId: "th-ws",
      senderUserId: "u-me",
      message: "Held locally then queued",
      createdAt: "2026-12-20T10:02:00Z",
    };
    globalThis.fetch = (async (input: RequestInfo | URL, init?: RequestInit) => {
      const url = String(input);
      if (url.endsWith("/api/threads/th-ws/turns") && init?.method === "POST") {
        return jsonResponse({ queued: serverQueued }, 202);
      }
      return jsonResponse({});
    }) as typeof fetch;

    const queryClient = createDefaultQueryClient();
    const thread = makeThread({ id: "th-ws", isCaptain: true, captainKind: "workstream" });
    const detail = makeDetail(thread, { queuedMessages: [] });
    queryClient.setQueryData(queryKeys.threads.detail("th-ws"), detail);
    useThreadStreamStore.getState().hydrate("th-ws", detail);

    let handleSendNow: ReturnType<typeof useThreadSteerQueue>["handleSendNowQueued"] | null = null;
    function Harness(): null {
      const stream = useThreadStreamStore((s) => s.threads["th-ws"]);
      const steer = useThreadSteerQueue({
        threadId: "th-ws",
        detail,
        detailFetching: false,
        stream,
        activeTurnId: null,
        activeTurnOwner: undefined,
        isStreaming: false,
        hasChatRoom: true,
        chatRoomViewerId: "u-me",
        questionRouting: { answerAsOther: false, submitText: () => false },
        sendMessage: () => undefined,
        restoreToComposer: () => undefined,
        enqueueLocalPending: () => undefined,
      });
      handleSendNow = steer.handleSendNowQueued;
      return null;
    }

    const root = mountHeadless(
      <CoreProvider
        platform={PLATFORM}
        storage={storage}
        queryClient={queryClient}
        autoConnectWorkspaceEvents={false}
      >
        <Harness />
      </CoreProvider>,
    );

    try {
      const localItem = {
        id: "local-1",
        text: "Held locally then queued",
        turnId: null,
        baseline: 0,
        status: "queued" as const,
        localOnly: true,
        createdAt: Date.now(),
      };
      flushSync(() => {
        useThreadInteractionStore.getState().enqueueSteer("th-ws", localItem);
      });
      await handleSendNow!(localItem);
      await wait(40);

      expect(useThreadInteractionStore.getState().steerQueueByThread["th-ws"]).toBeUndefined();
      const updated = queryClient.getQueryData<ThreadDetail>(queryKeys.threads.detail("th-ws"));
      expect(updated?.queuedMessages?.map((q) => q.id)).toEqual(["qm-flushed"]);
    } finally {
      root.unmount();
    }
  });

  test("useSideThreadSend preserves optimistic steers, steered/queued POST /turns responses, own model settings & fast WS completion (TON-295, TON-293)", async () => {
    const steerPosts: string[] = [];
    const turnBodies: Array<{ modelKey?: string; routeId?: string; message?: string }> = [];
    let turnResponseMode: "steered" | "queued" | "turn" = "steered";
    let resolveTurnPost: ((res: Response) => void) | null = null;

    globalThis.fetch = (async (input: RequestInfo | URL, init?: RequestInit) => {
      const url = String(input);
      if (url.endsWith("/api/threads/th-side/steer") && init?.method === "POST") {
        const body = JSON.parse(String(init.body)) as { text: string };
        steerPosts.push(body.text);
        return jsonResponse({ steerId: "st-side-1", turnId: "turn-live", status: "queued" }, 202);
      }
      if (url.endsWith("/api/threads/th-side/turns") && init?.method === "POST") {
        turnBodies.push(JSON.parse(String(init.body)));
        if (turnResponseMode === "steered") {
          return jsonResponse(
            { steered: true, steerId: "st-race", turnId: "turn-live", status: "queued" },
            202,
          );
        }
        if (turnResponseMode === "queued") {
          return jsonResponse(
            {
              queued: {
                id: "qm-side-1",
                threadId: "th-side",
                senderUserId: "u-1",
                message: "Queued side message",
                createdAt: "2026-12-20T10:03:00Z",
              },
            },
            202,
          );
        }
        return new Promise<Response>((resolve) => {
          resolveTurnPost = resolve;
        });
      }
      return jsonResponse({});
    }) as typeof fetch;

    const queryClient = createDefaultQueryClient();
    const sideThread = makeThread({
      id: "th-side",
      parentThreadId: "th-main",
      modelKey: "side-model",
      routeId: "side-route",
      status: "running",
    });
    const liveTurn: TurnRecord = {
      id: "turn-live",
      threadId: "th-side",
      userMessage: "Initial side question",
      harness: "claude-code",
      modelKey: "side-model",
      routeId: "side-route",
      status: "running",
      startedAt: "2026-12-20T10:00:00Z",
    };
    const detail = makeDetail(sideThread, {
      liveActive: true,
      activeTurnId: "turn-live",
      turns: [liveTurn],
    });
    queryClient.setQueryData(queryKeys.threads.detail("th-side"), detail);
    useThreadStreamStore.getState().hydrate("th-side", detail);
    // Main thread has a different model; SideThreadView must keep its own!
    useComposerStore.getState().setModel("main-model", "main-route");

    let ctrl: ReturnType<typeof useSideThreadSend> | null = null;
    function Harness(): null {
      const stream = useThreadStreamStore((s) => s.threads["th-side"]);
      const activeTurnId = stream?.activeTurnId ?? null;
      const isStreaming = Boolean(activeTurnId);
      ctrl = useSideThreadSend({
        sideThreadId: "th-side",
        thread: sideThread,
        detail,
        detailFetching: false,
        stream,
        activeTurnId,
        isStreaming,
        modelKey: "side-model",
        routeId: "side-route",
        effort: "high",
        fastMode: false,
      });
      return null;
    }

    const root = mountHeadless(
      <CoreProvider
        platform={PLATFORM}
        storage={storage}
        queryClient={queryClient}
        autoConnectWorkspaceEvents={false}
      >
        <Harness />
      </CoreProvider>,
    );

    try {
      // 1. Steer while streaming -> immediately enqueues visible SteerQueue row and posts /steer.
      useComposerStore.getState().setDraft("th-side", "Live side steer");
      flushSync(() => {
        ctrl!.steer.handleSteer("Live side steer");
      });
      expect(ctrl!.steer.steerQueue.length).toBe(1);
      expect(ctrl!.steer.steerQueue[0]?.text).toBe("Live side steer");
      expect(ctrl!.steer.steerQueue[0]?.status).toBe("sending");
      const queueHtml = renderToStaticMarkup(
        <SteerQueue
          items={ctrl!.steer.steerQueue}
          onEdit={ctrl!.steer.handleEditQueued}
          onSendNow={ctrl!.steer.handleSendNowQueued}
          onRemove={ctrl!.steer.handleRemoveQueued}
        />,
      );
      expect(queueHtml).toContain('data-slot="steer-queue"');
      expect(queueHtml).toContain("Live side steer");
      await wait(40);
      expect(steerPosts).toEqual(["Live side steer"]);
      expect(useThreadInteractionStore.getState().steerQueueByThread["th-side"]?.[0]?.steerId).toBe(
        "st-side-1",
      );
      expect(useThreadInteractionStore.getState().steerQueueByThread["th-side"]?.[0]?.status).toBe(
        "queued",
      );

      // 2. Race: handleSubmit sends POST /turns which returns isSteeredTurnResponse -> stays visible in SteerQueue!
      useThreadInteractionStore.getState().clearThreadInteractions("th-side");
      turnResponseMode = "steered";
      flushSync(() => {
        ctrl!.handleSubmit("Raced steer");
      });
      await wait(40);
      expect(useThreadInteractionStore.getState().steerQueueByThread["th-side"]?.[0]?.text).toBe(
        "Raced steer",
      );
      expect(useThreadInteractionStore.getState().steerQueueByThread["th-side"]?.[0]?.steerId).toBe(
        "st-race",
      );
      expect(turnBodies[0]?.modelKey).toBe("side-model");
      expect(turnBodies[0]?.routeId).toBe("side-route");

      // 3. handleSubmit receiving isQueuedSendResponse -> recorded in ThreadDetail.queuedMessages (never dropped!).
      turnResponseMode = "queued";
      flushSync(() => {
        ctrl!.handleSubmit("Queued side message");
      });
      await wait(40);
      const cachedDetail = queryClient.getQueryData<ThreadDetail>(queryKeys.threads.detail("th-side"));
      expect(cachedDetail?.queuedMessages?.map((q) => q.id)).toEqual(["qm-side-1"]);

      // 4. Local steer flush uses side thread's OWN model/route (never main-model).
      useThreadStreamStore.getState().applyEvent("th-side", 2, "2026-12-20T10:01:00Z", {
        type: "turn_completed",
        turnId: "turn-live",
      });
      useThreadInteractionStore.getState().clearThreadInteractions("th-side");
      const localRow = {
        id: "local-side-1",
        text: "Flush with side model",
        turnId: null,
        baseline: 0,
        status: "queued" as const,
        localOnly: true,
        createdAt: Date.now(),
      };
      flushSync(() => {
        useThreadInteractionStore.getState().enqueueSteer("th-side", localRow);
      });
      await ctrl!.steer.handleSendNowQueued(localRow);
      await wait(40);
      expect(turnBodies[turnBodies.length - 1]?.modelKey).toBe("side-model");
      expect(turnBodies[turnBodies.length - 1]?.routeId).toBe("side-route");

      // 5. Fast WS turn_completed arrives BEFORE POST /turns resolves -> NOT stuck streaming (TON-293)!
      turnResponseMode = "turn";
      flushSync(() => {
        ctrl!.handleSubmit("Fast turn");
      });
      await wait(20);
      expect(resolveTurnPost).not.toBeNull();

      flushSync(() => {
        useThreadStreamStore.getState().applyEvent("th-side", 3, "2026-12-20T10:04:00Z", {
          type: "turn_started",
          turnId: "turn-fast",
          userMessage: "Fast turn",
        });
        useThreadStreamStore.getState().applyEvent("th-side", 4, "2026-12-20T10:04:01Z", {
          type: "turn_completed",
          turnId: "turn-fast",
          durationMs: 1000,
        });
      });

      resolveTurnPost!(
        jsonResponse({
          id: "turn-fast",
          threadId: "th-side",
          userMessage: "Fast turn",
          harness: "claude-code",
          modelKey: "side-model",
          routeId: "side-route",
          status: "running",
          startedAt: "2026-12-20T10:04:00Z",
        }),
      );
      await wait(40);

      const finalStream = useThreadStreamStore.getState().threads["th-side"]!;
      expect(finalStream.turnsById["turn-fast"]?.status).toBe("completed");
      expect(finalStream.activeTurnId).toBeNull();
      expect(finalStream.status).toBe("idle");
    } finally {
      root.unmount();
    }
  });

  test("SideThreadView renders QueuedMessages in markup when server-queued messages exist (TON-295)", () => {
    // Provide minimal window.history for WebNavigationProvider during SSR render inside this headless test file.
    const g = globalThis as { window?: { history?: { length: number } } };
    const prevHistory = g.window?.history;
    if (g.window && !g.window.history) g.window.history = { length: 1 };

    try {
      const queryClient = createDefaultQueryClient();
      const sideThread = makeThread({ id: "th-side-ssr", parentThreadId: "th-main" });
      queryClient.setQueryData(
        queryKeys.threads.detail("th-side-ssr"),
        makeDetail(sideThread, {
          queuedMessages: [
            {
              id: "qm-ssr",
              threadId: "th-side-ssr",
              senderUserId: "u-1",
              message: "Visible queued side msg",
              createdAt: "2026-12-20T10:03:00Z",
            },
          ],
        }),
      );

      const html = renderToStaticMarkup(
        <CoreProvider
          platform={PLATFORM}
          storage={storage}
          queryClient={queryClient}
          autoConnectWorkspaceEvents={false}
        >
          <MemoryRouter>
            <WebNavigationProvider>
              <SideThreadView sideThreadId="th-side-ssr" parent={makeThread({ id: "th-main" })} />
            </WebNavigationProvider>
          </MemoryRouter>
        </CoreProvider>,
      );

      expect(html).toContain('data-slot="workstream-queue"');
      expect(html).toContain("Visible queued side msg");
    } finally {
      if (g.window) {
        if (prevHistory === undefined) delete g.window.history;
        else g.window.history = prevHistory;
      }
    }
  });
});
