import { describe, expect, test } from "bun:test";
import type { BackgroundTask, ChatBlock, PullRequestInfo } from "@ton618/core";
import {
  extractCreatedPullRequestRefsFromBlocks,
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

  test("extracts GitLab and self-hosted MR URLs including nested subgroups", () => {
    const text = [
      "Opened https://gitlab.com/gitlab-org/editor-extensions/gitlab-lsp/-/merge_requests/19/diffs",
      "And https://code.example.org/team/sub/app/-/merge_requests/7",
    ].join("\n");
    expect(extractPullRequestRefsFromText(text)).toEqual([
      {
        owner: "gitlab-org/editor-extensions",
        repo: "gitlab-lsp",
        fullRepo: "gitlab-org/editor-extensions/gitlab-lsp",
        number: 19,
        url: "https://gitlab.com/gitlab-org/editor-extensions/gitlab-lsp/-/merge_requests/19",
      },
      {
        owner: "team/sub",
        repo: "app",
        fullRepo: "team/sub/app",
        number: 7,
        url: "https://code.example.org/team/sub/app/-/merge_requests/7",
      },
    ]);
    expect(
      formatPRLabel({
        number: 19,
        repo: "gitlab-lsp",
        hostKind: "gitlab",
        kind: "mr",
        url: "https://gitlab.com/gitlab-org/editor-extensions/gitlab-lsp/-/merge_requests/19",
        state: "open",
      }),
    ).toBe("gitlab-lsp!19");

    // Same owner/repo and number on GitHub vs GitLab must not collide.
    const both = extractPullRequestRefsFromText(
      "https://github.com/acme/api/pull/1 and https://gitlab.com/acme/api/-/merge_requests/1",
    );
    expect(both).toHaveLength(2);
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

  test("extractCreatedPullRequestRefsFromBlocks keeps PRs the thread opened, not ones it listed", () => {
    const blocks: ChatBlock[] = [
      {
        id: "b1",
        turnId: "t1",
        seq: 1,
        kind: "tool_call",
        callId: "c1",
        toolName: "Bash",
        category: "shell",
        status: "completed",
        input: { command: "ton prs list" },
        output: "1 open https://github.com/acme/app/pull/3\n2 open https://github.com/acme/app/pull/4",
        startedAt: "2026-12-11T00:00:00Z",
      },
      {
        id: "b2",
        turnId: "t1",
        seq: 2,
        kind: "tool_call",
        callId: "c2",
        toolName: "Bash",
        category: "shell",
        status: "completed",
        input: { command: 'gh pr create --draft --title "fix: thing"' },
        output: "https://github.com/acme/app/pull/7\n",
        startedAt: "2026-12-11T00:00:00Z",
      },
      {
        id: "b3",
        turnId: "t1",
        seq: 3,
        kind: "text",
        content: "See also https://github.com/acme/app/pull/5",
      },
      {
        id: "b4",
        turnId: "t1",
        seq: 4,
        kind: "task",
        task: {
          taskId: "s1",
          kind: "subagent",
          title: "Open the PR",
          status: "completed",
          startedAt: "2026-12-11T00:00:00Z",
          steps: [
            {
              id: "st1",
              kind: "tool_call",
              toolName: "Bash",
              content: "ton prs create --title x",
              output: "Created PR: https://github.com/acme/app/pull/8",
            },
            {
              id: "st2",
              kind: "tool_call",
              toolName: "Bash",
              content: "gh pr list",
              output: "https://github.com/acme/app/pull/9",
            },
            {
              id: "st3",
              kind: "tool_call",
              toolName: "Bash",
              output: "Created PR (draft): https://github.com/acme/app/pull/10",
            },
          ],
        },
      },
    ];
    expect(extractCreatedPullRequestRefsFromBlocks(blocks).map((r) => r.number)).toEqual([7, 8, 10]);
  });
});
