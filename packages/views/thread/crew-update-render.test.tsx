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
            <Seed
              entries={[
                [queryKeys.auth.me(), VIEWER],
                [queryKeys.threads.detail("crew-7"), { thread: { id: "crew-7", captainId: "cap-1", title: "Fix migrations" }, turns: [], blocks: [], latestSeq: 0 }],
                ...[...REPLY_TEXT].filter(([, t]) => t !== LOADING).map(([callId, t]) => [
                  ["crew-replies", "u-owner", "cap-1", "crew-7", callId],
                  t === null
                    ? { threadId: "crew-7", via: "tell", status: "private", private: true }
                    : t === PENDING
                      ? { threadId: "crew-7", via: "tell", status: "pending", pending: true }
                      : t === CANCELLED
                        ? { threadId: "crew-7", via: "tell", status: "cancelled" }
                        : t === LOADING
                          ? undefined
                          : { threadId: "crew-7", via: "tell", status: "delivered", text: `[message from TH-1 "aaa"]\n${t}` },
                ] as [readonly unknown[], unknown]),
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
/** An ids-only crew reply record; its text is what the crew-replies read answers (seeded below). */
const reply = (text: string, threadId = "crew-7"): ToolCallBlock => {
  const callId = `crew-reply-${++seq}`;
  REPLY_TEXT.set(callId, text);
  return {
    id: `b${seq}`, turnId: CREW_TURN.id, seq, kind: "tool_call", callId, toolName: "ton618_crew_reply",
    toolKind: "crew_reply", display: "hidden", category: "other", status: "completed",
    input: { threadId, via: "tell", turnId: "crew-turn-1", at }, startedAt: at, createdAt: at,
  };
};
/** callId -> reply text (null = the viewer can't read the crew; PENDING = not delivered yet). */
const REPLY_TEXT = new Map<string, string | null>();
const PENDING = "\u0000pending";
const CANCELLED = "\u0000cancelled";
/** Not read yet (loading): never seeded into the cache. */
const LOADING = "\u0000loading";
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

  test("M15 v5: a mixed-case shell send never breaks the turn (it still draws, as Needs captain)", () => {
    const tell: ToolCallBlock = { ...bash('ton threads Tell TH-7 "hello"'), output: "ok" };
    const html = render(CREW_TURN, [tell, text("[no-reply]")], ROOM);
    expect(html).toContain('data-turn-id="turn-crew-1"');
    expect(html).toContain(ROW);
    expect(html).toContain("Needs captain");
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
    expect(html).not.toContain('data-slot="crew-update-row"');
    expect(html).toContain('data-slot="inbound-message"');
  });
});

// Review of #314 (TH-2784): conservative compact line, private replies, own captain only.
describe("TON-349 review: the compact line only when we're sure", () => {
  const steer = (over: Partial<SteerBlock>): SteerBlock => ({ id: `s-${++seq}`, turnId: CREW_TURN.id, seq, kind: "steer", text: "", createdAt: at, ...over });
  const crewSteer = (code: string, body: string, status = "message") =>
    steer({
      steerId: `st-${seq}`,
      text: `[message from ${code} "Fix migrations"]\n${body}`,
      source: { kind: "thread", threadId: "crew-7", threadCode: code, title: "Fix migrations" },
      ...(status ? {} : {}),
    });

  test("M1: an owner's Lark message steered into the turn keeps the full turn and stays visible", () => {
    const lark = steer({
      steerId: "st-lark",
      text: "[via lark · conversation oc_1 · from Owner · DM]\n先别合并 #312",
      source: { kind: "connector", via: "lark", author: "Owner", conversationId: "oc_1" },
    });
    const html = render(CREW_TURN, [reply("Use 087."), lark, text("[no-reply]")], ROOM);
    expect(html).not.toContain(ROW);
    expect(html).toContain("Lark");
  });

  test("M1: an issue comment steered into the turn keeps the full turn", () => {
    const comment = steer({
      steerId: "st-ic",
      text: '[issue comment] TON-9 "Docs" (status: in_progress) — Owner commented:\nPlease also cover hot reload.',
      source: { kind: "issue_comment", issueCode: "TON-9", author: "Owner", authorKind: "user" },
    });
    const html = render(CREW_TURN, [reply("Use 087."), comment, text("[no-reply]")], ROOM);
    expect(html).not.toContain(ROW);
  });

  test("a second crew message steered in stays compact and shows as its own request", () => {
    const html = render(CREW_TURN, [reply("Use 087."), crewSteer("TH-7", "Also: which base branch?"), text("[no-reply]")], ROOM);
    expect(html).toContain(ROW);
    // The later question has no reply yet.
    expect(html).toContain('data-label="needs_captain"');
  });

  test("M2: a decision card, an inline error, an image or a restart notice keeps the full turn", () => {
    const card: ToolCallBlock = {
      id: `b${++seq}`, turnId: CREW_TURN.id, seq, kind: "tool_call", callId: "card-1", toolName: "ton618_action_card", toolKind: "action_card",
      category: "other", status: "completed", input: { domain: "outcome", entityId: "oc-1", requestId: "rq-1", kind: "budget" }, startedAt: at, createdAt: at,
    };
    expect(render(CREW_TURN, [card, text("[no-reply]")], ROOM)).not.toContain(ROW);
    const err: ChatBlock = { id: `b${++seq}`, turnId: CREW_TURN.id, seq, kind: "error", code: "permission_denied", message: "denied", createdAt: at };
    expect(render(CREW_TURN, [err, text("[no-reply]")], ROOM)).not.toContain(ROW);
    expect(render({ ...CREW_TURN, status: "cancelled", errorCode: "server_restarted" }, [text("[no-reply]")], ROOM)).not.toContain(ROW);
    expect(render({ ...CREW_TURN, status: "cancelled" }, [text("[no-reply]")], ROOM)).not.toContain(ROW);
    expect(render({ ...CREW_TURN, errorMessage: "partial failure" }, [text("[no-reply]")], ROOM)).not.toContain(ROW);
  });

  test("L1: only hidden records means no View steps", () => {
    const html = render(CREW_TURN, [reply("Use 087."), text("[no-reply]")], ROOM);
    expect(html).not.toContain("View steps");
  });

  test("H1: a reply to a crew the viewer can't read shows 'Reply sent to a private thread', never text", () => {
    const html = render(CREW_TURN, [reply(null as unknown as string), text("[no-reply]")], ROOM);
    expect(html).toContain("Reply sent to a private thread");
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
});

describe("TON-349 review L3: crew steers in a person's turn get the label, not folding", () => {
  test("Needs captain beside a crew question steered into the owner's turn, Answered once replied", () => {
    const ownerTurn: TurnRecord = { ...CREW_TURN, id: "turn-owner", userMessage: "Ship wave 1", source: undefined, senderUserId: "u-owner", status: "completed" };
    const q: SteerBlock = {
      id: "s-q", turnId: ownerTurn.id, seq: 50, kind: "steer", steerId: "st-q", createdAt: at,
      text: '[crew update]\n- TH-7 "Fix migrations" [question_requested] — Which migration number?',
      source: { kind: "crew_update", items: [{ threadId: "crew-7", threadCode: "TH-7", title: "Fix migrations", status: "question_requested", summary: "Which migration number?" }] },
    };
    const before = render(ownerTurn, [text("Merging."), q, text("Still merging.")], ROOM);
    expect(before).not.toContain(ROW);
    expect(before).toContain('data-label="needs_captain"');
    const r = { ...reply("Use 087."), seq: 60, turnId: ownerTurn.id };
    const after = render(ownerTurn, [text("Merging."), q, r, text("Done.")], ROOM);
    expect(after).toContain('data-label="answered"');
  });
});

// Review v2 of #314 (TH-2784): images, stamp-only bubbles, full-view pairing, pending replies,
// and a live crew turn streams normally.
describe("TON-349 review v2", () => {
  test("M2: an earlier Markdown image in captain text keeps the full turn (never folded away)", () => {
    const steer: SteerBlock = {
      id: `s-${++seq}`, turnId: CREW_TURN.id, seq, kind: "steer", steerId: `st-${seq}`, createdAt: at,
      text: '[message from TH-7 "Fix migrations"]\nAlso the base branch?',
      source: { kind: "thread", threadId: "crew-7", threadCode: "TH-7", title: "Fix migrations" },
    };
    const html = render(CREW_TURN, [text("Here is the graph: ![deps](/api/drive/cap-1/files/renders/deps.png)"), steer, text("[no-reply]")], ROOM);
    expect(html).not.toContain(ROW);
    expect(html).toContain("deps.png");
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

  test("M7: the opening question counts in the full view too (a later question stays Needs captain)", () => {
    // Reviewer repro: prompt = TH-7's question; TH-7 asks again; ONE reply after both; then a
    // person steers (forcing the full view). In order, that reply answers the opening question,
    // so the second one is still waiting.
    const q2: SteerBlock = {
      id: `s-${++seq}`, turnId: CREW_TURN.id, seq, kind: "steer", steerId: `st-${seq}`, createdAt: at,
      text: '[crew update]\n- TH-7 "Fix migrations" [question_requested] — And the down migration?',
      source: { kind: "crew_update", items: [{ threadId: "crew-7", threadCode: "TH-7", title: "Fix migrations", status: "question_requested", summary: "And the down migration?" }] },
    };
    const r = reply("Use 087.");
    const person: SteerBlock = { id: `s-${++seq}`, turnId: CREW_TURN.id, seq, kind: "steer", steerId: `st-${seq}`, text: "keep it short", fromPerson: true, createdAt: at };
    const html = render(CREW_TURN, [text("Looking."), q2, text("Checking."), r, person, text("ok")], ROOM);
    expect(html).not.toContain(ROW);
    expect(html).toContain('data-label="needs_captain"');
    expect(html).not.toContain('data-label="answered"');
  });

  test("M8: a reply the crew hasn't taken yet doesn't count as Answered and reads as waiting", () => {
    const r = reply(PENDING);
    const html = render(CREW_TURN, [r, text("[no-reply]")], ROOM);
    expect(html).toContain(ROW);
    expect(html).toContain('data-label="needs_captain"');
    expect(html).not.toContain('data-label="answered"');
  });

  test("M9: while the crew-started turn is live it streams normally (no compact line yet)", () => {
    const live = { ...CREW_TURN, status: "running" as const, completedAt: undefined };
    const html = render(live, [text("Merged TON-342 — next up")], ROOM);
    expect(html).not.toContain(ROW);
    expect(html).toContain("Merged TON-342");
  });
});

// Review v3 of #314 (TH-2784).
describe("TON-349 review v3", () => {
  const crewSteer = () => {
    const s: SteerBlock = {
      id: `s-${++seq}`, turnId: CREW_TURN.id, seq, kind: "steer", steerId: `st-${seq}`, createdAt: at,
      text: '[message from TH-7 "Fix migrations"]\nAlso the base branch?',
      source: { kind: "thread", threadId: "crew-7", threadCode: "TH-7", title: "Fix migrations" },
    };
    return s;
  };

  for (const [label, md] of [
    ["a reference-style image", "See the plot: ![plot][img]\n\n[img]: /api/drive/cap-1/files/renders/plot.png"],
    ["an image with bracketed alt text", "See ![plot [north]](https://example.org/p.png)"],
    ["a bare file reference", "Rendered renders/plot.png for review."],
  ] as const) {
    test(`M2: ${label} anywhere in the turn keeps the full turn`, () => {
      const html = render(CREW_TURN, [text(md), crewSteer(), text("[no-reply]")], ROOM);
      expect(html).not.toContain(ROW);
    });
  }

  test("M8: a reply read still loading is not Answered", () => {
    const html = render(CREW_TURN, [reply(LOADING), text("[no-reply]")], ROOM);
    expect(html).toContain(ROW);
    expect(html).toContain('data-label="needs_captain"');
    expect(html).not.toContain('data-label="answered"');
  });

  test("M10: a cancelled reply is not Answered", () => {
    const html = render(CREW_TURN, [reply(CANCELLED), text("[no-reply]")], ROOM);
    expect(html).toContain('data-label="needs_captain"');
    expect(html).not.toContain('data-label="answered"');
  });

  test("TON-370: a crew question keeps the note about the ton CLI, which is said only once", () => {
    const note = {
      ...bash("unused"), callId: "runtime-cli", toolName: "ton618_runtime_cli", toolKind: "runtime_cli", display: "hidden", category: "other",
      input: { reason: "no space left on MacBook", ownCli: true },
    } as ToolCallBlock;
    for (const room of [null, ROOM]) {
      const html = render(CREW_TURN, [note, bash("ls"), text("[no-reply]")], room);
      expect(html.split("no space left on MacBook. The agent uses").length).toBe(3); // the line and its tooltip
    }
    expect(render(CREW_TURN, [bash("ls"), text("[no-reply]")], ROOM)).toContain(ROW);
  });
});
