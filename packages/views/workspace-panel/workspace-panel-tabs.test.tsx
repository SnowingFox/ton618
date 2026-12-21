import { beforeEach, describe, expect, test } from "bun:test";
import * as React from "react";
import { renderToStaticMarkup } from "react-dom/server";
import { MemoryRouter } from "react-router-dom";
import { CoreProvider, createDefaultQueryClient, type PlatformAdapter, type Thread } from "@ton618/core";
import { TooltipProvider } from "@ton618/ui";
import { WebNavigationProvider } from "../navigation/web";
import { WorkspacePanel } from "./workspace-panel";
import { WorkspacePanelTabBar } from "./workspace-panel-tabbar";
import {
  getThreadWorkspacePanelState,
  getWorkspacePanelStore,
  visiblePanelTabs,
  type WorkspacePanelTabId,
} from "./workspace-panel-store";

/*
 * TON-47 & TON-320: in the workspace panel's tab strip the focusable select button carries
 * role="tab"/aria-selected (the wrapper is presentational) and only the selected tab is a Tab
 * stop (arrow keys move between tabs). Only Overview is pinned/non-closable; every other tab
 * renders a Close button and stays closed once closed until reopened.
 */

const STUB_PLATFORM: PlatformAdapter = {
  isDesktop: false,
  os: "web",
  apiBaseUrl: "http://127.0.0.1:8618",
  wsBaseUrl: "ws://127.0.0.1:8618",
  openExternal: () => undefined,
};

function renderPanel(threadId: string, isBot: boolean, thread?: Thread): string {
  return renderToStaticMarkup(
    <MemoryRouter>
      <WebNavigationProvider>
        <CoreProvider
          platform={STUB_PLATFORM}
          queryClient={createDefaultQueryClient()}
          autoConnectWorkspaceEvents={false}
        >
          <TooltipProvider>
            <WorkspacePanel
              threadId={threadId}
              thread={thread}
              isBot={isBot}
              open
              onClose={() => undefined}
            />
          </TooltipProvider>
        </CoreProvider>
      </WebNavigationProvider>
    </MemoryRouter>,
  );
}

function renderTabBar({
  threadId = "th-bar",
  isBot = true,
  isWorkstream = false,
  visibleTabs,
  activeTab = "overview",
}: {
  threadId?: string;
  isBot?: boolean;
  isWorkstream?: boolean;
  visibleTabs: readonly WorkspacePanelTabId[];
  activeTab?: WorkspacePanelTabId;
}): string {
  return renderToStaticMarkup(
    <MemoryRouter>
      <WebNavigationProvider>
        <CoreProvider
          platform={STUB_PLATFORM}
          queryClient={createDefaultQueryClient()}
          autoConnectWorkspaceEvents={false}
        >
          <TooltipProvider>
            <WorkspacePanelTabBar
              threadId={threadId}
              isBot={isBot}
              isWorkstream={isWorkstream}
              isFullscreen={false}
              presentation="docked"
              visibleTabs={visibleTabs}
              activeTab={activeTab}
              activeDesktopId={null}
              desktopExpanded={false}
              onToggleDesktopExpanded={() => undefined}
              openIssueCount={0}
              integrationAttention={0}
              subagentCount={0}
              openPRCount={0}
              changedCount={0}
              hasCheckout={false}
              browserAvailable={false}
              shellAvailable={false}
              desktopAvailable={false}
              shellTooltips={{}}
              onSelectTab={() => undefined}
              onCloseTab={() => undefined}
              onIssueTabResolved={() => undefined}
              onOpenMenuPage={() => undefined}
              onClose={() => undefined}
            />
          </TooltipProvider>
        </CoreProvider>
      </WebNavigationProvider>
    </MemoryRouter>,
  );
}

/** The workspace panel's tablist markup, up to the `+` menu button. */
function tablist(html: string): string {
  const start = html.indexOf('aria-label="Workspace views"');
  const end = html.indexOf('data-slot="workspace-panel-add"');
  expect(start).toBeGreaterThan(-1);
  expect(end).toBeGreaterThan(start);
  return html.slice(start, end);
}

/** The wrapper's opening tag (`data-tab="<tab>"`) followed by the opening tags inside it. */
function tabTags(strip: string, tab: string): string[] {
  const at = strip.indexOf(`data-tab="${tab}"`);
  expect(at).toBeGreaterThan(-1);
  const wrapperStart = strip.lastIndexOf("<div", at);
  const next = strip.indexOf("data-tab=", at + 1);
  const chunk = strip.slice(wrapperStart, next === -1 ? undefined : strip.lastIndexOf("<div", next));
  return chunk.match(/<[a-z]+\b[^>]*>/g) ?? [];
}

function tabChunk(strip: string, tab: string): string {
  const at = strip.indexOf(`data-tab="${tab}"`);
  expect(at).toBeGreaterThan(-1);
  const wrapperStart = strip.lastIndexOf("<div", at);
  const next = strip.indexOf("data-tab=", at + 1);
  return strip.slice(wrapperStart, next === -1 ? undefined : strip.lastIndexOf("<div", next));
}

describe("WorkspacePanel tab strip accessibility", () => {
  beforeEach(() => {
    getWorkspacePanelStore().resetAll();
  });

  test("captain strip order: Overview pinned, every other tab closable with × (TON-320)", () => {
    const strip = tablist(renderPanel("th-order-bot", true));
    const order = [...strip.matchAll(/data-tab="([^"]+)"/g)].map((m) => m[1]);
    expect(order).toEqual(["overview", "flows", "outcomes", "issues", "drive", "memory", "integrations"]);
    // Only Overview omits the close button; every other tab renders one.
    expect(tabChunk(strip, "overview")).not.toContain("Close ");
    for (const [tab, label] of [
      ["flows", "Flows"],
      ["outcomes", "Outcomes"],
      ["issues", "Issues"],
      ["drive", "Drive"],
      ["memory", "Memory"],
      ["integrations", "Integrations"],
    ] as const) {
      expect(tabChunk(strip, tab)).toContain(`aria-label="Close ${label} tab"`);
    }
    // The strip scrolls sideways with the edge fade on narrow widths, never collapses Integrations
    // to icon-only, and renders consistent icon + truncated title anatomy on every tab.
    expect(strip).toContain("scroll-fade-x");
    expect(strip).toContain("overflow-x-auto");
    expect(strip).toContain("@max-[440px]/wtabs:px-1.5");
    expect(strip).toContain('data-slot="wtab-label"');
    expect(strip).not.toContain('data-compact="true"');
    expect(strip).not.toContain("sr-only");
    const icons = strip.match(/<svg\b/g) ?? [];
    expect(icons.length).toBeGreaterThanOrEqual(6);
  });

  test("workstream strip shows Overview (pinned) + Flows/Issues/Drive/Memory (all closable) and remembers closures", () => {
    const wsThread = {
      id: "ws-1",
      isCaptain: true,
      captainKind: "workstream",
    } as Thread;
    const strip = tablist(renderPanel("ws-1", true, wsThread));
    const order = [...strip.matchAll(/data-tab="([^"]+)"/g)].map((m) => m[1]);
    expect(order).toEqual(["overview", "flows", "issues", "drive", "memory"]);
    expect(tabChunk(strip, "overview")).not.toContain("Close ");
    for (const [tab, label] of [
      ["flows", "Flows"],
      ["issues", "Issues"],
      ["drive", "Drive"],
      ["memory", "Memory"],
    ] as const) {
      expect(tabChunk(strip, tab)).toContain(`aria-label="Close ${label} tab"`);
    }

    // Closing Flows and Memory removes them from the store & rendered strip without re-injection.
    const store = getWorkspacePanelStore();
    const defaults = { isBot: true, isWorkstream: true };
    store.closeTab("ws-1", "flows", defaults);
    store.closeTab("ws-1", "memory", defaults);
    const afterCloseState = getThreadWorkspacePanelState(
      getWorkspacePanelStore().byThread,
      "ws-1",
      defaults,
    );
    const afterClose = tablist(
      renderTabBar({
        threadId: "ws-1",
        isBot: true,
        isWorkstream: true,
        visibleTabs: visiblePanelTabs(afterCloseState.openTabs, true, true),
        activeTab: afterCloseState.activeTab,
      }),
    );
    expect([...afterClose.matchAll(/data-tab="([^"]+)"/g)].map((m) => m[1])).toEqual([
      "overview",
      "issues",
      "drive",
    ]);

    // Reopening from the `+` menu puts Flows back in the strip and selects it.
    store.openTab("ws-1", "flows", defaults);
    const afterReopenState = getThreadWorkspacePanelState(
      getWorkspacePanelStore().byThread,
      "ws-1",
      defaults,
    );
    const afterReopen = tablist(
      renderTabBar({
        threadId: "ws-1",
        isBot: true,
        isWorkstream: true,
        visibleTabs: visiblePanelTabs(afterReopenState.openTabs, true, true),
        activeTab: afterReopenState.activeTab,
      }),
    );
    expect([...afterReopen.matchAll(/data-tab="([^"]+)"/g)].map((m) => m[1])).toEqual([
      "overview",
      "issues",
      "drive",
      "flows",
    ]);
    expect(tabChunk(afterReopen, "flows")).toContain('aria-selected="true"');
    expect(tabChunk(afterReopen, "flows")).toContain('aria-label="Close Flows tab"');
  });

  test("tabbar renders × close button on every static and dynamic tab except Overview", () => {
    const allTabs: WorkspacePanelTabId[] = [
      "overview",
      "flows",
      "outcomes",
      "issues",
      "drive",
      "memory",
      "integrations",
      "automations",
      "files",
      "setup",
      "changes",
      "prs",
      "subagent",
      "issue:TON-1",
      "flow:FL-1",
      "side:side-1",
      "shell:sbx_1",
      "desktop:sbx_1",
      "preview:prev-1",
    ];
    const strip = tablist(
      renderTabBar({
        visibleTabs: allTabs,
        activeTab: "flows",
      }),
    );
    expect(tabChunk(strip, "overview")).not.toContain("Close ");
    for (const tab of allTabs.slice(1)) {
      expect(tabChunk(strip, tab)).toContain("Close ");
    }
  });

  test("role=tab and aria-selected sit on the focusable select button, not the wrapper", () => {
    const strip = tablist(renderPanel("th-a11y-bot", true));

    const [overviewWrapper, overviewSelect] = tabTags(strip, "overview");
    expect(overviewWrapper).toContain('role="presentation"');
    expect(overviewWrapper).not.toContain('role="tab"');
    expect(overviewWrapper).not.toContain("aria-selected");
    expect(overviewSelect).toStartWith("<button");
    expect(overviewSelect).toContain('role="tab"');
    expect(overviewSelect).toContain('aria-selected="true"');
    expect(overviewSelect).toContain('tabindex="0"');

    for (const tab of ["flows", "outcomes", "issues", "drive", "memory", "integrations"]) {
      const [wrapper, select] = tabTags(strip, tab);
      expect(wrapper).toContain('role="presentation"');
      expect(select).toStartWith("<button");
      expect(select).toContain('role="tab"');
      expect(select).toContain('aria-selected="false"');
      // Roving tabindex: unselected tabs are reached with the arrow keys, not Tab.
      expect(select).toContain('tabindex="-1"');
    }

    // Every role="tab" in the strip is a button, and exactly one is a Tab stop.
    const tabRoles = strip.match(/<[a-z]+\b[^>]*role="tab"[^>]*>/g) ?? [];
    expect(tabRoles).toHaveLength(7);
    for (const tag of tabRoles) expect(tag).toStartWith("<button");
    expect(tabRoles.filter((tag) => tag.includes('tabindex="0"'))).toHaveLength(1);
  });

  test("a non-bot thread's selected tab is its single Tab stop", () => {
    const strip = tablist(renderPanel("th-a11y", false));
    const tabRoles = strip.match(/<[a-z]+\b[^>]*role="tab"[^>]*>/g) ?? [];
    expect(tabRoles).toHaveLength(1);
    expect(tabRoles[0]).toStartWith("<button");
    expect(tabRoles[0]).toContain('aria-selected="true"');
    expect(tabRoles[0]).toContain('tabindex="0"');
    expect(tabChunk(strip, "overview")).not.toContain("Close ");
  });

  test("a project-bound non-bot thread renders Issues as closable and stays closed once closed", () => {
    const projectThread = {
      id: "th-proj",
      projectId: "proj-1",
    } as Thread;
    const strip = tablist(renderPanel("th-proj", false, projectThread));
    expect([...strip.matchAll(/data-tab="([^"]+)"/g)].map((m) => m[1])).toEqual([
      "overview",
      "issues",
    ]);
    expect(tabChunk(strip, "overview")).not.toContain("Close ");
    expect(tabChunk(strip, "issues")).toContain('aria-label="Close Issues tab"');

    const defaults = { isBot: false, hasProject: true };
    getWorkspacePanelStore().closeTab("th-proj", "issues", defaults);
    const closedState = getThreadWorkspacePanelState(
      getWorkspacePanelStore().byThread,
      "th-proj",
      defaults,
    );
    const afterClose = tablist(
      renderTabBar({
        threadId: "th-proj",
        isBot: false,
        visibleTabs: visiblePanelTabs(closedState.openTabs, false),
        activeTab: closedState.activeTab,
      }),
    );
    expect([...afterClose.matchAll(/data-tab="([^"]+)"/g)].map((m) => m[1])).toEqual(["overview"]);
  });
});
