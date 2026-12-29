import { describe, expect, test } from "bun:test";
import * as React from "react";
import { renderToStaticMarkup } from "react-dom/server";
import type { ChatBlock, ToolCallBlock } from "@ton618/core";
import { TooltipProvider } from "@ton618/ui";
import { chatActivity, msToNextTurnSecond, nextTurnElapsedMs, shouldShowChatWorking } from "./chat-working-model";
import { ChatWorkingSummary } from "./chat-working-summary";
import { ChatWorkingTrace } from "./chat-working-trace";

function tool(seq: number, category: "read" | "shell", status: ToolCallBlock["status"] = "completed"): ToolCallBlock {
  return {
    id: String(seq), callId: String(seq), turnId: "t", seq,
    kind: "tool_call", category, toolName: category === "read" ? "Read" : "Bash",
    status, input: { command: "private command" }, output: "private output", startedAt: "2026-12-20T00:00:00Z",
  };
}

function text(seq: number, content: string): ChatBlock {
  return { kind: "text", id: `x${seq}`, seq, turnId: "t", content };
}

/** What is on screen: no tags, and no invisible slot sizers. */
const visible = (html: string) =>
  html
    .replace(/<span aria-hidden="true" class="(?:invisible|ton-shimmer-sweep)[^>]*>[^<]*<\/span>/g, "")
    .replace(/<[^>]+>/g, "");

const render = (node: React.ReactNode) => renderToStaticMarkup(<TooltipProvider>{node}</TooltipProvider>);

describe("chat working summary", () => {
  test("before tools, shimmers with a stable elapsed slot and no idle disclosure or dot grid", () => {
    const html = render(<ChatWorkingSummary threadId="th" blocks={[]} startedAtMs={Date.now() - 5000} />);
    expect(visible(html)).toBe("Thinking for 5s");
    expect(html).toContain('class="ton-live-shimmer flex min-w-0');
    expect(html).not.toContain("ton-shimmer-sweep");
    expect(html).toContain("duration-roll");
    expect(html).not.toContain("dot-grid-loader");
    expect(html).not.toContain("aria-expanded");
  });
  test("collapsed it is one line: the aggregate summary, no rows built and no raw thoughts or outputs", () => {
    const blocks: ChatBlock[] = [
      { kind: "thinking", id: "thought", seq: 0, turnId: "t", content: "private thought" },
      ...Array.from({ length: 13 }, (_, i) => tool(i + 1, i < 6 ? "read" : "shell")),
      { kind: "thinking", id: "tail", seq: 14, turnId: "t", content: "private thought", streaming: true },
    ];
    const activity = chatActivity(blocks);
    expect(activity.summary).toBe("Explored 6 files, ran 7 commands");
    const html = render(<ChatWorkingSummary threadId="th" blocks={blocks} />);
    expect(html).toContain('aria-expanded="false"');
    expect(html).toContain(activity.summary!);
    expect(html).not.toContain("private");
    expect(html).not.toContain('data-slot="chat-working-trace"');
  });
  test("running tools count immediately and single commands stay compact", () => {
    expect(chatActivity([tool(1, "shell", "running")]).summary).toBe("Running 1 command");
    expect(chatActivity([tool(1, "shell")]).summary).toBe("Ran 1 command");
    expect(chatActivity([tool(1, "shell", "error")]).activities[0]?.label).toContain("failed");
  });
});

describe("how long the turn has run (TON-375)", () => {
  const start = Date.parse("2026-12-22T10:00:00Z");
  const words = (blocks: ChatBlock[], ago: number) =>
    visible(render(<ChatWorkingSummary threadId="th" blocks={blocks} startedAtMs={Date.now() - ago} />));

  test("thinking alone is still Thinking; the first step makes it Working, on the same clock", () => {
    const thought: ChatBlock = { kind: "thinking", id: "th", seq: 0, turnId: "t", content: "private", streaming: true };
    expect(words([thought], 8_200)).toBe("Thinking for 8s");
    expect(words([thought, tool(1, "read"), ...[2, 3, 4, 5].map((n) => tool(n, "shell"))], 72_200))
      .toBe("Working for 1m 12s·Explored 1 file, ran 4 commands");
    expect(words([tool(1, "shell", "running")], 72_200)).toBe("Working for 1m 12s·Running 1 command");
  });
  test("the clock counts whole seconds from the turn's start and never runs backwards", () => {
    expect(nextTurnElapsedMs(0, start, start + 9_999)).toBe(9_000);
    expect(nextTurnElapsedMs(9_000, start, start + 10_000)).toBe(10_000);
    // The server confirms the send with a later start; the system clock is set back.
    expect(nextTurnElapsedMs(3_000, start + 1_500, start + 3_100)).toBe(3_000);
    expect(nextTurnElapsedMs(9_000, start, start - 60_000)).toBe(9_000);
    expect(nextTurnElapsedMs(0, start, start - 60_000)).toBe(0);
    // After sleep it shows the real time at once.
    expect(nextTurnElapsedMs(9_000, start, start + 3_600_500)).toBe(3_600_000);
  });
  test("the next tick lands on the turn's next second", () => {
    expect(msToNextTurnSecond(start, start)).toBe(1_000);
    expect(msToNextTurnSecond(start, start + 8_750)).toBe(250);
    expect(msToNextTurnSecond(start, start - 400)).toBe(1_000);
  });
  test("screen readers get a silent timer, and the button's name holds still", () => {
    const html = render(<ChatWorkingSummary threadId="th" blocks={[tool(1, "shell")]} startedAtMs={Date.now() - 72_200} />);
    expect(html).toContain('role="timer" aria-label="1m 12s"');
    expect(html).not.toContain("aria-live");
    expect(html.match(/<button[^>]*>/)?.[0]).toContain('aria-label="Ran 1 command"');
  });
});

describe("expanded Working shows the transcript step trace (TON-335)", () => {
  test("groups commands and file reads in order, with the agent's narration between them", () => {
    const blocks: ChatBlock[] = [
      tool(1, "shell"), tool(2, "shell"), tool(3, "shell"), tool(4, "shell"),
      text(5, "The Threads page row uses the same glyph, so I'll give it the cloud icon."),
      tool(6, "shell"), tool(7, "shell"),
      text(8, "Tests and typecheck pass. Taking a screenshot."),
      tool(9, "read"), tool(10, "shell"), tool(11, "shell", "running"),
    ];
    const html = render(<ChatWorkingTrace threadId="th" blocks={blocks} />);
    expect(html).toContain('data-slot="chat-working-trace"');
    const plain = html.replace(/<[^>]+>/g, " ").replace(/\s+/g, " ");
    const ran4 = plain.indexOf("Ran 4 commands");
    const first = plain.indexOf("The Threads page row");
    const ran2 = plain.indexOf("Ran 2 commands");
    const second = plain.indexOf("Tests and typecheck pass");
    const explored = plain.indexOf("1 file , running 2 commands");
    for (const at of [ran4, first, ran2, second, explored]) expect(at).toBeGreaterThan(-1);
    expect(ran4).toBeLessThan(first);
    expect(first).toBeLessThan(ran2);
    expect(ran2).toBeLessThan(second);
    expect(second).toBeLessThan(explored);
    // Each group is its own disclosure, closed by default, like the transcript.
    expect((html.match(/aria-expanded="false"/g) ?? []).length).toBeGreaterThanOrEqual(3);
  });
});

describe("one live state per chat turn (TON-335)", () => {
  const base = { inChat: true, isLastSegment: true, tailWaiting: false, pendingInteractive: false, captainLive: true, segmentHasReply: false };
  test("a running turn with no reply yet shows Working", () => {
    expect(shouldShowChatWorking(base)).toBe(true);
  });
  test("once the reply bubble exists, Working goes away (no reply + Working together)", () => {
    expect(shouldShowChatWorking({ ...base, segmentHasReply: true })).toBe(false);
  });
  test("a settled turn, an earlier segment, a pending question or transcript mode never show it", () => {
    expect(shouldShowChatWorking({ ...base, captainLive: false })).toBe(false);
    expect(shouldShowChatWorking({ ...base, isLastSegment: false })).toBe(false);
    expect(shouldShowChatWorking({ ...base, pendingInteractive: true })).toBe(false);
    expect(shouldShowChatWorking({ ...base, inChat: false })).toBe(false);
  });
});
