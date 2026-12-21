import { describe, expect, test } from "bun:test";
import * as React from "react";
import { renderToStaticMarkup } from "react-dom/server";
import { MemoryRouter } from "react-router-dom";
import {
  CoreProvider,
  queryKeys,
  useCore,
  usesChatLayout,
  type AuthMe,
  type ChatBlock,
  type PlatformAdapter,
  type Project,
  type Thread,
  type ThreadContextUsage,
  type TurnRecord,
  type WorkstreamDetail,
  type WorkstreamMember,
} from "@ton618/core";
import { Dialog, TooltipProvider } from "@ton618/ui";
import { CaptainForm } from "../captains/captain-dialog";
import { ComposerCard } from "../composer/composer-card";
import { WebNavigationProvider } from "../navigation/web";
import { ComposerFooterStrip } from "../thread/composer-footer-strip";
import { ThreadTopBarActions } from "../thread/thread-actions-menu";
import { ThreadUsagePopover } from "../thread/thread-usage-popover";
import { TurnView } from "../thread/turn-view";
import {
  ChatCaptainColumn,
  ChatHumanMessage,
  ChatRoomContext,
  ChatThinkingInline,
  ChatThinkingLine,
  chatBubbleClass,
  type ChatRoom,
} from "./chat-presentation";
import { useWorkstreamChatRoom } from "./use-chat-room";
import { deriveWorkstreamTurnMeta } from "./workstream-message-row";
import { NewWorkstreamForm } from "./new-workstream-dialog";
import { WorkstreamHeaderPeople } from "./workstream-header-people";
import { MemberSearchList } from "./workstream-members";
import { WorkstreamOverviewHeader } from "./workstream-overview";

const STUB_PLATFORM: PlatformAdapter = {
  isDesktop: false,
  os: "web",
  apiBaseUrl: "http://127.0.0.1:18618",
  wsBaseUrl: "ws://127.0.0.1:18618",
  openExternal: () => undefined,
};

const WS_ID = "ws-v3";

const FIVE_MEMBERS: WorkstreamMember[] = [
  { userId: "u-ana", name: "Ana Ruiz", owner: true },
  { userId: "u-ben", name: "Ben Okafor" },
  { userId: "u-chi", name: "Chi Nguyen" },
  { userId: "u-dee", name: "Dee Park" },
  { userId: "u-eli", name: "Eli Chen" },
];

const WORKSTREAM_DETAIL: WorkstreamDetail = {
  id: "bot-ws-1",
  workspaceId: WS_ID,
  targetId: "cloud",
  cwd: "/workspace",
  title: "Billing v2",
  status: "idle",
  harness: "claude-code",
  modelKey: "claude-opus-5-5",
  routeId: "default",
  effort: "xhigh",
  createdByUserId: "u-ana",
  createdAt: "2026-12-20T09:00:00Z",
  updatedAt: "2026-12-20T10:00:00Z",
  lastActivityAt: "2026-12-20T10:00:00Z",
  crewCount: 0,
  openCrewCount: 0,
  needsYou: false,
  cloudAvailable: true,
  members: FIVE_MEMBERS,
  canManageMembers: true,
  chat: { available: true, provider: "lark", name: "" },
};

const WORKSTREAM_THREAD: Thread = {
  id: "bot-ws-1",
  workspaceId: WS_ID,
  targetId: "cloud",
  runOn: "cloud",
  cwd: "/workspace",
  title: "Billing v2",
  isCaptain: true,
  captainKind: "workstream",
  harness: "claude-code",
  modelKey: "claude-opus-5-5",
  routeId: "default",
  effort: "xhigh",
  status: "idle",
  createdByUserId: "u-ana",
  visibility: "private",
  createdAt: "2026-12-20T09:00:00Z",
  updatedAt: "2026-12-20T10:00:00Z",
  lastActivityAt: "2026-12-20T10:00:00Z",
};

const PERSONAL_CAPTAIN_THREAD: Thread = {
  ...WORKSTREAM_THREAD,
  id: "bot-personal-1",
  title: "Personal Captain",
  captainKind: undefined,
  runOn: undefined,
  targetId: "local",
};

const REGULAR_THREAD: Thread = {
  ...PERSONAL_CAPTAIN_THREAD,
  id: "th-regular-1",
  title: "Regular Thread",
  isCaptain: false,
};

const SAMPLE_CONTEXT = (threadId: string): ThreadContextUsage => ({
  threadId,
  harness: "claude-code",
  source: "harness",
  usedTokens: 52_000,
  maxTokens: 200_000,
  percent: 26,
  categories: [],
  updatedAt: "2026-12-20T10:00:00Z",
});

const SAMPLE_USAGE = {
  totalTokens: 192_300,
  totalCostUsd: 0.57,
  inputTokens: 40_000,
  outputTokens: 12_300,
  cacheReadTokens: 130_000,
  cacheWriteTokens: 10_000,
  reasoningTokens: 0,
  turnCount: 3,
  byModel: [],
};

const PROJECTS: Project[] = [
  {
    id: "proj-uuid-1234",
    workspaceId: WS_ID,
    name: "ton618",
    targetId: "local",
    cwd: "/repo/ton618",
    createdAt: "2026-12-01T00:00:00Z",
    updatedAt: "2026-12-01T00:00:00Z",
  },
];

const VIEWER: AuthMe = {
  kind: "user",
  workspaceId: WS_ID,
  activeWorkspaceId: WS_ID,
  userId: "u-ana",
  name: "Ana Ruiz",
  role: "owner",
  signedIn: true,
};

function Seed({ entries }: { entries: Array<[readonly unknown[], unknown]> }): null {
  const { queryClient } = useCore();
  for (const [key, data] of entries) queryClient.setQueryData(key, data);
  return null;
}

function renderWithProviders(
  element: React.ReactElement,
  entries: Array<[readonly unknown[], unknown]> = [],
): string {
  const seeded: Array<[readonly unknown[], unknown]> = [
    [queryKeys.auth.me(), VIEWER],
    [queryKeys.workstreams.detail(WORKSTREAM_DETAIL.id), WORKSTREAM_DETAIL],
    [queryKeys.projects.all, PROJECTS],
    ...entries,
  ];
  return renderToStaticMarkup(
    <MemoryRouter>
      <WebNavigationProvider>
        <CoreProvider platform={STUB_PLATFORM} autoConnectWorkspaceEvents={false}>
          <TooltipProvider>
            <Seed entries={seeded} />
            {element}
          </TooltipProvider>
        </CoreProvider>
      </WebNavigationProvider>
    </MemoryRouter>,
  );
}

const noop = () => undefined;

describe("Workstreams v3 polish (TON-240)", () => {
  test("Header puts overlapping member avatars (+N) before (...) on workstreams, folds Share into (...), and omits usage for all captains while keeping it for regular threads (TON-240, TON-318)", () => {
    const wsHtml = renderWithProviders(
      <ThreadTopBarActions
        thread={WORKSTREAM_THREAD}
        usage={SAMPLE_USAGE}
        diffStats={{ fileCount: 0, additions: 0, deletions: 0 } as never}
        isStreaming={false}
        onRename={noop}
        onPinToggle={noop}
        onPromoteToCaptain={noop}
        onCompact={noop}
        onOpenChanges={noop}
        onArchiveToggle={noop}
        onDelete={noop}
      />,
    );
    expect(wsHtml).toContain('data-slot="workstream-header-people"');
    expect(wsHtml).toContain('data-slot="workstream-header-people-extra"');
    expect(wsHtml).toContain("+2");
    expect(wsHtml).not.toContain('data-slot="thread-usage-summary"');
    expect(wsHtml).not.toContain('data-slot="thread-share-trigger"');
    expect(wsHtml.indexOf('data-slot="workstream-header-people"')).toBeLessThan(
      wsHtml.indexOf('data-slot="thread-actions-trigger"'),
    );

    const personalCaptainHtml = renderWithProviders(
      <ThreadTopBarActions
        thread={PERSONAL_CAPTAIN_THREAD}
        usage={SAMPLE_USAGE}
        diffStats={{ fileCount: 0, additions: 0, deletions: 0 } as never}
        isStreaming={false}
        onRename={noop}
        onPinToggle={noop}
        onPromoteToCaptain={noop}
        onCompact={noop}
        onOpenChanges={noop}
        onArchiveToggle={noop}
        onDelete={noop}
      />,
    );
    expect(personalCaptainHtml).not.toContain('data-slot="thread-usage-summary"');
    expect(personalCaptainHtml).not.toContain('data-slot="workstream-header-people"');
    expect(personalCaptainHtml).not.toContain('data-slot="thread-share-trigger"');
    expect(personalCaptainHtml).toContain('data-slot="thread-actions-trigger"');

    const regularThreadHtml = renderWithProviders(
      <ThreadTopBarActions
        thread={REGULAR_THREAD}
        usage={SAMPLE_USAGE}
        diffStats={{ fileCount: 0, additions: 0, deletions: 0 } as never}
        isStreaming={false}
        onRename={noop}
        onPinToggle={noop}
        onPromoteToCaptain={noop}
        onCompact={noop}
        onOpenChanges={noop}
        onArchiveToggle={noop}
        onDelete={noop}
      />,
    );
    expect(regularThreadHtml).toContain('data-slot="thread-usage-summary"');
    expect(regularThreadHtml).not.toContain('data-slot="thread-share-trigger"');
  });

  test("ComposerFooterStrip shows [ContextUsageButton] [ThreadUsagePopover] for all captains (personal + workstream) and omits both on regular threads (TON-318)", () => {
    for (const thread of [WORKSTREAM_THREAD, PERSONAL_CAPTAIN_THREAD]) {
      const html = renderWithProviders(
        <ComposerFooterStrip
          thread={thread}
          loading={false}
          isStreaming={false}
          reconnecting={false}
          usage={SAMPLE_USAGE}
          ownUsage={SAMPLE_USAGE}
          usageLoading={false}
          subagents={[]}
          onCompact={noop}
        />,
        [[queryKeys.threads.context(thread.id), SAMPLE_CONTEXT(thread.id)]],
      );
      expect(html).toContain('data-slot="composer-footer-usage"');
      expect(html).toContain('data-slot="context-usage-trigger"');
      expect(html).toContain("size-6");
      expect(html).toContain('data-slot="thread-usage-summary"');
      expect(html).toContain('data-placement="footer"');
      expect(html.indexOf('data-slot="context-usage-trigger"')).toBeLessThan(
        html.indexOf('data-slot="thread-usage-summary"'),
      );
    }

    const regularHtml = renderWithProviders(
      <ComposerFooterStrip
        thread={REGULAR_THREAD}
        loading={false}
        isStreaming={false}
        reconnecting={false}
        usage={SAMPLE_USAGE}
        ownUsage={SAMPLE_USAGE}
        usageLoading={false}
        subagents={[]}
        onCompact={noop}
      />,
      [[queryKeys.threads.context(REGULAR_THREAD.id), SAMPLE_CONTEXT(REGULAR_THREAD.id)]],
    );
    expect(regularHtml).not.toContain('data-slot="composer-footer-usage"');
    expect(regularHtml).not.toContain('data-slot="context-usage-trigger"');
    expect(regularHtml).not.toContain('data-slot="thread-usage-summary"');
  });

  test("ComposerCard hides ContextUsageButton in ComposerToolbar when showContextUsage={false} and keeps it by default (TON-318)", () => {
    const baseProps = {
      threadId: PERSONAL_CAPTAIN_THREAD.id,
      value: "",
      onChange: noop,
      onSubmit: noop,
      harness: "claude-code" as const,
      onHarnessChange: noop,
      modelKey: "claude-opus-5-5",
      routeId: "default",
      onSelectModel: noop,
      effort: "high" as const,
      onEffortChange: noop,
      fastMode: false,
      onFastModeChange: noop,
      planMode: false,
      onPlanModeChange: noop,
    };
    const seeded: Array<[readonly unknown[], unknown]> = [
      [queryKeys.threads.context(PERSONAL_CAPTAIN_THREAD.id), SAMPLE_CONTEXT(PERSONAL_CAPTAIN_THREAD.id)],
    ];

    const footerOwnedHtml = renderWithProviders(
      <ComposerCard {...baseProps} showContextUsage={false} />,
      seeded,
    );
    expect(footerOwnedHtml).not.toContain('data-slot="context-usage-trigger"');

    const toolbarOwnedHtml = renderWithProviders(<ComposerCard {...baseProps} />, seeded);
    expect(toolbarOwnedHtml).toContain('data-slot="context-usage-trigger"');
  });

  test("Footer usage popover uses quiet Button trigger with middot separator", () => {
    const html = renderWithProviders(
      <ThreadUsagePopover thread={WORKSTREAM_THREAD} usage={SAMPLE_USAGE} placement="footer" />,
    );
    expect(html).toContain('data-slot="thread-usage-summary"');
    expect(html).toContain('data-placement="footer"');
    expect(html).toContain("192.3k");
    expect(html).toContain("·");
    expect(html).toContain("$0.57");
  });

  test("WorkstreamOverviewHeader omits both People and Chat group cards when Drive is external (TON-240 / TON-242)", () => {
    const html = renderWithProviders(
      <WorkstreamOverviewHeader workstreamId={WORKSTREAM_DETAIL.id} includeDrive={false} />,
    );
    expect(html).not.toContain('data-section="workstream-people"');
    expect(html).not.toContain('data-section="workstream-chat"');
    expect(html).not.toContain("See all");
    expect(html).toBe("");
  });

  test("WorkstreamHeaderPeople renders overlapping avatars with Button primitive", () => {
    const html = renderWithProviders(<WorkstreamHeaderPeople workstreamId={WORKSTREAM_DETAIL.id} />);
    expect(html).toContain('data-slot="workstream-header-people"');
    expect(html).toContain("+2");
    expect(html.match(/data-slot="person-face"/g)?.length).toBe(3);
  });

  test("ChatHumanMessage renders your own message right-aligned with no avatar or You label, and teammate left-aligned with borderless 24px bottom avatar", () => {
    const mineHtml = renderWithProviders(
      <ChatHumanMessage
        person={{ userId: "u-ana", name: "Ana Ruiz", isYou: true }}
        timestamp="10:39 AM"
      >
        <div>hi</div>
      </ChatHumanMessage>,
    );
    expect(mineHtml).toContain("justify-end");
    expect(mineHtml).toContain("max-w-[77%]");
    expect(mineHtml).not.toContain('data-slot="person-face"');
    expect(mineHtml).not.toContain(">You<");

    const otherHtml = renderWithProviders(
      <ChatHumanMessage
        person={{ userId: "u-ben", name: "Ben Okafor", isYou: false }}
        timestamp="10:39 AM"
      >
        <div>hello</div>
      </ChatHumanMessage>,
    );
    expect(otherHtml).toContain("grid-cols-[1.5rem_minmax(0,1fr)]");
    expect(otherHtml).toContain("gap-x-2");
    expect(otherHtml).toContain("self-end");
    expect(otherHtml).toContain("size-6");
    expect(otherHtml).toContain("rounded-(--radius-inner)");
    expect(otherHtml).toContain('data-slot="person-face"');
    expect(otherHtml).toContain("Ben Okafor");
    expect(otherHtml).toContain('<time data-slot="chat-timestamp"');
    expect(otherHtml).toContain("opacity-0");
  });

  test("ChatCaptainColumn aligns borderless 24px avatar at bottom, hides timestamp at rest, and shows pure TextShimmer Thinking without DotGridLoader", () => {
    const room: ChatRoom = {
      members: FIVE_MEMBERS,
      viewerId: "u-ana",
      captain: { id: "bot-ws-1", name: "Billing v2" },
    };

    const settledHtml = renderWithProviders(
      <ChatCaptainColumn room={room} working={false} timestamp="10:39 AM">
        <div>Answer</div>
      </ChatCaptainColumn>,
    );
    expect(settledHtml).toContain("grid-cols-[1.5rem_minmax(0,1fr)]");
    expect(settledHtml).toContain("gap-x-2");
    expect(settledHtml).toContain("self-end");
    expect(settledHtml).toContain("size-6");
    expect(settledHtml).toContain("rounded-(--radius-inner)");
    expect(settledHtml).toContain("width:24px;height:24px");
    expect(settledHtml).not.toContain("shadow-[inset_0_0_0_0.5px");
    expect(settledHtml).toContain("Billing v2");
    expect(settledHtml).toContain('<time data-slot="chat-timestamp"');
    expect(settledHtml).toContain("opacity-0");

    const thinkingHtml = renderWithProviders(
      <ChatCaptainColumn room={room} working>
        <ChatThinkingLine />
      </ChatCaptainColumn>,
    );
    expect(thinkingHtml).toContain('data-slot="chat-thinking"');
    expect(thinkingHtml).toContain('data-slot="text-shimmer"');
    expect(thinkingHtml).toContain("Thinking");
    expect(thinkingHtml).not.toContain('data-slot="dot-grid-loader"');
    expect(thinkingHtml).toContain("leading-5");
    expect(thinkingHtml).not.toContain("leading-none");

    const inlineThinkingHtml = renderWithProviders(<ChatThinkingInline />);
    expect(inlineThinkingHtml).toContain('data-slot="chat-thinking-inline"');
    expect(inlineThinkingHtml).toContain('data-slot="text-shimmer"');
    expect(inlineThinkingHtml).not.toContain('data-slot="dot-grid-loader"');
  });

  test("live crew work and live WorkGroup each own the chat activity line so Thinking does not duplicate it", () => {
    const room: ChatRoom = {
      members: FIVE_MEMBERS,
      viewerId: "u-ana",
      captain: { id: "bot-ws-1", name: "Billing v2" },
    };
    const crewMeta = deriveWorkstreamTurnMeta({
      room,
      turn: {
        status: "running",
        startedAt: "2026-12-20T10:39:00Z",
        completedAt: undefined,
      },
      isActiveTurn: true,
      chatHasAnswer: false,
      machineWaking: false,
      retrying: false,
      hasAnyErrorBlock: false,
      hasActiveCrew: true,
    });
    expect(crewMeta.showThinkingLine).toBe(false);
    expect(crewMeta.showInlineThinking).toBe(false);

    const workMeta = deriveWorkstreamTurnMeta({
      room,
      turn: {
        status: "running",
        startedAt: "2026-12-20T10:39:00Z",
        completedAt: undefined,
      },
      isActiveTurn: true,
      chatHasAnswer: false,
      machineWaking: false,
      retrying: false,
      hasAnyErrorBlock: false,
      hasActiveWorkGroup: true,
    });
    expect(workMeta.showThinkingLine).toBe(false);
    expect(workMeta.showInlineThinking).toBe(false);
  });

  test("TurnView in chat mode uses compact spacing, blue own bubble, pure TextShimmer Thinking, and non-captain thread keeps transcript layout", () => {
    const room: ChatRoom = {
      members: FIVE_MEMBERS,
      viewerId: "u-ana",
      captain: { id: "bot-ws-1", name: "Billing v2" },
    };
    const settledTurn: TurnRecord = {
      id: "turn-1",
      threadId: "bot-ws-1",
      userMessage: "hi",
      senderUserId: "u-ana",
      harness: "claude-code",
      modelKey: "claude-opus-5-5",
      routeId: "default",
      status: "completed",
      startedAt: "2026-12-20T10:39:00Z",
      completedAt: "2026-12-20T10:39:10Z",
    };
    const answerBlocks: ChatBlock[] = [
      {
        id: "blk-1",
        turnId: "turn-1",
        seq: 1,
        kind: "text",
        content: "Hi! What should I start on?",
        streaming: false,
        createdAt: "2026-12-20T10:39:05Z",
        updatedAt: "2026-12-20T10:39:10Z",
      },
    ];

    const chatHtml = renderWithProviders(
      <ChatRoomContext.Provider value={room}>
        <TurnView threadId="bot-ws-1" turn={settledTurn} blocks={answerBlocks} />
      </ChatRoomContext.Provider>,
    );
    expect(chatHtml).toContain("gap-1.5 py-1");
    expect(chatHtml).toContain('data-mine="true"');
    expect(chatHtml).toContain("bg-chat-bubble-mine");
    expect(chatHtml).toContain("text-chat-bubble-mine-foreground");
    expect(chatHtml).toContain("px-2.5 py-1.5");
    expect(chatHtml).toContain('data-slot="chat-answer"');
    expect(chatHtml).toContain('data-slot="chat-message-actions"');
    expect(chatHtml).toContain('data-bubble-actions="true"');
    expect(chatHtml).toContain("sm:left-full sm:pl-1");
    expect(chatHtml).toContain("sm:right-full sm:justify-end sm:pr-1");
    expect(chatHtml).toContain("sm:*:sticky");
    expect(chatHtml).toContain("md:*:top-(--scroll-fade-ramp,32px)");
    expect(chatHtml).toContain("sm:opacity-0");
    expect(chatHtml).toContain("max-sm:hidden");
    expect(chatHtml).not.toContain("bg-popover/95");
    // No permanent copy footer under messages in chat layout
    expect(chatHtml).not.toContain('aria-label="Copy response"');

    const activeTurn: TurnRecord = {
      ...settledTurn,
      id: "turn-2",
      status: "running",
      completedAt: undefined,
    };
    const thinkingHtml = renderWithProviders(
      <ChatRoomContext.Provider value={room}>
        <TurnView threadId="bot-ws-1" turn={activeTurn} blocks={[]} isActiveTurn />
      </ChatRoomContext.Provider>,
    );
    expect(thinkingHtml).toContain('data-slot="chat-thinking"');
    expect(thinkingHtml).toContain('data-slot="text-shimmer"');
    expect(thinkingHtml).toContain("Thinking");
    expect(thinkingHtml).not.toContain('data-slot="dot-grid-loader"');

    // Traditional non-captain thread (ChatRoomContext = null) stays in transcript layout
    const threadHtml = renderWithProviders(
      <TurnView threadId="thr-worktree-1" turn={settledTurn} blocks={answerBlocks} />,
    );
    expect(threadHtml).toContain("gap-2.5 py-3");
    expect(threadHtml).not.toContain('data-slot="chat-captain"');
    expect(threadHtml).not.toContain('data-slot="chat-answer"');
    expect(threadHtml).toContain('aria-label="Copy response"');
  });

  test("TON-314: all Captains (personal & workstreams) use chat layout; non-captain threads stay transcript; Chat layout toggle removed", () => {
    const regularThread: Thread = {
      ...PERSONAL_CAPTAIN_THREAD,
      id: "thr-regular-1",
      title: "Fix tests",
      isCaptain: false,
    };

    expect(usesChatLayout(WORKSTREAM_THREAD)).toBe(true);
    expect(usesChatLayout(PERSONAL_CAPTAIN_THREAD)).toBe(true);
    expect(usesChatLayout(regularThread)).toBe(false);

    function RoomProbe({ thread }: { thread: Thread }) {
      const room = useWorkstreamChatRoom(thread);
      return <div data-room={room ? room.captain.name : "none"} data-default-sender={room?.defaultSenderUserId ?? ""} />;
    }

    const personalRoomHtml = renderWithProviders(<RoomProbe thread={PERSONAL_CAPTAIN_THREAD} />);
    expect(personalRoomHtml).toContain('data-room="Personal Captain"');
    expect(personalRoomHtml).toContain('data-default-sender="u-ana"');

    const workstreamRoomHtml = renderWithProviders(<RoomProbe thread={WORKSTREAM_THREAD} />);
    expect(workstreamRoomHtml).toContain('data-room="Billing v2"');

    const regularRoomHtml = renderWithProviders(<RoomProbe thread={regularThread} />);
    expect(regularRoomHtml).toContain('data-room="none"');

    const editCaptainHtml = renderWithProviders(
      <Dialog open>
        <CaptainForm captainId={PERSONAL_CAPTAIN_THREAD.id} />
      </Dialog>,
      [
        [
          queryKeys.captains.all,
          [
            {
              ...WORKSTREAM_DETAIL,
              id: PERSONAL_CAPTAIN_THREAD.id,
              title: PERSONAL_CAPTAIN_THREAD.title,
              captainKind: undefined,
            },
          ],
        ],
      ],
    );
    expect(editCaptainHtml).not.toContain("Chat layout");
  });

  test("TON-314: chat mode shows live expandable WorkGroup while running and hides ALL Worked-for rows once finished", () => {
    const room: ChatRoom = {
      members: FIVE_MEMBERS,
      viewerId: "u-ana",
      captain: { id: "bot-ws-1", name: "aaa" },
    };
    const toolBlocks: ChatBlock[] = [
      {
        id: "tool-1",
        turnId: "turn-trace",
        seq: 1,
        kind: "tool_call",
        callId: "call-1",
        toolName: "Bash",
        category: "shell",
        toolKind: "shell",
        input: { command: "bun test" },
        status: "running",
        startedAt: "2026-12-20T10:39:01Z",
        createdAt: "2026-12-20T10:39:01Z",
        updatedAt: "2026-12-20T10:39:02Z",
      },
    ];
    const settledBlocks: ChatBlock[] = [
      {
        ...toolBlocks[0]!,
        status: "completed",
        completedAt: "2026-12-20T10:39:05Z",
      } as ChatBlock,
      {
        id: "ans-1",
        turnId: "turn-trace",
        seq: 2,
        kind: "text",
        content: "All 8 lanes finished.",
        streaming: false,
        createdAt: "2026-12-20T10:39:06Z",
        updatedAt: "2026-12-20T10:39:07Z",
      },
    ];
    const baseTurn: TurnRecord = {
      id: "turn-trace",
      threadId: "bot-ws-1",
      userMessage: "run checks",
      senderUserId: "u-ana",
      harness: "claude-code",
      modelKey: "claude-opus-5-5",
      routeId: "default",
      status: "running",
      startedAt: "2026-12-20T10:39:00Z",
    };

    // 1. Running in chat mode: shows live WorkGroup with pure TextShimmer (no DotGridLoader, no duplicate ChatThinkingLine)
    const liveHtml = renderWithProviders(
      <ChatRoomContext.Provider value={room}>
        <TurnView threadId="bot-ws-1" turn={baseTurn} blocks={toolBlocks} isActiveTurn />
      </ChatRoomContext.Provider>,
    );
    expect(liveHtml).toContain('data-slot="work-group"');
    expect(liveHtml).toContain("Working");
    expect(liveHtml).toContain('data-slot="text-shimmer"');
    expect(liveHtml).not.toContain('data-slot="chat-thinking"');
    expect(liveHtml).not.toContain('data-slot="dot-grid-loader"');

    // 2. Finished in chat mode (completed, cancelled, server_restarted, failed): ALL Worked-for WorkGroup rows hidden
    const finishedCases: Array<Partial<TurnRecord>> = [
      { status: "completed", completedAt: "2026-12-20T10:39:08Z" },
      { status: "cancelled", completedAt: "2026-12-20T10:39:08Z" },
      {
        status: "cancelled",
        errorCode: "server_restarted",
        errorMessage: "Interrupted by a server update.",
        completedAt: "2026-12-20T10:39:08Z",
      },
      { status: "failed", errorMessage: "upstream timeout", completedAt: "2026-12-20T10:39:08Z" },
    ];
    for (const patch of finishedCases) {
      const doneHtml = renderWithProviders(
        <ChatRoomContext.Provider value={room}>
          <TurnView
            threadId="bot-ws-1"
            turn={{ ...baseTurn, ...patch }}
            blocks={settledBlocks}
            isActiveTurn={false}
          />
        </ChatRoomContext.Provider>,
      );
      expect(doneHtml).not.toContain('data-slot="work-group"');
      expect(doneHtml).not.toContain("Worked");
      expect(doneHtml).toContain("All 8 lanes finished.");
      // More (...) menu remains mounted so View trace stays available via ChatTraceDialog
      expect(doneHtml).toContain('aria-label="More message actions"');
    }

    // 3. Traditional non-captain thread keeps Worked-for WorkGroup after completion
    const transcriptDoneHtml = renderWithProviders(
      <TurnView
        threadId="thr-worktree-1"
        turn={{ ...baseTurn, status: "completed", completedAt: "2026-12-20T10:39:08Z" }}
        blocks={settledBlocks}
        isActiveTurn={false}
      />,
    );
    expect(transcriptDoneHtml).toContain('data-slot="work-group"');
    expect(transcriptDoneHtml).toContain("Worked");
  });

  test("TON-314: mid-turn steers render chronologically outside ChatCaptainColumn without orphaned captain name or Steered mid-turn label", () => {
    const room: ChatRoom = {
      members: FIVE_MEMBERS,
      viewerId: "u-ana",
      captain: { id: "bot-ws-1", name: "aaa" },
    };
    const activeTurn: TurnRecord = {
      id: "turn-steer",
      threadId: "bot-ws-1",
      userMessage: "Initial prompt",
      senderUserId: "u-ana",
      harness: "claude-code",
      modelKey: "claude-opus-5-5",
      routeId: "default",
      status: "running",
      startedAt: "2026-12-20T10:39:00Z",
    };

    // Case A (Image 5): two mid-turn steers before any captain reply while turn is active
    const earlySteerBlocks: ChatBlock[] = [
      {
        id: "steer-1",
        turnId: "turn-steer",
        seq: 1,
        kind: "steer",
        text: "First mid-turn steer",
        createdAt: "2026-12-20T10:39:05Z",
        updatedAt: "2026-12-20T10:39:05Z",
      },
      {
        id: "steer-2",
        turnId: "turn-steer",
        seq: 2,
        kind: "steer",
        text: "Second mid-turn steer",
        createdAt: "2026-12-20T10:39:09Z",
        updatedAt: "2026-12-20T10:39:09Z",
      },
    ];
    const earlySteerHtml = renderWithProviders(
      <ChatRoomContext.Provider value={room}>
        <TurnView threadId="bot-ws-1" turn={activeTurn} blocks={earlySteerBlocks} isActiveTurn />
      </ChatRoomContext.Provider>,
    );
    // Only ONE chat-captain column (at the bottom for Thinking), never stranded above the steers
    expect(earlySteerHtml.match(/data-slot="chat-captain"/g)?.length).toBe(1);
    const steer1Pos = earlySteerHtml.indexOf("First mid-turn steer");
    const steer2Pos = earlySteerHtml.indexOf("Second mid-turn steer");
    const captainPos = earlySteerHtml.indexOf('data-slot="chat-captain"');
    expect(steer1Pos).toBeGreaterThan(-1);
    expect(steer2Pos).toBeGreaterThan(steer1Pos);
    expect(captainPos).toBeGreaterThan(steer2Pos);
    expect(earlySteerHtml).not.toContain("Steered mid-turn");
    expect(earlySteerHtml).toContain("bg-chat-bubble-mine");

    // Case B: captain replied before steer, then replied again after steer -> two separate captain columns sandwiching the steer
    const interleavedBlocks: ChatBlock[] = [
      {
        id: "txt-1",
        turnId: "turn-steer",
        seq: 1,
        kind: "text",
        content: "Part 1 response",
        streaming: false,
        createdAt: "2026-12-20T10:39:03Z",
        updatedAt: "2026-12-20T10:39:04Z",
      },
      {
        id: "steer-mid",
        turnId: "turn-steer",
        seq: 2,
        kind: "steer",
        text: "Change direction",
        createdAt: "2026-12-20T10:39:05Z",
        updatedAt: "2026-12-20T10:39:05Z",
      },
      {
        id: "txt-2",
        turnId: "turn-steer",
        seq: 3,
        kind: "text",
        content: "Part 2 response",
        streaming: false,
        createdAt: "2026-12-20T10:39:07Z",
        updatedAt: "2026-12-20T10:39:08Z",
      },
    ];
    const interleavedHtml = renderWithProviders(
      <ChatRoomContext.Provider value={room}>
        <TurnView
          threadId="bot-ws-1"
          turn={{ ...activeTurn, status: "completed", completedAt: "2026-12-20T10:39:09Z" }}
          blocks={interleavedBlocks}
        />
      </ChatRoomContext.Provider>,
    );
    expect(interleavedHtml.match(/data-slot="chat-captain"/g)?.length).toBe(2);
    const part1Pos = interleavedHtml.indexOf("Part 1 response");
    const midSteerPos = interleavedHtml.indexOf("Change direction");
    const part2Pos = interleavedHtml.indexOf("Part 2 response");
    expect(part1Pos).toBeGreaterThan(-1);
    expect(midSteerPos).toBeGreaterThan(part1Pos);
    expect(part2Pos).toBeGreaterThan(midSteerPos);
    expect(interleavedHtml).not.toContain("Steered mid-turn");

    // Own-bubble token class check
    expect(chatBubbleClass(true)).toContain("bg-chat-bubble-mine");
    expect(chatBubbleClass(true)).toContain("text-chat-bubble-mine-foreground");
    expect(chatBubbleClass(true)).toContain("px-2.5 py-1.5");
    expect(chatBubbleClass(false)).not.toContain("bg-chat-bubble-mine");
  });

  test("NewWorkstreamForm uses Capy single-column layout, pill primary Create workstream, and renders project name (never raw id)", () => {
    const html = renderWithProviders(
      <Dialog open>
        <NewWorkstreamForm />
      </Dialog>,
    );
    expect(html).toContain("Create workstream");
    expect(html).toContain('data-variant="primary"');
    expect(html).toContain("rounded-full");
    expect(html).toContain("No project");
    expect(html).not.toContain("proj-uuid-1234");
  });

  test("MemberSearchList uses @ton618/ui CommandItem rows without raw buttons", () => {
    const html = renderWithProviders(
      <MemberSearchList
        members={[
          { userId: "u-ana", name: "Ana Ruiz", email: "ana@acme.dev", role: "member", joinedAt: "2026-12-01T00:00:00Z" },
          { userId: "u-ben", name: "Ben Okafor", email: "ben@acme.dev", role: "member", joinedAt: "2026-12-01T00:00:00Z" },
        ]}
        picked={new Set(["u-ana"])}
        onToggle={noop}
      />,
    );
    expect(html).toContain('data-slot="command-item"');
    expect(html).toContain('role="option"');
    expect(html).toContain('aria-checked="true"');
    expect(html).toContain('data-checked="true"');
    expect(html).not.toContain("<button");
  });
});
