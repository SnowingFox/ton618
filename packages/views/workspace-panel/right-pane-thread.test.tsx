import { afterEach, beforeEach, describe, expect, test } from "bun:test";
import * as React from "react";
import { renderToStaticMarkup } from "react-dom/server";
import { MemoryRouter } from "react-router-dom";
import {
  CoreProvider,
  createDefaultQueryClient,
  queryKeys,
  useShellStore,
  useThreadStreamStore,
  type ExecutionTarget,
  type PlatformAdapter,
  type Thread,
  type ThreadDetail,
} from "@ton618/core";
import {
  SideSheet,
  TooltipProvider,
  computeExpandedSideSheetWidth,
} from "@ton618/ui";
import { WebNavigationProvider } from "../navigation/web";
import {
  OpenFullThreadButton,
  PaneThreadTab,
  resolvePaneTabStatusGlyph,
} from "./pane-thread-tab";
import { PaneThreadView } from "./pane-thread-view";
import { SideThreadView } from "./side-thread-view";
import { WorkspacePanel } from "./workspace-panel";
import { getWorkspacePanelStore } from "./workspace-panel-store";

const STUB_PLATFORM: PlatformAdapter = {
  isDesktop: false,
  os: "web",
  apiBaseUrl: "http://127.0.0.1:8618",
  wsBaseUrl: "ws://127.0.0.1:8618",
  openExternal: () => undefined,
};

function makeThread(overrides: Partial<Thread> = {}): Thread {
  return {
    id: "th-crew-1",
    code: "TH-101",
    title: "Refactor authentication token refresh flow across workers",
    targetId: "t-local",
    cwd: "/repo",
    harness: "claude-code",
    modelKey: "claude-sonnet-4-6",
    routeId: "subscription:claude",
    effort: "high",
    status: "idle",
    runOn: "cloud",
    lastActivityAt: "2026-12-19T10:00:00Z",
    createdAt: "2026-12-19T09:00:00Z",
    updatedAt: "2026-12-19T10:00:00Z",
    ...overrides,
  } as Thread;
}

function makeDetail(thread: Thread, liveActive = false): ThreadDetail {
  return {
    thread,
    turns: [],
    blocks: [],
    liveActive,
    activeTurnId: liveActive ? "turn-live" : undefined,
    latestSeq: 0,
  } as ThreadDetail;
}

function renderWithProviders(
  node: React.ReactNode,
  queryClient = createDefaultQueryClient(),
): string {
  return renderToStaticMarkup(
    <MemoryRouter>
      <WebNavigationProvider>
        <CoreProvider
          platform={STUB_PLATFORM}
          queryClient={queryClient}
          autoConnectWorkspaceEvents={false}
        >
          <TooltipProvider>{node}</TooltipProvider>
        </CoreProvider>
      </WebNavigationProvider>
    </MemoryRouter>,
  );
}

describe("TON-219 right-pane thread tabs", () => {
  beforeEach(() => {
    getWorkspacePanelStore().resetAll();
    useShellStore.getState().reset();
    useThreadStreamStore.getState().reset();
  });

  afterEach(() => {
    getWorkspacePanelStore().resetAll();
    useShellStore.getState().reset();
    useThreadStreamStore.getState().reset();
  });

  test("resolves trailing status glyph priority: working > waiting > archived > failed > none", () => {
    expect(resolvePaneTabStatusGlyph({ working: true, archived: true })).toBe("working");
    expect(resolvePaneTabStatusGlyph({ working: false, waiting: true, archived: true })).toBe("waiting");
    expect(resolvePaneTabStatusGlyph({ working: false, archived: true })).toBe("archived");
    expect(resolvePaneTabStatusGlyph({ working: false, status: "error" })).toBe("failed");
    expect(resolvePaneTabStatusGlyph({ working: false, status: "idle" })).toBe("none");
  });

  test("computeExpandedSideSheetWidth widens cleanly while reserving room for the main thread", () => {
    expect(computeExpandedSideSheetWidth(1200, 400)).toBe(720);
    expect(computeExpandedSideSheetWidth(1440, 400)).toBe(864);
    expect(computeExpandedSideSheetWidth(900, 400)).toBe(480);
    expect(computeExpandedSideSheetWidth(null, 400)).toBe(680);
  });

  test("PaneThreadTab renders Capy-style anatomy: leading icon, faded truncated title, and status-to-close cross-fade slot", () => {
    const qc = createDefaultQueryClient();
    const runningCrew = makeThread({
      id: "crew-run",
      code: "TH-201",
      title: "Implement right-pane interactive thread tabs with live stream",
      status: "running",
      runOn: "cloud",
    });
    const archivedCrew = makeThread({
      id: "crew-arch",
      code: "TH-202",
      title: "Earlier spike",
      status: "idle",
      archived: true,
      runOn: undefined,
      targetId: "t-mac",
    });
    qc.setQueryData(queryKeys.threads.detail(runningCrew.id), makeDetail(runningCrew, true));
    qc.setQueryData(queryKeys.threads.detail(archivedCrew.id), makeDetail(archivedCrew, false));
    qc.setQueryData<ExecutionTarget[]>(queryKeys.targets.all, [
      { id: "t-mac", name: "MacBook Pro", kind: "local", status: "online" } as ExecutionTarget,
    ]);

    const html = renderWithProviders(
      <div role="tablist">
        <PaneThreadTab
          tab="thread:crew-arch"
          targetThreadId={archivedCrew.id}
          selected={false}
          roving={false}
          onSelect={() => undefined}
          onClose={() => undefined}
        />
        <PaneThreadTab
          tab="thread:crew-run"
          targetThreadId={runningCrew.id}
          selected
          roving
          onSelect={() => undefined}
          onClose={() => undefined}
        />
      </div>,
      qc,
    );

    // Tab sizing, 4px radius, 12px medium, accessible role="tab" on select button
    expect(html).toContain('data-tab="thread:crew-arch"');
    expect(html).toContain('data-tab="thread:crew-run"');
    expect(html).toContain("rounded-[4px]");
    expect(html).toContain("text-[12px]");
    expect(html).toContain('aria-selected="true"');
    expect(html).toContain('aria-selected="false"');

    // Leading cloud icon on cloud thread & laptop icon on local thread
    expect(html).toContain("lucide-cloud");
    expect(html).toContain("lucide-laptop");

    // Long title carries the right-edge fade mask; short title does not
    expect(html).toContain('data-truncated="true"');
    expect(html).toContain("mask-image:linear-gradient");

    // Fixed 16px trailing cross-fade slot: status glyph fades out, × fades in on hover/focus
    expect(html).toContain('data-status-glyph="archived"');
    expect(html).toContain('data-status-glyph="working"');
    expect(html).toContain('data-slot="wtab-status-glyph"');
    expect(html).toContain('data-slot="wtab-close"');
    expect(html).toContain("group-hover/wtab:opacity-0");
    expect(html).toContain("group-hover/wtab:opacity-100");
    expect(html).toContain("motion-reduce:transition-none");
  });

  test("OpenFullThreadButton links to /threads/<id> for regular/crew threads and /bots/<id> for captains", () => {
    const qc = createDefaultQueryClient();
    const crew = makeThread({ id: "crew-7", isCaptain: false });
    const captain = makeThread({ id: "cap-2", isCaptain: true, title: "Docs Captain" });
    qc.setQueryData(queryKeys.threads.detail(crew.id), makeDetail(crew));
    qc.setQueryData(queryKeys.threads.detail(captain.id), makeDetail(captain));

    const crewHtml = renderWithProviders(<OpenFullThreadButton targetThreadId={crew.id} />, qc);
    expect(crewHtml).toContain('data-slot="workspace-panel-open-full"');
    expect(crewHtml).toContain('href="/threads/crew-7"');

    const capHtml = renderWithProviders(<OpenFullThreadButton targetThreadId={captain.id} />, qc);
    expect(capHtml).toContain('data-slot="workspace-panel-open-full"');
    expect(capHtml).toContain('href="/bots/cap-2"');
  });

  test("PaneThreadView renders full interactive composer while SideThreadView remains read-only", () => {
    const qc = createDefaultQueryClient();
    const crew = makeThread({
      id: "crew-interactive",
      title: "Fix cloud snapshot retry",
      harness: "codex",
      modelKey: "gpt-6.3-astra",
      runOn: "cloud",
    });
    const side = makeThread({
      id: "side-readonly",
      parentThreadId: "th-main",
      title: "Quick side question",
      harness: "codex",
    });
    qc.setQueryData(queryKeys.threads.detail(crew.id), makeDetail(crew));
    qc.setQueryData(queryKeys.threads.detail(side.id), makeDetail(side));

    // Full thread in right pane: interactive composer (no locked harness / Read-only hint)
    const paneHtml = renderWithProviders(<PaneThreadView paneThreadId={crew.id} />, qc);
    expect(paneHtml).toContain('data-slot="pane-thread-view"');
    expect(paneHtml).toContain('data-pane-thread-id="crew-interactive"');
    expect(paneHtml).toContain('data-slot="composer-attach-button"');
    expect(paneHtml).not.toContain('data-slot="composer-harness-locked"');
    expect(paneHtml).not.toContain("Read-only");

    // Side thread in right pane: remains read-only with locked harness
    const sideHtml = renderWithProviders(
      <SideThreadView sideThreadId={side.id} parent={makeThread({ id: "th-main" })} />,
      qc,
    );
    expect(sideHtml).toContain('data-slot="side-thread-view"');
    expect(sideHtml).toContain('data-slot="composer-harness-locked"');
    expect(sideHtml).toContain("Read-only");
  });

  test("WorkspacePanel header renders sticky 44px hairline bar, scrollable strip, Expand & Close actions, and adapts on mobile", () => {
    const desktopHtml = renderWithProviders(
      <WorkspacePanel
        threadId="cap-1"
        thread={makeThread({ id: "cap-1", isCaptain: true, title: "Captain" })}
        isBot
        open
        presentation="docked"
        onClose={() => undefined}
      />,
    );
    expect(desktopHtml).toContain("sticky top-0");
    expect(desktopHtml).toContain("min-h-11");
    expect(desktopHtml).toContain("border-b-[0.5px]");
    expect(desktopHtml).toContain("scroll-fade-x");
    expect(desktopHtml).toContain('data-slot="workspace-panel-add"');
    expect(desktopHtml).toContain('data-slot="workspace-panel-expand"');
    expect(desktopHtml).toContain('data-slot="workspace-panel-collapse"');
    // Overview is active by default, so Open full ↗ is hidden
    expect(desktopHtml).not.toContain('data-slot="workspace-panel-open-full"');

    // Mobile fullscreen sheet shows Back button and hides desktop Expand button
    const mobileHtml = renderWithProviders(
      <WorkspacePanel
        threadId="cap-1"
        thread={makeThread({ id: "cap-1", isCaptain: true, title: "Captain" })}
        isBot
        open
        presentation="fullscreen"
        onClose={() => undefined}
      />,
    );
    expect(mobileHtml).toContain('aria-label="Back to thread"');
    expect(mobileHtml).not.toContain('data-slot="workspace-panel-expand"');
  });

  test("SideSheet expands smoothly with prefers-reduced-motion support and shell store toggle", () => {
    expect(useShellStore.getState().workspacePanelExpanded).toBe(false);
    useShellStore.getState().toggleWorkspacePanelExpanded();
    expect(useShellStore.getState().workspacePanelExpanded).toBe(true);

    const normalHtml = renderToStaticMarkup(
      <SideSheet onClose={() => undefined} width={400} expanded={false} presentation="docked">
        <div>Body</div>
      </SideSheet>,
    );
    expect(normalHtml).not.toContain('data-expanded="true"');
    expect(normalHtml).toContain("max-w-[45%]");
    expect(normalHtml).toContain("width:400px");
    expect(normalHtml).toContain("motion-reduce:transition-none");

    const expandedHtml = renderToStaticMarkup(
      <SideSheet onClose={() => undefined} width={400} expanded presentation="docked">
        <div>Body</div>
      </SideSheet>,
    );
    expect(expandedHtml).toContain('data-expanded="true"');
    expect(expandedHtml).toContain("max-w-[65%]");
    expect(expandedHtml).toContain("width:680px");
    expect(expandedHtml).toContain("motion-reduce:transition-none");
  });
});
