import { describe, expect, test } from "bun:test";
import * as React from "react";
import { renderToStaticMarkup } from "react-dom/server";
import { MemoryRouter } from "react-router-dom";
import { CoreProvider, createDefaultQueryClient, queryKeys, type Issue, type PlatformAdapter } from "@ton618/core";
import { WebNavigationProvider } from "../navigation/web";
import { NeedsYouAskDock, NeedsYouCard } from "./needs-you-ask-dock";
import { needsYouItems } from "./needs-you-ask-model";

const platform: PlatformAdapter = {
  isDesktop: false, os: "web", apiBaseUrl: "http://127.0.0.1:1", wsBaseUrl: "ws://127.0.0.1:1",
  openExternal: () => undefined,
};
const noop = () => undefined;
const createdAt = "2026-12-20T19:35:00Z";
const issue: Issue = {
  id: "i", code: "TON-313", number: 313, title: "Review tests", status: "needs_you",
  priority: "normal", createdAt, updatedAt: createdAt,
  activeAsk: {
    id: "ask", issueId: "i", question: "Merge both?", status: "pending", createdAt, allowOther: true,
    context: "On `main`\n\n- One\n- Two", options: [{ label: "Hold" }, { label: "Merge (Recommended)" }],
  },
};

function render(element: React.ReactNode, issues = [issue]) {
  const queryClient = createDefaultQueryClient();
  queryClient.setQueryData(queryKeys.issues.list({ captainId: "c", status: "needs_you", limit: 250 }), issues);
  return renderToStaticMarkup(
    <MemoryRouter>
      <WebNavigationProvider>
        <CoreProvider platform={platform} queryClient={queryClient} autoConnectWorkspaceEvents={false}>
          {element}
        </CoreProvider>
      </WebNavigationProvider>
    </MemoryRouter>,
  );
}

function dock(captainId?: string, suspended = false) {
  return (
    <NeedsYouAskDock captainId={captainId} suspended={suspended} onOpenIssue={noop} onOpenFlow={noop}>
      <div>Chat draft</div>
    </NeedsYouAskDock>
  );
}

const props = {
  item: needsYouItems({ issues: [issue] })[0]!, index: 0, count: 2, busy: false, loading: false,
  canAnswer: true, custom: true, draft: "", onClose: noop, onDismiss: noop, onSwitch: noop,
  onSubmit: noop, onDraft: noop, onOpenIssue: noop, onOpenFlow: noop,
};

describe("NeedsYouAskDock", () => {
  test("places the pending count and question before the intact composer", () => {
    const html = render(dock("c"));
    expect(html).toContain('data-slot="needs-you-pill"');
    expect(html).toContain("1 pending. Merge both?");
    expect(html.indexOf("Merge both?")).toBeLessThan(html.indexOf("Chat draft"));
    expect(html).not.toContain('data-slot="needs-you-card"');
  });
  test("does not compete with an active tray or unscoped thread", () => {
    for (const html of [render(dock("c", true)), render(dock()), render(dock("c"), [])]) {
      expect(html).toContain("Chat draft");
      expect(html).not.toContain("needs-you-pill");
    }
  });
  test("expanded card renders markdown, issue chip, pager, recommendation and custom editor", () => {
    const html = render(<NeedsYouCard {...props} />);
    for (const fragment of ["<code", "<ul", "issue-entity-chip", "TON-313", "Next request", "1 / 2",
      "Hide for now", "Send answer", "Or type your own answer", 'data-option="1"', "Recommended"]) {
      expect(html).toContain(fragment);
    }
    expect(html).not.toContain("Merge (Recommended)");
    expect(html.match(/aria-pressed="true"/g)).toHaveLength(1);
    expect(render(<NeedsYouCard {...props} draft="Wait until tomorrow" />)).not.toContain('aria-pressed="true"');
  });
  test("unidentified gates can only collapse, never hide another request", () => {
    const item = { kind: "thread", title: "Review", key: "thread:t", threadId: "t" } as const;
    const card = (collapseOnly: boolean) => render(
      <NeedsYouCard {...props} item={{ ...item, collapseOnly }} custom={false} canAnswer={false} />,
    );
    expect(card(true)).toContain(">Collapse<");
    expect(card(true)).not.toContain("Hide for now");
    expect(card(false)).toContain("Hide for now");
  });
  test("review-only access cannot submit, and options-only asks have no custom editor", () => {
    const html = render(<NeedsYouCard {...props} canAnswer={false} custom={false} />);
    expect(html).toContain("Review issue");
    expect(html).not.toContain("Send answer");
    expect(html).not.toContain("<textarea");
    expect(render(<NeedsYouCard {...props} custom={false} />)).not.toContain("<textarea");
  });
});
