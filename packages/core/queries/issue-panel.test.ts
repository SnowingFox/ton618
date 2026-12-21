import assert from "node:assert/strict";
import { describe, it } from "node:test";
import { QueryClient } from "@tanstack/react-query";
import { issueCountsReq, issueGroupPageReq, issueGroupsReq, type IssueRequestFn } from "../api/issues";
import type { Issue, IssueGroups } from "../protocol/issues";
import { appendGroupPage, patchIssueInGroups, removeIssueFromGroups } from "./issue-panel";
import { queryKeys } from "./query-key-factory";
import { applyWorkWorkspaceEvent } from "./workspace-event-work";
import { resetThreadIssueAccess } from "./workstream-access";

/*
 * TON-338 v2: the panel Issues tab pages from the server. Counts come from GET /issues/counts,
 * the tab from GET /issues/groups (counts + first page per group), "Show more" from one group
 * page. Search and filters go to the server. Live updates patch loaded windows and refetch only
 * the queries whose scope can contain the issue.
 */

const issue = (n: number, extra: Partial<Issue> = {}): Issue => ({
  id: `iss-${n}`,
  code: `TON-${n}`,
  number: n,
  title: `Issue ${n}`,
  status: "todo",
  priority: "normal",
  captainId: "cap-1",
  createdAt: "",
  updatedAt: "",
  ...extra,
});

function recorder(reply: unknown) {
  const calls: { path: string; query: Record<string, unknown> }[] = [];
  const req = (async (path: string, options?: { query?: Record<string, unknown> }) => {
    calls.push({ path, query: options?.query ?? {} });
    return reply;
  }) as IssueRequestFn;
  return { req, calls };
}

describe("panel issue requests", () => {
  it("counts, groups and group pages send search and filters to the server", async () => {
    const q = { captainId: "cap-1", search: " zebra ", priorities: ["urgent", "high"] as const, labels: ["backend"], groups: ["todo"] as const };
    const counts = recorder({ total: 3, groups: [{ status: "todo", count: 3 }] });
    assert.deepEqual(await issueCountsReq(counts.req, { ...q, priorities: [...q.priorities], groups: [...q.groups] }), { total: 3, groups: [{ status: "todo", count: 3 }] });
    assert.equal(counts.calls[0]?.path, "/api/issues/counts");
    assert.equal(counts.calls[0]?.query.search, "zebra");
    assert.equal(counts.calls[0]?.query.priorities, "urgent,high");
    assert.equal(counts.calls[0]?.query.labels, "backend");
    assert.equal(counts.calls[0]?.query.groups, "todo");

    const groups = recorder({ total: 0, groups: [], labels: [] });
    await issueGroupsReq(groups.req, { captainId: "cap-1" }, { windows: { todo: 60 } });
    assert.equal(groups.calls[0]?.path, "/api/issues/groups");
    assert.equal(groups.calls[0]?.query.limit, 30);
    assert.equal(groups.calls[0]?.query.windows, "todo:60");

    const page = recorder({ issues: [issue(31)], nextOffset: 60 });
    const got = await issueGroupPageReq(page.req, { captainId: "cap-1" }, "todo", 30);
    assert.deepEqual(got, { issues: [issue(31)], nextOffset: 60 });
    assert.equal(page.calls[0]?.query.group, "todo");
    assert.equal(page.calls[0]?.query.offset, 30);
    assert.equal(page.calls[0]?.query.paged, true);
  });
});

function seed(client: QueryClient): readonly unknown[] {
  const key = queryKeys.issues.groups({ captainId: "cap-1" });
  client.setQueryData<IssueGroups>(key, {
    total: 41,
    labels: [],
    groups: [
      { status: "in_progress", count: 1, issues: [issue(100, { status: "in_progress" })] },
      { status: "todo", count: 40, issues: Array.from({ length: 30 }, (_, i) => issue(i + 1)), nextOffset: 30 },
    ],
  });
  return key;
}

describe("panel issue cache", () => {
  it("Show more appends the next page of one group only", () => {
    const client = new QueryClient();
    const key = seed(client);
    appendGroupPage(client, key, "todo", 30, Array.from({ length: 10 }, (_, i) => issue(31 + i)), undefined);
    const data = client.getQueryData<IssueGroups>(key)!;
    assert.equal(data.groups[1]?.issues.length, 40);
    assert.equal(data.groups[1]?.nextOffset, undefined);
    assert.equal(data.groups[0]?.issues.length, 1);
  });

  it("an update in the same group patches in place; a status change reports a move", () => {
    const client = new QueryClient();
    const key = seed(client);
    assert.equal(patchIssueInGroups(client, issue(5, { title: "Renamed" })), "same");
    assert.equal(client.getQueryData<IssueGroups>(key)!.groups[1]?.issues[4]?.title, "Renamed");
    assert.equal(patchIssueInGroups(client, issue(6, { status: "done" })), "moved");
    assert.equal(patchIssueInGroups(client, issue(999)), "absent");
  });

  it("a delete drops the row and lowers its group count", () => {
    const client = new QueryClient();
    const key = seed(client);
    removeIssueFromGroups(client, "iss-100", undefined);
    const data = client.getQueryData<IssueGroups>(key)!;
    assert.equal(data.total, 40);
    assert.equal(data.groups.length, 1);
  });

  it("an in-place update refetches counts but not the group windows; other scopes are untouched", () => {
    const client = new QueryClient();
    const key = seed(client);
    const counts = queryKeys.issues.counts({ captainId: "cap-1" });
    const otherScope = queryKeys.issues.groups({ captainId: "cap-2" });
    client.setQueryData(counts, { total: 41, groups: [] });
    client.setQueryData(otherScope, { total: 0, groups: [], labels: [] });
    applyWorkWorkspaceEvent(client, { type: "issue.updated", issueId: "iss-5", issue: issue(5, { title: "x" }) } as never);
    assert.equal(client.getQueryState(counts)?.isInvalidated, true);
    assert.equal(client.getQueryState(key)?.isInvalidated, false);
    assert.equal(client.getQueryState(otherScope)?.isInvalidated, false);

    applyWorkWorkspaceEvent(client, { type: "issue.updated", issueId: "iss-6", issue: issue(6, { status: "done" }) } as never);
    assert.equal(client.getQueryState(key)?.isInvalidated, true);
    assert.equal(client.getQueryState(otherScope)?.isInvalidated, false);
  });

  it("revoked access resets cached panel windows that hold the captain's issues", () => {
    const client = new QueryClient();
    const key = seed(client);
    resetThreadIssueAccess(client, "cap-1");
    assert.equal(client.getQueryData(key), undefined);
  });
});
