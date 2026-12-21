import { describe, expect, test } from "bun:test";
import * as React from "react";
import { renderToStaticMarkup } from "react-dom/server";
import { MemoryRouter } from "react-router-dom";
import {
  CoreProvider,
  queryKeys,
  useCore,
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
  ChatThinkingLine,
  type ChatRoom,
} from "./chat-presentation";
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

  test("ChatHumanMessage renders your own message right-aligned with no avatar or You label, and teammate left-aligned with bottom avatar", () => {
    const mineHtml = renderWithProviders(
      <ChatHumanMessage
        person={{ userId: "u-ana", name: "Ana Ruiz", isYou: true }}
        timestamp="10:39 AM"
      >
        <div>hi</div>
      </ChatHumanMessage>,
    );
    expect(mineHtml).toContain("justify-end");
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
    expect(otherHtml).toContain("items-end");
    expect(otherHtml).toContain('data-slot="person-face"');
    expect(otherHtml).toContain("Ben Okafor");
    expect(otherHtml).toContain('data-slot="chat-timestamp"');
    expect(otherHtml).toContain("opacity-0");
  });

  test("ChatCaptainColumn aligns avatar at bottom, hides timestamp at rest, and shows Thinking with DotGridLoader while working", () => {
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
    expect(settledHtml).toContain("items-end");
    expect(settledHtml).toContain("Billing v2");
    expect(settledHtml).toContain('data-slot="chat-timestamp"');
    expect(settledHtml).toContain("opacity-0");

    const thinkingHtml = renderWithProviders(
      <ChatCaptainColumn room={room} working>
        <ChatThinkingLine />
      </ChatCaptainColumn>,
    );
    expect(thinkingHtml).toContain('data-slot="chat-thinking"');
    expect(thinkingHtml).toContain("Thinking");
    expect(thinkingHtml).toContain('data-slot="dot-grid-loader"');
    expect(thinkingHtml).toContain("leading-5");
    expect(thinkingHtml).not.toContain("leading-none");
  });

  test("live crew work owns the chat activity line so Thinking does not duplicate it", () => {
    const room: ChatRoom = {
      members: FIVE_MEMBERS,
      viewerId: "u-ana",
      captain: { id: "bot-ws-1", name: "Billing v2" },
    };
    const meta = deriveWorkstreamTurnMeta({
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
    expect(meta.showThinkingLine).toBe(false);
    expect(meta.showInlineThinking).toBe(false);
  });

  test("TurnView in workstream chat hides permanent copy/time footer and shows hover-only actions + Thinking state; personal captain is unchanged", () => {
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
    expect(chatHtml).toContain('data-slot="chat-answer"');
    expect(chatHtml).toContain('data-slot="chat-message-actions"');
    expect(chatHtml).toContain("sm:opacity-0");
    expect(chatHtml).toContain("max-sm:hidden");
    // No permanent copy footer under messages in workstream chat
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
    expect(thinkingHtml).toContain("Thinking");
    expect(thinkingHtml).toContain('data-slot="dot-grid-loader"');

    // Personal captain (ChatRoomContext = null) stays completely untouched
    const personalHtml = renderWithProviders(
      <TurnView threadId="bot-personal-1" turn={settledTurn} blocks={answerBlocks} />,
    );
    expect(personalHtml).not.toContain('data-slot="chat-captain"');
    expect(personalHtml).not.toContain('data-slot="chat-answer"');
    expect(personalHtml).toContain('aria-label="Copy response"');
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
