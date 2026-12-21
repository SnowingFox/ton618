import { describe, expect, test } from "bun:test";
import * as React from "react";
import { renderToStaticMarkup } from "react-dom/server";
import type { ChatBlock, ToolCallBlock } from "@ton618/core";
import { TooltipProvider } from "@ton618/ui";
import { chatActivity, shouldShowChatWorking } from "./chat-working-model";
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

const render = (node: React.ReactNode) => renderToStaticMarkup(<TooltipProvider>{node}</TooltipProvider>);

describe("chat working summary", () => {
  test("before tools, shimmers with a stable elapsed slot and no idle disclosure or dot grid", () => {
    const html = render(<ChatWorkingSummary threadId="th" blocks={[]} startedAtMs={Date.now() - 5000} />);
    expect(html).toContain("Working");
    expect(html).toContain("ton-shimmer-sweep");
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
