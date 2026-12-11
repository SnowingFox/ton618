import { describe, expect, test } from "bun:test";
import type { BackgroundTask, PullRequestInfo } from "@ton618/core";
import {
  extractPullRequestRefsFromTask,
  extractPullRequestRefsFromText,
  findPRForBranch,
  formatPRLabel,
  resolvePullRequestRefs,
} from "./pr-refs";

describe("pr-refs", () => {
  test("extracts and deduplicates GitHub PR URLs from text", () => {
    const text = [
      "Opened https://github.com/SnowingFox/ton618/pull/137/files for review.",
      "Follow-up: https://github.com/SnowingFox/ton618/pull/137 and https://github.com/example-org/demo/pull/42)",
    ].join("\n");
    expect(extractPullRequestRefsFromText(text)).toEqual([
      {
        owner: "SnowingFox",
        repo: "ton618",
        fullRepo: "SnowingFox/ton618",
        number: 137,
        url: "https://github.com/SnowingFox/ton618/pull/137",
      },
      {
        owner: "example-org",
        repo: "demo",
        fullRepo: "example-org/demo",
        number: 42,
        url: "https://github.com/example-org/demo/pull/42",
      },
    ]);
  });

  test("extracts PR URLs from subagent steps and enriches with live PR metadata", () => {
    const task: BackgroundTask = {
      taskId: "t1",
      kind: "subagent",
      title: "Fix race",
      status: "completed",
      startedAt: "2026-12-11T00:00:00Z",
      steps: [
        {
          id: "s1",
          kind: "tool_call",
          toolName: "Bash",
          output: "https://github.com/SnowingFox/ton618/pull/23\n",
        },
      ],
    };
    const refs = extractPullRequestRefsFromTask(task);
    expect(refs).toHaveLength(1);

    const live: PullRequestInfo[] = [
      {
        number: 23,
        repo: "ton618",
        fullRepo: "SnowingFox/ton618",
        title: "Stack tests",
        url: "https://github.com/SnowingFox/ton618/pull/23",
        state: "merged",
        headBranch: "demo/stack-03-test",
      },
    ];
    const resolved = resolvePullRequestRefs(refs, live);
    expect(resolved[0]?.state).toBe("merged");
    expect(resolved[0]?.title).toBe("Stack tests");
    expect(formatPRLabel(resolved[0]!)).toBe("ton618#23");
    expect(formatPRLabel(resolved[0]!, true)).toBe("#23");
  });

  test("findPRForBranch prioritizes open > draft > merged > closed and skips main", () => {
    const prs: PullRequestInfo[] = [
      { number: 10, repo: "ton618", url: "https://github.com/a/ton618/pull/10", state: "closed", headBranch: "feat/cli" },
      { number: 12, repo: "ton618", url: "https://github.com/a/ton618/pull/12", state: "merged", headBranch: "feat/cli" },
      { number: 15, repo: "ton618", url: "https://github.com/a/ton618/pull/15", state: "open", headBranch: "feat/cli" },
      { number: 99, repo: "ton618", url: "https://github.com/a/ton618/pull/99", state: "open", headBranch: "main" },
    ];
    expect(findPRForBranch(prs, "feat/cli")?.number).toBe(15);
    expect(findPRForBranch(prs, "main")).toBeUndefined();
    expect(findPRForBranch(prs, "unknown")).toBeUndefined();
  });
});
