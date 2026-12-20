import { describe, expect, test } from "bun:test";
import * as React from "react";
import { renderToStaticMarkup } from "react-dom/server";
import { MemoryRouter } from "react-router-dom";
import { CoreProvider, createDefaultQueryClient, type PlatformAdapter } from "@ton618/core";
import { TooltipProvider } from "@ton618/ui";
import { WebNavigationProvider } from "../navigation/web";
import { WorkspacePanel } from "./workspace-panel";

/*
 * TON-47: in the workspace panel's tab strip the focusable select button carries
 * role="tab"/aria-selected (the wrapper is presentational) and only the selected tab is a Tab
 * stop (arrow keys move between tabs). Server rendering reads the panel store's initial state,
 * so this renders a bot thread: its resident tabs (Overview selected; Flows, Outcomes, Issues
 * and Integrations not) are always there.
 */

const STUB_PLATFORM: PlatformAdapter = {
  isDesktop: false,
  os: "web",
  apiBaseUrl: "http://127.0.0.1:8618",
  wsBaseUrl: "ws://127.0.0.1:8618",
  openExternal: () => undefined,
};

function renderPanel(threadId: string, isBot: boolean): string {
  return renderToStaticMarkup(
    <MemoryRouter>
      <WebNavigationProvider>
        <CoreProvider
          platform={STUB_PLATFORM}
          queryClient={createDefaultQueryClient()}
          autoConnectWorkspaceEvents={false}
        >
          <TooltipProvider>
            <WorkspacePanel threadId={threadId} isBot={isBot} open onClose={() => undefined} />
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

describe("WorkspacePanel tab strip accessibility", () => {
  test("captain strip order: Overview, Flows, Outcomes, Issues, Drive, Memory, Integrations, none closable", () => {
    const strip = tablist(renderPanel("th-order-bot", true));
    const order = [...strip.matchAll(/data-tab="([^"]+)"/g)].map((m) => m[1]);
    expect(order).toEqual(["overview", "flows", "outcomes", "issues", "drive", "memory", "integrations"]);
    expect(strip).not.toContain("Close ");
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
  });
});
