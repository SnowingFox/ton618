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
  type TurnReaction,
  type TurnRecord,
} from "@ton618/core";
import { TooltipProvider } from "@ton618/ui";
import { WebNavigationProvider } from "../navigation/web";
import { ChatRoomContext, type ChatRoom } from "../workstreams/chat-presentation";
import { ChatReactionChips } from "./chat-reaction-chips";
import {
  isSilentCompletedChatTurn,
  isSilentReplyText,
} from "./chat-silent-turn-model";
import { partitionTurnBlocks, splitTurnIntoSegments } from "./transcript-model";
import { TurnView } from "./turn-view";

const PLATFORM: PlatformAdapter = {
  isDesktop: false,
  os: "web",
  apiBaseUrl: "http://127.0.0.1:18618",
  wsBaseUrl: "ws://127.0.0.1:18618",
  openExternal: () => undefined,
};

const VIEWER: AuthMe = {
  kind: "user",
  workspaceId: "ws-1",
  activeWorkspaceId: "ws-1",
  userId: "u-owner",
  name: "Owner",
  role: "owner",
  signedIn: true,
};

const ROOM: ChatRoom = {
  members: [{ userId: "u-owner", name: "Owner", owner: true }],
  viewerId: "u-owner",
  captain: {
    id: "cap-aaa",
    name: "aaa",
    avatar: { kind: "pixel", value: "cat", background: "oklch(30% 0.004 286)" },
  },
};

function Seed({ entries }: { entries: Array<[readonly unknown[], unknown]> }): null {
  const { queryClient } = useCore();
  for (const [key, data] of entries) queryClient.setQueryData(key, data);
  return null;
}

function renderChat(
  element: React.ReactElement,
  entries: Array<[readonly unknown[], unknown]> = [],
): string {
  return renderToStaticMarkup(
    <MemoryRouter>
      <WebNavigationProvider>
        <CoreProvider platform={PLATFORM} autoConnectWorkspaceEvents={false}>
          <TooltipProvider>
            <Seed entries={[[queryKeys.auth.me(), VIEWER], ...entries]} />
            <ChatRoomContext.Provider value={ROOM}>{element}</ChatRoomContext.Provider>
          </TooltipProvider>
        </CoreProvider>
      </WebNavigationProvider>
    </MemoryRouter>,
  );
}

function makeTurn(overrides: Partial<TurnRecord> = {}): TurnRecord {
  return {
    id: "turn-cool",
    threadId: "cap-aaa",
    turnIndex: 1,
    userMessage: "cool",
    senderUserId: "u-owner",
    harness: "claude-code",
    modelKey: "claude-opus-5-5",
    routeId: "official",
    status: "completed",
    startedAt: "2026-12-21T13:07:00Z",
    completedAt: "2026-12-21T13:07:02Z",
    ...overrides,
  };
}

const REACT_TOOL_BLOCK: ChatBlock = {
  id: "blk-tool-1",
  turnId: "turn-cool",
  seq: 1,
  kind: "tool_call",
  callId: "call-1",
  toolName: "Bash",
  category: "shell",
  input: { command: "ton threads react 👍" },
  output: "Reacted 👍 on turn-cool (user)",
  status: "completed",
  startedAt: "2026-12-21T13:07:01Z",
  createdAt: "2026-12-21T13:07:01Z",
};

const BOT_THUMBS_UP: TurnReaction = {
  turnId: "turn-cool",
  threadId: "cap-aaa",
  messageKey: "user",
  actorKind: "bot",
  botId: "cap-aaa",
  userName: "aaa",
  emoji: "👍",
  createdAt: "2026-12-21T13:07:01Z",
  updatedAt: "2026-12-21T13:07:01Z",
};

describe("TON-317 silent AI emoji-only reactions", () => {
  test("isSilentReplyText recognizes empty text and [no-reply] sentinel variants", () => {
    expect(isSilentReplyText("")).toBe(true);
    expect(isSilentReplyText("  \n\t ")).toBe(true);
    expect(isSilentReplyText("[no-reply]")).toBe(true);
    expect(isSilentReplyText("[NO_REPLY]")).toBe(true);
    expect(isSilentReplyText("[no reply]")).toBe(true);
    expect(isSilentReplyText("`[no-reply]`")).toBe(true);
    expect(isSilentReplyText("cool")).toBe(false);
    expect(isSilentReplyText("[no-reply] actually here is an answer")).toBe(false);
  });

  test("isSilentCompletedChatTurn suppresses only completed chat turns with no visible assistant content", () => {
    const toolOnlyPartition = partitionTurnBlocks([REACT_TOOL_BLOCK], {
      turnActive: false,
      turnStatus: "completed",
    });
    const toolOnlySegments = splitTurnIntoSegments(toolOnlyPartition);

    expect(
      isSilentCompletedChatTurn({
        room: ROOM,
        turnStatus: "completed",
        isActiveTurn: false,
        segments: toolOnlySegments,
        hasPreStreamStatus: false,
        canRetry: false,
      }),
    ).toBe(true);

    // Running turns keep the captain column (Thinking / live activity).
    expect(
      isSilentCompletedChatTurn({
        room: ROOM,
        turnStatus: "running",
        isActiveTurn: true,
        segments: toolOnlySegments,
        hasPreStreamStatus: false,
        canRetry: false,
      }),
    ).toBe(false);

    // Transcript mode (!room) never suppresses.
    expect(
      isSilentCompletedChatTurn({
        room: null,
        turnStatus: "completed",
        isActiveTurn: false,
        segments: toolOnlySegments,
        hasPreStreamStatus: false,
        canRetry: false,
      }),
    ).toBe(false);

    // Real text block is visible, not silent.
    const textPartition = partitionTurnBlocks(
      [
        REACT_TOOL_BLOCK,
        {
          id: "blk-txt",
          turnId: "turn-cool",
          seq: 2,
          kind: "text",
          content: "Got it, merging now.",
          createdAt: "2026-12-21T13:07:02Z",
        },
      ],
      { turnActive: false, turnStatus: "completed" },
    );
    expect(
      isSilentCompletedChatTurn({
        room: ROOM,
        turnStatus: "completed",
        isActiveTurn: false,
        segments: splitTurnIntoSegments(textPartition),
        hasPreStreamStatus: false,
        canRetry: false,
      }),
    ).toBe(false);
  });

  test("completed emoji-only turn renders user bubble + bot reaction chip with NO empty captain row or orphaned avatar", () => {
    const html = renderChat(
      <TurnView
        threadId="cap-aaa"
        turn={makeTurn()}
        blocks={[REACT_TOOL_BLOCK]}
        isActiveTurn={false}
      />,
      [[queryKeys.reactions.turn("cap-aaa", "turn-cool"), { reactions: [BOT_THUMBS_UP] }]],
    );

    expect(html).toContain('data-slot="user-message"');
    expect(html).toContain("cool");
    expect(html).toContain('data-slot="chat-reaction-chip"');
    expect(html).toContain("👍");
    expect(html).toContain("👍 1 (aaa)");
    // Bot reaction chip is not marked mine (user bubble carries data-mine="true" from TON-314).
    expect(html).not.toMatch(
      /data-slot="chat-reaction-chip"[^>]*data-mine="true"|data-mine="true"[^>]*data-slot="chat-reaction-chip"/,
    );
    // No empty captain column, no orphaned avatar, no empty answer bubble!
    expect(html).not.toContain('data-slot="chat-captain"');
    expect(html).not.toContain('data-slot="chat-answer"');
  });

  test("completed turn emitting [no-reply] sentinel also suppresses captain row and never prints [no-reply]", () => {
    const sentinelBlock: ChatBlock = {
      id: "blk-silent",
      turnId: "turn-cool",
      seq: 2,
      kind: "text",
      content: "[no-reply]",
      createdAt: "2026-12-21T13:07:02Z",
    };
    const html = renderChat(
      <TurnView
        threadId="cap-aaa"
        turn={makeTurn()}
        blocks={[REACT_TOOL_BLOCK, sentinelBlock]}
        isActiveTurn={false}
      />,
      [[queryKeys.reactions.turn("cap-aaa", "turn-cool"), { reactions: [BOT_THUMBS_UP] }]],
    );

    expect(html).toContain("cool");
    expect(html).toContain("👍 1 (aaa)");
    expect(html).not.toContain('data-slot="chat-captain"');
    expect(html).not.toContain('data-slot="chat-answer"');
    expect(html).not.toContain("[no-reply]");
  });

  test("active running turn still renders captain column while thinking, and normal reply still renders captain bubble", () => {
    const liveHtml = renderChat(
      <TurnView
        threadId="cap-aaa"
        turn={makeTurn({ status: "running", completedAt: undefined })}
        blocks={[]}
        isActiveTurn
      />,
    );
    expect(liveHtml).toContain('data-slot="chat-captain"');
    expect(liveHtml).toContain("Thinking");

    const answeredHtml = renderChat(
      <TurnView
        threadId="cap-aaa"
        turn={makeTurn()}
        blocks={[
          {
            id: "blk-ans",
            turnId: "turn-cool",
            seq: 1,
            kind: "text",
            content: "On it!",
            createdAt: "2026-12-21T13:07:02Z",
          },
        ]}
        isActiveTurn={false}
      />,
    );
    expect(answeredHtml).toContain('data-slot="chat-captain"');
    expect(answeredHtml).toContain('data-slot="chat-answer"');
    expect(answeredHtml).toContain("On it!");
  });

  test("ChatReactionChips displays captain name cleanly in aria-label and falls back to room captain name", () => {
    const botReactionNoName: TurnReaction = {
      ...BOT_THUMBS_UP,
      userName: "",
    };
    const html = renderChat(
      <ChatReactionChips threadId="cap-aaa" turnId="turn-cool" messageKey="user" isMine />,
      [[queryKeys.reactions.turn("cap-aaa", "turn-cool"), { reactions: [botReactionNoName] }]],
    );
    expect(html).toContain('aria-label="👍 1 (aaa)"');
    expect(html).not.toContain('data-mine="true"');
  });
});
