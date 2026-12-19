import { describe, expect, test } from "bun:test";
import type { BotStackLayer } from "@galaxia/core";
import { buildStackTrees, layerStateLabel } from "./bot-stack-model";

const L = (branch: string, parent: string, extra: Partial<BotStackLayer> = {}): BotStackLayer => ({
  branch,
  parent,
  ahead: 1,
  behind: 0,
  ...extra,
});

describe("bot stack model", () => {
  test("buildStackTrees nests layers under their base, depth-first", () => {
    const trees = buildStackTrees([
      L("feat/ui", "feat/api", { needsRestack: true, behind: 2 }),
      L("feat/api", "batch/x"),
      L("feat/cli", "feat/api"),
      L("fix/y", "main"),
    ]);
    expect(trees.map((t) => t.base)).toEqual(["batch/x", "main"]);
    expect(trees[0]!.rows.map((r) => `${r.depth}:${r.layer.branch}`)).toEqual([
      "0:feat/api",
      "1:feat/cli",
      "1:feat/ui",
    ]);
    expect(trees[0]!.needsRestack).toBe(1);
    expect(trees[1]!.rows).toHaveLength(1);
  });

  test("buildStackTrees keeps cycle members instead of dropping them", () => {
    const trees = buildStackTrees([L("a", "b"), L("b", "a")]);
    expect(trees.flatMap((t) => t.rows.map((r) => r.layer.branch)).sort()).toEqual(["a", "b"]);
  });

  test("layerStateLabel", () => {
    expect(layerStateLabel(L("a", "b", { ahead: 3 }))).toBe("+3");
    expect(layerStateLabel(L("a", "b", { needsRestack: true, behind: 2 }))).toBe("2 behind · restack");
    expect(layerStateLabel(L("a", "b", { landedInto: "b" }))).toBe("landed in b");
  });
});
