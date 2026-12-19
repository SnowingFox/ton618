import { describe, expect, test } from "bun:test";
import type { Thread, WorktreeInfo } from "@galaxia/core";
import { buildBranchPickerModel, sanitizeBranchName } from "./branch-picker-model";

function wt(path: string, branch: string, isMain = false): WorktreeInfo {
  return { path, branch, isMain };
}

function thread(overrides: Partial<Thread> & { id: string }): Thread {
  return {
    title: overrides.id,
    targetId: "local",
    cwd: "/repo",
    harness: "claude-code",
    modelKey: "claude-opus-5-5",
    routeId: "default",
    effort: "high",
    status: "idle",
    lastActivityAt: "2026-12-10T10:00:00Z",
    createdAt: "2026-12-10T10:00:00Z",
    updatedAt: "2026-12-10T10:00:00Z",
    ...overrides,
  };
}

describe("sanitizeBranchName", () => {
  test("converts whitespace to dashes and rejects git-illegal names", () => {
    expect(sanitizeBranchName("  feat/new picker ")).toBe("feat/new-picker");
    expect(sanitizeBranchName("fix..bug")).toBe("");
    expect(sanitizeBranchName("/leading")).toBe("");
    expect(sanitizeBranchName("trailing.lock")).toBe("");
    expect(sanitizeBranchName("")).toBe("");
  });
});

describe("buildBranchPickerModel", () => {
  test("groups worktrees, local branches, and remote branches with create suggestion", () => {
    const model = buildBranchPickerModel({
      branches: {
        current: "main",
        defaultBranch: "main",
        branches: ["main", "feat/wt", "feat/local-only"],
        remoteBranches: ["feat/remote-only"],
      },
      worktrees: [
        wt("/repo/.wt/feat-wt", "feat/wt", false),
        wt("/repo", "main", true),
      ],
      threads: [
        thread({ id: "t1", branch: "feat/wt", worktreePath: "/repo/.wt/feat-wt", status: "running" }),
        thread({ id: "t2", branch: "main", cwd: "/repo", status: "idle" }),
      ],
      currentBranch: "feat/wt",
      currentWorktreePath: "/repo/.wt/feat-wt",
      query: "",
    });

    expect(model.worktrees.map((w) => w.branch)).toEqual(["main", "feat/wt"]);
    expect(model.worktrees[1]!.isCurrent).toBe(true);
    expect(model.worktrees[1]!.threadCount).toBe(1);
    expect(model.worktrees[1]!.hasRunningThread).toBe(true);
    expect(model.localBranches.map((b) => b.branch)).toEqual(["feat/local-only"]);
    expect(model.remoteBranches.map((b) => b.branch)).toEqual(["feat/remote-only"]);
    expect(model.canCreateBranch).toBeNull();
  });

  test("offers creating a new branch when query does not match an existing one", () => {
    const model = buildBranchPickerModel({
      branches: { current: "main", branches: ["main", "feat/a"], remoteBranches: [] },
      worktrees: [wt("/repo", "main", true)],
      query: "feat/brand new",
    });
    expect(model.canCreateBranch).toBe("feat/brand-new");
    expect(model.worktrees).toHaveLength(0);
    expect(model.localBranches).toHaveLength(0);
  });

  test("does not offer create when an exact match exists", () => {
    const model = buildBranchPickerModel({
      branches: { current: "main", branches: ["main", "feat/a"], remoteBranches: [] },
      worktrees: [wt("/repo", "main", true)],
      query: "feat/a",
    });
    expect(model.canCreateBranch).toBeNull();
    expect(model.localBranches.map((b) => b.branch)).toEqual(["feat/a"]);
  });
});
