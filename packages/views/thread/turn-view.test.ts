import { describe, expect, test } from "bun:test";
import * as React from "react";
import { renderToStaticMarkup } from "react-dom/server";
import type { ChatBlock, ToolCallBlock, ToolCategory } from "@galaxia/core";
import { AttachmentThumbnailImage, buildAggregateSummary } from "./turn-view";

function makeToolCall(
  id: string,
  toolName: string,
  category: ToolCategory,
  status: ToolCallBlock["status"],
  input: Record<string, unknown> = {},
): ToolCallBlock {
  return {
    id,
    turnId: "turn_1",
    seq: 1,
    kind: "tool_call",
    callId: `tc_${id}`,
    toolName,
    category,
    input,
    status,
    startedAt: "2026-12-12T00:00:00Z",
    createdAt: "2026-12-12T00:00:00Z",
    updatedAt: "2026-12-12T00:00:00Z",
  };
}

describe("buildAggregateSummary", () => {
  test("returns undefined when only a single running shell command exists (no Ran/Running duplication)", () => {
    const blocks: ChatBlock[] = [
      makeToolCall("1", "Bash", "shell", "running", {
        command: "R=$PWD/renders && galaxia issues update TON-53 --status in_progress",
      }),
    ];
    expect(buildAggregateSummary(blocks, true)).toBeUndefined();
    expect(buildAggregateSummary(blocks, false)).toBeUndefined();
  });

  test("excludes pending tool calls from settled counts", () => {
    const pendingTool = {
      ...makeToolCall("1", "Bash", "shell", "running", { command: "bun test" }),
      status: "pending" as unknown as ToolCallBlock["status"],
    };
    expect(buildAggregateSummary([pendingTool], true)).toBeUndefined();
  });

  test("uses concise count summary ('Ran 1 command') while active so it never echoes a long shell snippet", () => {
    const blocks: ChatBlock[] = [
      makeToolCall("1", "Bash", "shell", "completed", {
        command: "R=$PWD/renders && galaxia issues update TON-53 --status in_progress",
      }),
      makeToolCall("2", "Bash", "shell", "running", {
        command: "bun run build:web",
      }),
    ];
    const summary = buildAggregateSummary(blocks, true);
    expect(summary).toBeDefined();
    expect(summary?.action).toBe("Ran");
    expect(summary?.detailParts).toHaveLength(1);
    expect(summary?.detailParts[0]?.text).toBe("1 command");
    expect(summary?.detailParts[0]?.count).toBe(1);
  });

  test("counts only settled tools while excluding the currently running tool", () => {
    const blocks: ChatBlock[] = [
      makeToolCall("1", "Bash", "shell", "completed", { command: "git status" }),
      makeToolCall("2", "Bash", "shell", "error", { command: "bun test" }),
      makeToolCall("3", "Bash", "shell", "running", { command: "bun run typecheck" }),
    ];
    const summary = buildAggregateSummary(blocks, true);
    expect(summary?.action).toBe("Ran");
    expect(summary?.detailParts[0]?.text).toBe("2 commands");
    expect(summary?.detailParts[0]?.count).toBe(2);
  });

  test("mixed settled exploration excludes running command until it settles", () => {
    const blocks: ChatBlock[] = [
      makeToolCall("1", "Read", "read", "completed", { file_path: "/repo/a.ts" }),
      makeToolCall("2", "Read", "read", "completed", { file_path: "/repo/b.ts" }),
      makeToolCall("3", "Bash", "shell", "running", { command: "bun test" }),
    ];
    const summary = buildAggregateSummary(blocks, true);
    expect(summary?.action).toBe("Explored");
    expect(summary?.detailParts.map((p) => p.text)).toEqual(["2 files"]);
  });

  test("keeps short command label for single settled command when inactive", () => {
    const blocks: ChatBlock[] = [
      makeToolCall("1", "Bash", "shell", "completed", { command: "bun test" }),
    ];
    const summary = buildAggregateSummary(blocks, false);
    expect(summary?.action).toBe("Ran");
    expect(summary?.detailParts[0]?.text).toBe("bun test");
  });

  test("returns undefined for empty or thinking-only blocks", () => {
    expect(buildAggregateSummary([], true)).toBeUndefined();
    const thinkingOnly: ChatBlock[] = [
      {
        id: "t1",
        turnId: "turn_1",
        seq: 1,
        kind: "thinking",
        content: "Analyzing...",
        streaming: true,
        createdAt: "2026-12-12T00:00:00Z",
        updatedAt: "2026-12-12T00:00:00Z",
      },
    ];
    expect(buildAggregateSummary(thinkingOnly, true)).toBeUndefined();
  });
});

describe("AttachmentThumbnailImage", () => {
  test("renders fixed footprint with Skeleton overlay and opacity-0 before image load", () => {
    const singleHtml = renderToStaticMarkup(
      React.createElement(AttachmentThumbnailImage, {
        src: "/api/threads/t1/attachments/a1",
        alt: "screenshot.png",
        single: true,
        onOpen: () => {},
      }),
    );
    expect(singleHtml).toContain('data-slot="attachment-thumbnail"');
    expect(singleHtml).toContain('data-loaded="false"');
    expect(singleHtml).toContain("h-20 w-28");
    expect(singleHtml).toContain('data-slot="skeleton"');
    expect(singleHtml).toContain("opacity-0");
    expect(singleHtml).toContain("transition-opacity");

    const multiHtml = renderToStaticMarkup(
      React.createElement(AttachmentThumbnailImage, {
        src: "/api/threads/t1/attachments/a2",
        alt: "second.png",
        single: false,
        onOpen: () => {},
      }),
    );
    expect(multiHtml).toContain("size-14 sm:size-16");
    expect(multiHtml).not.toContain("h-20 w-28");
    expect(multiHtml).toContain('data-slot="skeleton"');
  });
});
