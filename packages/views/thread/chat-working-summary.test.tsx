import { describe, expect, test } from "bun:test";
import * as React from "react";
import { renderToStaticMarkup } from "react-dom/server";
import type { ChatBlock, ToolCallBlock } from "@ton618/core";
import { chatActivity } from "./chat-working-model";
import { ChatWorkingSummary } from "./chat-working-summary";

function tool(seq: number, category: "read" | "shell", status: ToolCallBlock["status"] = "completed"): ToolCallBlock {
  return {
    id: String(seq), callId: String(seq), turnId: "t", seq,
    kind: "tool_call", category, toolName: category === "read" ? "Read" : "Bash",
    status, input: { command: "private command" }, output: "private output", startedAt: "2026-12-20T00:00:00Z",
  };
}

describe("chat working summary", () => {
  test("before tools, shimmers with a stable elapsed slot and no idle disclosure or dot grid", () => {
    const html = renderToStaticMarkup(<ChatWorkingSummary blocks={[]} startedAtMs={Date.now() - 5000} />);
    expect(html).toContain("Working");
    expect(html).toContain("ton-shimmer-sweep");
    expect(html).toContain("duration-roll");
    expect(html).not.toContain("dot-grid-loader");
    expect(html).not.toContain("aria-expanded");
  });
  test("aggregates mixed activity with brief chronological groups and no raw thoughts or outputs", () => {
    const blocks: ChatBlock[] = [
      { kind: "thinking", id: "thought", seq: 0, turnId: "t", content: "private thought" },
      ...Array.from({ length: 13 }, (_, i) => tool(i + 1, i < 6 ? "read" : "shell")),
      { kind: "thinking", id: "tail", seq: 14, turnId: "t", content: "private thought", streaming: true },
    ];
    const activity = chatActivity(blocks);
    expect(activity.summary).toBe("Explored 6 files, ran 7 commands");
    expect(activity.activities.map((row) => row.label)).toEqual(["Thought", "Explored 6 files", "Ran 7 commands", "Thinking"]);
    const html = renderToStaticMarkup(<ChatWorkingSummary blocks={blocks} />);
    expect(html).toContain('aria-expanded="false"');
    expect(html).toContain(activity.summary!);
    expect(html).not.toContain("private");
  });
  test("running tools count immediately and single commands stay compact", () => {
    expect(chatActivity([tool(1, "shell", "running")]).summary).toBe("Running 1 command");
    expect(chatActivity([tool(1, "shell")]).summary).toBe("Ran 1 command");
    expect(chatActivity([tool(1, "shell", "error")]).activities[0]?.label).toContain("failed");
  });
});
