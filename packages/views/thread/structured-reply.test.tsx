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
  type AuthMe,
  type ExecutionTarget,
  type PlatformAdapter,
  type SteerBlock,
  type Thread,
  type ThreadDetail,
  type TurnReplyRef,
} from "@ton618/core";
import { TooltipProvider } from "@ton618/ui";
import { mountHeadless, useHeadlessReactRoot } from "@ton618/ui/lib/headless-react-root";
import { ComposerCard } from "../composer/composer-card";
import {
  formatReplyPreview,
  useComposerFocusEffect,
  requestFocusComposer,
} from "../composer/composer-reply-banner";
import { WebNavigationProvider } from "../navigation/web";
import { ChatRoomContext, type ChatRoom } from "../workstreams/chat-presentation";
import { WorkstreamHumanTurnRow } from "../workstreams/workstream-message-row";
import { ChatMessageActions } from "./chat-message-actions";
import { TurnReplyHeader } from "./turn-reply-header";
import { TurnSteerBlockRow } from "./turn-steer-row";
import { useThreadSend } from "./use-thread-send";
import { useThreadSteerQueue } from "./use-thread-steer-queue";

const PLATFORM: PlatformAdapter = {
  isDesktop: false,
  os: "web",
  apiBaseUrl: "http://127.0.0.1:1",
  wsBaseUrl: "ws://127.0.0.1:1",
  openExternal: () => undefined,
};

const VIEWER: AuthMe = {
  kind: "user",
  workspaceId: "ws-1",
  activeWorkspaceId: "ws-1",
  userId: "u-ana",
  name: "Ana Ruiz",
  role: "owner",
  signedIn: true,
};

const ROOM: ChatRoom = {
  members: [
    { userId: "u-ana", name: "Ana Ruiz", owner: true },
    { userId: "u-ben", name: "Ben Okafor" },
  ],
  viewerId: "u-ana",
  captain: { id: "bot-aaa", name: "aaa" },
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
    id: "bot-aaa",
    code: "TH-10",
    title: "aaa",
    isCaptain: true,
    targetId: "tgt-1",
    cwd: "/repo",
    harness: "claude-code",
    modelKey: "claude-sonnet-5-5",
    routeId: "official",
    effort: "high",
    status: "idle",
    lastActivityAt: "2026-12-21T10:00:00Z",
    createdAt: "2026-12-21T10:00:00Z",
    updatedAt: "2026-12-21T10:00:00Z",
    ...patch,
  } as Thread;
}

function renderSSR(element: React.ReactElement): string {
  const qc = createDefaultQueryClient();
  qc.setQueryData(queryKeys.auth.me(), VIEWER);
  qc.setQueryData(queryKeys.models.all, []);
  return renderToStaticMarkup(
    <MemoryRouter>
      <WebNavigationProvider>
        <CoreProvider platform={PLATFORM} queryClient={qc} autoConnectWorkspaceEvents={false}>
          <TooltipProvider>
            <ChatRoomContext.Provider value={ROOM}>{element}</ChatRoomContext.Provider>
          </TooltipProvider>
        </CoreProvider>
      </WebNavigationProvider>
    </MemoryRouter>,
  );
}

describe("Structured Reply UX markup & formatting (TON-316)", () => {
  const storage = createMemoryStorage();

  beforeEach(() => {
    setCoreStorageAdapter(storage);
    useComposerStore.getState().reset();
    useThreadInteractionStore.getState().reset();
    useThreadStreamStore.getState().reset();
  });

  test("formatReplyPreview strips markdown, collapses whitespace, preserves CJK/emoji safely, and falls back", () => {
    expect(
      formatReplyPreview(
        "## Heading\n> **TON-5** `bash` & [docs](https://example.com)\n```ts\nconst x = 1\n```",
      ),
    ).toBe("Heading TON-5 bash & docs const x = 1");

    const cjkEmoji = "冒烟测试🎉".repeat(80);
    const clamped = formatReplyPreview(cjkEmoji);
    expect(Array.from(clamped).length).toBe(240);
    expect(clamped.endsWith("\uD83C")).toBe(false);

    expect(formatReplyPreview("   \n  ", "Attachment")).toBe("Attachment");
  });

  test("ComposerCard wraps in soft gray Reply shell with right-edge fade only when replyTo is active", () => {
    const noop = () => {};
    const baseProps = {
      threadId: "bot-aaa",
      draftKey: "bot-aaa",
      onSubmit: noop,
      harness: "claude-code" as const,
      onHarnessChange: noop,
      modelKey: "claude-sonnet-5-5",
      routeId: "official",
      onSelectModel: noop,
      effort: "high" as const,
      onEffortChange: noop,
      fastMode: false,
      onFastModeChange: noop,
      planMode: false,
      onPlanModeChange: noop,
    };

    const plainHtml = renderSSR(<ComposerCard {...baseProps} />);
    expect(plainHtml).toContain('data-slot="composer-card"');
    expect(plainHtml).not.toContain('data-slot="composer-reply-shell"');

    const longRef: TurnReplyRef = {
      turnId: "turn-42",
      messageKey: "assistant",
      senderName: "aaa",
      preview:
        "Smoke test: tool calls and Go toolchain on... 冒烟测试过了，全绿：bash、read、写读 scratch 文件、git log",
    };

    const replyHtml = renderSSR(<ComposerCard {...baseProps} replyTo={longRef} />);
    expect(replyHtml).toContain('data-slot="composer-reply-shell"');
    expect(replyHtml).toContain('data-slot="composer-reply-banner"');
    expect(replyHtml).toContain("Replying to");
    expect(replyHtml).toContain("冒烟测试过了");
    expect(replyHtml).toContain('aria-label="Cancel reply"');
    expect(replyHtml).toContain('data-faded="true"');
    // Banner renders directly above composer-card inside the outer gray shell
    expect(replyHtml.indexOf('data-slot="composer-reply-shell"')).toBeLessThan(
      replyHtml.indexOf('data-slot="composer-reply-banner"'),
    );
    expect(replyHtml.indexOf('data-slot="composer-reply-banner"')).toBeLessThan(
      replyHtml.indexOf('data-slot="composer-card"'),
    );
  });

  test("ChatMessageActions hides Reply on optimistic turns and readOnly threads", () => {
    const normalHtml = renderSSR(
      <ChatMessageActions
        threadId="bot-aaa"
        turnId="turn-42"
        messageKey="assistant"
        text="hello"
        senderName="aaa"
      />,
    );
    expect(normalHtml).toContain('aria-label="Reply to message"');

    const optHtml = renderSSR(
      <ChatMessageActions
        threadId="bot-aaa"
        turnId="optimistic-1"
        messageKey="user"
        text="hello"
        isMine
      />,
    );
    expect(optHtml).not.toContain('aria-label="Reply to message"');

    const roHtml = renderSSR(
      <ChatMessageActions
        threadId="bot-aaa"
        turnId="turn-42"
        messageKey="assistant"
        text="hello"
        readOnly
      />,
    );
    expect(roHtml).not.toContain('aria-label="Reply to message"');
  });

  test("TurnReplyHeader renders above own (right-aligned) and teammate (left-aligned) bubbles outside chat-bubble-anchor, and on steer rows", () => {
    const replyTo: TurnReplyRef = {
      turnId: "turn-9",
      messageKey: "assistant",
      senderName: "aaa",
      preview:
        "TON-5 冒烟测试过了，全绿：bash、read、写读 scratch 文件、git log、cd server && go build ./internal/kv/",
    };

    const ownHtml = renderSSR(
      <WorkstreamHumanTurnRow
        person={{ userId: "u-ana", name: "Ana Ruiz", isYou: true }}
        meta={{ captainWorking: false, showThinkingLine: false, showInlineThinking: false }}
        threadId="bot-aaa"
        turnId="turn-10"
        turnStatus="completed"
        text="cool"
        replyTo={replyTo}
        readOnly={false}
        onEdit={() => {}}
        blocks={[]}
        captainName="aaa"
        outcomeCommand={false}
      >
        <p>cool</p>
      </WorkstreamHumanTurnRow>,
    );

    expect(ownHtml).toContain('data-slot="turn-reply-header"');
    expect(ownHtml).toContain('data-reply-turn-id="turn-9"');
    expect(ownHtml).toContain('data-align="end"');
    expect(ownHtml).toContain("aaa");
    expect(ownHtml).toContain("TON-5 冒烟测试过了");
    expect(ownHtml.indexOf('data-slot="turn-reply-header"')).toBeLessThan(
      ownHtml.indexOf('data-slot="chat-bubble-anchor"'),
    );

    const teammateHtml = renderSSR(
      <WorkstreamHumanTurnRow
        person={{ userId: "u-ben", name: "Ben Okafor", isYou: false }}
        meta={{ captainWorking: false, showThinkingLine: false, showInlineThinking: false }}
        threadId="bot-aaa"
        turnId="turn-11"
        turnStatus="completed"
        text="agreed"
        replyTo={replyTo}
        readOnly={false}
        onEdit={() => {}}
        blocks={[]}
        captainName="aaa"
        outcomeCommand={false}
      >
        <p>agreed</p>
      </WorkstreamHumanTurnRow>,
    );
    expect(teammateHtml).toContain('data-align="start"');

    const shortHtml = renderToStaticMarkup(
      <TurnReplyHeader
        threadId="bot-aaa"
        replyTo={{ turnId: "turn-2", senderName: "aaa", preview: "ok" }}
        align="end"
      />,
    );
    expect(shortHtml).not.toContain('data-faded="true"');

    const steer: SteerBlock = {
      id: "steer-s1",
      turnId: "turn-10",
      seq: 5,
      kind: "steer",
      steerId: "s1",
      text: "one more check",
      steerText: "one more check",
      replyTo,
      createdAt: "2026-12-21T10:01:00Z",
      updatedAt: "2026-12-21T10:01:00Z",
    };
    const steerHtml = renderToStaticMarkup(
      <TurnSteerBlockRow
        steer={steer}
        threadId="bot-aaa"
        turnId="turn-10"
        turnStatus="running"
        isActiveTurn
        steerKeysAtMount={new Set()}
        room={ROOM}
        chatSender={{ userId: "u-ana", name: "Ana Ruiz", isYou: true }}
        onOpenDrivePath={() => {}}
      />,
    );
    expect(steerHtml).toContain('data-slot="turn-reply-header"');
    expect(steerHtml).toContain('data-reply-turn-id="turn-9"');
  });
});

describe("Structured Reply send, steer & composer focus hooks (TON-316)", () => {
  useHeadlessReactRoot();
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

  test("useThreadSend sends replyTo in POST /turns, paints optimistic turn with replyTo, and clears composer replyTo", async () => {
    const sentBodies: Record<string, unknown>[] = [];
    globalThis.fetch = (async (input: RequestInfo | URL, init?: RequestInit) => {
      const url = typeof input === "string" ? input : input instanceof URL ? input.href : input.url;
      if (url.includes("/turns") && init?.method === "POST") {
        const body = JSON.parse(String(init.body ?? "{}")) as Record<string, unknown>;
        sentBodies.push(body);
        return jsonResponse(
          {
            id: "turn-real-2",
            threadId: "bot-aaa",
            turnIndex: 2,
            userMessage: body.message,
            replyTo: body.replyTo,
            harness: "claude-code",
            modelKey: "claude-sonnet-5-5",
            routeId: "byok-1",
            status: "running",
            startedAt: "2026-12-21T10:05:00Z",
          },
          201,
        );
      }
      return jsonResponse({});
    }) as typeof fetch;

    const qc = createDefaultQueryClient();
    const thread = makeThread();
    const detail: ThreadDetail = {
      thread,
      turns: [],
      blocks: [],
      latestSeq: 1,
      liveActive: false,
    };
    const targets: ExecutionTarget[] = [
      {
        id: "tgt-1",
        nodeId: "node-1",
        name: "Mac",
        kind: "local",
        status: "online",
        harnesses: [],
        createdAt: "2026-12-21T00:00:00Z",
        updatedAt: "2026-12-21T00:00:00Z",
      },
    ];

    const replyTo: TurnReplyRef = {
      turnId: "turn-1",
      messageKey: "assistant",
      senderName: "aaa",
      preview: "TON-5 smoke passed",
    };
    useComposerStore.getState().setModel("claude-sonnet-5-5", "byok-1");
    useComposerStore.getState().setDraft("bot-aaa", "cool");
    useComposerStore.getState().setReplyTo("bot-aaa", replyTo);

    let sendApi: ReturnType<typeof useThreadSend> | null = null;
    function Harness(): null {
      sendApi = useThreadSend({
        threadId: "bot-aaa",
        detail,
        targets,
        activeTurnId: null,
        chatRoomViewerId: "u-ana",
        questionRouting: { answerAsOther: false, submitText: () => false },
      });
      return null;
    }

    const root = mountHeadless(
      <CoreProvider
        platform={PLATFORM}
        storage={storage}
        queryClient={qc}
        autoConnectWorkspaceEvents={false}
      >
        <Harness />
      </CoreProvider>,
    );

    try {
      flushSync(() => {
        sendApi!.handleSend("cool");
      });

      expect(useComposerStore.getState().draftsByThread["bot-aaa"]).toBeUndefined();
      expect(useComposerStore.getState().replyToByThread["bot-aaa"]).toBeUndefined();
      const stream = useThreadStreamStore.getState().threads["bot-aaa"];
      const optId = stream?.turnOrder[0];
      expect(optId?.startsWith("optimistic-")).toBe(true);
      expect(stream?.turnsById[optId!]?.replyTo).toEqual(replyTo);

      await new Promise((r) => setTimeout(r, 30));

      expect(sentBodies.length).toBe(1);
      expect(sentBodies[0]?.message).toBe("cool");
      expect(sentBodies[0]?.replyTo).toEqual(replyTo);
      expect(useThreadStreamStore.getState().threads["bot-aaa"]?.turnsById["turn-real-2"]?.replyTo).toEqual(
        replyTo,
      );
    } finally {
      flushSync(() => root.unmount());
    }
  });

  test("useThreadSteerQueue sends replyTo in POST /steer and clears composer replyTo", async () => {
    const steerBodies: Record<string, unknown>[] = [];
    globalThis.fetch = (async (input: RequestInfo | URL, init?: RequestInit) => {
      const url = typeof input === "string" ? input : input instanceof URL ? input.href : input.url;
      if (url.includes("/steer") && init?.method === "POST") {
        const body = JSON.parse(String(init.body ?? "{}")) as Record<string, unknown>;
        steerBodies.push(body);
        return jsonResponse({ steerId: "st-9", turnId: "turn-live", status: "queued" }, 200);
      }
      return jsonResponse({});
    }) as typeof fetch;

    const qc = createDefaultQueryClient();
    const thread = makeThread({ status: "running" });
    const detail: ThreadDetail = {
      thread,
      turns: [],
      blocks: [],
      latestSeq: 1,
      liveActive: true,
      activeTurnId: "turn-live",
    };

    const replyTo: TurnReplyRef = {
      turnId: "turn-1",
      messageKey: "assistant",
      senderName: "aaa",
      preview: "Earlier answer",
    };
    useComposerStore.getState().setModel("claude-sonnet-5-5", "byok-1");
    useComposerStore.getState().setDraft("bot-aaa", "also verify");
    useComposerStore.getState().setReplyTo("bot-aaa", replyTo);

    let steerApi: ReturnType<typeof useThreadSteerQueue> | null = null;
    function Harness(): null {
      const send = useThreadSend({
        threadId: "bot-aaa",
        detail,
        targets: [],
        activeTurnId: "turn-live",
        chatRoomViewerId: "u-ana",
        questionRouting: { answerAsOther: false, submitText: () => false },
      });
      steerApi = useThreadSteerQueue({
        threadId: "bot-aaa",
        detail,
        detailFetching: false,
        stream: undefined,
        activeTurnId: "turn-live",
        activeTurnOwner: "u-ana",
        isStreaming: true,
        hasChatRoom: true,
        chatRoomViewerId: "u-ana",
        questionRouting: { answerAsOther: false, submitText: () => false },
        sendMessage: send.sendMessage,
        restoreToComposer: send.restoreToComposer,
        enqueueLocalPending: send.enqueueLocalPending,
      });
      return null;
    }

    const root = mountHeadless(
      <CoreProvider
        platform={PLATFORM}
        storage={storage}
        queryClient={qc}
        autoConnectWorkspaceEvents={false}
      >
        <Harness />
      </CoreProvider>,
    );

    try {
      flushSync(() => {
        steerApi!.handleSteer("also verify");
      });

      expect(useComposerStore.getState().replyToByThread["bot-aaa"]).toBeUndefined();
      await new Promise((r) => setTimeout(r, 30));

      expect(steerBodies.length).toBe(1);
      expect(steerBodies[0]?.text).toBe("also verify");
      expect(steerBodies[0]?.replyTo).toEqual(replyTo);
    } finally {
      flushSync(() => root.unmount());
    }
  });

  test("useComposerFocusEffect focuses textarea and moves caret to end on requestFocusComposer", async () => {
    let focused = false;
    let range = null as [number, number] | null;
    const fakeTextarea = {
      value: "existing",
      focus: () => {
        focused = true;
      },
      setSelectionRange: (s: number, e: number) => {
        range = [s, e];
      },
    } as unknown as HTMLTextAreaElement;

    function FocusHarness(): null {
      const ref = React.useRef<HTMLTextAreaElement | null>(fakeTextarea);
      useComposerFocusEffect("bot-aaa", ref);
      return null;
    }

    const root = mountHeadless(<FocusHarness />);
    try {
      requestFocusComposer("other-thread");
      await new Promise((r) => setTimeout(r, 30));
      expect(focused).toBe(false);

      requestFocusComposer("bot-aaa");
      await new Promise((r) => setTimeout(r, 30));
      expect(focused).toBe(true);
      expect(range).toEqual([8, 8]);
    } finally {
      flushSync(() => root.unmount());
    }
  });
});
