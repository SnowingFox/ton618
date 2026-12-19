import { describe, expect, test } from "bun:test";
import type { Issue, PullRequestInfo } from "@galaxia/core";
import {
  collectThreadPullRequests,
  issuePullRequestRefs,
  orderThreadIssues,
  pullRequestUrlKey,
} from "./thread-context-model";

const THREAD = "thread-1";

function makeIssue(overrides: Partial<Issue> & { id: string }): Issue {
  return {
    code: `APP-${overrides.id}`,
    number: 1,
    title: `Issue ${overrides.id}`,
    status: "todo",
    priority: "normal",
    createdAt: "2026-12-10T00:00:00Z",
    updatedAt: "2026-12-10T00:00:00Z",
    ...overrides,
  };
}

function makePr(number: number, overrides: Partial<PullRequestInfo> = {}): PullRequestInfo {
  return {
    number,
    repo: "app",
    fullRepo: "acme/app",
    title: `PR ${number}`,
    url: `https://github.com/acme/app/pull/${number}`,
    state: "open",
    ...overrides,
  };
}

describe("orderThreadIssues", () => {
  test("puts issues assigned to the thread ahead of linked ones and drops duplicates", () => {
    const linked = makeIssue({ id: "1", assignedThreadId: "other" });
    const assigned = makeIssue({ id: "2", assignedThreadId: THREAD });
    const unassigned = makeIssue({ id: "3" });
    expect(
      orderThreadIssues([linked, assigned, unassigned, assigned], THREAD).map((i) => i.id),
    ).toEqual(["2", "1", "3"]);
  });
});

describe("pullRequestUrlKey", () => {
  test("ignores case, trailing slashes, query and fragment", () => {
    expect(pullRequestUrlKey("https://GitHub.com/Acme/App/pull/7/")).toBe(
      "https://github.com/acme/app/pull/7",
    );
    expect(pullRequestUrlKey("https://github.com/acme/app/pull/7?x=1#top")).toBe(
      "https://github.com/acme/app/pull/7",
    );
    expect(pullRequestUrlKey(undefined)).toBe("");
  });
});

describe("issuePullRequestRefs", () => {
  test("reads pr links by URL, falls back to repo + number, and skips thread links", () => {
    const issue = makeIssue({
      id: "1",
      links: [
        { id: "l1", issueId: "1", kind: "thread", threadId: THREAD, createdAt: "" },
        {
          id: "l2",
          issueId: "1",
          kind: "pr",
          prUrl: "https://github.com/acme/app/pull/12/files",
          createdAt: "",
        },
        { id: "l3", issueId: "1", kind: "pr", repo: "acme/lib", prNumber: 4, createdAt: "" },
        { id: "l4", issueId: "1", kind: "pr", repo: "lib", prNumber: 5, createdAt: "" },
      ],
    });
    expect(issuePullRequestRefs([issue]).map((r) => r.url)).toEqual([
      "https://github.com/acme/app/pull/12",
      "https://github.com/acme/lib/pull/4",
    ]);
  });
});

describe("collectThreadPullRequests", () => {
  test("keeps only the thread's own PRs; other repo PRs only enrich them", () => {
    const repoPRs = [
      makePr(1, { title: "Unrelated" }),
      makePr(2, { title: "Opened by the thread", state: "merged" }),
      makePr(3, { title: "Linked to the issue", isDraft: true }),
    ];
    const issue = makeIssue({
      id: "9",
      assignedThreadId: THREAD,
      links: [
        {
          id: "l1",
          issueId: "9",
          kind: "pr",
          prUrl: "https://github.com/acme/app/pull/3",
          createdAt: "",
        },
      ],
    });
    const prs = collectThreadPullRequests({
      transcriptRefs: [
        { owner: "acme", repo: "app", fullRepo: "acme/app", number: 2, url: "https://github.com/acme/app/pull/2" },
      ],
      issues: [issue],
      repoPRs,
    });
    expect(prs.map((p) => p.number)).toEqual([2, 3]);
    expect(prs[0]?.state).toBe("merged");
    expect(prs[1]?.title).toBe("Linked to the issue");
  });

  test("puts the branch PR first and dedupes the same PR across sources by URL", () => {
    const branchPr = makePr(5, { url: "https://github.com/acme/app/pull/5/" });
    const issue = makeIssue({
      id: "9",
      links: [
        { id: "l1", issueId: "9", kind: "pr", repo: "Acme/App", prNumber: 5, createdAt: "" },
        { id: "l2", issueId: "9", kind: "pr", repo: "acme/app", prNumber: 6, createdAt: "" },
      ],
    });
    const prs = collectThreadPullRequests({
      branchPr,
      transcriptRefs: [
        { owner: "acme", repo: "app", fullRepo: "acme/app", number: 5, url: "https://github.com/acme/app/pull/5" },
      ],
      issues: [issue],
    });
    expect(prs.map((p) => p.number)).toEqual([5, 6]);
    expect(prs[0]).toBe(branchPr);
    // Not in the repo listing: shown from the link alone.
    expect(prs[1]).toMatchObject({ fullRepo: "acme/app", state: "open" });
  });

  test("returns nothing when the thread has no branch PR, transcript PRs or issue PRs", () => {
    expect(collectThreadPullRequests({ repoPRs: [makePr(1), makePr(2)] })).toEqual([]);
  });
});
