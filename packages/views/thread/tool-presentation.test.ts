import { describe, expect, test } from "bun:test";
import type { ToolCallBlock } from "@ton618/core";
import { presentToolCall } from "./tool-presentation";
import { partitionTurnBlocks } from "./transcript-model";

function tool(toolName: string, input: Record<string, unknown> = {}, status: ToolCallBlock["status"] = "completed", output?: unknown): ToolCallBlock {
  return {
    id: `tool-${toolName}`,
    turnId: "t1",
    seq: 1,
    kind: "tool_call",
    callId: `call-${toolName}`,
    toolName,
    category: "other",
    status,
    input,
    output,
    startedAt: "2026-12-15T00:00:00Z",
    createdAt: "2026-12-15T00:00:00Z",
    updatedAt: "2026-12-15T00:00:00Z",
  } as ToolCallBlock;
}

describe("presentToolCall", () => {
  test("EnterPlanMode is one quiet line, never the CLI's instructions to the model", () => {
    const p = presentToolCall(tool("EnterPlanMode", {}, "completed", "Entered plan mode. You should now focus on…"));
    expect(p).toEqual({ kind: "quiet", action: "Entered plan mode", detail: "read-only" });
  });

  test("calls that have their own card, or are harness plumbing, are hidden", () => {
    expect(presentToolCall(tool("ExitPlanMode"))?.kind).toBe("hidden");
    expect(presentToolCall(tool("AskUserQuestion"))?.kind).toBe("hidden");
    expect(presentToolCall(tool("ToolSearch", { query: "select:EnterPlanMode" }))?.kind).toBe("hidden");
  });

  test("the same action reads the same across harness naming styles", () => {
    expect(presentToolCall(tool("Skill", { skill: "my-lark" }))).toEqual({ kind: "quiet", action: "Used skill", detail: "my-lark" });
    expect(presentToolCall(tool("contextCompaction"))).toEqual({ kind: "quiet", action: "Compacted context" });
    expect(presentToolCall(tool("context_compaction"))).toEqual({ kind: "quiet", action: "Compacted context" });
    expect(presentToolCall(tool("imageView", { path: "/tmp/a.png" }))).toEqual({ kind: "quiet", action: "Viewed image", detail: "/tmp/a.png" });
  });

  test("compacting before the turn reads as one quiet line with the token drop (TON-329)", () => {
    const pre = (status: ToolCallBlock["status"], output?: unknown) =>
      presentToolCall({ ...tool("compact", { trigger: "before_turn", usedTokens: 930000 }, status, output), toolKind: "compaction", display: "quiet" } as ToolCallBlock);
    expect(pre("running")).toEqual({ kind: "quiet", action: "Compacting context before this turn" });
    expect(pre("completed", { preTokens: 930000, postTokens: 40600 })).toEqual({
      kind: "quiet",
      action: "Compacted context before this turn",
      detail: "930k → 41k",
    });
    expect(pre("completed")).toEqual({ kind: "quiet", action: "Compacted context before this turn", detail: undefined });
    expect(pre("error")).toEqual({ kind: "quiet", action: "Couldn't compact context", detail: "turn ran anyway" });
    expect(pre("cancelled")).toEqual({ kind: "quiet", action: "Stopped compacting context" });
  });

  test("a carried-over conversation is one quiet status line (TON-141)", () => {
    const carry = (input: Record<string, unknown>) =>
      presentToolCall({ ...tool("ton618_carryover", input), toolKind: "carryover", display: "quiet" } as ToolCallBlock);
    expect(carry({ mode: "transcript", turns: 42 })).toEqual({ kind: "quiet", action: "Carried over 42 earlier turns" });
    expect(carry({ mode: "transcript", turns: 1 })).toEqual({ kind: "quiet", action: "Carried over 1 earlier turn" });
    expect(carry({ mode: "compacted", turns: 120, summarized: 90 })).toEqual({
      kind: "quiet",
      action: "Carried over 120 earlier turns",
      detail: "90 summarized",
    });
    expect(carry({ mode: "trimmed", turns: 120, omitted: 70 })).toEqual({
      kind: "quiet",
      action: "Carried over 120 earlier turns",
      detail: "70 oldest left out",
    });
    expect(carry({ mode: "session_moved", from: "MacBook" })).toEqual({ kind: "quiet", action: "Moved session", detail: "from MacBook" });
    // Blocks from a server without the stamp still read as the quiet line (name fallback).
    expect(presentToolCall(tool("ton618_carryover", { mode: "transcript", turns: 3 }))).toEqual({
      kind: "quiet",
      action: "Carried over 3 earlier turns",
    });
  });

  test("ordinary tools keep their regular views", () => {
    expect(presentToolCall({ ...tool("Bash", { command: "ls" }), category: "shell" })).toBeUndefined();
    expect(presentToolCall({ ...tool("Read", { file_path: "a.ts" }), category: "read" })).toBeUndefined();
  });

  test("hidden calls are not steps of the turn (they don't count in groups)", () => {
    const blocks = [tool("ToolSearch"), tool("EnterPlanMode"), tool("ExitPlanMode")];
    const { blocks: steps } = partitionTurnBlocks(blocks);
    expect(steps.map((b) => (b.kind === "tool_call" ? b.toolName : b.kind))).toEqual(["EnterPlanMode"]);
  });
});

describe("server-stamped tool kinds", () => {
  test("display/toolKind from the server win over the tool name", () => {
    const codexPlan = { ...tool("someNewPlanTool"), toolKind: "plan_enter", display: "quiet" } as ToolCallBlock;
    expect(presentToolCall(codexPlan)).toEqual({ kind: "quiet", action: "Entered plan mode", detail: "read-only" });
    const hidden = { ...tool("whatever"), toolKind: "todo", display: "hidden" } as ToolCallBlock;
    expect(presentToolCall(hidden)?.kind).toBe("hidden");
  });

  test("a quiet kind this client doesn't know shows its name, never the raw output", () => {
    const b = { ...tool("FutureTool", {}, "completed", "long text written for the model"), toolKind: "other", display: "quiet" } as ToolCallBlock;
    expect(presentToolCall(b)).toEqual({ kind: "quiet", action: "FutureTool" });
  });

  test("line and card kinds use the regular views", () => {
    const shell = { ...tool("commandExecution", { command: "ls" }), category: "shell", toolKind: "shell", display: "card" } as ToolCallBlock;
    expect(presentToolCall(shell)).toBeUndefined();
  });
});
