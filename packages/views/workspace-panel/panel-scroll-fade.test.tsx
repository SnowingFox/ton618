import { describe, expect, test } from "bun:test";
import * as React from "react";
import { renderToStaticMarkup } from "react-dom/server";
import { MemoryRouter } from "react-router-dom";
import { CoreProvider, createDefaultQueryClient, type PlatformAdapter, type Thread } from "@ton618/core";
import { TooltipProvider, applyEdgeFade } from "@ton618/ui";
import { WebNavigationProvider } from "../navigation/web";
import { PANEL_SCROLL_SLOT, PanelScrollArea } from "./panel-scroll-area";
import { WorkspacePanel } from "./workspace-panel";
import { getWorkspacePanelStore, type WorkspacePanelTabId } from "./workspace-panel-store";

/*
 * TON-338: the right workspace panel's scrolling tab bodies fade content under the tab bar and
 * into the bottom edge (the same pixel-ramp fades as the left sidebar), instead of hard-cutting.
 * The fades are panel-coloured overlays, ignore the pointer, and skip the opacity transition
 * under reduced motion.
 */

const STUB_PLATFORM: PlatformAdapter = {
  isDesktop: false,
  os: "web",
  apiBaseUrl: "http://127.0.0.1:8618",
  wsBaseUrl: "ws://127.0.0.1:8618",
  openExternal: () => undefined,
};

function renderPanel(threadId: string, tab: WorkspacePanelTabId): string {
  const thread = { id: threadId, title: "Captain", isCaptain: true } as unknown as Thread;
  getWorkspacePanelStore().openTab(threadId, tab, { isBot: true });
  return renderToStaticMarkup(
    <MemoryRouter>
      <WebNavigationProvider>
        <CoreProvider platform={STUB_PLATFORM} queryClient={createDefaultQueryClient()} autoConnectWorkspaceEvents={false}>
          <TooltipProvider>
            <WorkspacePanel threadId={threadId} thread={thread} isBot open onClose={() => undefined} />
          </TooltipProvider>
        </CoreProvider>
      </WebNavigationProvider>
    </MemoryRouter>,
  );
}

const tagOf = (html: string, slot: string) =>
  html.match(new RegExp(`<div[^>]*data-slot="${slot}"[^>]*>`))?.[0] ?? "";

describe("right panel scroll fades", () => {
  test("the panel scroll area draws a top and a bottom fade over a scrolling viewport", () => {
    const html = renderToStaticMarkup(<PanelScrollArea>Overview</PanelScrollArea>);
    const viewport = tagOf(html, "panel-scroll-viewport");
    expect(viewport).toContain("overflow-y-auto");
    // The panel keeps its thin scrollbar (the sidebar hides its own).
    expect(viewport).not.toContain("no-scrollbar");

    for (const edge of ["top", "bottom"] as const) {
      const fade = tagOf(html, `panel-scroll-fade-${edge}`);
      expect(fade).toContain('aria-hidden="true"');
      expect(fade).toContain("pointer-events-none");
      expect(fade).toContain("from-panel");
      expect(fade).toContain("motion-reduce:transition-none");
      expect(fade).toContain(`var(--panel-scroll-${edge}-opacity, 0)`);
    }
    expect(tagOf(html, "panel-scroll-fade-top")).toContain("bg-gradient-to-b");
    expect(tagOf(html, "panel-scroll-fade-bottom")).toContain("bg-gradient-to-t");
  });

  test("the fade opacity follows the scroll distance from each edge", () => {
    const values = new Map<string, string>();
    const target = { style: { setProperty: (name: string, value: string) => values.set(name, value) } };

    applyEdgeFade({ scrollTop: 0, scrollHeight: 300, clientHeight: 300 }, target, PANEL_SCROLL_SLOT);
    expect(values.get("--panel-scroll-top-opacity")).toBe("0");
    expect(values.get("--panel-scroll-bottom-opacity")).toBe("0");

    applyEdgeFade({ scrollTop: 0, scrollHeight: 1200, clientHeight: 300 }, target, PANEL_SCROLL_SLOT);
    expect(values.get("--panel-scroll-top-opacity")).toBe("0");
    expect(values.get("--panel-scroll-bottom-opacity")).toBe("1");

    applyEdgeFade({ scrollTop: 900, scrollHeight: 1200, clientHeight: 300 }, target, PANEL_SCROLL_SLOT);
    expect(values.get("--panel-scroll-top-opacity")).toBe("1");
    expect(values.get("--panel-scroll-bottom-opacity")).toBe("0");
  });

  test.each(["overview", "issues", "setup", "prs"] as const)("the %s tab scrolls inside the faded area", (tab) => {
    const html = renderPanel(`th-fade-${tab}`, tab);
    expect(html).toContain('data-slot="panel-scroll-area"');
    expect(html).toContain('data-slot="panel-scroll-fade-top"');
    expect(html).toContain('data-slot="panel-scroll-fade-bottom"');
  });
});

describe("Issues tab state per thread (TON-338 L1)", () => {
  test("the Issues subtree is keyed by thread so switching threads never carries a search across", async () => {
    const src = await Bun.file(new URL("./workspace-panel.tsx", import.meta.url)).text();
    expect(src).toContain("<PanelScrollArea key={`issues:${threadId}`}>");
  });
});
