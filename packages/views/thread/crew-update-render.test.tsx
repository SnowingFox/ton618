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
  type SteerBlock,
  type ToolCallBlock,
  type TurnRecord,
} from "@ton618/core";
import { TooltipProvider } from "@ton618/ui";
import { WebNavigationProvider } from "../navigation/web";
import { ChatRoomContext, type ChatRoom } from "../workstreams/chat-presentation";
import { TurnView } from "./turn-view";

// TON-349: crew traffic in the captain chat is one update line (crew, status, Needs captain /
// Answered, last reply preview), and a captain's message inside a crew thread is the captain's
// chat bubble with avatar, name and time.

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
            <Seed entries={[[queryKeys.auth.me(), VIEWER]]} />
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
const reply = (text: string): ToolCallBlock => ({
  id: `b${++seq}`, turnId: CREW_TURN.id, seq, kind: "tool_call", callId: `c${seq}`, toolName: "ton618_crew_reply",
  toolKind: "crew_reply", display: "hidden", category: "other", status: "completed",
  input: { threadId: "crew-7", threadCode: "TH-7", via: "tell", text }, startedAt: at, createdAt: at,
});
const text = (content: string): ChatBlock => ({ id: `b${++seq}`, turnId: CREW_TURN.id, seq, kind: "text", content, createdAt: at });

const ROW = 'data-slot="crew-update-row"';

describe("TON-349: crew update line in the captain chat", () => {
  test("a crew question the captain hasn't answered reads Needs captain, with no captain bubble", () => {
    const html = render(CREW_TURN, [bash("ton threads peek TH-7 --ai"), text("[no-reply]")], ROOM);
    expect(html).toContain(ROW);
    expect(html).toContain('data-label="needs_captain"');
    expect(html).toContain("Needs captain");
    expect(html).toContain("has a question");
    expect(html).not.toContain('data-slot="chat-answer"');
    expect(html).not.toContain('data-slot="inbound-message"');
  });

  test("after the captain tells the crew: Answered, with a one-line preview of its reply", () => {
    const html = render(CREW_TURN, [bash("ton threads tell TH-7 'Use 087'"), reply("Use 087 and restack on main.\nThen ping me."), text("[no-reply]")], ROOM);
    expect(html).toContain('data-label="answered"');
    expect(html).toContain('data-slot="crew-update-preview"');
    const preview = html.slice(html.indexOf('data-slot="crew-update-preview"'));
    expect(preview).toContain("</span> Use 087 and restack on main.</p>");
    expect(preview).not.toContain("</span> Use 087 and restack on main.\nThen ping me.");
  });

  test("text the captain wrote for the owner stays a captain bubble under the line", () => {
    const html = render(CREW_TURN, [reply("Use 087."), text("TON-342 merged; TON-345 is next.")], ROOM);
    expect(html).toContain(ROW);
    expect(html).toContain('data-slot="chat-answer"');
    expect(html).toContain("TON-342 merged; TON-345 is next.");
  });

  test("a person's steer into the turn keeps the full chat turn (never folded into a line)", () => {
    const steer: SteerBlock = { id: "s1", turnId: CREW_TURN.id, seq: 9, kind: "steer", steerId: "s1", text: "also check CI", fromPerson: true, createdAt: at };
    const html = render(CREW_TURN, [reply("Use 087."), steer, text("Checked CI too.")], ROOM);
    expect(html).not.toContain(ROW);
    expect(html).toContain("also check CI");
  });

  test("a failed crew-triggered turn keeps its full view (Retry lives there)", () => {
    const html = render({ ...CREW_TURN, status: "failed", errorMessage: "boom" }, [], ROOM);
    expect(html).not.toContain(ROW);
  });

  test("outside chat presentation nothing changes", () => {
    const html = render(CREW_TURN, [reply("Use 087."), text("[no-reply]")], null);
    expect(html).not.toContain(ROW);
  });
});

describe("TON-349: captain messages inside a crew thread", () => {
  const brief: TurnRecord = {
    ...CREW_TURN,
    id: "turn-brief",
    threadId: "crew-7",
    userMessage: '[message from TH-1 "aaa"]\nMap every Go package under **server/**.',
    source: { kind: "thread", threadId: "cap-1", threadCode: "TH-1", title: "aaa", isBot: true },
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
      source: { kind: "thread", threadId: "cap-1", threadCode: "TH-1", title: "aaa", isBot: true }, createdAt: at,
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
    expect(html).not.toContain('data-slot="crew-update-row"');
    expect(html).toContain('data-slot="inbound-message"');
  });
});
