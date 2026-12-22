import { describe, expect, test } from "bun:test";
import * as React from "react";
import { renderToStaticMarkup } from "react-dom/server";
import { MemoryRouter } from "react-router-dom";
import { CoreProvider, queryKeys, useCore, type AuthMe, type ChatBlock, type MessageSource, type PlatformAdapter, type SteerBlock, type ToolCallBlock, type TurnRecord } from "@ton618/core";
import { TooltipProvider } from "@ton618/ui";
import { WebNavigationProvider } from "../navigation/web";
import { ChatRoomContext, type ChatRoom } from "../workstreams/chat-presentation";
import { traceSteps } from "./chat-trace-steps";
import { TurnView } from "./turn-view";

// TON-357 (owner, image-10): crew messages stay out of the captain chat. What the captain wrote, a
// person's messages, cards, errors and files are drawn as in any other turn.

const PLATFORM: PlatformAdapter = { isDesktop: false, os: "web", apiBaseUrl: "http://127.0.0.1:18618", wsBaseUrl: "ws://127.0.0.1:18618", openExternal: () => undefined };
const VIEWER: AuthMe = { kind: "user", workspaceId: "ws-1", activeWorkspaceId: "ws-1", userId: "u-owner", name: "Owner", role: "owner", signedIn: true };
const ROOM: ChatRoom = { members: [{ userId: "u-owner", name: "Owner", owner: true }], viewerId: "u-owner", captain: { id: "cap-1", name: "aaa" } };

function Seed(): null {
  useCore().queryClient.setQueryData(queryKeys.auth.me(), VIEWER);
  return null;
}
function render(turn: TurnRecord, blocks: ChatBlock[], opts: { room?: ChatRoom | null; live?: boolean } = {}): string {
  return renderToStaticMarkup(
    <MemoryRouter>
      <WebNavigationProvider>
        <CoreProvider platform={PLATFORM} autoConnectWorkspaceEvents={false}>
          <TooltipProvider>
            <Seed />
            <ChatRoomContext.Provider value={opts.room === undefined ? ROOM : opts.room}>
              <TurnView threadId="cap-1" turn={turn} blocks={blocks} isActiveTurn={opts.live} />
            </ChatRoomContext.Provider>
          </TooltipProvider>
        </CoreProvider>
      </WebNavigationProvider>
    </MemoryRouter>,
  );
}

const at = "2026-12-22T01:00:05Z";
let seq = 0;
const base = () => ({ id: `b${++seq}`, turnId: "t1", seq, createdAt: at });
const text = (content: string, streaming = false): ChatBlock => ({ ...base(), kind: "text", content, streaming });
const bash = (command: string): ToolCallBlock => ({ ...base(), kind: "tool_call", callId: `c${seq}`, toolName: "Bash", category: "shell", status: "completed", input: { command }, startedAt: at });
const steer = (over: Partial<SteerBlock>): SteerBlock => ({ ...base(), kind: "steer", steerId: `s${seq}`, text: "", ...over });
const wrote: MessageSource = { kind: "thread", threadId: "crew-7", threadCode: "TH-7", title: "Fix migrations" };
const update = (...status: string[]): MessageSource => ({ kind: "crew_update", items: status.map((s, i) => ({ threadId: `crew-${i}`, threadCode: `TH-${i + 1}`, title: `Work ${i}`, status: s, summary: "The other shots are in Drive." })) });
const crewSteer = (over: Partial<SteerBlock> = {}) => steer({ text: '[message from TH-7 "Fix migrations"]\nCI is red.', source: wrote, ...over });
const turnFrom = (source: MessageSource | undefined, over: Partial<TurnRecord> = {}): TurnRecord => ({
  id: "t1", threadId: "cap-1", turnIndex: 4, source, userMessage: source?.kind === "thread" ? '[message from TH-7 "Fix migrations"]\nPR is up.' : "[crew update]",
  harness: "claude-code", modelKey: "claude-opus-5-5", routeId: "official", status: "completed", startedAt: "2026-12-22T01:00:00Z", completedAt: "2026-12-22T01:00:20Z", ...over,
});
const live = { status: "running" as const, completedAt: undefined };
const file = { id: "a1", kind: "file" as const, name: "report.pdf", path: "/tmp/report.pdf" };

const EMPTY = 'data-quiet="true"';
const LINE = 'data-slot="crew-update-row"';
const ROW = 'data-slot="inbound-message"';
const ANSWER = 'data-slot="chat-answer"';
const count = (html: string, needle: string) => html.split(needle).length - 1;
function expectNothing(html: string): void {
  expect(html).toContain(EMPTY);
  for (const drawn of [LINE, ROW, ANSWER, 'data-slot="chat-captain"', "TH-"]) expect(html).not.toContain(drawn);
}

describe("crew messages stay out of the captain chat", () => {
  test("image-10: finished, wrote, finished, each ended with [no-reply], draw nothing", () => {
    for (const source of [update("completed"), wrote, update("completed", "completed")]) {
      expectNothing(render(turnFrom(source), [bash("ton threads peek TH-7"), text("[no-reply]")]));
      expectNothing(render(turnFrom(source), [bash("ton threads peek TH-7")]));
    }
  });

  test("what the captain wrote is a normal bubble, with no crew line above it", () => {
    const html = render(turnFrom(wrote), [bash("gh pr view 321"), text("PR 321 is up.")]);
    expect(count(html, ANSWER)).toBe(1);
    expect(html).toContain("PR 321 is up.");
    for (const gone of [LINE, ROW, EMPTY]) expect(html).not.toContain(gone);
  });

  test("everything the captain wrote shows, also around a crew message that came in between", () => {
    const html = render(turnFrom(update("completed")), [text("Wave 1 merged."), crewSteer(), bash("gh run list"), text("CI fixed.")]);
    expect(count(html, ANSWER)).toBe(2);
    expect(html).toContain("Wave 1 merged.");
    expect(html).toContain("CI fixed.");
    expect(html).not.toContain(ROW);
  });

  test("an image or a file in the captain's text stays, without the crew's row", () => {
    const html = render(turnFrom(wrote), [text("Here: ![shot](/api/drive/cap-1/files/a.png)"), bash("ls"), text("Shipped, see reports/a.pdf.")]);
    expect(html).toContain("a.png");
    expect(html).toContain("reports/a.pdf");
    expect(html).not.toContain(ROW);
  });
});

describe("what keeps the crew row", () => {
  test.each(["failed", "plan_proposed", "question_requested", "approval_requested"])("a crew report that says %s", (status) => {
    expect(render(turnFrom(update("completed", status)), [text("[no-reply]")])).toContain(LINE);
    const inPersonsTurn = render(turnFrom(undefined, { userMessage: "Ship it", senderUserId: "u-owner" }), [text("On it."), steer({ text: "[crew update]", source: update(status) }), text("Done.")]);
    expect(inPersonsTurn).toContain(ROW);
  });

  test("a file the crew sent", () => {
    expect(render(turnFrom(wrote, { attachments: [file] }), [text("[no-reply]")])).toContain(LINE);
    expect(render(turnFrom(wrote), [text("Ok."), crewSteer({ attachments: [file] }), text("[no-reply]")])).toContain(LINE);
  });

  test("a failed or cancelled turn, and one that holds a plan, a question or an approval", () => {
    for (const over of [{ status: "failed" as const, errorMessage: "boom" }, { status: "cancelled" as const }]) {
      expect(render(turnFrom(wrote, over), [text("Looking.")])).toContain(ROW);
    }
    const plan: ChatBlock = { ...base(), kind: "plan", planId: "p1", title: "Plan", overview: "Do it", markdown: "Do it", status: "approved" } as ChatBlock;
    const question: ChatBlock = { ...base(), kind: "question", questionId: "q1", status: "answered", questions: [] } as unknown as ChatBlock;
    const approval: ChatBlock = { ...base(), kind: "approval", approvalId: "a1", toolName: "Bash", status: "denied" } as unknown as ChatBlock;
    for (const gate of [plan, question, approval]) expect(render(turnFrom(wrote), [gate, text("[no-reply]")])).toContain(ROW);
  });

  test("narration of a turn that then stayed silent keeps its line: no bubble leads to it", () => {
    expect(render(turnFrom(wrote), [text("TH-7 forgot the migration, telling it."), bash("ton threads tell TH-7 x"), text("[no-reply]")])).toContain(LINE);
  });

  test("a message without a stored crew sender", () => {
    const pasted = turnFrom(undefined, { userMessage: '[message from TH-7 "Fix"]\nis this right?', senderUserId: "u-owner" });
    expect(render(pasted, [text("[no-reply]")])).toContain("TH-7");
    expect(render(turnFrom(wrote), [text("a"), steer({ text: '[message from TH-7 "Fix"]\nlost sender' }), text("[no-reply]")])).toContain("lost sender");
    expect(render(turnFrom(wrote), [text("a"), crewSteer({ text: "report\n\nowner words", mergedSteerIds: ["a", "b"] }), text("[no-reply]")])).toContain("owner words");
  });
});

describe("a running turn", () => {
  test("started by crew: only the captain's Working line, whatever the crew reported", () => {
    for (const source of [wrote, update("completed"), update("failed")]) {
      const html = render(turnFrom(source, live), [bash("ton threads peek TH-7"), crewSteer()], { live: true });
      expect(html).toContain("Working");
      for (const gone of [LINE, ROW, EMPTY, "CI is red."]) expect(html).not.toContain(gone);
    }
  });

  test("a [no-reply] that is still arriving never shows", () => {
    for (const part of ["[", "[no-", "[no-reply]"]) {
      const html = render(turnFrom(wrote, live), [bash("ls"), text(part, true)], { live: true });
      expect(html).not.toContain(ANSWER);
      expect(html).toContain("Working");
    }
    expect(render(turnFrom(wrote, live), [text("[note] merged", true)], { live: true })).toContain("[note] merged");
  });
});

describe("a person's words always stay", () => {
  test("a crew message in a person's turn goes, the rest of the turn stays", () => {
    const html = render(turnFrom(undefined, { userMessage: "Ship wave 1", senderUserId: "u-owner" }), [text("Merging now."), crewSteer(), text("Fixed CI, merged.")]);
    for (const shown of ["Ship wave 1", "Merging now.", "Fixed CI, merged."]) expect(html).toContain(shown);
    expect(html).not.toContain(ROW);
  });

  test("a person's message in a crew turn stays, and so does what the captain said around it", () => {
    const html = render(turnFrom(wrote), [text("Looking."), steer({ text: "also check CI", fromPerson: true }), text("CI is green.")]);
    for (const shown of ["Looking.", "also check CI", "CI is green."]) expect(html).toContain(shown);
    expect(html).not.toContain(ROW);
  });

  test("messages from Lark, an issue or another captain keep their rows", () => {
    const lark = steer({ text: "[via lark · conversation oc_1 · from Owner · DM]\n先别合并", source: { kind: "connector", via: "lark", author: "Owner", conversationId: "oc_1" } });
    expect(render(turnFrom(wrote), [text("a"), lark, text("[no-reply]")])).toContain("Lark");
    expect(render(turnFrom({ kind: "thread", threadId: "cap-2", threadCode: "TH-2", title: "outcomes", isBot: true }), [text("Ok.")])).toContain(ROW);
  });

  test("outside a chat nothing changes", () => {
    expect(render(turnFrom(wrote), [text("Told TH-7.")], { room: null })).toContain(ROW);
  });
});

test("the trace of a bubble holds the captain's words between its steps", () => {
  const steps = traceSteps([text("Checking CI first."), bash("gh run list"), text("[no-reply]"), crewSteer(), bash("gh pr merge"), text("Merged.")]);
  expect(steps.map((b) => (b.kind === "text" ? b.content : b.kind))).toEqual(["Checking CI first.", "tool_call", "tool_call"]);
});
