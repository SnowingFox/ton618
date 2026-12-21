import assert from "node:assert/strict";
import { afterEach, beforeEach, describe, it, mock } from "node:test";
import { QueryClient } from "@tanstack/react-query";
import { issueCountsReq, issueGroupPageReq, issueGroupsReq, type IssueRequestFn } from "../api/issues";
import type { Issue, IssueGroupPage, IssueGroups, IssuePanelQuery, IssueStatus } from "../protocol/issues";
import {
  PANEL_REFRESH_DEBOUNCE_MS,
  PANEL_REFRESH_MAX_WAIT_MS,
  fetchFlatList,
  fetchGroupWindows,
  isPanelIssueQuery,
  schedulePanelIssueRefresh,
  showMoreInFlat,
  showMoreInGroup,
  type IssueFlatList,
} from "./issue-panel";
import { queryKeys } from "./query-key-factory";
import { applyWorkWorkspaceEvent } from "./workspace-event-work";
import { resetThreadIssueAccess } from "./workstream-access";

/*
 * TON-338: the panel Issues tab pages from the server by cursor and is never patched by hand.
 * v4: one generation counter per panel query orders every refetch and every "Show more"; a
 * response or error of an older generation is dropped, "Show more" waits for a refetch, and a
 * refetch re-reads exactly the rows shown. Events refresh through one debounce with a max wait.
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
const range = (from: number, to: number) => Array.from({ length: to - from + 1 }, (_, i) => issue(from + i));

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
    await issueCountsReq(counts.req, { captainId: "cap-1", search: " zebra ", priorities: ["urgent", "high"], groups: ["todo"] });
    assert.equal(counts.calls[0]?.query.search, "zebra");
    assert.equal(counts.calls[0]?.query.priorities, "urgent,high");
    const groups = recorder({ total: 0, groups: [], labels: [] });
    await issueGroupsReq(groups.req, { captainId: "cap-1" }, { windows: { todo: 60 } });
    assert.equal(groups.calls[0]?.query.windows, "todo:60");
    const page = recorder({ issues: [issue(31)], nextCursor: "c2" });
    assert.deepEqual(await issueGroupPageReq(page.req, { captainId: "cap-1" }, "todo", "c1"), { issues: [issue(31)], nextCursor: "c2" });
    assert.equal(page.calls[0]?.query.after, "c1");
  });
});

/* ----------------------- a controllable fake panel API ----------------------- */

type Deferred<T> = { promise: Promise<T>; resolve: (v: T) => void; reject: (e: unknown) => void };
function deferred<T>(): Deferred<T> {
  let resolve!: (v: T) => void;
  let reject!: (e: unknown) => void;
  const promise = new Promise<T>((res, rej) => ((resolve = res), (reject = rej)));
  return { promise, resolve, reject };
}

/** A server whose Todo group is `rows`; each request returns a deferred the test settles. */
function fakeServer(initial: Issue[]) {
  let rows = initial.slice();
  const pending: { kind: "groups" | "page"; windows?: Partial<Record<IssueStatus, number>>; after?: string; limit?: number; d: Deferred<unknown> }[] = [];
  const cursorOf = (i: Issue) => `after-${i.id}`;
  const answerGroups = (windows: Partial<Record<IssueStatus, number>> = {}): IssueGroups => {
    const n = windows.todo ?? 30;
    const shown = rows.slice(0, n);
    return {
      total: rows.length,
      labels: [],
      groups: [{ status: "todo", count: rows.length, issues: shown, ...(rows.length > n ? { nextCursor: cursorOf(shown.at(-1)!) } : {}) }],
    };
  };
  const answerPage = (after: string | undefined, limit = 30): IssueGroupPage => {
    const start = after ? rows.findIndex((r) => cursorOf(r) === after) + 1 : 0;
    const page = rows.slice(start, start + limit);
    return { issues: page, ...(rows.length > start + limit ? { nextCursor: cursorOf(page.at(-1)!) } : {}) };
  };
  const api = {
    issueGroups: (_q: IssuePanelQuery, opts?: { windows?: Partial<Record<IssueStatus, number>> }) => {
      const d = deferred<unknown>();
      pending.push({ kind: "groups", windows: opts?.windows, d });
      return d.promise as Promise<IssueGroups>;
    },
    issueGroupPage: (_q: IssuePanelQuery, _g: IssueStatus | undefined, after: string | undefined, opts?: { limit?: number }) => {
      const d = deferred<unknown>();
      pending.push({ kind: "page", after, limit: opts?.limit, d });
      return d.promise as Promise<IssueGroupPage>;
    },
  };
  return {
    api: api as never,
    set: (next: Issue[]) => (rows = next.slice()),
    /** Settle request #i with what the server holds now. */
    answer: (i: number) => {
      const p = pending[i]!;
      p.d.resolve(p.kind === "groups" ? answerGroups(p.windows) : answerPage(p.after, p.limit));
    },
    fail: (i: number, err: unknown) => pending[i]!.d.reject(err),
    pending,
  };
}

const flush = () => new Promise((r) => setTimeout(r, 0));
const Q: IssuePanelQuery = { captainId: "cap-1" };

/** Load the group windows through the real query function, the way useQuery does. */
async function loadGroups(client: QueryClient, server: ReturnType<typeof fakeServer>) {
  const key = queryKeys.issues.groups(Q);
  const p = client.fetchQuery({ queryKey: key, queryFn: () => fetchGroupWindows(client, server.api, Q) });
  await flush();
  server.answer(server.pending.length - 1);
  await p;
  return key;
}
const todoIds = (client: QueryClient) => client.getQueryData<IssueGroups>(queryKeys.issues.groups(Q))!.groups[0]!.issues.map((i) => i.id);

describe("one generation per panel query (M4)", () => {
  it("a page delayed past a refetch is dropped even when the cursor is unchanged", async () => {
    const client = new QueryClient();
    const server = fakeServer(range(1, 65));
    await loadGroups(client, server);
    const more = showMoreInGroup(client, server.api, Q, "todo"); // request #1, held
    await flush();
    // Row 40 is deleted; a refetch of the first 30 starts and finishes (cursor still after row 30).
    server.set(range(1, 65).filter((i) => i.number !== 40));
    const refresh = client.fetchQuery({ queryKey: queryKeys.issues.groups(Q), queryFn: () => fetchGroupWindows(client, server.api, Q), staleTime: 0 });
    await flush();
    server.answer(2);
    await refresh;
    // The old page (holding row 40) now arrives: it must not land.
    server.pending[1]!.d.resolve({ issues: range(31, 60), nextCursor: "after-iss-60" });
    assert.equal(await more, "stale");
    assert.equal(todoIds(client).length, 30);
    assert.ok(!todoIds(client).includes("iss-40"));
  });

  it("Show more waits while a refetch is in flight, so a refetch can't collapse a page", async () => {
    const client = new QueryClient();
    const server = fakeServer(range(1, 65));
    await loadGroups(client, server);
    const refresh = client.fetchQuery({ queryKey: queryKeys.issues.groups(Q), queryFn: () => fetchGroupWindows(client, server.api, Q), staleTime: 0 });
    await flush();
    assert.equal(await showMoreInGroup(client, server.api, Q, "todo"), "busy");
    server.answer(1);
    await refresh;
    assert.equal(todoIds(client).length, 30);
  });

  it("a refetch re-reads exactly the rows shown, so pages never shrink", async () => {
    const client = new QueryClient();
    const server = fakeServer(range(1, 65));
    await loadGroups(client, server);
    const more = showMoreInGroup(client, server.api, Q, "todo");
    await flush();
    server.answer(1);
    assert.equal(await more, "appended");
    assert.equal(todoIds(client).length, 60);
    const refresh = client.fetchQuery({ queryKey: queryKeys.issues.groups(Q), queryFn: () => fetchGroupWindows(client, server.api, Q), staleTime: 0 });
    await flush();
    assert.deepEqual(server.pending[2]!.windows, { todo: 60 });
    server.answer(2);
    await refresh;
    assert.equal(todoIds(client).length, 60);
  });

  it("the flat list follows the same rules", async () => {
    const client = new QueryClient();
    const server = fakeServer(range(1, 65));
    const key = queryKeys.issues.flat(Q);
    const first = client.fetchQuery({ queryKey: key, queryFn: () => fetchFlatList(client, server.api, Q) });
    await flush();
    server.answer(0);
    await first;
    const more = showMoreInFlat(client, server.api, Q);
    await flush();
    server.set(range(1, 65).filter((i) => i.number !== 40));
    const refresh = client.fetchQuery({ queryKey: key, queryFn: () => fetchFlatList(client, server.api, Q), staleTime: 0 });
    await flush();
    server.answer(2);
    await refresh;
    server.pending[1]!.d.resolve({ issues: range(31, 60), nextCursor: "after-iss-60" });
    assert.equal(await more, "stale");
    assert.equal(client.getQueryData<IssueFlatList>(key)!.issues.length, 30);
  });
});

describe("stale errors are dropped (L8)", () => {
  it("an old Show more failure never reaches a newer generation", async () => {
    const client = new QueryClient();
    const server = fakeServer(range(1, 65));
    await loadGroups(client, server);
    const more = showMoreInGroup(client, server.api, Q, "todo");
    await flush();
    // A refetch (a new search or a live change) supersedes it before its 503 arrives.
    const refresh = client.fetchQuery({ queryKey: queryKeys.issues.groups(Q), queryFn: () => fetchGroupWindows(client, server.api, Q), staleTime: 0 });
    await flush();
    server.answer(2);
    await refresh;
    server.fail(1, Object.assign(new Error("unavailable"), { status: 503 }));
    assert.equal(await more, "stale");
  });

  it("a failure of the current generation still surfaces for the retry row", async () => {
    const client = new QueryClient();
    const server = fakeServer(range(1, 65));
    await loadGroups(client, server);
    const more = showMoreInGroup(client, server.api, Q, "todo");
    await flush();
    server.fail(1, Object.assign(new Error("unavailable"), { status: 503 }));
    await assert.rejects(more, /unavailable/);
  });
});

describe("debounced refresh with a max wait (M6)", () => {
  beforeEach(() => mock.timers.enable({ apis: ["setTimeout"] }));
  afterEach(() => mock.timers.reset());

  function panelClient() {
    const client = new QueryClient();
    client.setQueryData(queryKeys.issues.groups(Q), { total: 0, groups: [], labels: [] });
    client.setQueryData([...queryKeys.issues.counts(Q), "plain"], { total: 0, groups: [] });
    client.setQueryData(queryKeys.issues.list(Q), [issue(1)]);
    const panel: number[] = [];
    let now = 0;
    const orig = client.invalidateQueries.bind(client);
    client.invalidateQueries = ((filters?: Parameters<typeof orig>[0]) => {
      if (client.getQueryCache().findAll(filters ?? {}).some(isPanelIssueQuery)) panel.push(now);
      return orig(filters);
    }) as typeof client.invalidateQueries;
    const tick = (ms: number) => {
      now += ms;
      mock.timers.tick(ms);
    };
    return { client, panel, tick };
  }

  it("a burst refetches once, after the trailing debounce", () => {
    const { client, panel, tick } = panelClient();
    for (let i = 0; i < 3; i++) applyWorkWorkspaceEvent(client, { type: "issue.updated", issueId: "iss-5", issue: issue(5) } as never);
    tick(PANEL_REFRESH_DEBOUNCE_MS - 1);
    assert.equal(panel.length, 0);
    tick(1);
    assert.equal(panel.length, 1);
  });

  it("events every 100 ms still refresh at least every max-wait period, then once more at the end", () => {
    const { client, panel, tick } = panelClient();
    const streamMs = 5200;
    for (let t = 0; t < streamMs; t += 100) {
      applyWorkWorkspaceEvent(client, { type: "issue.updated", issueId: "iss-5", issue: issue(5) } as never);
      tick(100);
    }
    // At least one refresh per max-wait window during the stream, none later than the max wait.
    assert.ok(panel.length >= Math.floor(streamMs / PANEL_REFRESH_MAX_WAIT_MS), `refreshes during stream: ${panel}`);
    assert.ok(panel[0]! <= PANEL_REFRESH_MAX_WAIT_MS);
    for (let i = 1; i < panel.length; i++) assert.ok(panel[i]! - panel[i - 1]! <= PANEL_REFRESH_MAX_WAIT_MS + 100);
    const during = panel.length;
    tick(PANEL_REFRESH_DEBOUNCE_MS);
    assert.equal(panel.length, during + 1, "trailing refresh after the stream stops");
  });

  it("a sharing change for a loaded row refetches once, not twice (L10)", () => {
    const { client, panel, tick } = panelClient();
    client.setQueryData(queryKeys.issues.groups(Q), { total: 1, labels: [], groups: [{ status: "todo", count: 1, issues: [issue(1)] }] });
    let resets = 0;
    const origReset = client.resetQueries.bind(client);
    client.resetQueries = ((filters?: Parameters<typeof origReset>[0]) => {
      if (filters?.queryKey?.[0] === "issues") resets++;
      return origReset(filters);
    }) as typeof client.resetQueries;
    resetThreadIssueAccess(client, "cap-1");
    tick(PANEL_REFRESH_MAX_WAIT_MS * 2);
    assert.equal(resets, 1);
    assert.equal(panel.length, 0, "no extra debounced refetch on top of the reset");
  });

  it("a sharing change with no loaded row refreshes through the debounce (M5 kept)", () => {
    const { client, panel, tick } = panelClient();
    resetThreadIssueAccess(client, "thread-not-loaded");
    tick(PANEL_REFRESH_DEBOUNCE_MS);
    assert.equal(panel.length, 1);
  });

  it("schedulePanelIssueRefresh coalesces repeated calls", () => {
    const { client, panel, tick } = panelClient();
    for (let i = 0; i < 5; i++) schedulePanelIssueRefresh(client);
    tick(PANEL_REFRESH_DEBOUNCE_MS);
    assert.equal(panel.length, 1);
  });
});

describe("panel queries", () => {
  it("only counts, groups and flat lists are panel queries", () => {
    assert.ok(isPanelIssueQuery({ queryKey: queryKeys.issues.groups({}) }));
    assert.ok(isPanelIssueQuery({ queryKey: queryKeys.issues.flat({}) }));
    assert.ok(!isPanelIssueQuery({ queryKey: queryKeys.issues.list({}) }));
  });
});
