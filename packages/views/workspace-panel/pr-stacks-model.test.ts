import { describe, expect, test } from "bun:test";
import type { PullRequestInfo } from "@ton618/core";
import {
  countPullRequests,
  effectivePullRequestState,
  formatStackLayerChip,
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
