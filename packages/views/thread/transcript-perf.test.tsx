import { describe, expect, test } from "bun:test";
import * as React from "react";
import { renderToStaticMarkup } from "react-dom/server";
import type { ChatBlock, ToolCallBlock } from "@galaxia/core";
import { StepGroupSummary, ShellToolView, groupTranscriptSteps } from "@galaxia/ui";
import { normalizeToolInput, estimateTokensFromBlocks, editToolLineStats } from "./transcript-model";
import { toTranscriptStep } from "./transcript-steps";

/*
 * TON-147: a heavy thread (13 min of thinking, 50+ tool calls, 10k-line outputs) stuttered,
 * and opening "Explored" / "Ran N commands" groups or a command's output froze it. The causes
 * these tests pin down: collapsed groups built every row, long outputs laid out every line,
 * and per-render model work (tool input JSON, line stats) was redone for unchanged blocks.
 */

function shell(id: string, output: string, extra: Partial<ToolCallBlock> = {}): ToolCallBlock {
  const input = { command: `rg -n water src # ${id}`, description: "Search" };
  return {
    id,
    turnId: "t1",
    seq: Number(id.replace(/\D/g, "")) || 1,
    kind: "tool_call",
    callId: id,
    toolName: "Bash",
    category: "shell",
    status: "completed",
    input: { ...input, _partialInput: JSON.stringify(input) },
    output,
    startedAt: "2026-12-15T07:00:00Z",
    ...extra,
  };
}

const bigOutput = (lines: number) =>
  Array.from({ length: lines }, (_, i) => `src/scene/water-${i}.ts:${i}: const wave = ${i};`).join("\n");

describe("collapsed step groups build no rows (TON-147)", () => {
  test("a closed Ran group renders its header only, however many commands it holds", () => {
    const blocks = Array.from({ length: 40 }, (_, i) => shell(`call_${i + 1}`, bigOutput(50)));
    const [group] = groupTranscriptSteps(blocks.map(toTranscriptStep), { thinkingRuns: true });
    expect(group?.kind).toBe("tool_group");
    if (group?.kind !== "tool_group") return;
    let rows = 0;
    const html = renderToStaticMarkup(
      <StepGroupSummary
        group={group}
        live={false}
        renderStep={(step) => {
          rows += 1;
          return <span data-row={step.id} />;
        }}
      />,
    );
    expect(html).toContain("Ran");
    expect(rows).toBe(0);
    expect(html).not.toContain("data-row=");
  });

  test("an open group still lists every row", () => {
    const blocks = Array.from({ length: 6 }, (_, i) => shell(`call_${i + 1}`, "ok"));
    const [group] = groupTranscriptSteps(blocks.map(toTranscriptStep), { thinkingRuns: true });
    if (group?.kind !== "tool_group") throw new Error("expected a group");
    const html = renderToStaticMarkup(
      <StepGroupSummary
        group={group}
        live={false}
        defaultOpen
        renderStep={(step) => <span data-row={step.id} />}
      />,
    );
    expect(html.match(/data-row=/g)).toHaveLength(6);
  });
});

describe("long command output stays cheap to lay out (TON-147)", () => {
  test("a 12,000-line result renders in content-visibility blocks with every line kept", () => {
    const output = bigOutput(12_000);
    const html = renderToStaticMarkup(
      <ShellToolView variant="card" command="rg -n water src" output={output} exitCode={0} />,
    );
    const chunks = html.match(/data-slot="shell-output-chunk"/g) ?? [];
    expect(chunks.length).toBe(80);
    expect(html).toContain("content-visibility:auto");
    expect(html).toContain("src/scene/water-0.ts:0:");
    expect(html).toContain("src/scene/water-11999.ts:11999:");
    // The text (what selection and copy see) is the output exactly, blank lines included
    const text = html
      .slice(html.indexOf('data-slot="shell-output"'))
      .replace(/^[^>]*>/, "")
      .split("</pre>")[0]!
      .replace(/<[^>]+>/g, "");
    expect(text).toBe(output);
  });

  test("blank lines at block boundaries survive chunking", () => {
    const lines = Array.from({ length: 900 }, (_, i) => (i % 150 === 149 || i % 150 === 0 ? "" : `l${i}`));
    const output = lines.join("\n");
    const html = renderToStaticMarkup(
      <ShellToolView variant="card" command="cat" output={output} exitCode={0} />,
    );
    const text = html
      .slice(html.indexOf('data-slot="shell-output"'))
      .replace(/^[^>]*>/, "")
      .split("</pre>")[0]!
      .replace(/<[^>]+>/g, "");
    // Trailing blank lines are trimmed by the card, as before
    expect(text).toBe(output.replace(/\n+$/, ""));
  });

  test("a short result renders as plain text, as before", () => {
    const html = renderToStaticMarkup(
      <ShellToolView variant="card" command="ls" output={"a\nb\n"} exitCode={0} />,
    );
    expect(html).not.toContain("shell-output-chunk");
  });

  test("a closed command row does not render its output at all", () => {
    const html = renderToStaticMarkup(<ShellToolView command="rg" output={bigOutput(12_000)} />);
    expect(html).not.toContain("water-11999");
  });
});

describe("per-block model work is done once per block (TON-147)", () => {
  test("projections, parsed inputs and counts are reused for an unchanged block", () => {
    const block = shell("call_1", "ok");
    expect(toTranscriptStep(block)).toBe(toTranscriptStep(block));
    const a = normalizeToolInput(block.input);
    const b = normalizeToolInput(block.input);
    expect(a).toEqual({ command: "rg -n water src # call_1", description: "Search" });
    // Callers may mutate what they get: each call returns its own copy
    expect(a).not.toBe(b);
    a.command = "changed";
    expect(normalizeToolInput(block.input).command).toBe("rg -n water src # call_1");
  });

  test("a replaced block (a new delta) is projected again", () => {
    const block = shell("call_2", "ok", { status: "running" });
    const next = { ...block, status: "completed" as const };
    expect(toTranscriptStep(block).status).toBe("running");
    expect(toTranscriptStep(next).status).toBe("completed");
  });

  test("token estimate and line stats match the uncached results", () => {
    const edit: ToolCallBlock = {
      ...shell("call_3", "updated"),
      toolName: "Edit",
      category: "edit",
      input: { file_path: "/repo/a.ts", old_string: "a\nb", new_string: "a\nb\nc\nd" },
    };
    const blocks: ChatBlock[] = [edit, { id: "th", turnId: "t1", seq: 4, kind: "thinking", content: "x".repeat(400) }];
    const first = estimateTokensFromBlocks(blocks);
    expect(first).toBe(Math.round((JSON.stringify(edit.input).length + 400) / 4));
    expect(estimateTokensFromBlocks(blocks)).toBe(first);
    expect(editToolLineStats(edit)).toEqual({ additions: 4, deletions: 2 });
    expect(editToolLineStats(edit)).toEqual({ additions: 4, deletions: 2 });
    expect(editToolLineStats({ ...edit, status: "error" })).toBeUndefined();
  });
});
