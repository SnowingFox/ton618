import { describe, expect, test } from "bun:test";
import type { ChatBlock, MessageSource, TextBlock, TurnRecord } from "@ton618/core";
import cases from "../../../server/internal/protocol/testdata/silent_replies.json";
import {
  isSilentReplyText,
  malformedLeadingSilentNote,
  mayBecomeSilentReply,
  normalizeAutomationSilentBlocks,
  silentReplyNote,
  withoutArrivingMarker,
} from "./chat-silent-turn-model";
import { crewTurnView } from "./crew-update-visibility";
import { partitionTurnBlocks, splitTurnIntoSegments } from "./transcript-segments";

/* TON-389: "[no-" must not flash as a bubble, whoever started the turn, and no other reply waits for it. */

describe("text that could still become [no-reply]", () => {
  test("every beginning of every accepted spelling waits", () => {
    for (const spelling of ["[no-reply]", "[no_reply]", "[no reply]", "[noreply]", "[NO-REPLY]", "`[no-reply]`", "[ no-reply ]", "  [no-reply]"]) {
      expect(isSilentReplyText(spelling)).toBe(true);
      for (let end = spelling.search(/\S/) + 1; end <= spelling.length; end += 1) {
        expect([spelling.slice(0, end), mayBecomeSilentReply(spelling.slice(0, end))]).toEqual([spelling.slice(0, end), true]);
      }
    }
  });

  test("anything else shows as soon as it differs", () => {
    for (const reply of ["[n]", "[link](https://e.f)", "[nothing", "[no problem", "[x] done", "`bun test`", "No", "[no-reply] and more", "[no-reply]\n\nBut", "- [no"]) {
      expect([reply, mayBecomeSilentReply(reply)]).toEqual([reply, false]);
    }
    // "[" alone waits; the next character decides.
    expect([mayBecomeSilentReply("["), mayBecomeSilentReply("[t")]).toEqual([true, false]);
  });
});

describe("a text whose last line is only the marker (TON-484)", () => {
  test("is silent as a whole, by the same cases as on the server", () => {
    for (const { text, silent, note } of cases) expect([text, silentReplyNote(text)]).toEqual([text, silent ? note : null]);
  });

  test("the marker never shows while it arrives, and the words above it do", () => {
    const text = "The release is out.\n\n`[no-reply]`\n[no-reply]";
    for (let end = 1; end <= text.length; end += 1) {
      const shown = withoutArrivingMarker(text.slice(0, end));
      expect([end, shown.trimEnd()]).toEqual([end, text.slice(0, Math.min(end, 19)).trimEnd()]);
    }
    for (const other of ["See [no", "One.\n[note] two", "One.\n[no-reply] is a marker", "One.\n\n"]) expect(withoutArrivingMarker(other)).toBe(other);
  });
});

describe("a running turn", () => {
  const shows = (content: string, { person = true, streaming = true, inChat = true } = {}) => {
    const turn = {
      id: "t", threadId: "cap", userMessage: person ? "Thanks!" : "PR is ready.", status: "running", startedAt: "2026-12-22T10:00:00Z", harness: "claude-code", modelKey: "m", routeId: "r",
      ...(person ? {} : { source: { kind: "thread", threadId: "crew-1", threadCode: "TH-9", title: "Import" } }),
    } as TurnRecord;
    const block = { id: "x", turnId: "t", seq: 1, kind: "text", content, streaming, createdAt: "2026-12-22T10:00:01Z" } as TextBlock;
    const view = crewTurnView({ inChat, turn, segments: splitTurnIntoSegments(partitionTurnBlocks([block]), Date.parse(turn.startedAt), undefined), isActiveTurn: true });
    return view.segments.flatMap((seg) => [...seg.pureTextBlocks, ...(seg.finalTextBlock ? [seg.finalTextBlock] : [])]).map((b) => b.content).join("");
  };

  test("holds the start of [no-reply] back in a turn a person started, like in one from the crew", () => {
    for (const person of [true, false]) {
      expect(shows("[no", { person })).toBe("");
      expect(shows("[no problem", { person })).toBe("[no problem");
    }
  });

  test("only while it streams, and only in a chat", () => {
    expect(shows("[no", { streaming: false })).toBe("[no");
    expect(shows("[no", { inChat: false })).toBe("[no");
  });
});

describe("malformed leading marker on automation wakes (TON-612)", () => {
  const at = "2026-12-22T10:00:01Z";
  const text = (id: string, seq: number, content: string, streaming = false): ChatBlock =>
    ({ id, turnId: "t", seq, kind: "text", content, streaming, createdAt: at } as ChatBlock);
  const steer = (seq: number, source: MessageSource | undefined): ChatBlock =>
    ({ id: `s${seq}`, turnId: "t", seq, kind: "steer", steerId: `s${seq}`, text: "x", source, fromPerson: !source, createdAt: at } as ChatBlock);
  const automation: MessageSource = { kind: "automation", automationId: "a-1", automationName: "FL-40" };
  const flow: MessageSource = { kind: "flow", title: "FL-40" };
  const timer: MessageSource = { kind: "timer", wakeupId: "w-1" };
  const outcome: MessageSource = { kind: "outcome", metric: "Tests" };

  test("recognizes only a leading literal marker glued straight to a word", () => {
    expect(malformedLeadingSilentNote("[no-reply]已将 FL-40 的 official 步骤更新为 todo")).toBe("已将 FL-40 的 official 步骤更新为 todo");
    expect(malformedLeadingSilentNote("  [NO_REPLY]已将进度同步")).toBe("已将进度同步");
    expect(malformedLeadingSilentNote("[no-reply][no-reply]已将进度同步")).toBe("已将进度同步");
    for (const other of [
      "[no-reply]", "[no-reply][no-reply]", "[no-reply] extra words", "[no-reply]\n\nBut this is for you.",
      "`[no-reply]`已将", "```\n[no-reply]已将\n```", "I end with [no-reply]", "已将 [no-reply]", "", null, undefined,
    ]) expect([other, malformedLeadingSilentNote(other)]).toEqual([other, null]);
  });

  test("normalizes only automation/flow/timer/outcome replies, tracking steer sources forward", () => {
    const note = text("a", 1, "[no-reply]已将 FL-40 的步骤更新为 todo");
    // No change returns the exact same array (no allocation).
    const plain = [text("p", 1, "FL-40 is blocked on review.")];
    expect(normalizeAutomationSilentBlocks({ source: automation }, plain)).toBe(plain);
    expect(normalizeAutomationSilentBlocks({ source: { kind: "thread", threadId: "c1" } }, [note])[0]).toBe(note);
    for (const source of [automation, flow, timer, outcome]) {
      const out = normalizeAutomationSilentBlocks({ source }, [note]);
      expect(out[0]!.kind === "text" && out[0]!.content).toBe("已将 FL-40 的步骤更新为 todo\n[no-reply]");
      expect(isSilentReplyText((out[0] as TextBlock).content)).toBe(true);
    }
    // A steer switches the source for later texts: person after automation stays untouched, automation after person normalizes.
    const mixed = normalizeAutomationSilentBlocks({ source: automation }, [
      text("p", 1, "[no-reply]已将 自动化开头"),
      steer(2, undefined),
      text("a", 3, "[no-reply]已将 用户回答"),
      steer(4, automation),
      text("b", 5, "[no-reply]已将 再次自动化"),
    ]);
    expect((mixed[0] as TextBlock).content).toBe("已将 自动化开头\n[no-reply]");
    expect((mixed[2] as TextBlock).content).toBe("[no-reply]已将 用户回答");
    expect((mixed[4] as TextBlock).content).toBe("已将 再次自动化\n[no-reply]");
  });
});
