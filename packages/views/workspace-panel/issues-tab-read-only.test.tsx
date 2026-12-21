import { describe, expect, test } from "bun:test";
import * as React from "react";
import { renderToStaticMarkup } from "react-dom/server";
import { MemoryRouter } from "react-router-dom";
import {
  CoreProvider,
  createDefaultQueryClient,
  queryKeys,
  type Issue,
  type PlatformAdapter,
  type Thread,
} from "@ton618/core";
import { TooltipProvider } from "@ton618/ui";
import { WebNavigationProvider } from "../navigation/web";
import { nextShowMoreLimit, showMoreWindow } from "../common/show-more-paging";
import { ISSUES_TAB_PAGE_SIZE, IssuesTab, issueListParamsFor } from "./issues-tab";
import { clearIssuesTabViews, writeIssuesTabView } from "./issues-tab-view-cache";

/*
 * TON-338: the Issues tab in a thread's right panel is read-only (search, filter and display stay;
 * no "New issue" and no GitHub import), and long lists render a first page per status group with
 * a quiet "Show N more" row while the group header keeps counting every issue.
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

function renderTab(issues: Issue[], thread: Thread = captain, isBot = true, truncated = false): string {
  const queryClient = createDefaultQueryClient();
  queryClient.setQueryData(queryKeys.issues.allPages(issueListParamsFor(CAPTAIN, thread, isBot)), {
    issues,
    truncated,
  });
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

describe("Issues tab toolbar is read-only", () => {
  test("search, filter and display stay; New issue and GitHub import are gone", () => {
    const html = renderTab([makeIssue(1, "todo")]);
    expect(html).toContain('aria-label="Search issues"');
    expect(html).toContain('aria-label="Filter"');
    expect(html).toContain('aria-label="Display options"');
    expect(html).not.toContain('aria-label="New issue"');
    expect(html).not.toContain("Import GitHub issues");
  });

  test("a project thread (not a captain) is read-only too", () => {
    const thread = { id: CAPTAIN, title: "Crew", projectId: "proj-1" } as unknown as Thread;
    const html = renderTab([makeIssue(1, "todo")], thread, false);
    expect(html).not.toContain('aria-label="New issue"');
    expect(html).not.toContain("Import GitHub issues");
  });

  test("the empty state does not ask the reader to create an issue", () => {
    const html = renderTab([]);
    expect(html).toContain("No issues here yet");
    expect(html).not.toContain("Create an issue");
  });
});

describe("Issues tab paging", () => {
  test("a group at the page size renders every row and no Show more", () => {
    const html = renderTab(Array.from({ length: ISSUES_TAB_PAGE_SIZE }, (_, i) => makeIssue(i + 1, "todo")));
    expect(rowCount(html, "todo")).toBe(ISSUES_TAB_PAGE_SIZE);
    expect(html).not.toContain('data-slot="issues-show-more"');
  });

  test("one row past the page size shows the first page and Show 1 more; the header counts all", () => {
    const total = ISSUES_TAB_PAGE_SIZE + 1;
    const html = renderTab(Array.from({ length: total }, (_, i) => makeIssue(i + 1, "todo")));
    expect(rowCount(html, "todo")).toBe(ISSUES_TAB_PAGE_SIZE);
    expect(html).toContain('data-slot="issues-show-more"');
    expect(html).toContain('data-page="todo"');
    expect(html).toContain("Show 1 more");
    const header = html.split('data-section="todo"')[1]?.split("</button>")[0] ?? "";
    expect(header).toContain(`tabular-nums">${total}</span>`);
  });

  test("each status group pages on its own", () => {
    const issues = [
      ...Array.from({ length: 75 }, (_, i) => makeIssue(i + 1, "todo")),
      ...Array.from({ length: 4 }, (_, i) => makeIssue(100 + i, "in_progress")),
    ];
    const html = renderTab(issues);
    expect(rowCount(html, "in_progress")).toBe(4);
    expect(rowCount(html, "todo")).toBe(ISSUES_TAB_PAGE_SIZE);
    // The next page reveals at most one page, not everything that is left.
    expect(html).toContain(`Show ${ISSUES_TAB_PAGE_SIZE} more`);
    expect(html.split('data-slot="issues-show-more"').length - 1).toBe(1);
  });
});

describe("show-more paging window", () => {
  const items = Array.from({ length: 65 }, (_, i) => i);

  test("starts at one page and reveals one page per click until the end", () => {
    const first = showMoreWindow(items, undefined, 30);
    expect(first.visible).toHaveLength(30);
    expect(first.hiddenCount).toBe(35);
    expect(first.nextCount).toBe(30);

    const secondLimit = nextShowMoreLimit(undefined, items.length, 30);
    expect(secondLimit).toBe(60);
    const second = showMoreWindow(items, secondLimit, 30);
    expect(second.visible).toHaveLength(60);
    expect(second.nextCount).toBe(5);

    const thirdLimit = nextShowMoreLimit(secondLimit, items.length, 30);
    expect(thirdLimit).toBe(65);
    const third = showMoreWindow(items, thirdLimit, 30);
    expect(third.visible).toHaveLength(65);
    expect(third.hiddenCount).toBe(0);
    expect(third.nextCount).toBe(0);
  });

  test("short lists, empty lists and odd page sizes stay safe", () => {
    expect(showMoreWindow([1, 2], undefined, 30)).toEqual({ visible: [1, 2], hiddenCount: 0, nextCount: 0 });
    expect(showMoreWindow([], undefined, 30).visible).toHaveLength(0);
    // A limit below one page never hides the first page; a zero page size still shows a row.
    expect(showMoreWindow(items, 3, 30).visible).toHaveLength(30);
    expect(showMoreWindow(items, undefined, 0).visible).toHaveLength(1);
    expect(nextShowMoreLimit(1000, items.length, 30)).toBe(65);
  });
});

describe("Issues tab reads every issue (L2)", () => {
  test("a captain with more than 250 issues counts, pages and lists past the old ceiling", () => {
    const total = 251;
    const html = renderTab(Array.from({ length: total }, (_, i) => makeIssue(i + 1, "todo")));
    const header = html.split('data-section="todo"')[1]?.split("</button>")[0] ?? "";
    expect(header).toContain(`tabular-nums">${total}</span>`);
    expect(rowCount(html, "todo")).toBe(ISSUES_TAB_PAGE_SIZE);
    expect(html).toContain('data-slot="issues-show-more"');
  });

  test("issue list params ask for every page, not a 250-row slice", () => {
    expect(issueListParamsFor(CAPTAIN, captain, true)).toEqual({ captainId: CAPTAIN });
    const thread = { id: "t", projectId: "proj-1" } as unknown as Thread;
    expect(issueListParamsFor("t", thread, false)).toEqual({ projectId: "proj-1" });
    expect(issueListParamsFor("t", undefined, false)).toEqual({ threadId: "t" });
  });

  test("past the client cap the tab says the list stops and points to the Issues page", () => {
    const html = renderTab([makeIssue(1, "todo")], captain, true, true);
    expect(html).toContain('data-slot="issues-truncated"');
    expect(html).toContain('href="/issues"');
  });
});

describe("Issues tab keeps its place across an issue round trip (L1)", () => {
  test("revealed pages and the view come back from the per-thread cache", () => {
    clearIssuesTabViews();
    const issues = Array.from({ length: 75 }, (_, i) => makeIssue(i + 1, "todo"));
    const pagingKey = JSON.stringify([CAPTAIN, "all", "", [], [], [], false, true]);
    writeIssuesTabView(CAPTAIN, {
      pagingKey,
      limits: { todo: ISSUES_TAB_PAGE_SIZE * 2 },
      scrollTop: 2433,
      anchorCode: "TON-48",
      anchorOffset: 4,
      scope: "all",
      search: "",
      searchOpen: false,
      statuses: [],
      priorities: [],
      labels: [],
      groupByStatus: true,
      showSubIssues: false,
      collapsed: ["cancelled"],
    });
    const html = renderTab(issues);
    expect(rowCount(html, "todo")).toBe(ISSUES_TAB_PAGE_SIZE * 2);
    expect(html).toContain("Show 15 more");
    clearIssuesTabViews();
  });

  test("a cached search and filter come back with their own paging", () => {
    clearIssuesTabViews();
    const issues = Array.from({ length: 40 }, (_, i) => makeIssue(i + 1, i % 2 ? "todo" : "in_progress"));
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
    const html = renderTab(issues);
    expect(html).toContain('value="Issue"');
    expect(rowCount(html, "in_progress")).toBe(0);
    // Limits saved under another paging key do not leak into this view.
    expect(rowCount(html, "todo")).toBe(20);
    clearIssuesTabViews();
  });
});
