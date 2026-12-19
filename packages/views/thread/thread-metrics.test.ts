import { describe, expect, test } from "bun:test";
import type { GitStatusAndDiff, TurnRecord } from "@galaxia/core";
import {
  combineCaptainUsage,
  computeGitChangeStats,
  computeThreadUsageTotals,
  countPairedModifiedLines,
  formatCompactCost,
  formatModelDisplayName,
} from "./thread-metrics";

function makeTurn(overrides: Partial<TurnRecord> & { id: string }): TurnRecord {
  return {
    threadId: "thr-1",
    userMessage: "hi",
    harness: "claude-code",
    modelKey: "claude-opus-5-5",
    routeId: "magpie",
    status: "completed",
    startedAt: "2026-12-10T00:00:00Z",
    ...overrides,
  };
}

describe("thread-metrics", () => {
  test("aggregates tokens and cost across multiple turns", () => {
    const totals = computeThreadUsageTotals(
      [
        makeTurn({
          id: "t1",
          usage: {
            inputTokens: 1000,
            outputTokens: 500,
            cacheReadTokens: 2000,
            totalTokens: 3500,
            costUsd: 0.12,
          },
        }),
        makeTurn({
          id: "t2",
          usage: {
            inputTokens: 2000,
            outputTokens: 1000,
            cacheReadTokens: 5000,
            costUsd: 0.27,
          },
        }),
      ],
      undefined,
      0.35,
    );

    expect(totals.totalTokens).toBe(11_500);
    expect(totals.inputTokens).toBe(3000);
    expect(totals.outputTokens).toBe(1500);
    expect(totals.cacheReadTokens).toBe(7000);
    expect(totals.totalCostUsd).toBeCloseTo(0.39, 4);
    expect(totals.turnCount).toBe(2);
    expect(totals.cacheHitPercent).toBe(70);
    expect(totals.byModel).toEqual([
      {
        modelKey: "claude-opus-5-5",
        routeId: "magpie",
        totalTokens: 11_500,
        costUsd: 0.39,
        turnCount: 2,
      },
    ]);
  });

  test("computes cacheHitPercent including cacheWriteTokens and omits when prompt is zero", () => {
    const withCacheWrite = computeThreadUsageTotals([
      makeTurn({
        id: "t1",
        usage: {
          inputTokens: 1000,
          outputTokens: 500,
          cacheReadTokens: 6000,
          cacheWriteTokens: 3000,
        },
      }),
    ]);
    expect(withCacheWrite.cacheHitPercent).toBe(60);

    const outputOnly = computeThreadUsageTotals([
      makeTurn({
        id: "t1",
        usage: {
          inputTokens: 0,
          outputTokens: 500,
        },
      }),
    ]);
    expect(outputOnly.cacheHitPercent).toBeUndefined();

    const empty = computeThreadUsageTotals([]);
    expect(empty.cacheHitPercent).toBeUndefined();
    expect(empty.byModel).toEqual([]);
  });

  test("aggregates byModel across turns sorted by totalTokens descending", () => {
    const totals = computeThreadUsageTotals([
      makeTurn({
        id: "t1",
        modelKey: "claude-2/claude-opus-4-6",
        routeId: "magpie",
        usage: { inputTokens: 1000, outputTokens: 500, costUsd: 0.25 },
      }),
      makeTurn({
        id: "t2",
        modelKey: "cursor/claude-sonnet-4-5",
        routeId: "cursor",
        usage: { inputTokens: 8000, outputTokens: 2000, costUsd: 0.15 },
      }),
      makeTurn({
        id: "t3",
        modelKey: "claude-2/claude-opus-4-6",
        routeId: "magpie",
        usage: { inputTokens: 2000, outputTokens: 1000, costUsd: 0.4 },
      }),
    ]);

    expect(totals.byModel).toEqual([
      {
        modelKey: "cursor/claude-sonnet-4-5",
        routeId: "cursor",
        totalTokens: 10_000,
        costUsd: 0.15,
        turnCount: 1,
      },
      {
        modelKey: "claude-2/claude-opus-4-6",
        routeId: "magpie",
        totalTokens: 4500,
        costUsd: 0.65,
        turnCount: 2,
      },
    ]);
  });

  test("falls back to thread.lastUsage and totalCostUsd when turns lack usage", () => {
    const totals = computeThreadUsageTotals(
      [makeTurn({ id: "t1" })],
      { inputTokens: 800, outputTokens: 200 },
      0.04,
    );
    expect(totals.totalTokens).toBe(1000);
    expect(totals.totalCostUsd).toBe(0.04);
    expect(totals.cacheHitPercent).toBe(0);
    expect(totals.byModel).toEqual([
      {
        modelKey: "claude-opus-5-5",
        routeId: "magpie",
        totalTokens: 1000,
        costUsd: 0.04,
        turnCount: 1,
      },
    ]);

    const fallbackOnly = computeThreadUsageTotals(
      [],
      { inputTokens: 200, outputTokens: 100, cacheReadTokens: 700 },
      0.08,
      "claude-2/claude-opus-4-6",
      "magpie",
    );
    expect(fallbackOnly.cacheHitPercent).toBe(78);
    expect(fallbackOnly.byModel).toEqual([
      {
        modelKey: "claude-2/claude-opus-4-6",
        routeId: "magpie",
        totalTokens: 1000,
        costUsd: 0.08,
        turnCount: 1,
      },
    ]);
  });

  test("prefers server usageTotals when paginated tail window has fewer turns", () => {
    const totals = computeThreadUsageTotals(
      [
        makeTurn({
          id: "t12",
          usage: {
            inputTokens: 1000,
            outputTokens: 500,
            cacheReadTokens: 2000,
            totalTokens: 3500,
            costUsd: 0.12,
          },
        }),
      ],
      undefined,
      1.87,
      "claude-opus-5-5",
      "magpie",
      {
        inputTokens: 120_000,
        outputTokens: 30_000,
        cacheReadTokens: 1_750_000,
        cacheWriteTokens: 0,
        reasoningTokens: 0,
        totalTokens: 1_900_000,
        totalCostUsd: 1.87,
        turnCount: 33,
        byModel: [
          {
            modelKey: "claude-opus-5-5",
            routeId: "magpie",
            totalTokens: 1_500_000,
            costUsd: 1.5,
            turnCount: 25,
          },
          {
            modelKey: "claude-sonnet-4-5",
            routeId: "cursor",
            totalTokens: 400_000,
            costUsd: 0.37,
            turnCount: 8,
          },
        ],
      },
    );

    expect(totals.totalTokens).toBe(1_900_000);
    expect(totals.totalCostUsd).toBeCloseTo(1.87, 4);
    expect(totals.turnCount).toBe(33);
    expect(totals.cacheHitPercent).toBe(94);
    expect(totals.byModel).toHaveLength(2);
    expect(totals.byModel[0]?.modelKey).toBe("claude-opus-5-5");
  });

  test("combines a captain's own usage with every crew thread's summary (archived included)", () => {
    const own = combineCaptainUsage(
      {
        inputTokens: 1000,
        outputTokens: 100,
        cacheReadTokens: 9000,
        cacheWriteTokens: 500,
        reasoningTokens: 50,
        totalTokens: 10600,
        totalCostUsd: 1.5,
        turnCount: 3,
        cacheHitPercent: 86,
        byModel: [{ modelKey: "claude-2/claude-opus-5-5", totalTokens: 10600, costUsd: 1.5, turnCount: 3 }],
      },
      [
        {
          id: "crew-1",
          usageSummary: {
            inputTokens: 200,
            outputTokens: 20,
            cacheReadTokens: 800,
            cacheWriteTokens: 0,
            reasoningTokens: 0,
            totalTokens: 1020,
            totalCostUsd: 0.5,
            turnCount: 2,
            byModel: [
              { modelKey: "claude-2/claude-opus-5-5", totalTokens: 20, costUsd: 0.1, turnCount: 1 },
              { modelKey: "codex/gpt-6.3-astra", totalTokens: 1000, costUsd: 0.4, turnCount: 1 },
            ],
          },
        },
        { id: "crew-2" }, // no usage rows yet
      ],
    );
    expect(own.totalTokens).toBe(11620);
    expect(own.totalCostUsd).toBe(2.0);
    expect(own.turnCount).toBe(5);
    expect(own.cacheHitPercent).toBe(Math.round((9800 / (9800 + 1200 + 500)) * 100));
    expect(own.byModel.map((m) => [m.modelKey, m.totalTokens, m.costUsd])).toEqual([
      ["claude-2/claude-opus-5-5", 10620, 1.6],
      ["codex/gpt-6.3-astra", 1000, 0.4],
    ]);
  });

  test("formats model keys into clean display names", () => {
    expect(formatModelDisplayName("claude-2/claude-opus-4-6")).toBe(
      "Claude Opus 4.6",
    );
    expect(formatModelDisplayName("cursor/claude-sonnet-4-5-20250929")).toBe(
      "Claude Sonnet 4.5",
    );
    expect(formatModelDisplayName("openrouter/anthropic/claude-3-7-sonnet")).toBe(
      "Claude 3.7 Sonnet",
    );
    expect(formatModelDisplayName("claude-2/claude-opus-4-6[1m]")).toBe(
      "Claude Opus 4.6 [1m]",
    );
    expect(formatModelDisplayName("openai/gpt-5.2-codex")).toBe(
      "GPT-5.2 Codex",
    );
    expect(formatModelDisplayName("google/gemini-2.5-pro")).toBe(
      "Gemini 2.5 Pro",
    );
    expect(formatModelDisplayName("deepseek/deepseek-r1")).toBe("DeepSeek R1");
    expect(formatModelDisplayName("openai/o3-mini")).toBe("o3 Mini");
    expect(formatModelDisplayName("")).toBe("Unknown");
  });

  test("formats compact cost cleanly", () => {
    expect(formatCompactCost(0)).toBe("$0");
    expect(formatCompactCost(undefined)).toBe("$0");
    expect(formatCompactCost(0.004)).toBe("<$0.01");
    expect(formatCompactCost(0.39)).toBe("$0.39");
    expect(formatCompactCost(12.4)).toBe("$12.40");
    expect(formatCompactCost(128.6)).toBe("$129");
  });

  test("counts paired modified lines in unified diff patches", () => {
    const patch = [
      "@@ -1,5 +1,6 @@",
      " unchanged",
      "-old line 1",
      "-old line 2",
      "+new line 1",
      "+new line 2",
      "+added line 3",
      " context",
      "-pure delete",
      " context 2",
      "+pure add",
    ].join("\n");

    expect(countPairedModifiedLines(patch)).toBe(2);

    const git: GitStatusAndDiff = {
      isRepo: true,
      dirty: true,
      files: [{ path: "README.md", status: "modified", staged: false }],
      diffs: [
        {
          path: "README.md",
          status: "modified",
          additions: 4,
          deletions: 3,
          patch,
        },
      ],
      totalAdditions: 4,
      totalDeletions: 3,
    };

    expect(computeGitChangeStats(git)).toEqual({
      additions: 4,
      deletions: 3,
      modified: 2,
      fileCount: 1,
      hasChanges: true,
    });
  });
});
