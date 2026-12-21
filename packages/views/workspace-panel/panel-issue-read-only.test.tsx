import { describe, expect, test } from "bun:test";
import * as React from "react";
import { renderToStaticMarkup } from "react-dom/server";
import { MemoryRouter } from "react-router-dom";
import {
  CoreProvider,
  createDefaultQueryClient,
  queryKeys,
  type Issue,
  type IssueDetail,
  type PlatformAdapter,
} from "@ton618/core";
import { TooltipProvider } from "@ton618/ui";
import { WebNavigationProvider } from "../navigation/web";
import { IssueDetailTab } from "./issue-detail/issue-detail-tab";
import { IssueListRow, type IssueRowContext } from "./issue-row";

/*
 * TON-338 M1 (captain decision): nothing in the thread right panel creates issues, and the panel's
 * Issues list is read-only. The panel's issue detail hides "Add sub-issue" (header +, the
 * property-bar menu item and the empty-state link), so the sub-issue composer can't open; list rows
 * show a plain status glyph instead of a status picker. Detail stays editable otherwise (status
 * picker, Needs-you answers, comments), and the full /issues page keeps every create entry point.
 */

const STUB_PLATFORM: PlatformAdapter = {
  isDesktop: false,
  os: "web",
  apiBaseUrl: "http://127.0.0.1:8618",
  wsBaseUrl: "ws://127.0.0.1:8618",
  openExternal: () => undefined,
};

const issue: Issue = {
  id: "iss-1",
  code: "TON-1",
  number: 1,
  title: "Parent issue",
  status: "todo",
  priority: "normal",
  captainId: "cap-1",
  projectId: "proj-1",
  createdAt: "2026-12-10T10:00:00Z",
  updatedAt: "2026-12-10T10:00:00Z",
};

function wrap(node: React.ReactNode, seed?: (qc: ReturnType<typeof createDefaultQueryClient>) => void) {
  const qc = createDefaultQueryClient();
  seed?.(qc);
  return renderToStaticMarkup(
    <MemoryRouter>
      <WebNavigationProvider>
        <CoreProvider platform={STUB_PLATFORM} queryClient={qc} autoConnectWorkspaceEvents={false}>
          <TooltipProvider>{node}</TooltipProvider>
        </CoreProvider>
      </WebNavigationProvider>
    </MemoryRouter>,
  );
}

function renderDetail(readOnlyCreation: boolean): string {
  const detail: IssueDetail = { issue, links: [], comments: [], subIssues: [], events: [] };
  return wrap(
    <IssueDetailTab
      issueIdOrCode="TON-1"
      bot={null}
      onOpenIssue={() => undefined}
      onClose={() => undefined}
      onSpawnCrew={() => undefined}
      spawningIssueId={null}
      allowCreate={!readOnlyCreation}
    />,
    (qc) => qc.setQueryData(queryKeys.issues.detail("TON-1"), detail),
  );
}

const ctx: IssueRowContext = { bot: null, crew: new Map(), onOpenIssue: () => undefined };

describe("thread panel creates no issues (M1)", () => {
  test("panel issue detail has no Add sub-issue entry point", () => {
    const html = renderDetail(true);
    expect(html).toContain('data-slot="issue-sub-issues"');
    expect(html).not.toContain('aria-label="Add sub-issue"');
    expect(html).not.toContain("Add a sub-issue");
    // The property bar's + menu keeps linking PRs and threads but not creating sub-issues.
    expect(html).not.toContain('title="Add sub-issue, PR or thread"');
    // Editing the issue itself stays: the status picker and the comment composer.
    expect(html).toContain('aria-label="Status: Todo"');
  });

  test("the /issues page detail keeps every Add sub-issue entry point", () => {
    const html = renderDetail(false);
    expect(html).toContain('aria-label="Add sub-issue"');
    expect(html).toContain("Add a sub-issue");
    expect(html).toContain('title="Add sub-issue, PR or thread"');
  });

  test("panel list rows show a status glyph, not a status picker", () => {
    const readOnly = wrap(<IssueListRow issue={issue} ctx={{ ...ctx, readOnly: true }} />);
    expect(readOnly).toContain('data-slot="issue-row"');
    expect(readOnly).not.toContain('aria-label="Status: Todo"');
    expect(readOnly).toContain('data-slot="issue-row-status"');

    const editable = wrap(<IssueListRow issue={issue} ctx={ctx} />);
    expect(editable).toContain('aria-label="Status: Todo"');
  });
});
