import { describe, expect, test } from "bun:test";
import type { PullRequestInfo } from "@ton618/core";
import {
  countPullRequests,
  countPullRequestsByStatus,
  effectivePullRequestState,
  formatStackLayerChip,
  groupPullRequestsByStatus,
  groupPullRequestsWithStacks,
} from "./pr-stacks-model";

function makePr(overrides: Partial<PullRequestInfo> & { number: number }): PullRequestInfo {
  const { number, ...rest } = overrides;
  return {
    number,
    repo: "ton618",
    fullRepo: "acme/ton618",
    title: `PR #${number}`,
    url: `https://github.com/acme/ton618/pull/${number}`,
    state: "open",
    ...rest,
  };
}

describe("groupPullRequestsWithStacks", () => {
  test("returns empty array for empty input", () => {
    expect(groupPullRequestsWithStacks([])).toEqual([]);
  });

  test("sorts standalone PRs open -> draft -> merged -> closed, then by updatedAt", () => {
    const entries = groupPullRequestsWithStacks([
      makePr({ number: 10, state: "closed", updatedAt: "2026-12-10T10:00:00Z" }),
      makePr({ number: 11, state: "merged", updatedAt: "2026-12-11T10:00:00Z" }),
      makePr({ number: 12, state: "open", isDraft: true, updatedAt: "2026-12-11T12:00:00Z" }),
      makePr({ number: 13, state: "open", updatedAt: "2026-12-11T09:00:00Z" }),
      makePr({ number: 14, state: "open", updatedAt: "2026-12-11T11:00:00Z" }),
    ]);

    expect(entries.map((e) => (e.kind === "single" ? e.pr.number : -1))).toEqual([
      14, 13, 12, 11, 10,
    ]);
    expect(effectivePullRequestState(entries[2]!.kind === "single" ? entries[2]!.pr : makePr({ number: 0 }))).toBe("draft");
  });

  test("groups PRs sharing stackId ordered by stackPosition and formats layer chips", () => {
    const entries = groupPullRequestsWithStacks([
      makePr({
        number: 103,
        stackId: "stack-auth",
        stackPosition: 3,
        stackSize: 3,
        state: "draft",
        updatedAt: "2026-12-11T12:00:00Z",
      }),
      makePr({
        number: 101,
        stackId: "stack-auth",
        stackPosition: 1,
        stackSize: 3,
        state: "merged",
        updatedAt: "2026-12-10T12:00:00Z",
      }),
      makePr({
        number: 102,
        stackId: "stack-auth",
        stackPosition: 2,
        stackSize: 3,
        state: "open",
        updatedAt: "2026-12-11T11:00:00Z",
      }),
      makePr({
        number: 99,
        state: "merged",
        updatedAt: "2026-12-11T13:00:00Z",
      }),
    ]);

    expect(entries.length).toBe(2);
    expect(entries[0]?.kind).toBe("stack");
    if (entries[0]?.kind === "stack") {
      expect(entries[0].stackId).toBe("stack-auth");
      expect(entries[0].state).toBe("open");
      expect(entries[0].layers.map((l) => l.number)).toEqual([101, 102, 103]);
      expect(
        entries[0].layers.map((l, idx) =>
          formatStackLayerChip(l, idx, entries[0]!.kind === "stack" ? entries[0]!.layers.length : 1),
        ),
      ).toEqual(["1/3", "2/3", "3/3"]);
    }
    expect(entries[1]?.kind).toBe("single");
    expect(countPullRequests(entries)).toBe(4);
  });

  test("orders stack layers topologically via stackParentNumber or branch links when stackPosition is omitted", () => {
    const entries = groupPullRequestsWithStacks([
      makePr({
        number: 203,
        stackId: "s-chain",
        baseBranch: "feat/step-2",
        headBranch: "feat/step-3",
      }),
      makePr({
        number: 201,
        stackId: "s-chain",
        baseBranch: "main",
        headBranch: "feat/step-1",
      }),
      makePr({
        number: 202,
        stackId: "s-chain",
        stackParentNumber: 201,
        baseBranch: "feat/step-1",
        headBranch: "feat/step-2",
      }),
    ]);

    expect(entries.length).toBe(1);
    expect(entries[0]?.kind).toBe("stack");
    if (entries[0]?.kind === "stack") {
      expect(entries[0].layers.map((l) => l.number)).toEqual([201, 202, 203]);
    }
  });

  test("treats a single PR with stackId as standalone and deduplicates repeated entries", () => {
    const entries = groupPullRequestsWithStacks([
      makePr({ number: 50, stackId: "solo", title: undefined }),
      makePr({ number: 50, stackId: "solo", title: "Enriched title", checksState: "passing" }),
    ]);

    expect(entries.length).toBe(1);
    expect(entries[0]?.kind).toBe("single");
    if (entries[0]?.kind === "single") {
      expect(entries[0].pr.title).toBe("Enriched title");
      expect(entries[0].pr.checksState).toBe("passing");
    }
  });
});

describe("groupPullRequestsByStatus", () => {
  test("splits into Open / Merged / Closed (drafts count as open), newest first, empty groups dropped", () => {
    const sections = groupPullRequestsByStatus([
      makePr({ number: 1, state: "merged", updatedAt: "2026-12-10T10:00:00Z" }),
      makePr({ number: 2, state: "open", isDraft: true, updatedAt: "2026-12-10T09:00:00Z" }),
      makePr({ number: 3, state: "merged", updatedAt: "2026-12-11T10:00:00Z" }),
      makePr({ number: 4, state: "open", updatedAt: "2026-12-12T10:00:00Z" }),
    ]);
    expect(sections.map((s) => s.id)).toEqual(["open", "merged"]);
    expect(sections[0]!.pullRequests.map((p) => p.number)).toEqual([4, 2]);
    expect(sections[1]!.pullRequests.map((p) => p.number)).toEqual([3, 1]);
  });

  test("filters by status and searches title, number, branch and issue codes", () => {
    const prs = [
      makePr({ number: 21, state: "merged", title: "stack 1/3: layer type", matchedIssueCodes: ["TON-25"] }),
      makePr({ number: 20, state: "closed", title: "docs: desktop-electron", headBranch: "docs/electron" }),
      makePr({ number: 19, state: "closed", title: "docs: docs-site" }),
    ];
    expect(groupPullRequestsByStatus(prs, { filter: "closed" }).map((s) => s.id)).toEqual(["closed"]);
    const byIssue = groupPullRequestsByStatus(prs, { query: "ton-25" });
    expect(byIssue.flatMap((s) => s.pullRequests.map((p) => p.number))).toEqual([21]);
    const byBranch = groupPullRequestsByStatus(prs, { query: "electron" });
    expect(byBranch.flatMap((s) => s.pullRequests.map((p) => p.number))).toEqual([20]);
    const byNumber = groupPullRequestsByStatus(prs, { query: "#19" });
    expect(byNumber.flatMap((s) => s.pullRequests.map((p) => p.number))).toEqual([19]);
  });

  test("dedupes the same PR and counts per status", () => {
    const prs = [
      makePr({ number: 5, state: "open" }),
      makePr({ number: 5, state: "open", title: "richer" }),
      makePr({ number: 6, state: "merged" }),
    ];
    expect(groupPullRequestsByStatus(prs)[0]!.pullRequests).toHaveLength(1);
    expect(countPullRequestsByStatus(prs)).toEqual({ all: 2, open: 1, merged: 1, closed: 0 });
  });
});
