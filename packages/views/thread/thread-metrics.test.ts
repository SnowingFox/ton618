import { describe, expect, test } from "bun:test";
import type { GitStatusAndDiff, TurnRecord } from "@ton618/core";
import {
  computeGitChangeStats,
  computeThreadUsageTotals,
  countPairedModifiedLines,
  formatCompactCost,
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
  });

  test("falls back to thread.lastUsage and totalCostUsd when turns lack usage", () => {
    const totals = computeThreadUsageTotals(
      [makeTurn({ id: "t1" })],
      { inputTokens: 800, outputTokens: 200 },
      0.04,
    );
    expect(totals.totalTokens).toBe(1000);
    expect(totals.totalCostUsd).toBe(0.04);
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
