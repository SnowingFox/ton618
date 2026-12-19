import { describe, expect, test } from "bun:test";
import * as React from "react";
import { renderToStaticMarkup } from "react-dom/server";
import { MemoryRouter } from "react-router-dom";
import {
  CoreProvider,
  queryKeys,
  useCore,
  type CaptainCard,
  type PlatformAdapter,
  type Project,
  type Thread,
} from "@galaxia/core";
import { TooltipProvider } from "@galaxia/ui";
import { SidebarCaptainsSection } from "../captains/captain-sidebar-section";
import { WebNavigationProvider } from "../navigation/web";
import { MainSidebar, SIDEBAR_MY_THREADS_PARAMS } from "./sidebar";

const STUB_PLATFORM: PlatformAdapter = {
  isDesktop: false,
  os: "web",
  apiBaseUrl: "http://127.0.0.1:8618",
  wsBaseUrl: "ws://127.0.0.1:8618",
  openExternal: () => undefined,
};

// The project groups read my threads only (TON-161).
const THREADS_KEY = queryKeys.threads.list(SIDEBAR_MY_THREADS_PARAMS);

// Recent on purpose: groups idle for 48h start collapsed (isSidebarGroupCollapsed), so a fixed
// date would make these tests fail once the calendar moves past it.
const RECENT = new Date(Date.now() - 5 * 60_000).toISOString();

function makeThread(overrides: Partial<Thread> & { id: string; title: string }): Thread {
  return {
    targetId: "local",
    cwd: "/Users/dev/galaxia",
    harness: "claude-code",
    modelKey: "claude-sonnet-5-5",
    routeId: "default",
    effort: "high",
    status: "idle",
    createdAt: RECENT,
    updatedAt: RECENT,
    lastActivityAt: RECENT,
    ...overrides,
  };
}

function makeCaptain(overrides: Partial<CaptainCard> & { id: string; title: string }): CaptainCard {
  return {
    ...makeThread(overrides),
    isCaptain: true,
    crewCount: 3,
    openCrewCount: 1,
    needsYou: false,
    preview: "Put these issues together",
    ...overrides,
  };
}

const PROJECT: Project = {
  id: "proj-ton",
  name: "galaxia",
  targetId: "local",
  cwd: "/Users/dev/galaxia",
  createdAt: "2026-12-01T00:00:00Z",
  updatedAt: "2026-12-01T00:00:00Z",
};

/** Writes cached query data before its siblings render (SSR renders in order). */
function Seed({ entries }: { entries: Array<[readonly unknown[], unknown]> }): null {
  const { queryClient } = useCore();
  for (const [key, data] of entries) queryClient.setQueryData(key, data);
  return null;
}

function render(
  element: React.ReactElement,
  entries: Array<[readonly unknown[], unknown]> = [],
): string {
  return renderToStaticMarkup(
    <MemoryRouter>
      <WebNavigationProvider>
        <CoreProvider platform={STUB_PLATFORM} autoConnectWorkspaceEvents={false}>
          <TooltipProvider>
            <Seed entries={entries} />
            {element}
          </TooltipProvider>
        </CoreProvider>
      </WebNavigationProvider>
    </MemoryRouter>,
  );
}

function count(html: string, needle: string): number {
  return html.split(needle).length - 1;
}

describe("SidebarCaptainsSection loading", () => {
  test("shows captain row skeletons until the first list arrives", () => {
    const html = render(<SidebarCaptainsSection threads={[]} />);
    expect(html).toContain('data-slot="sidebar-captains-loading"');
    expect(count(html, 'data-slot="captain-row-skeleton"')).toBe(2);
    // Same box as CaptainRow: 28px avatar inside py-1.5 pr-2 pl-1.5.
    expect(html).toContain("size-7");
    expect(html).toContain("py-1.5 pr-2 pl-1.5");
    expect(html).not.toContain("New Captain</span>");
  });

  test("renders the real rows, not skeletons, once captains are cached", () => {
    const html = render(<SidebarCaptainsSection threads={[]} />, [
      [queryKeys.captains.all, [makeCaptain({ id: "cap-1", title: "galaxia" })]],
    ]);
    expect(html).not.toContain("captain-row-skeleton");
    expect(html).toContain("galaxia");
    expect(html).toContain("1/3 crew");
  });

  test("an empty cached list shows the New Captain prompt, not skeletons", () => {
    const html = render(<SidebarCaptainsSection threads={[]} />, [[queryKeys.captains.all, []]]);
    expect(html).not.toContain("captain-row-skeleton");
    expect(html).toContain("Coordinates crew, keeps its own notes");
  });
});

describe("MainSidebar thread groups loading", () => {
  test("shows group skeletons (header + thread rows) instead of 'No threads yet'", () => {
    const html = render(<MainSidebar />);
    expect(html).toContain('data-slot="sidebar-groups-loading"');
    expect(count(html, 'data-slot="sidebar-thread-row-skeleton"')).toBe(5);
    expect(html).toContain("flex h-[30px] items-center gap-1 rounded-md pr-1");
    expect(html).not.toContain("No threads yet");
  });

  test("keeps the skeleton while projects are still loading, so threads don't jump groups", () => {
    const html = render(<MainSidebar />, [
      [THREADS_KEY, [makeThread({ id: "t-1", title: "Fix sidebar", projectId: PROJECT.id })]],
    ]);
    expect(html).toContain('data-slot="sidebar-groups-loading"');
    expect(html).not.toContain("Fix sidebar");
  });

  test("renders the real groups once threads and projects are cached", () => {
    const html = render(<MainSidebar />, [
      [THREADS_KEY, [makeThread({ id: "t-1", title: "Fix sidebar", projectId: PROJECT.id })]],
      [queryKeys.projects.all, [PROJECT]],
    ]);
    expect(html).not.toContain("sidebar-groups-loading");
    expect(html).not.toContain("sidebar-thread-row-skeleton");
    expect(html).toContain("Fix sidebar");
  });

  test("a teammate's thread that a realtime patch put in my list stays out", () => {
    const html = render(<MainSidebar />, [
      [
        THREADS_KEY,
        [
          makeThread({ id: "t-1", title: "Fix sidebar", projectId: PROJECT.id, createdByUserId: "u-me" }),
          makeThread({ id: "t-2", title: "Teammate work", projectId: PROJECT.id, createdByUserId: "u-mate" }),
        ],
      ],
      [queryKeys.projects.all, [PROJECT]],
      [queryKeys.auth.whoami(), { kind: "user", workspaceId: "ws", userId: "u-me" }],
    ]);
    expect(html).toContain("Fix sidebar");
    expect(html).not.toContain("Teammate work");
  });

  test("an empty cached thread list still says 'No threads yet'", () => {
    const html = render(<MainSidebar />, [
      [THREADS_KEY, []],
      [queryKeys.projects.all, []],
    ]);
    expect(html).not.toContain("sidebar-groups-loading");
    expect(html).toContain("No threads yet");
  });
});
