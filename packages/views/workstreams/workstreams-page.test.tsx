import { describe, expect, test } from "bun:test";
import * as React from "react";
import { renderToStaticMarkup } from "react-dom/server";
import { MemoryRouter } from "react-router-dom";
import { CoreProvider, createDefaultQueryClient, queryKeys, type Issue, type WorkstreamCard } from "@ton618/core";
import { TooltipProvider } from "@ton618/ui";
import { IssuesPage } from "../issues/issues-page";
import { WebNavigationProvider } from "../navigation/web";
import { IssueListRow } from "../workspace-panel/issue-row";
import { WorkstreamsPage } from "./workstreams-page";

const createdAt = "2026-12-01T00:00:00Z";
const issue: Issue = {
  id: "tracker", title: "Release", workstreamId: "release", code: "APP-14", number: 14,
  status: "in_progress", priority: "normal", updatedAt: createdAt, createdAt,
};
const row: WorkstreamCard = {
  isCaptain: true, captainKind: "workstream", crewCount: 0, openCrewCount: 0, needsYou: false,
  targetId: "target", cwd: "", harness: "codex", modelKey: "", routeId: "", effort: "high",
  lastActivityAt: createdAt, updatedAt: createdAt,
  id: "release", title: "Release", status: "idle", createdByUserId: "viewer", createdAt,
  issue: { ...issue, subIssueCounts: { done: 3, total: 7 } }, members: [{ userId: "viewer", name: "Ari" }],
  chat: { available: true, externalChatId: "group", name: "Release team" },
};

function render(rows: WorkstreamCard[], content = <WorkstreamsPage />) {
  const client = createDefaultQueryClient();
  client.setQueryData(queryKeys.auth.me(), { kind: "user", userId: "viewer", signedIn: true });
  client.setQueryData(queryKeys.workstreams.all, rows);
  client.setQueryData(queryKeys.issues.list({ limit: 300 }), [issue]);
  client.setQueryData(queryKeys.connectors.all, []);
  return renderToStaticMarkup(
    <MemoryRouter><WebNavigationProvider>
      <CoreProvider queryClient={client} autoConnectWorkspaceEvents={false} platform={{
        isDesktop: false, os: "web", apiBaseUrl: "http://127.0.0.1:1", wsBaseUrl: "ws://127.0.0.1:1", openExternal: () => undefined,
      }}>
        <TooltipProvider>{content}</TooltipProvider>
      </CoreProvider>
    </WebNavigationProvider></MemoryRouter>,
  );
}

describe("WorkstreamsPage", () => {
  test("both pages keep icon actions in the header and filters beside the tabs", () => {
    for (const [entity, content] of [["workstream", <WorkstreamsPage />], ["issue", <IssuesPage />]] as const) {
      const html = render([row], content);
      const header = html.match(/<header\b.*?<\/header>/s)?.[0] ?? "";
      expect(header).toContain('border-b-[0.5px]');
      expect(header).toContain(`aria-label="Search ${entity}s"`);
      expect(header).toContain(`aria-label="New ${entity}"`);
      expect(header).not.toContain(`>New ${entity}<`);
      expect(header).not.toContain("Display options");
      expect(header).not.toContain("Filter");
      expect(header).not.toContain("Lark for Workstreams");
      if (entity === "issue") expect(header).toContain('aria-keyshortcuts="c"');
      const toolbar = html.split('data-slot="issue-list-toolbar"')[1]?.split("<section")[0] ?? "";
      expect(toolbar.split(">")[0]).not.toContain("border-b");
      expect(toolbar).toContain('role="tablist"');
      expect(toolbar).toContain('aria-label="Filter');
      expect(toolbar).toContain('aria-label="Display options"');
      if (entity === "workstream") expect(toolbar).toContain('aria-label="Lark for Workstreams"');
    }
  });

  test("extra collaborators are counted separately from the stacked avatars", () => {
    const members = ["Ari", "Mira", "Sam", "River"].map((name) => ({ userId: name, name }));
    const html = render([{ ...row, members }]);
    expect(html).toContain('aria-label="4 members"');
    expect(html).toContain(">+1</span>");
    expect(render([{ ...row, members: members.slice(0, 3) }])).not.toContain(">+0</span>");
  });

  test("renders grouped rows with separate Issue, chat and status controls and a closed Lark popover", () => {
    const html = render([row, { ...row, id: "old", title: "Legacy room", issue: undefined }]);
    for (const text of [
      'data-section="in_progress"', 'data-section="todo"', 'href="/workstreams/release"', 'href="/issues?pane=issue:APP-14"',
      "Change status of APP-14", "Legacy room", "3 of 7 sub-issues done", "Assigned to me", "Created by me", "Outcomes",
      'aria-label="Lark for Workstreams"', 'data-slot="workstream-row-lark-mark"', "New workstream",
    ]) expect(html).toContain(text);
    expect(html).not.toContain('data-slot="workstreams-lark-block"');
  });

  test("keeps the empty creation action separate from an empty personal scope", () => {
    expect(render([])).toContain("Create a workstream");
    expect(render([{ ...row, issue: { ...row.issue!, status: "done" } }])).toContain("Show all workstreams");
  });

  test("the native issue row links straight back to its team chat", () => {
    const html = render([], <IssueListRow issue={issue} showCode ctx={{
      bot: null, crew: new Map(), onOpenIssue: () => undefined,
    }} />);
    expect(html).toContain('href="/workstreams/release"');
    expect(html).toContain("Open Workstream for APP-14");
  });
});
