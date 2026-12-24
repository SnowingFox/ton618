import { describe, expect, test } from "bun:test";
import type { ChatBlock, MessageSource, TurnRecord } from "@ton618/core";
import { withNoteForPerson } from "./chat-note-for-person";
import { crewTurnView } from "./crew-update-visibility";
import { partitionTurnBlocks, splitTurnIntoSegments } from "./transcript-segments";

// TON-484: the note above a [no-reply] shows, without the marker, only when somebody would get no answer without it.
// The server decides the same in protocol.AnswerOf (TestAnswerOf).

const NOTE = "All is out.\n\n[no-reply]";
let seq = 0;
const base = () => ({ id: `b${++seq}`, turnId: "t", seq, createdAt: "2026-12-24T10:00:00Z" });
const text = (content: string) => ({ ...base(), kind: "text", content }) as ChatBlock;
const tool = (toolName = "Bash", input = {}) => ({ ...base(), kind: "tool_call", callId: `c${seq}`, toolName, input, status: "completed" }) as ChatBlock;
const steer = (source?: MessageSource) => ({ ...base(), kind: "steer", steerId: `s${seq}`, text: "news", source }) as ChatBlock;
const crew: MessageSource = { kind: "thread", threadId: "crew-7", report: "done" };
const lark: MessageSource = { kind: "connector", via: "lark" };
const texts = (source: MessageSource | undefined, ...blocks: ChatBlock[]) =>
  withNoteForPerson({ source } as TurnRecord, blocks).flatMap((b) => (b.kind === "text" ? [b.content] : []));

describe("the note above a [no-reply]", () => {
  test("shows when a person would get nothing else", () => {
    for (const source of [undefined, lark]) expect(texts(source, text("Looking."), tool(), text(NOTE))).toEqual(["Looking.", "All is out."]);
    expect(texts(crew, text("Merged."), steer(), text(NOTE))).toEqual(["Merged.", "All is out."]);
    expect(texts(crew, steer(lark), text(NOTE))).toEqual(["All is out."]);
    expect(texts(crew, tool("ton618_for_owner", { via: "mark" }), text(NOTE))).toEqual(["All is out."]);
  });

  test("is the first one after the person's message", () => {
    expect(texts(undefined, text(NOTE), steer(crew), text("Told TH-7.\n[no-reply]"), steer(crew), text("[no-reply]"))).toEqual(["All is out.", "Told TH-7.\n[no-reply]", "[no-reply]"]);
  });

  test("stays silent when nobody waits, or somebody was answered", () => {
    const same = (source: MessageSource | undefined, ...blocks: ChatBlock[]) => expect(withNoteForPerson({ source } as TurnRecord, blocks)).toBe(blocks);
    same(crew, text(NOTE));
    same(crew, tool("ton618_for_owner", { via: "ask" }), text(NOTE));
    same(undefined, text("Yes."), steer(crew), text(NOTE));
    same(undefined, text(NOTE), steer(crew), text("The job is done."));
    same(undefined, text("[no-reply]"));
    same(crew, text(NOTE), steer());
  });

  test("stays silent under a text that the chat draws in the same part, and shows after one that tools hide", () => {
    expect(texts(undefined, text("Yes."), text(NOTE))).toEqual(["Yes.", NOTE]);
    expect(texts(undefined, text("Looking."), tool(), text(NOTE))).toEqual(["Looking.", "All is out."]);
  });

  test("is drawn whatever the captain did after it", () => {
    const drawn = (source: MessageSource | undefined, ...blocks: ChatBlock[]) => {
      const turn = { id: "t", threadId: "cap", userMessage: "x", source, status: "completed", startedAt: "2026-12-24T10:00:00Z", completedAt: "2026-12-24T10:01:00Z" } as TurnRecord;
      const [from, to] = [Date.parse(turn.startedAt!), Date.parse(turn.completedAt!)];
      const segments = splitTurnIntoSegments(partitionTurnBlocks(withNoteForPerson(turn, blocks), { turnActive: false, turnStatus: "completed", turnEndedAtMs: to }), from, to);
      const view = crewTurnView({ inChat: true, inbound: null, turn, segments, chronological: segments.length > 1, hasSetupView: false, isActiveTurn: false });
      return view.segments.flatMap((s) => [...s.pureTextBlocks, ...s.liftedTextBlocks, ...(s.finalTextBlock ? [s.finalTextBlock] : [])]).map((b) => b.content).filter((c) => c.trim());
    };
    for (const after of [[tool()], [tool(), text(" \n")], [tool(), steer(crew), text("[no-reply]")]]) {
      expect(drawn(undefined, text(NOTE), ...after).filter((c) => c !== "[no-reply]")).toEqual(["All is out."]);
      expect(drawn(undefined, tool(), text(NOTE), ...after).filter((c) => c !== "[no-reply]")).toEqual(["All is out."]);
    }
    // Words between two tools are no answer, as before.
    expect(drawn(undefined, text("Looking."), tool())).toEqual([]);
  });

  test("every order of up to four blocks, with a person or crew writing in between: one answer, never none and never two", () => {
    const PARTS = {
      note: () => text(NOTE), words: () => text("Looking."), marker: () => text("[no-reply]"), tool: () => tool(),
      hidden: () => tool("ton618_for_owner", { via: "ask" }), diff: () => ({ ...base(), kind: "diff", files: [], totalAdditions: 0, totalDeletions: 0 }) as unknown as ChatBlock,
      crew: () => steer(crew), person: () => steer(),
    };
    type Part = keyof typeof PARTS;
    const names = Object.keys(PARTS) as Part[];
    const orders = (n: number): Part[][] => (n === 0 ? [[]] : orders(n - 1).flatMap((o) => names.map((p) => [...o, p])));
    const wrong = [1, 2, 3, 4].flatMap(orders).filter((order) => {
      const last = order.lastIndexOf("person") + 1;
      const rest = order.slice(last);
      if (!rest.includes("note")) return false;
      const blocks = order.map((p) => PARTS[p]());
      const seen = withNoteForPerson({ completedAt: "2026-12-24T10:01:00Z" }, blocks);
      const parts = splitTurnIntoSegments(partitionTurnBlocks(seen), 0, 1);
      const drawn = parts.flatMap((s) => [...s.pureTextBlocks, ...s.liftedTextBlocks, ...(s.finalTextBlock ? [s.finalTextBlock] : [])]).filter((b) => blocks.findIndex((x) => x.id === b.id) >= last && !b.content.includes("[no-reply]"));
      const notes = drawn.filter((b) => b.content === "All is out.").length;
      // The captain ended every part on the bare marker: it chose to say nothing, as before.
      const chose = !rest.join(" ").split("crew").some((part) => {
        const said = part.trim().split(" ").filter((p) => p === "note" || p === "words" || p === "marker");
        return said.at(-1) === "note" || (said.includes("note") && !part.includes("tool"));
      });
      return notes > 1 || (notes === 1 && drawn.length > 1) || (drawn.length === 0 && !chose);
    });
    expect(wrong.map((o) => o.join(" "))).toEqual([]);
  }, 60_000);

  test("keeps its identity while the turn goes on", () => {
    const note = text(NOTE);
    const first = withNoteForPerson({}, [note])[0];
    expect(withNoteForPerson({}, [note, tool()])[0]).toBe(first!);
  });
});
