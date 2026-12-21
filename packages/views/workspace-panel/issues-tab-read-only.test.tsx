import { describe, expect, test } from "bun:test";
import * as React from "react";
import { renderToStaticMarkup } from "react-dom/server";
import { MemoryRouter } from "react-router-dom";
import {
  CoreProvider,
  createDefaultQueryClient,
  queryKeys,
  type Issue,
  type IssueGroups,
  type IssueStatus,
  type PlatformAdapter,
  type Thread,
} from "@ton618/core";
import { TooltipProvider } from "@ton618/ui";
import { WebNavigationProvider } from "../navigation/web";
import { nextShowMoreLimit, showMoreWindow } from "../common/show-more-paging";
import { ISSUES_TAB_PAGE_SIZE, IssuesTab } from "./issues-tab";
import { EMPTY_FILTERS } from "./issues-filter-popover";
import { issueScopeFor, issuesTabQuery, openIssueCountQuery } from "./issues-tab-model";
import { clearIssuesTabViews, writeIssuesTabView } from "./issues-tab-view-cache";

/*
 * TON-338: the Issues tab in a thread's right panel is read-only (search, filter and display stay;
 * no "New issue" and no GitHub import). It pages from the server: each status group shows its
 * server count and first 30 rows, "Show N more" loads the next page of that group, and search
 * and filters are part of the server query.
 */

const STUB_PLATFORM: PlatformAdapter = {
  isDesktop: false,
  os: "web",
  apiBaseUrl: "http://127.0.0.1:8618",
  wsBaseUrl: "ws://127.0.0.1:8618",
  openExternal: () => undefined,
};

const CAPTAIN = "cap-338";

function makeIssue(n: number, status: Issue["status"]): Issue {
  return {
    id: `iss-${status}-${n}`,
    code: `TON-${n}`,
    number: n,
    title: `Issue ${status} ${n}`,
    status,
    priority: "normal",
    captainId: CAPTAIN,
    projectId: "proj-1",
    createdAt: "2026-12-10T10:00:00Z",
    updatedAt: "2026-12-10T10:00:00Z",
  };
}

const captain = {
  id: CAPTAIN,
  title: "Captain",
  isCaptain: true,
  projectId: "proj-1",
} as unknown as Thread;

/** Server groups as GET /api/issues/groups returns them: count + loaded rows + nextCursor. */
function groupsOf(spec: { status: IssueStatus; count: number; loaded?: number; cursor?: string | null }[]): IssueGroups {
  let n = 0;
  return {
    total: spec.reduce((sum, g) => sum + g.count, 0),
    labels: [],
    groups: spec.map((g) => {
      const loaded = Math.min(g.count, g.loaded ?? ISSUES_TAB_PAGE_SIZE);
      return {
        status: g.status,
        count: g.count,
        issues: Array.from({ length: loaded }, () => makeIssue(++n, g.status)),
        ...(g.cursor !== undefined ? (g.cursor ? { nextCursor: g.cursor } : {}) : loaded < g.count ? { nextCursor: `after-${loaded}` } : {}),
      };
    }),
  };
}

const defaultQuery = (thread: Thread = captain, isBot = true, search = "") =>
  issuesTabQuery({ threadId: CAPTAIN, thread, isBot, scope: "all", search, filters: EMPTY_FILTERS, showSubIssues: false });

function renderTab(data: IssueGroups, opts: { thread?: Thread; isBot?: boolean; query?: object } = {}): string {
  const thread = opts.thread ?? captain;
  const isBot = opts.isBot ?? true;
  const queryClient = createDefaultQueryClient();
  queryClient.setQueryData(queryKeys.issues.groups((opts.query ?? defaultQuery(thread, isBot)) as never), data);
  return renderToStaticMarkup(
    <MemoryRouter>
      <WebNavigationProvider>
        <CoreProvider platform={STUB_PLATFORM} queryClient={queryClient} autoConnectWorkspaceEvents={false}>
          <TooltipProvider>
            <IssuesTab threadId={CAPTAIN} thread={thread} isBot={isBot} onOpenIssue={() => undefined} />
          </TooltipProvider>
        </CoreProvider>
      </WebNavigationProvider>
    </MemoryRouter>,
  );
}

const rowCount = (html: string, status?: string) => {
  if (!status) return html.split('data-slot="issue-row"').length - 1;
  const section = html.split(`<section data-status="${status}"`)[1]?.split("<section")[0] ?? "";
  return section.split('data-slot="issue-row"').length - 1;
};
const headerCount = (html: string, status: string) =>
  html.split(`data-section="${status}"`)[1]?.split("</button>")[0]?.match(/tabular-nums">(\d+)<\/span>/)?.[1];

describe("Issues tab toolbar is read-only", () => {
  test("search, filter and display stay; New issue and GitHub import are gone", () => {
    const html = renderTab(groupsOf([{ status: "todo", count: 1 }]));
    expect(html).toContain('aria-label="Search issues"');
    expect(html).toContain('aria-label="Filter"');
    expect(html).toContain('aria-label="Display options"');
    expect(html).not.toContain('aria-label="New issue"');
    expect(html).not.toContain("Import GitHub issues");
  });

  test("a project thread (not a captain) is read-only too", () => {
    const thread = { id: CAPTAIN, title: "Crew", projectId: "proj-1" } as unknown as Thread;
    const html = renderTab(groupsOf([{ status: "todo", count: 1 }]), { thread, isBot: false });
    expect(html).not.toContain('aria-label="New issue"');
    expect(html).not.toContain("Import GitHub issues");
  });

  test("the empty state does not ask the reader to create an issue", () => {
    const html = renderTab(groupsOf([]));
    expect(html).toContain("No issues here yet");
    expect(html).not.toContain("Create an issue");
  });
});

describe("Issues tab pages from the server (M2)", () => {
  test("a group that fits one page renders every row and no Show more", () => {
    const html = renderTab(groupsOf([{ status: "todo", count: ISSUES_TAB_PAGE_SIZE }]));
    expect(rowCount(html, "todo")).toBe(ISSUES_TAB_PAGE_SIZE);
    expect(html).not.toContain('data-slot="issues-show-more"');
  });

  test("the header shows the server count; Show more offers the next page of that group", () => {
    const html = renderTab(groupsOf([{ status: "todo", count: 5001 }]));
    expect(headerCount(html, "todo")).toBe("5001");
    expect(rowCount(html, "todo")).toBe(ISSUES_TAB_PAGE_SIZE);
    expect(html).toContain('data-page="todo"');
    expect(html).toContain(`Show ${ISSUES_TAB_PAGE_SIZE} more`);
  });

  test("one row past a page offers Show 1 more", () => {
    const html = renderTab(groupsOf([{ status: "todo", count: ISSUES_TAB_PAGE_SIZE + 1 }]));
    expect(html).toContain("Show 1 more");
  });

  test("Show more follows the server cursor, not the count (L5)", () => {
    // 60 of 60 shown with a stale count of 61: no cursor, so no "Show 1 more".
    const done = renderTab(groupsOf([{ status: "todo", count: 61, loaded: 60, cursor: null }]));
    expect(done).not.toContain('data-slot="issues-show-more"');
    // A cursor with a count already met still offers the next page (the count is only a label).
    const more = renderTab(groupsOf([{ status: "todo", count: 60, loaded: 60, cursor: "after-60" }]));
    expect(more).toContain(`Show ${ISSUES_TAB_PAGE_SIZE} more`);
  });

  test("each status group pages on its own", () => {
    const html = renderTab(groupsOf([{ status: "in_progress", count: 4 }, { status: "todo", count: 75 }]));
    expect(rowCount(html, "in_progress")).toBe(4);
    expect(rowCount(html, "todo")).toBe(ISSUES_TAB_PAGE_SIZE);
    expect(html.split('data-slot="issues-show-more"').length - 1).toBe(1);
  });
});

describe("Issues tab server queries (M2/L2)", () => {
  test("scopes: bots see their own issues, threads their project or themselves", () => {
    expect(issueScopeFor(CAPTAIN, captain, true)).toEqual({ captainId: CAPTAIN });
    const thread = { id: "t", projectId: "proj-1" } as unknown as Thread;
    expect(issueScopeFor("t", thread, false)).toEqual({ projectId: "proj-1" });
    expect(issueScopeFor("t", undefined, false)).toEqual({ threadId: "t" });
  });

  test("search, filters, Assigned and Mentioned become server query fields", () => {
    const q = issuesTabQuery({
      threadId: CAPTAIN,
      thread: captain,
      isBot: true,
      scope: "assigned",
      search: "  backend ",
      filters: { statuses: new Set(["todo", "needs_you"]), priorities: new Set(["urgent"]), labels: new Set(["ux", "api"]) },
      showSubIssues: false,
    });
    expect(q).toEqual({
      captainId: CAPTAIN,
      assignee: CAPTAIN,
      rootOnly: true,
      search: "backend",
      groups: ["needs_you", "todo"],
      priorities: ["urgent"],
      labels: ["api", "ux"],
    });
    const mentioned = issuesTabQuery({
      threadId: CAPTAIN, thread: captain, isBot: true, scope: "mentioned", search: "old title", filters: EMPTY_FILTERS, showSubIssues: true,
    });
    expect(mentioned).toEqual({ mentions: CAPTAIN, search: "old title" });
  });

  test("the badge counts open issues with one count query", () => {
    expect(openIssueCountQuery(CAPTAIN, captain, true)).toEqual({ captainId: CAPTAIN, status: "open" });
  });
});

describe("Issues tab keeps its place across an issue round trip (L1)", () => {
  test("a restored search and filter come back with the server query for them", () => {
    clearIssuesTabViews();
    writeIssuesTabView(CAPTAIN, {
      pagingKey: "stale",
      limits: { todo: 90 },
      scrollTop: 0,
      scope: "all",
      search: "Issue",
      searchOpen: true,
      statuses: ["todo"],
      priorities: [],
      labels: [],
      groupByStatus: true,
      showSubIssues: false,
      collapsed: [],
    });
    const query = issuesTabQuery({
      threadId: CAPTAIN, thread: captain, isBot: true, scope: "all", search: "Issue",
      filters: { statuses: new Set(["todo"]), priorities: new Set(), labels: new Set() }, showSubIssues: false,
    });
    const html = renderTab(groupsOf([{ status: "todo", count: 20 }]), { query });
    expect(html).toContain('value="Issue"');
    expect(rowCount(html, "todo")).toBe(20);
    clearIssuesTabViews();
  });
});

describe("show-more paging window", () => {
  const items = Array.from({ length: 65 }, (_, i) => i);

  test("starts at one page and reveals one page per click until the end", () => {
    const first = showMoreWindow(items, undefined, 30);
    expect(first.visible).toHaveLength(30);
    expect(first.nextCount).toBe(30);
    const secondLimit = nextShowMoreLimit(undefined, items.length, 30);
    expect(showMoreWindow(items, secondLimit, 30).nextCount).toBe(5);
    expect(showMoreWindow(items, nextShowMoreLimit(secondLimit, items.length, 30), 30).nextCount).toBe(0);
  });

  test("short lists, empty lists and odd page sizes stay safe", () => {
    expect(showMoreWindow([1, 2], undefined, 30)).toEqual({ visible: [1, 2], hiddenCount: 0, nextCount: 0 });
    expect(showMoreWindow([], undefined, 30).visible).toHaveLength(0);
    expect(showMoreWindow(items, 3, 30).visible).toHaveLength(30);
    expect(showMoreWindow(items, undefined, 0).visible).toHaveLength(1);
    expect(nextShowMoreLimit(1000, items.length, 30)).toBe(65);
  });
});

describe("list end row (L5/L7)", () => {
  test("more only with a cursor; a failed page offers a quiet retry", async () => {
    const { listEndRow } = await import("./issues-list-end-model");
    const base = { total: 61, shown: 30, pageSize: 30, loading: false, failed: false };
    expect(listEndRow({ ...base, nextCursor: undefined })).toEqual({ kind: "none" });
    expect(listEndRow({ ...base, nextCursor: "c" })).toEqual({ kind: "more", count: 30, loading: false });
    expect(listEndRow({ ...base, shown: 60, nextCursor: "c" })).toEqual({ kind: "more", count: 1, loading: false });
    expect(listEndRow({ ...base, shown: 60, total: 60, nextCursor: undefined })).toEqual({ kind: "none" });
    expect(listEndRow({ ...base, nextCursor: "c", failed: true })).toEqual({ kind: "retry", loading: false });
  });
});
