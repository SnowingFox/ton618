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
  type MessageSource,
  type PlatformAdapter,
  type SteerBlock,
  type ToolCallBlock,
  type TurnRecord,
} from "@ton618/core";
import { TooltipProvider } from "@ton618/ui";
import { WebNavigationProvider } from "../navigation/web";
import { ChatRoomContext, type ChatRoom } from "../workstreams/chat-presentation";
import { TurnView } from "./turn-view";

// TON-349: a captain's message inside a crew thread is the captain's chat bubble with avatar, name and time.

const PLATFORM: PlatformAdapter = {
  isDesktop: false,
  os: "web",
  apiBaseUrl: "http://127.0.0.1:18618",
  wsBaseUrl: "ws://127.0.0.1:18618",
  openExternal: () => undefined,
};
const VIEWER: AuthMe = { kind: "user", workspaceId: "ws-1", activeWorkspaceId: "ws-1", userId: "u-owner", name: "Owner", role: "owner", signedIn: true };
const ROOM: ChatRoom = { members: [{ userId: "u-owner", name: "Owner", owner: true }], viewerId: "u-owner", captain: { id: "cap-1", name: "aaa" } };

function Seed({ entries }: { entries: Array<[readonly unknown[], unknown]> }): null {
  const { queryClient } = useCore();
  for (const [key, data] of entries) queryClient.setQueryData(key, data);
  return null;
}

function render(turn: TurnRecord, blocks: ChatBlock[], room: ChatRoom | null, threadId = "cap-1"): string {
  return renderToStaticMarkup(
    <MemoryRouter>
      <WebNavigationProvider>
        <CoreProvider platform={PLATFORM} autoConnectWorkspaceEvents={false}>
          <TooltipProvider>
            <Seed
              entries={[
                [queryKeys.auth.me(), VIEWER],
                [queryKeys.threads.detail("crew-7"), { thread: { id: "crew-7", captainId: "cap-1", title: "Fix migrations" }, turns: [], blocks: [], latestSeq: 0 }],
              ]}
            />
            <ChatRoomContext.Provider value={room}>
              <TurnView threadId={threadId} turn={turn} blocks={blocks} />
            </ChatRoomContext.Provider>
          </TooltipProvider>
        </CoreProvider>
      </WebNavigationProvider>
    </MemoryRouter>,
  );
}

const CREW_TURN: TurnRecord = {
  id: "turn-crew-1",
  threadId: "cap-1",
  turnIndex: 4,
  userMessage: '[crew update]\n- TH-7 "Fix migrations" [question_requested] — Which migration number?',
  source: {
    kind: "crew_update",
    items: [{ threadId: "crew-7", threadCode: "TH-7", title: "Fix migrations", status: "question_requested", summary: "Which migration number?" }],
  },
  harness: "claude-code",
  modelKey: "claude-opus-5-5",
  routeId: "official",
  status: "completed",
  startedAt: "2026-12-22T01:00:00Z",
  completedAt: "2026-12-22T01:00:20Z",
};

let seq = 0;
const at = "2026-12-22T01:00:05Z";
const bash = (command: string): ToolCallBlock => ({
  id: `b${++seq}`, turnId: CREW_TURN.id, seq, kind: "tool_call", callId: `c${seq}`, toolName: "Bash", category: "shell",
  status: "completed", input: { command }, startedAt: at, createdAt: at,
});
const text = (content: string): ChatBlock => ({ id: `b${++seq}`, turnId: CREW_TURN.id, seq, kind: "text", content, createdAt: at });

describe("TON-349: captain messages inside a crew thread", () => {
  const brief: TurnRecord = {
    ...CREW_TURN,
    id: "turn-brief",
    threadId: "crew-7",
    userMessage: '[message from TH-1 "aaa"]\nMap every Go package under **server/**.',
    source: { kind: "thread", threadId: "cap-1", threadCode: "TH-1", title: "aaa", isBot: true, relation: "captain" },
    startedAt: "2026-12-22T01:23:00Z",
  };

  test("the brief is the captain's chat bubble: avatar, name, visible time, markdown body", () => {
    const html = render(brief, [text("On it.")], null, "crew-7");
    expect(html).toContain('data-slot="captain-message"');
    expect(html).toContain('data-slot="chat-captain"');
    expect(html).toContain(">aaa<");
    expect(html).toContain('data-slot="chat-timestamp"');
    expect(html).not.toContain("opacity-0 transition-opacity duration-150 group-hover/chatrow");
    expect(html).toMatch(/<strong[^>]*>server\/<\/strong>/);
    expect(html).not.toContain("[message from TH-1");
    expect(html).not.toContain('data-slot="inbound-message"');
  });

  test("a captain steer mid-turn is the captain's bubble too; a crew peer's stays the quiet row", () => {
    const fromCaptain: SteerBlock = {
      id: "s2", turnId: brief.id, seq: 5, kind: "steer", steerId: "s2",
      text: '[message from TH-1 "aaa"]\nRouting: hand off to TH-9 when done.',
      source: { kind: "thread", threadId: "cap-1", threadCode: "TH-1", title: "aaa", isBot: true, relation: "captain" }, createdAt: at,
    };
    const fromPeer: SteerBlock = {
      id: "s3", turnId: brief.id, seq: 7, kind: "steer", steerId: "s3",
      text: '[message from TH-9 "Consumer"]\nReady when you are.',
      source: { kind: "thread", threadId: "crew-9", threadCode: "TH-9", title: "Consumer" }, createdAt: at,
    };
    const html = render(brief, [text("Working."), fromCaptain, text("Noted."), fromPeer, text("ok")], null, "crew-7");
    expect(html.split('data-slot="captain-message"').length - 1).toBe(2);
    expect(html).toContain("Routing: hand off to TH-9 when done.");
    expect(html).toContain('data-slot="inbound-message"');
  });

  test("in a captain's own chat, a message from another captain keeps its one-line row", () => {
    const fromOtherCaptain: TurnRecord = {
      ...brief, threadId: "cap-1",
      userMessage: '[message from TH-2 "Ops"]\nCan you take TON-12?',
      source: { kind: "thread", threadId: "cap-2", threadCode: "TH-2", title: "Ops", isBot: true },
    };
    const html = render(fromOtherCaptain, [text("Sure.")], ROOM);
    expect(html).not.toContain('data-slot="captain-message"');
    expect(html).toContain('data-slot="inbound-message"');
  });
});

describe("TON-349 review: captain bubbles only for the crew's own captain", () => {
  const brief = (src: Partial<MessageSource>, msg = 'Map every Go package under **server/**.') => ({
    ...CREW_TURN,
    id: `turn-brief-${++seq}`,
    threadId: "crew-7",
    userMessage: `[message from TH-1 "aaa"]\n${msg}`,
    source: { kind: "thread", threadId: "cap-1", threadCode: "TH-1", title: "aaa", isBot: true, ...src } as MessageSource,
  });

  test("M4: another captain (B) messaging this crew of A gets the neutral row", () => {
    const html = render(brief({ threadId: "cap-b", threadCode: "TH-2", title: "Ops", relation: undefined }), [text("ok")], null, "crew-7");
    expect(html).not.toContain('data-slot="captain-message"');
    expect(html).toContain('data-slot="inbound-message"');
  });

  test("M4: the server-stamped own captain (relation=captain) is the bubble", () => {
    const html = render(brief({ relation: "captain" }), [text("ok")], null, "crew-7");
    expect(html).toContain('data-slot="captain-message"');
  });

  test("M5: a brief that starts with a bracket keeps every word", () => {
    const sprint = {
      ...CREW_TURN, id: "turn-sprint", threadId: "crew-7",
      userMessage: "[Sprint 7] Map all server packages.",
      source: { kind: "thread", threadId: "cap-1", threadCode: "TH-1", title: "aaa", isBot: true, relation: "captain" } as MessageSource,
    };
    const html = render(sprint, [text("ok")], null, "crew-7");
    expect(html).toContain("[Sprint 7] Map all server packages.");
  });

  test("M4: an unstamped captain message never becomes a bubble, even when the cache says it's the crew's captain", () => {
    const unstamped: TurnRecord = {
      ...CREW_TURN, id: "turn-unstamped", threadId: "crew-7",
      userMessage: '[message from TH-1 "aaa"]\nOld brief from before recruitment.',
      source: { kind: "thread", threadId: "cap-1", threadCode: "TH-1", title: "aaa", isBot: true } as MessageSource,
    };
    const html = render(unstamped, [text("ok")], null, "crew-7");
    expect(html).not.toContain('data-slot="captain-message"');
    expect(html).toContain('data-slot="inbound-message"');
  });
});

describe("a crew question in the captain chat", () => {
  test("TON-370: a crew question keeps the note about the ton CLI, which is said only once", () => {
    const note = {
      ...bash("unused"), callId: "runtime-cli", toolName: "ton618_runtime_cli", toolKind: "runtime_cli", display: "hidden", category: "other",
      input: { reason: "no space left on MacBook", ownCli: true },
    } as ToolCallBlock;
    for (const room of [null, ROOM]) {
      const html = render(CREW_TURN, [note, bash("ls"), text("[no-reply]")], room);
      expect(html.split("no space left on MacBook. The agent uses").length).toBe(3); // the line and its tooltip
    }
  });
});
