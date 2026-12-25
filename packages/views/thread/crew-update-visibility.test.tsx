import { describe, expect, test } from "bun:test";
import * as React from "react";
import { renderToStaticMarkup } from "react-dom/server";
import { MemoryRouter } from "react-router-dom";
import { CoreProvider, queryKeys, useCore, type AuthMe, type ChatBlock, type MessageSource, type PlatformAdapter, type SteerBlock, type ToolCallBlock, type TurnRecord } from "@ton618/core";
import { TooltipProvider } from "@ton618/ui";
import { WebNavigationProvider } from "../navigation/web";
import { ChatRoomContext, type ChatRoom } from "../workstreams/chat-presentation";
import { traceSteps } from "./chat-trace-steps";
import { captainTexts, crewTurnView } from "./crew-update-visibility";
import { partitionTurnBlocks, splitTurnIntoSegments } from "./transcript-segments";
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
const PROPOSAL = '[message from TH-7 "Fix migrations"]\n[flow proposal] FL-20 Rollout: approve a new step\nDecide with `ton flows accept FL-20 1234abcd` or `ton flows decline FL-20 1234abcd`.';
const proposal = wrote;
const live = { status: "running" as const, completedAt: undefined };
const file = { id: "a1", kind: "file" as const, name: "report.pdf", path: "/tmp/report.pdf" };

const split = (blocks: ChatBlock[]) => splitTurnIntoSegments(partitionTurnBlocks(blocks), Date.parse("2026-12-22T01:00:00Z"), Date.parse("2026-12-22T01:00:20Z"));
const EMPTY = 'data-quiet="true"';
const ROW = 'data-slot="inbound-message"';
const ANSWER = 'data-slot="chat-answer"';
const count = (html: string, needle: string) => html.split(needle).length - 1;
function expectNothing(html: string): void {
  expect(html).toContain(EMPTY);
  for (const drawn of [ROW, ANSWER, 'data-slot="chat-captain"', "TH-"]) expect(html).not.toContain(drawn);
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
    for (const gone of [ROW, EMPTY]) expect(html).not.toContain(gone);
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

// Owner, image-14: three rows were left because the captain had written itself a note. The turns have
// the block order of the stored ones (1ff3d57b, a6793a28, 91e3f530), with other words.
describe("a turn the captain closed with [no-reply] draws nothing, also with working notes (TON-379)", () => {
  const note = "Both fixes are on main. Resuming the two reviews first.";
  const reply = () => ({ ...bash(""), toolName: "ton618_crew_reply", category: "other" }) as ChatBlock;
  const STORED: Array<{ label: string; source: MessageSource; blocks: () => ChatBlock[] }> = [
    { label: "finished: a tool, a note, tools", source: update("completed"), blocks: () => [bash("gh run list"), text(note), bash("ton threads list"), reply(), reply(), text("[no-reply]")] },
    { label: "wrote: a note, tools, two more crew messages", source: wrote, blocks: () => [text(note), bash("ton drive ls"), reply(), crewSteer(), steer({ text: "[crew update]", source: update("completed") }), text("[no-reply]")] },
    { label: "wrote: a note, tools", source: wrote, blocks: () => [text(note), bash("ton issues list"), reply(), text("[no-reply]")] },
  ];
  test.each(STORED)("$label", ({ source, blocks }) => {
    const html = render(turnFrom(source), blocks());
    expectNothing(html);
    expect(html).not.toContain(note);
    expect(html).not.toContain("View trace");
  });

  test("a turn that just stops after its tools, with no closing text", () => {
    expectNothing(render(turnFrom(wrote), [text(note), bash("ton threads tell TH-7 x")]));
  });

  test("the captain's last word still shows, also with a thought or blank text after it", () => {
    const thought = { ...base(), kind: "thinking", content: "hm" } as ChatBlock;
    for (const end of [[], [thought], [text("  ")]]) {
      const html = render(turnFrom(wrote), [bash("gh pr view"), text("PR 321 is up."), ...end]);
      expect(count(html, ANSWER)).toBe(1);
      expect(html).toContain("PR 321 is up.");
      expect(html).not.toContain(ROW);
    }
  });

  test("a plain text is a note whatever its length or place (review of #331, M2)", () => {
    for (const size of [11, 279, 280, 900]) {
      const words = "S".repeat(size);
      for (const blocks of [
        [text(words), bash("pwd")],
        [text(words), text("[no-reply]")],
        [text(words), bash("pwd"), text("[no-reply]")],
        [text(words), bash("pwd"), crewSteer(), bash("ls"), text("[no-reply]")],
        [text(words), text("[no-reply]"), crewSteer(), text("[no-reply]"), text("  ")],
      ]) {
        const html = render(turnFrom(wrote), blocks);
        expectNothing(html);
        expect(html).not.toContain(words);
      }
      expect(render(turnFrom(wrote), [bash("pwd"), text(words)])).toContain(words);
    }
  });

  // Turn 851 (822341db): a warning for the owner, finished before more crew news came in.
  test("[no-reply] answers only what came in last: a finished answer before it stays", () => {
    for (const words of ["Found a bug that is live now.", `Found a bug that is live now. ${"word ".repeat(70)}`]) {
      for (const end of [[text("[no-reply]")], [bash("ls"), text("[no-reply]")], [text("Note to self."), bash("ls")], [crewSteer(), text("[no-reply]")]]) {
        const html = render(turnFrom(wrote), [bash("gh pr view"), bash("ls"), text(words), crewSteer(), ...end]);
        expect(count(html, ANSWER)).toBe(1);
        expect(html).toContain("Found a bug that is live now.");
        for (const gone of [ROW, "Note to self.", "[no-reply]"]) expect(html).not.toContain(gone);
      }
    }
  });

  test("a person's message that crew news follows at once is still answered as a person's", () => {
    const report = `The full story. ${"word ".repeat(70)}`;
    const person = () => steer({ text: "what happened?", fromPerson: true });
    const thinking = () => ({ ...base(), kind: "thinking", content: "hm" }) as ChatBlock;
    for (const between of [[], [thinking()]]) {
      expect(render(turnFrom(wrote), [bash("ls"), person(), ...between, crewSteer(), text(report), bash("pwd")])).toContain("The full story.");
    }
    expect(render(turnFrom(wrote), [bash("ls"), person(), text("All good."), crewSteer(), text(report), bash("pwd")])).not.toContain("The full story.");
  });

  test("the other way round: a note before the crew message goes, the closing answer shows", () => {
    for (const note of ["Note to self.", `Note to self. ${"word ".repeat(70)}`]) {
      const html = render(turnFrom(wrote), [text(note), bash("ls"), crewSteer(), text("CI is fixed.")]);
      expect(count(html, ANSWER)).toBe(1);
      expect(html).toContain("CI is fixed.");
      expect(html).not.toContain("Note to self.");
    }
  });

  test("a finished answer before a failed crew shows, and so does the word on that crew", () => {
    const html = render(turnFrom(wrote), [text("Found a bug."), steer({ text: "[crew update]", source: update("failed") }), bash("ls"), text("Asked it to retry.")]);
    expect(html).not.toContain(ROW);
    expect(count(html, ANSWER)).toBe(2);
    expect(html.indexOf("Asked it to retry.")).toBeGreaterThan(html.indexOf("Found a bug."));
  });
});

// Owner, 2026-12-25, image-2: "TH-2784 failed, Answered" under a turn that the captain had ended with [no-reply].
describe("a crew that needs a look has one quiet line only while the captain has not dealt with it (TON-496)", () => {
  const crewReply = (threadId = "crew-0") => ({ ...bash(""), toolName: "ton618_crew_reply", toolKind: "crew_reply", display: "hidden", category: "other", input: { threadId, via: "tell" } }) as ChatBlock;
  const silent = () => text("[no-reply]");
  const NEEDS = ["failed", "plan_proposed", "question_requested", "approval_requested"];
  const inOwnersTurn = (source: MessageSource, ...after: Array<() => ChatBlock>) =>
    render(turnFrom(undefined, { userMessage: "Ship it", senderUserId: "u-owner" }), [text("On it."), steer({ text: "[crew update]", source }), ...after.map((make) => make())]);

  test("the turn of the screenshot: notes, answers to two crews, more news, [no-reply]", () => {
    expectNothing(render(turnFrom({ ...update("failed", "completed"), report: "done" }), [
      text("The reviewer's turn was stopped."), bash("ton threads create"), crewReply(), crewReply(), text("I use its branch."), silent(),
      steer({ text: "[crew update]", source: { ...update("completed"), report: "done" } }), silent(),
    ]));
  });

  test.each(NEEDS)("%s: gone once the captain said, answered or chose to say nothing", (status) => {
    for (const source of [update(status), { ...update(status), report: "done" as const }]) {
      expectNothing(render(turnFrom(source), [silent()]));
      expectNothing(render(turnFrom(source), [text("Note."), bash("ton threads tell TH-1 x"), crewReply()]));
      const said = render(turnFrom(source), [bash("ls"), text("TH-1 goes on.")]);
      expect(said).toContain("TH-1 goes on.");
      expect(said).not.toContain(ROW);
      for (const after of [silent, () => crewReply(), () => text("Done.")]) expect(inOwnersTurn(source, after)).not.toContain(ROW);
    }
  });

  test.each(NEEDS)("%s: one line, without a pill, when the turn just ends, fails or is stopped", (status) => {
    const words = { failed: "failed", plan_proposed: "plan proposed", question_requested: "question requested", approval_requested: "approval requested" }[status]!;
    for (const html of [
      render(turnFrom(update("completed", status)), []),
      render(turnFrom(update("completed", status)), [text("Looking."), bash("ls")]),
      render(turnFrom(update("completed", status), { status: "failed", errorMessage: "boom" }), []),
      render(turnFrom(update("completed", status), { status: "cancelled" }), [text("Looking.")]),
      inOwnersTurn(update("completed", status), () => bash("ls")),
    ]) {
      expect(count(html, ROW)).toBe(1);
      expect(html).toContain("TH-2");
      expect(html).toContain(`>${words}<`);
      for (const gone of [">completed<", "Answered", "Needs captain", "crew-update"]) expect(html).not.toContain(gone);
    }
  });

  test("an answer to one crew settles only that one", () => {
    const two = update("failed", "question_requested", "completed");
    const line = (...replies: string[]) => count(render(turnFrom(two), [bash("ls"), ...replies.map((id) => crewReply(id))]), ROW);
    expect([line(), line("crew-0"), line("crew-2"), line("crew-9"), line("crew-1", "crew-0")]).toEqual([1, 1, 1, 1, 0]);
    // An answer from before the failure came in is none.
    expect(count(render(turnFrom(wrote), [crewReply(), steer({ text: "[crew update]", source: update("failed") }), bash("ls")]), ROW)).toBe(1);
  });

  test("a failure the server calls routine is over, a question is not", () => {
    const line = (status: string) => count(render(turnFrom({ ...update(status), report: "routine" }), [bash("ls")]), ROW);
    expect([line("failed"), line("question_requested")]).toEqual([0, 1]);
  });

  test("[no-reply] in an earlier part settles nothing that came later", () => {
    const later = (...after: ChatBlock[]) => render(turnFrom(wrote), [silent(), steer({ text: "[crew update]", source: update("failed") }), ...after]);
    expect(count(later(bash("ls")), ROW)).toBe(1);
    expectNothing(later(silent()));
    // What came in back to back is dealt with together.
    expectNothing(render(turnFrom(update("failed")), [crewSteer(), silent()]));
  });

  test("while the turn runs there is no line that would go away again", () => {
    for (const source of [update("failed"), { ...update("failed"), report: "done" as const }]) {
      expect(render(turnFrom(source, live), [bash("ls")], { live: true })).not.toContain(ROW);
    }
    expect(inOwnersTurn(update("failed"))).toContain(ROW);
  });

  test("crew that needs nothing never has a line: finished, stopped, a message, a file, a failed turn of the captain", () => {
    for (const source of [update("completed"), update("cancelled"), wrote]) {
      for (const over of [{}, { attachments: [file] }, { status: "failed" as const, errorMessage: "boom" }, { status: "cancelled" as const }]) {
        expect(render(turnFrom(source, over), [])).not.toContain(ROW);
      }
      expect(inOwnersTurn(source, () => bash("ls"))).not.toContain(ROW);
    }
    expect(render(turnFrom(wrote), [text("Ok."), crewSteer({ attachments: [file] }), silent()])).not.toContain(ROW);
  });

  test("a turn that failed, was stopped or holds a plan, a question or an approval shows everything the captain wrote", () => {
    for (const over of [{ status: "failed" as const, errorMessage: "boom" }, { status: "cancelled" as const }]) {
      expect(render(turnFrom(wrote, over), [text("Looking."), bash("ls"), text("Half of")])).toContain("Half of");
    }
    const plan: ChatBlock = { ...base(), kind: "plan", planId: "p1", title: "Plan", overview: "Do it", markdown: "Do it", status: "approved" } as ChatBlock;
    const question: ChatBlock = { ...base(), kind: "question", questionId: "q1", status: "answered", questions: [] } as unknown as ChatBlock;
    const approval: ChatBlock = { ...base(), kind: "approval", approvalId: "a1", toolName: "Bash", status: "denied" } as unknown as ChatBlock;
    for (const gate of [plan, question, approval]) {
      const html = render(turnFrom(wrote), [gate, text("Here it is.")]);
      expect(html).toContain("Here it is.");
      expect(html).not.toContain(ROW);
    }
  });

  test("every order of up to four parts after a failed crew: a line exactly when nothing was said, answered or closed", () => {
    const PARTS = { tool: () => bash("ls"), note: () => text("NOTE"), silent, reply: () => crewReply(), other: () => crewReply("crew-9"), thought: () => ({ ...base(), kind: "thinking", content: "hm" }) as ChatBlock, blank: () => text("  "), news: () => crewSteer() };
    type Part = keyof typeof PARTS;
    const names = Object.keys(PARTS) as Part[];
    const orders = (n: number): Part[][] => (n === 0 ? [[]] : orders(n - 1).flatMap((o) => names.map((p) => [...o, p])));
    const wrong = [0, 1, 2, 3, 4].flatMap(orders).filter((order) => {
      const turn = turnFrom(update("failed"));
      const blocks = order.map((p) => PARTS[p]());
      const view = crewTurnView({ inChat: true, turn, segments: split(blocks), blocks, isActiveTurn: false });
      const parts = order.join(" ").split("news").map((part) => part.trim().split(" ").filter((p) => !["thought", "blank", "other"].includes(p)));
      const dealt = order.includes("reply") || parts.some((part) => ["note", "silent"].includes(part.at(-1) ?? ""));
      return view.hidePrompt !== dealt || view.segments.some((seg) => seg.steerAfter);
    });
    expect(wrong.map((o) => o.join(" "))).toEqual([]);
  });

  test("a message without a stored crew sender is somebody else's", () => {
    const pasted = turnFrom(undefined, { userMessage: '[message from TH-7 "Fix"]\nis this right?', senderUserId: "u-owner" });
    expect(render(pasted, [silent()])).toContain("TH-7");
    expect(render(turnFrom(wrote), [text("a"), steer({ text: '[message from TH-7 "Fix"]\nlost sender' }), silent()])).toContain("lost sender");
    expect(render(turnFrom(wrote), [text("a"), crewSteer({ text: "report\n\nowner words", mergedSteerIds: ["a", "b"] }), silent()])).toContain("owner words");
  });

  test.each([
    { label: "no sender", source: { kind: "thread" } },
    { label: "a blank sender id", source: { kind: "thread", threadId: "  ", threadCode: "TH-7" } },
    { label: "no items", source: { kind: "crew_update" } },
    { label: "an item without a thread id", source: { kind: "crew_update", items: [{ threadCode: "TH-7", status: "completed" }] } },
    { label: "an item without a status", source: { kind: "crew_update", items: [{ threadId: "crew-1", threadCode: "TH-7" }] } },
    { label: "a status nobody knows", source: { kind: "crew_update", items: [{ threadId: "crew-1", threadCode: "TH-7", status: "paused" }] } },
    { label: "a flow proposal", source: proposal },
  ])("crew with $label counts as one that needs a look", ({ source }) => {
    const turn = turnFrom(source as unknown as MessageSource, { userMessage: source === proposal ? PROPOSAL : '[message from TH-7 "Fix"]\nPR is up.' });
    expect(count(render(turn, [bash("ls")]), ROW)).toBe(1);
    expect(render(turn, [silent()])).toContain(EMPTY);
  });
});

describe("the captain's own words and files are never lost (review M2)", () => {
  const FILES = "The export:\n\n```files\nreports/q4.csv\n```";

  test("a files block before a tool shows like an image does", () => {
    const html = render(turnFrom(wrote), [text(FILES), bash("pwd"), text("[no-reply]")]);
    expect(html).toContain("q4.csv");
    expect(html).not.toContain(ROW);
    const done = render(turnFrom(wrote), [text(FILES), bash("pwd"), text("Finished.")]);
    expect(done).toContain("q4.csv");
    expect(done).toContain("Finished.");
  });

  // Review of #331 (TH-2783, M1): the last word took the place of the file picked as the final text.
  const thought = () => ({ ...base(), kind: "thinking", content: "hm" }) as ChatBlock;
  const FILLERS = [{ label: "a blank text", filler: () => text("  ") }, { label: "a thought", filler: thought }];
  const IMAGE = "Here: ![shot](/api/drive/cap-1/files/q4.csv.png)";

  test.each(FILLERS)("a file or an image stays, in order, when $label follows the last word", ({ filler }) => {
    for (const deliverable of [FILES, IMAGE]) {
      const silent = render(turnFrom(wrote), [text(deliverable), bash("pwd"), text("[no-reply]"), filler()]);
      expect(silent).toContain("q4.csv");
      expect(silent).not.toContain(EMPTY);
      const answered = render(turnFrom(wrote), [text(deliverable), bash("pwd"), text("Finished."), filler()]);
      expect(answered.indexOf("q4.csv")).toBeGreaterThan(-1);
      expect(answered.indexOf("Finished.")).toBeGreaterThan(answered.indexOf("q4.csv"));
    }
  });

  test.each(FILLERS)("a long report that shows stays when a short last word and $label follow", ({ filler }) => {
    const html = render(turnFrom(wrote), [text(`Long report. ${"word ".repeat(70)}`), bash("pwd"), text("Finished."), filler()]);
    expect(html).toContain("Long report.");
    expect(html.indexOf("Finished.")).toBeGreaterThan(html.indexOf("Long report."));
  });

  test("every kind of media shows before a tool that never reported its end", () => {
    const stuck = () => ({ ...bash("pwd"), status: "running" }) as ChatBlock;
    for (const [content, mark] of [[FILES, "q4.csv"], [IMAGE, "q4.csv.png"], ["Look:\n\n```chart\n{\"type\":\"kpi\"}\n```", "Look:"], ["Look:\n\n```mermaid\ngraph TD;A-->B\n```", "Look:"], ["Look:\n\n```svg\n<svg/>\n```", "Look:"]] as const) {
      for (const end of [[], [text("[no-reply]")], [text("[no-reply]"), text(" ")], [thought()]]) {
        expect(render(turnFrom(wrote), [text(content), stuck(), ...end])).toContain(mark);
      }
    }
  });

  test("every order of media, tool, thought, blank, short text, long text and [no-reply]", () => {
    const PARTS = ["media", "tool", "thought", "blank", "short", "long", "silent"] as const;
    type Part = (typeof PARTS)[number];
    const orders = (n: number): Part[][] => (n === 0 ? [[]] : orders(n - 1).flatMap((o) => PARTS.map((p) => [...o, p])));
    const wrong = [1, 2, 3, 4].flatMap(orders).flatMap((order) => {
      const blocks = order.map((part, i): ChatBlock => {
        if (part === "tool") return bash("pwd");
        if (part === "thought") return thought();
        if (part === "blank") return text("  ");
        if (part === "silent") return text("[no-reply]");
        if (part === "long") return text(`LONG_${i} ${"word ".repeat(70)}`);
        return text(part === "media" ? `MEDIA_${i}\n\n\`\`\`files\nreports/f${i}.csv\n\`\`\`` : `SHORT_${i}`);
      });
      const html = render(turnFrom(wrote), blocks);
      const last = order.findLastIndex((p) => p !== "thought" && p !== "blank");
      const word = order[last] === "short" || order[last] === "long" ? [`${order[last]!.toUpperCase()}_${last}`] : [];
      const due = [...order.flatMap((p, i) => (p === "media" ? [`MEDIA_${i}`, `f${i}.csv`] : [])), ...word];
      const at = due.map((d) => html.indexOf(d));
      const inOrder = at.every((x, i) => x >= 0 && (i === 0 || x > at[i - 1]!));
      const quiet = due.length > 0 || html.includes(EMPTY);
      // Every plain text that isn't on screen is in the trace, and none that is.
      const { shown } = captainTexts(split(blocks), () => "crew");
      const plain = order.flatMap((p, i) => (p === "short" || p === "long" ? [{ mark: `${p.toUpperCase()}_${i}`, block: blocks[i]! }] : []));
      const listed = traceSteps(blocks, shown);
      const once = plain.every(({ mark, block }) => html.includes(mark) !== listed.includes(block)) && (word.length > 0 || order[last] === "media" || plain.every(({ mark }) => !html.includes(mark)));
      const clean = !["[no-reply]", ROW, "View trace"].some((x) => html.includes(x));
      return inOrder && quiet && once && clean ? [] : [order.join(" ")];
    });
    expect(wrong).toEqual([]);
  }, 60_000);

  test("every order of up to two parts on both sides of a crew message is decided side by side", () => {
    const PARTS = ["media", "tool", "thought", "blank", "short", "long", "silent"] as const;
    type Part = (typeof PARTS)[number];
    const sides: Part[][] = PARTS.flatMap((a) => [[a], ...PARTS.map((b) => [a, b])]);
    const build = (order: Part[], from: number) => order.map((part, i): ChatBlock => {
      if (part === "tool") return bash("pwd");
      if (part === "thought") return thought();
      if (part === "blank") return text("  ");
      if (part === "silent") return text("[no-reply]");
      if (part === "media") return text(`MEDIA_${from + i}\n\n\`\`\`files\nreports/f${from + i}.csv\n\`\`\``);
      return text(`${part.toUpperCase()}_${from + i}${part === "long" ? ` ${"word ".repeat(70)}` : ""}`);
    });
    const marks = (order: Part[], from: number) => {
      const last = order.findLastIndex((p) => p !== "thought" && p !== "blank");
      const mark = (i: number) => `${order[i]!.toUpperCase()}_${from + i}`;
      const plain = order.flatMap((p, i) => (p === "short" || p === "long" ? [i] : []));
      const answered = ["short", "long", "media"].includes(order[last]!);
      return { due: order.flatMap((p, i) => (p === "media" || (i === last && plain.includes(i)) ? [mark(i)] : [])), gone: answered ? [] : plain.map(mark) };
    };
    const wrong = sides.flatMap((before) => sides.flatMap((after) => {
      const html = render(turnFrom(wrote), [...build(before, 0), crewSteer(), ...build(after, 5)]);
      const [a, b] = [marks(before, 0), marks(after, 5)];
      const at = [...a.due, ...b.due].map((m) => html.indexOf(m));
      const ok = at.every((x, i) => x >= 0 && (i === 0 || x > at[i - 1]!)) && ![...a.gone, ...b.gone, ROW, "[no-reply]"].some((x) => html.includes(x)) && html.includes(EMPTY) === (at.length === 0);
      return ok ? [] : [`${before.join(" ")} | ${after.join(" ")}`];
    }));
    expect(wrong).toEqual([]);
  }, 60_000);

  test("words before a subagent launch are a note, not the last word; a card after them takes nothing away", () => {
    const task = { ...base(), kind: "task", task: { taskId: "k1", kind: "subagent", title: "Check", status: "completed", startedAt: at, completedAt: at } } as ChatBlock;
    expect(render(turnFrom(wrote), [bash("ls"), { ...text("Launching a check."), seq: task.seq - 1 }, task])).not.toContain("Launching a check.");
    const card = { ...bash(""), toolName: "ton618_action_card", toolKind: "action_card" } as ChatBlock;
    expect(render(turnFrom(wrote), [bash("ls"), text("Please decide on this."), thought(), card])).toContain("Please decide on this.");
  });

  test("a person's message in a silent turn stays, with nothing of the turn around it", () => {
    const html = render(turnFrom(wrote), [text("TH-7 forgot the migration."), bash("pwd"), steer({ text: "stop", fromPerson: true }), text("[no-reply]")]);
    expect(html).toContain("stop");
    for (const gone of ["View trace", "TH-7", ROW]) expect(html).not.toContain(gone);
  });
});

describe("a running turn", () => {
  test("started by crew: only the captain's Working line", () => {
    for (const source of [wrote, update("completed")]) {
      const html = render(turnFrom(source, live), [bash("ton threads peek TH-7"), crewSteer()], { live: true });
      expect(html).toContain("Working");
      for (const gone of [ROW, EMPTY, "CI is red."]) expect(html).not.toContain(gone);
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

describe("no order of words, tools and [no-reply] loses what the captain wrote for the chat (review M2, TON-379)", () => {
  type Part = "note" | "tool" | "silent" | "thought";
  const PARTS: Part[] = ["note", "tool", "silent", "thought"];
  const orders = (length: number): Part[][] => (length === 0 ? [[]] : orders(length - 1).flatMap((o) => PARTS.map((p) => [...o, p])));
  const build = (order: readonly Part[], from = 0): ChatBlock[] =>
    order.map((part, i) => {
      if (part === "note") return text(`NOTE_${from + i}`);
      if (part === "tool") return bash("pwd");
      if (part === "thought") return { ...base(), kind: "thinking", content: "hm" } as ChatBlock;
      return text("[no-reply]");
    });
  /**
   * Notes that went missing. With a bubble on screen, every note is in it or in the trace it opens. With
   * none, the captain had nothing for the owner: only a note that is its last word would be missing.
   */
  const lost = (blocks: ChatBlock[]): string[] => {
    const html = render(turnFrom(wrote), blocks);
    const listed = traceSteps(blocks, captainTexts(split(blocks), (s) => (s ? "other" : "crew")).shown).flatMap((b) => (b.kind === "text" ? [b.content] : []));
    for (const gone of ["[no-reply]", ROW]) expect(html).not.toContain(gone);
    expect(listed.filter((t) => t.includes("no-reply"))).toEqual([]);
    const notes = blocks.flatMap((b) => (b.kind === "text" && b.content.startsWith("NOTE_") ? [b.content] : []));
    const said = blocks.filter((b) => b.kind !== "thinking").at(-1);
    const due = html.includes(ANSWER) ? notes.filter((n) => !listed.includes(n)) : notes.filter((n) => said?.kind === "text" && said.content === n);
    return due.filter((n) => !html.includes(n));
  };

  test("every order of up to five parts", () => {
    const failures = [1, 2, 3, 4, 5].flatMap(orders).filter((order) => lost(build(order)).length > 0);
    expect(failures.map((o) => o.join(" "))).toEqual([]);
  });

  test("every order of up to three parts on both sides of a person's message", () => {
    const sides = [1, 2, 3].flatMap(orders);
    const failures = sides.flatMap((before) => sides.filter((after) => lost([...build(before), steer({ text: "stop", fromPerson: true }), ...build(after, 10)]).length > 0).map((after) => `${before.join(" ")} | ${after.join(" ")}`));
    expect(failures.slice(0, 20)).toEqual([]);
  }, 60_000);

  test("what a bubble already shows is not repeated in its trace", () => {
    // Review of #331, L1: a thought after the answer.
    const answered = [text("Looking."), bash("pwd"), text("REPLYFINAL"), { ...base(), kind: "thinking", content: "hm" } as ChatBlock];
    expect(traceSteps(answered, captainTexts(split(answered), () => "crew").shown).map((b) => (b.kind === "text" ? b.content : b.kind))).toEqual(["Looking.", "tool_call"]);
    expect(traceSteps([bash("ls"), text("Shipped.")]).map((b) => b.kind)).toEqual(["tool_call"]);
    expect(traceSteps([text("One."), text("Two.")])).toEqual([]);
  });
});
