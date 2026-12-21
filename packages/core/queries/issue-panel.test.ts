import assert from "node:assert/strict";
import { afterEach, beforeEach, describe, it, mock } from "node:test";
import { QueryClient } from "@tanstack/react-query";
import { issueCountsReq, issueGroupPageReq, issueGroupsReq, type IssueRequestFn } from "../api/issues";
import type { Issue, IssueGroups } from "../protocol/issues";
import { PANEL_REFRESH_DEBOUNCE_MS, appendGroupPage, isPanelIssueQuery, schedulePanelIssueRefresh } from "./issue-panel";
import { queryKeys } from "./query-key-factory";
import { applyWorkWorkspaceEvent } from "./workspace-event-work";
import { resetThreadIssueAccess } from "./workstream-access";

/*
 * TON-338 v3: the panel Issues tab pages from the server by cursor and is never patched by hand.
 * Any issue, workstream or sharing event schedules exactly one debounced refetch of the panel
 * queries, which re-read the rows already shown; "Show more" appends a page only onto the window
 * it continued, so a refetch in between can never skip a row.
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
  it("counts, groups and cursor pages send search and filters to the server", async () => {
    const counts = recorder({ total: 3, groups: [{ status: "todo", count: 3 }] });
    await issueCountsReq(counts.req, { captainId: "cap-1", search: " zebra ", priorities: ["urgent", "high"], labels: ["backend"], groups: ["todo"] });
    assert.equal(counts.calls[0]?.path, "/api/issues/counts");
    assert.equal(counts.calls[0]?.query.search, "zebra");
    assert.equal(counts.calls[0]?.query.priorities, "urgent,high");
    assert.equal(counts.calls[0]?.query.groups, "todo");

    const groups = recorder({ total: 0, groups: [], labels: [] });
    await issueGroupsReq(groups.req, { captainId: "cap-1" }, { windows: { todo: 60 } });
    assert.equal(groups.calls[0]?.path, "/api/issues/groups");
    assert.equal(groups.calls[0]?.query.windows, "todo:60");

    const page = recorder({ issues: [issue(31)], nextCursor: "c2" });
    const got = await issueGroupPageReq(page.req, { captainId: "cap-1" }, "todo", "c1");
    assert.deepEqual(got, { issues: [issue(31)], nextCursor: "c2" });
    assert.equal(page.calls[0]?.query.after, "c1");
    assert.equal(page.calls[0]?.query.offset, undefined);
    // A last page has no cursor (the server's lookahead found no further row).
    const last = recorder({ issues: [issue(61)] });
    assert.deepEqual(await issueGroupPageReq(last.req, { captainId: "cap-1" }, "todo", "c2"), { issues: [issue(61)] });
  });
});

function seed(client: QueryClient): readonly unknown[] {
  const key = queryKeys.issues.groups({ captainId: "cap-1" });
  client.setQueryData<IssueGroups>(key, {
    total: 41,
    labels: [],
    groups: [
      { status: "in_progress", count: 1, issues: [issue(100, { status: "in_progress" })] },
      { status: "todo", count: 40, issues: Array.from({ length: 30 }, (_, i) => issue(i + 1)), nextCursor: "after-30" },
    ],
  });
  return key;
}

describe("Show more by cursor (M4)", () => {
  it("appends the page onto the window it continued and takes the new cursor", () => {
    const client = new QueryClient();
    const key = seed(client);
    appendGroupPage(client, key, "todo", "after-30", Array.from({ length: 10 }, (_, i) => issue(31 + i)), undefined);
    const todo = client.getQueryData<IssueGroups>(key)!.groups[1]!;
    assert.equal(todo.issues.length, 40);
    assert.equal(todo.nextCursor, undefined);
  });

  it("drops a page whose window was refetched meanwhile, so no row is skipped", () => {
    const client = new QueryClient();
    const key = seed(client);
    // A live insert refetched the window: same depth, new first row, new cursor.
    client.setQueryData<IssueGroups>(key, (prev) => ({
      ...prev!,
      groups: prev!.groups.map((g) =>
        g.status === "todo" ? { ...g, count: 41, issues: [issue(0), ...g.issues.slice(0, 29)], nextCursor: "after-29" } : g,
      ),
    }));
    appendGroupPage(client, key, "todo", "after-30", [issue(31)], "after-31");
    const todo = client.getQueryData<IssueGroups>(key)!.groups[1]!;
    assert.equal(todo.issues.length, 30);
    assert.equal(todo.nextCursor, "after-29");
    assert.ok(todo.issues.some((i) => i.id === "iss-29"));
  });
});

describe("live updates refetch once, debounced (M3/M5/L4)", () => {
  beforeEach(() => mock.timers.enable({ apis: ["setTimeout"] }));
  afterEach(() => mock.timers.reset());

  function panelClient() {
    const client = new QueryClient();
    seed(client);
    client.setQueryData([...queryKeys.issues.counts({ captainId: "cap-1" }), "plain"], { total: 41, groups: [] });
    client.setQueryData(queryKeys.issues.flat({ captainId: "cap-1", search: "x" }), { issues: [] });
    client.setQueryData(queryKeys.issues.list({ captainId: "cap-1" }), [issue(1)]);
    const calls: string[][] = [];
    const orig = client.invalidateQueries.bind(client);
    client.invalidateQueries = ((filters?: Parameters<typeof orig>[0]) => {
      const matched = client.getQueryCache().findAll(filters ?? {}).map((q) => String(q.queryKey[1]));
      calls.push(matched);
      return orig(filters);
    }) as typeof client.invalidateQueries;
    return { client, calls };
  }
  const panelRefetches = (calls: string[][]) => calls.filter((m) => m.some((k) => k === "groups" || k === "counts" || k === "flat"));

  it("a burst of issue events refetches the panel queries exactly once, after the debounce", () => {
    const { client, calls } = panelClient();
    applyWorkWorkspaceEvent(client, { type: "issue.updated", issueId: "iss-5", issue: issue(5, { title: "Birch" }) } as never);
    applyWorkWorkspaceEvent(client, { type: "issue.created", issue: issue(200) } as never);
    applyWorkWorkspaceEvent(client, { type: "issue.deleted", issueId: "iss-61" } as never);
    // Lists refetch right away; the panel waits for the burst to settle.
    assert.equal(panelRefetches(calls).length, 0);
    mock.timers.tick(PANEL_REFRESH_DEBOUNCE_MS - 1);
    assert.equal(panelRefetches(calls).length, 0);
    mock.timers.tick(1);
    const panel = panelRefetches(calls);
    assert.equal(panel.length, 1);
    assert.deepEqual([...panel[0]!].sort(), ["counts", "flat", "groups"]);
    // Nothing was patched by hand: the window still holds the server rows until it refetches.
    assert.equal(client.getQueryData<IssueGroups>(queryKeys.issues.groups({ captainId: "cap-1" }))!.groups[1]!.issues[4]!.title, "Issue 5");
  });

  it("an ID-only sharing change refreshes counts and partial windows even with no loaded row (M5)", () => {
    const { client, calls } = panelClient();
    resetThreadIssueAccess(client, "thread-not-in-any-loaded-row");
    mock.timers.tick(PANEL_REFRESH_DEBOUNCE_MS);
    assert.equal(panelRefetches(calls).length, 1);
  });

  it("schedulePanelIssueRefresh coalesces repeated calls", () => {
    const { client, calls } = panelClient();
    for (let i = 0; i < 5; i++) schedulePanelIssueRefresh(client);
    mock.timers.tick(PANEL_REFRESH_DEBOUNCE_MS);
    assert.equal(panelRefetches(calls).length, 1);
  });

  it("only counts, groups and flat lists are panel queries", () => {
    assert.ok(isPanelIssueQuery({ queryKey: queryKeys.issues.groups({}) }));
    assert.ok(isPanelIssueQuery({ queryKey: queryKeys.issues.flat({}) }));
    assert.ok(!isPanelIssueQuery({ queryKey: queryKeys.issues.list({}) }));
    assert.ok(!isPanelIssueQuery({ queryKey: queryKeys.issues.detail("TON-1") }));
  });
});

describe("revoked access", () => {
  it("resets cached panel windows that hold the captain's issues", () => {
    const client = new QueryClient();
    const key = seed(client);
    resetThreadIssueAccess(client, "cap-1");
    assert.equal(client.getQueryData(key), undefined);
  });
});
