import { describe, expect, test } from "bun:test";
import * as React from "react";
import { renderToStaticMarkup } from "react-dom/server";
import { MemoryRouter } from "react-router-dom";
import {
  CoreProvider,
  queryKeys,
  useCore,
  type CaptainCard,
  type FleetSummary,
  type PlatformAdapter,
  type Thread,
  type ThreadDetail,
  type WorkstreamCard,
} from "@ton618/core";
import { TooltipProvider } from "@ton618/ui";
import { SidebarCaptainsSection } from "./captains/captain-sidebar-section";
import { FleetPage } from "./captains/fleet-page";
import { ThreadEntityChip } from "./entities";
import {
  botIdFromPathname,
  captainRoutePath,
  isPathnameForThread,
  resolveThreadRouteRedirect,
  threadRoutePath,
  workstreamRoutePath,
} from "./navigation";
import { WebNavigationProvider } from "./navigation/web";
import { CaptainsScopedList } from "./outcomes/captains-scoped-list";
import { Ton618Routes } from "./routes";
import { botIdFromPathname as shellBotIdFromPathname } from "./shell/app-shell";
import { SIDEBAR_PRIMARY_NAV } from "./shell/sidebar-primary-nav";
import { threadLink } from "./thread/thread-row-context-menu";
import { ThreadsListPage } from "./threads/threads-page";
import { threadsQueryParams } from "./threads/threads-page-model";
import { ThreadContextSection } from "./workspace-panel/thread-context-section";
import { SidebarWorkstreamsSection } from "./workstreams/workstream-sidebar-section";
import { WorkstreamsPage } from "./workstreams/workstreams-page";

const STUB_PLATFORM: PlatformAdapter = {
  isDesktop: false,
  os: "web",
  apiBaseUrl: "http://127.0.0.1:1",
  wsBaseUrl: "ws://127.0.0.1:1",
  openExternal: () => undefined,
};

function makeThread(
  overrides: Partial<Thread> & { id: string; title: string },
): Thread {
  return {
    targetId: "local",
    cwd: "/repo",
    harness: "claude-code",
    modelKey: "claude-sonnet-5-5",
    routeId: "default",
    effort: "high",
    status: "idle",
    createdAt: "2026-12-20T08:00:00Z",
    updatedAt: "2026-12-20T08:00:00Z",
    lastActivityAt: "2026-12-20T08:00:00Z",
    ...overrides,
  };
}

function makeCaptain(
  overrides: Partial<CaptainCard> & { id: string; title: string },
): CaptainCard {
  return {
    ...makeThread({ isCaptain: true, ...overrides }),
    isCaptain: true,
    crewCount: 0,
    openCrewCount: 0,
    needsYou: false,
    ...overrides,
  };
}

function makeWorkstream(
  overrides: Partial<WorkstreamCard> & { id: string; title: string },
): WorkstreamCard {
  return {
    ...makeCaptain({ captainKind: "workstream", ...overrides }),
    captainKind: "workstream",
    members: [],
    ...overrides,
  };
}

function Seed({ entries }: { entries: Array<[readonly unknown[], unknown]> }): null {
  const { queryClient } = useCore();
  for (const [key, data] of entries) queryClient.setQueryData(key, data);
  return null;
}

function renderAt(
  url: string,
  element: React.ReactElement,
  entries: Array<[readonly unknown[], unknown]> = [],
): string {
  return renderToStaticMarkup(
    <MemoryRouter initialEntries={[url]}>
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

describe("Canonical thread/captain/workstream route helpers (TON-319)", () => {
  test("threadRoutePath separates workstreams, personal captains, and regular threads", () => {
    expect(
      threadRoutePath({ id: "ws-1", isCaptain: true, captainKind: "workstream" }),
    ).toBe("/workstreams/ws-1");
    expect(threadRoutePath({ id: "cap-1", isCaptain: true })).toBe("/captains/cap-1");
    expect(
      threadRoutePath({ id: "cap-2", isCaptain: true, captainKind: "" }),
    ).toBe("/captains/cap-2");
    expect(threadRoutePath({ id: "th-1", isCaptain: false })).toBe("/threads/th-1");
    expect(threadRoutePath({ id: "th-2" })).toBe("/threads/th-2");
    // Non-captain with stray captainKind still routes as a regular thread (mirrors isWorkstream).
    expect(
      threadRoutePath({ id: "th-3", isCaptain: false, captainKind: "workstream" }),
    ).toBe("/threads/th-3");
  });

  test("captainRoutePath and workstreamRoutePath generate canonical URLs", () => {
    expect(captainRoutePath("cap-1")).toBe("/captains/cap-1");
    expect(captainRoutePath({ id: "cap-1", captainKind: "" })).toBe("/captains/cap-1");
    expect(captainRoutePath({ id: "ws-1", captainKind: "workstream" })).toBe(
      "/workstreams/ws-1",
    );
    expect(workstreamRoutePath("ws-1")).toBe("/workstreams/ws-1");
  });

  test("threadLink builds canonical copy-link paths for workstreams, captains, and threads", () => {
    expect(
      threadLink({ id: "ws-9", isCaptain: true, captainKind: "workstream" }),
    ).toBe("/workstreams/ws-9");
    expect(threadLink({ id: "cap-9", isCaptain: true })).toBe("/captains/cap-9");
    expect(threadLink({ id: "th-9", isCaptain: false })).toBe("/threads/th-9");
  });

  test("botIdFromPathname recognizes /captains/:id, /workstreams/:id, and legacy /bots/:id while ignoring static sub-routes", () => {
    expect(shellBotIdFromPathname).toBe(botIdFromPathname);
    expect(botIdFromPathname("/captains/cap-1")).toBe("cap-1");
    expect(botIdFromPathname("/captains/cap-1?issue=TON-3#turn-1")).toBe("cap-1");
    expect(botIdFromPathname("/workstreams/ws-1")).toBe("ws-1");
    expect(botIdFromPathname("/workstreams/ws-1?draft=hi#top")).toBe("ws-1");
    expect(botIdFromPathname("/bots/legacy-1")).toBe("legacy-1");
    expect(botIdFromPathname("/captains/cap%201")).toBe("cap 1");

    // Static sub-routes and list pages are NOT bot chat IDs
    expect(botIdFromPathname("/captains")).toBeNull();
    expect(botIdFromPathname("/captains/outcomes")).toBeNull();
    expect(botIdFromPathname("/captains/outcomes/OUT-1")).toBeNull();
    expect(botIdFromPathname("/captains/automations")).toBeNull();
    expect(botIdFromPathname("/workstreams")).toBeNull();
    expect(botIdFromPathname("/bots")).toBeNull();
    expect(botIdFromPathname("/threads/th-1")).toBeNull();
    expect(botIdFromPathname("/fleet")).toBeNull();
  });

  test("isPathnameForThread matches all canonical and legacy thread/bot routes", () => {
    expect(isPathnameForThread("/threads/id-1", "id-1")).toBe(true);
    expect(isPathnameForThread("/captains/id-1", "id-1")).toBe(true);
    expect(isPathnameForThread("/workstreams/id-1", "id-1")).toBe(true);
    expect(isPathnameForThread("/bots/id-1", "id-1")).toBe(true);
    expect(isPathnameForThread("/workstreams/id-1?issue=TON-3#h", "id-1")).toBe(true);
    expect(isPathnameForThread("/captains/other", "id-1")).toBe(false);
    expect(isPathnameForThread("/captains/outcomes", "outcomes")).toBe(false);
    expect(isPathnameForThread("/captains/automations", "automations")).toBe(false);
  });

  test("SIDEBAR_PRIMARY_NAV highlights Captains only on index/tabs and keeps Workstreams active for workstream chats", () => {
    const captainsNav = SIDEBAR_PRIMARY_NAV.find((i) => i.to === "/captains")!;
    const workstreamsNav = SIDEBAR_PRIMARY_NAV.find((i) => i.to === "/workstreams")!;

    expect(captainsNav.match("/captains")).toBe(true);
    expect(captainsNav.match("/captains/outcomes")).toBe(true);
    expect(captainsNav.match("/captains/outcomes/OUT-1")).toBe(true);
    expect(captainsNav.match("/captains/automations")).toBe(true);
    expect(captainsNav.match("/captains/connectors")).toBe(true);
    expect(captainsNav.match("/captains/cap-1")).toBe(false);

    expect(workstreamsNav.match("/workstreams")).toBe(true);
    expect(workstreamsNav.match("/workstreams/ws-1")).toBe(true);
    expect(workstreamsNav.match("/workstreams-other")).toBe(false);
  });
});

describe("Canonical redirect resolution (TON-319)", () => {
  const captain = { id: "cap-1", isCaptain: true, captainKind: "" };
  const workstream = { id: "ws-1", isCaptain: true, captainKind: "workstream" };
  const regular = { id: "th-1", isCaptain: false };

  test("legacy /bots/:id redirects to /workstreams/:id, /captains/:id, or /threads/:id preserving query and hash", () => {
    expect(
      resolveThreadRouteRedirect({
        routeKind: "legacy-bot",
        threadId: "ws-1",
        thread: workstream,
        search: "?issue=TON-3",
        hash: "#turn-1",
      }),
    ).toBe("/workstreams/ws-1?issue=TON-3#turn-1");

    expect(
      resolveThreadRouteRedirect({
        routeKind: "legacy-bot",
        threadId: "cap-1",
        thread: captain,
        search: "?draft=hello",
        hash: "#top",
      }),
    ).toBe("/captains/cap-1?draft=hello#top");

    expect(
      resolveThreadRouteRedirect({
        routeKind: "legacy-bot",
        threadId: "th-1",
        thread: regular,
        search: "?a=1",
      }),
    ).toBe("/threads/th-1?a=1");

    // Waits while thread metadata is pending
    expect(
      resolveThreadRouteRedirect({
        routeKind: "legacy-bot",
        threadId: "ws-1",
        search: "?issue=TON-3",
      }),
    ).toBeNull();

    // On error, falls back to /captains/:id preserving query and hash
    expect(
      resolveThreadRouteRedirect({
        routeKind: "legacy-bot",
        threadId: "missing-1",
        isError: true,
        search: "?issue=TON-3",
        hash: "#err",
      }),
    ).toBe("/captains/missing-1?issue=TON-3#err");
  });

  test("canonicalizes mismatched /captains/:wsId <-> /workstreams/:capId and non-captains preserving query and hash", () => {
    expect(
      resolveThreadRouteRedirect({
        routeKind: "captain",
        threadId: "ws-1",
        thread: workstream,
        search: "?issue=TON-3",
        hash: "#h",
      }),
    ).toBe("/workstreams/ws-1?issue=TON-3#h");

    expect(
      resolveThreadRouteRedirect({
        routeKind: "workstream",
        threadId: "cap-1",
        thread: captain,
        search: "?draft=hi",
        hash: "#h",
      }),
    ).toBe("/captains/cap-1?draft=hi#h");

    expect(
      resolveThreadRouteRedirect({
        routeKind: "captain",
        threadId: "th-1",
        thread: regular,
        search: "?k=v",
      }),
    ).toBe("/threads/th-1?k=v");

    expect(
      resolveThreadRouteRedirect({
        routeKind: "workstream",
        threadId: "th-1",
        thread: regular,
        hash: "#turn-2",
      }),
    ).toBe("/threads/th-1#turn-2");

    // Matching routes do NOT redirect
    expect(
      resolveThreadRouteRedirect({
        routeKind: "captain",
        threadId: "cap-1",
        thread: captain,
      }),
    ).toBeNull();
    expect(
      resolveThreadRouteRedirect({
        routeKind: "workstream",
        threadId: "ws-1",
        thread: workstream,
      }),
    ).toBeNull();
  });

  test("an address that is not the thread's id goes to the id, whatever the route (TON-360)", () => {
    for (const [routeKind, thread, to] of [
      ["thread", regular, "/threads/th-1"],
      ["captain", captain, "/captains/cap-1"],
      ["workstream", workstream, "/workstreams/ws-1"],
    ] as const) {
      expect(resolveThreadRouteRedirect({ routeKind, threadId: "TH-12", thread, search: "?a=1", hash: "#end" })).toBe(`${to}?a=1#end`);
      expect(resolveThreadRouteRedirect({ routeKind, threadId: thread.id, thread })).toBeNull();
    }
  });

  test("/threads/:id redirects captains and workstreams to their canonical URLs preserving query and hash", () => {
    expect(
      resolveThreadRouteRedirect({
        routeKind: "thread",
        threadId: "ws-1",
        thread: workstream,
        search: "?issue=TON-9",
        hash: "#end",
      }),
    ).toBe("/workstreams/ws-1?issue=TON-9#end");

    expect(
      resolveThreadRouteRedirect({
        routeKind: "thread",
        threadId: "cap-1",
        thread: captain,
        search: "?draft=hi",
      }),
    ).toBe("/captains/cap-1?draft=hi");

    expect(
      resolveThreadRouteRedirect({
        routeKind: "thread",
        threadId: "th-1",
        thread: regular,
      }),
    ).toBeNull();
  });
});

describe("Rendered links & Ton618Routes (TON-319)", () => {
  const cap = makeCaptain({ id: "cap-1", title: "Release Captain" });
  const ws = makeWorkstream({ id: "ws-1", title: "Frontend Team", createdByUserId: "u-me" });
  const plain = makeThread({ id: "th-1", title: "Fix CSS", createdByUserId: "u-me" });

  test("SidebarCaptainsSection and SidebarWorkstreamsSection link to /captains/:id and /workstreams/:id with active states", () => {
    const capHtml = renderAt(
      "/captains/cap-1",
      <SidebarCaptainsSection threads={[]} />,
      [[queryKeys.captains.all, [cap, ws]]],
    );
    expect(capHtml).toContain('href="/captains/cap-1"');
    expect(capHtml).toContain("bg-row-active");
    expect(capHtml).not.toContain("/bots/");

    const wsHtml = renderAt(
      "/workstreams/ws-1",
      <SidebarWorkstreamsSection threads={[]} />,
      [[queryKeys.workstreams.all, [ws]]],
    );
    expect(wsHtml).toContain('href="/workstreams/ws-1"');
    expect(wsHtml).toContain("bg-row-active");
    expect(wsHtml).not.toContain("/bots/");
  });

  test("WorkstreamsPage, FleetPage, CaptainsScopedList, and ThreadsListPage emit zero /bots/ links", () => {
    const wsPageHtml = renderAt("/workstreams", <WorkstreamsPage />, [
      [queryKeys.auth.me(), { kind: "user", workspaceId: "w", userId: "u-me", signedIn: true }],
      [queryKeys.workstreams.all, [ws]],
      [queryKeys.connectors.all, []],
    ]);
    expect(wsPageHtml).toContain('href="/workstreams/ws-1"');
    expect(wsPageHtml).not.toContain("/bots/");

    const summary: FleetSummary = {
      totalThreads: 3,
      workingCount: 0,
      waitingCount: 0,
      needsAttentionCount: 0,
      idleCount: 3,
      activeTasks: [],
      captains: [cap, ws],
      threads: [
        {
          threadId: cap.id,
          title: cap.title,
          status: "idle",
          harness: "claude-code",
          activeTasksCount: 0,
          needsAttention: false,
          lastActivityAt: cap.lastActivityAt,
          totalCostUsd: 0,
        },
        {
          threadId: ws.id,
          title: ws.title,
          status: "idle",
          harness: "claude-code",
          activeTasksCount: 0,
          needsAttention: false,
          lastActivityAt: ws.lastActivityAt,
          totalCostUsd: 0,
        },
        {
          threadId: plain.id,
          title: plain.title,
          status: "idle",
          harness: "claude-code",
          activeTasksCount: 0,
          needsAttention: false,
          lastActivityAt: plain.lastActivityAt,
          totalCostUsd: 0,
        },
      ],
    };

    const fleetHtml = renderAt("/fleet", <FleetPage />, [
      [queryKeys.fleet.summary(), summary],
    ]);
    expect(fleetHtml).toContain('href="/captains/cap-1"');
    expect(fleetHtml).toContain('href="/workstreams/ws-1"');
    expect(fleetHtml).toContain('href="/threads/th-1"');
    expect(fleetHtml).not.toContain("/bots/");
    // Header create action is an icon-only + with an accessible name (AGENTS.md), no "+ New Captain" text.
    const fleetHeader = fleetHtml.slice(0, fleetHtml.indexOf("</header>"));
    expect(fleetHeader).toContain('aria-label="New Captain"');
    expect(fleetHeader).not.toMatch(/>\s*New Captain\s*</);

    const scopedHtml = renderAt("/captains", <CaptainsScopedList />, [
      [queryKeys.captains.all, [cap, ws]],
      [queryKeys.fleet.summary(), summary],
    ]);
    expect(scopedHtml).toContain(cap.title);
    expect(scopedHtml).not.toContain(ws.title);
    expect(scopedHtml).not.toContain("/bots/");

    const threadsHtml = renderAt("/threads?view=all", <ThreadsListPage />, [
      [queryKeys.auth.me(), { kind: "user", workspaceId: "w", userId: "u-me", signedIn: true }],
      [queryKeys.threads.list(threadsQueryParams("all", {})), [cap, ws, plain]],
    ]);
    expect(threadsHtml).toContain('href="/captains/cap-1"');
    expect(threadsHtml).toContain('href="/workstreams/ws-1"');
    expect(threadsHtml).toContain('href="/threads/th-1"');
    expect(threadsHtml).not.toContain("/bots/");
  });

  test("ThreadEntityChip and ThreadContextSection distinguish /workstreams/:id, /captains/:id, and /threads/:id", () => {
    const wsChip = renderAt("/", <ThreadEntityChip thread={ws} />);
    const capChip = renderAt("/", <ThreadEntityChip thread={cap} />);
    const thChip = renderAt("/", <ThreadEntityChip thread={plain} />);

    expect(wsChip).toContain('href="/workstreams/ws-1"');
    expect(capChip).toContain('href="/captains/cap-1"');
    expect(thChip).toContain('href="/threads/th-1"');

    const crewOfWs = makeThread({
      id: "crew-ws",
      title: "Crew of WS",
      captainId: ws.id,
      crewOfCaptain: true,
    });
    const crewOfCap = makeThread({
      id: "crew-cap",
      title: "Crew of Cap",
      captainId: cap.id,
      crewOfCaptain: true,
    });

    const ctxWsHtml = renderAt(
      "/threads/crew-ws",
      <ThreadContextSection threadId={crewOfWs.id} thread={crewOfWs} issues={[]} issuesLoading={false} />,
      [[queryKeys.captains.all, [cap, ws]]],
    );
    expect(ctxWsHtml).toContain('href="/workstreams/ws-1"');
    expect(ctxWsHtml).not.toContain("/bots/");

    const ctxCapHtml = renderAt(
      "/threads/crew-cap",
      <ThreadContextSection threadId={crewOfCap.id} thread={crewOfCap} issues={[]} issuesLoading={false} />,
      [[queryKeys.captains.all, [cap, ws]]],
    );
    expect(ctxCapHtml).toContain('href="/captains/cap-1"');
    expect(ctxCapHtml).not.toContain("/bots/");
  });

  test("Ton618Routes keeps static /captains/outcomes and /captains/automations above /captains/:threadId", () => {
    const outcomesHtml = renderAt("/captains/outcomes", <Ton618Routes />, [
      [queryKeys.fleet.summary(), { totalThreads: 0, workingCount: 0, waitingCount: 0, needsAttentionCount: 0, idleCount: 0, activeTasks: [], threads: [], captains: [] }],
      [queryKeys.outcomes.list({ status: "open" }), []],
    ]);
    expect(outcomesHtml).not.toContain('data-slot="thread-page"');

    const automationsHtml = renderAt("/captains/automations", <Ton618Routes />);
    expect(automationsHtml).not.toContain('data-slot="thread-page"');
  });

  test("a thread's short code waits for the id: no chat, no field to type in (TON-360)", () => {
    for (const [path, skeleton] of [
      ["/threads/TH-12", "turn-skeleton"],
      ["/captains/th-12", "chat-turn-skeleton"],
      ["/workstreams/Th-12", "chat-turn-skeleton"],
      ["/bots/TH-12?draft=hello", "chat-turn-skeleton"],
    ] as const) {
      const html = renderAt(path, <Ton618Routes />);
      expect(html).toContain('data-slot="thread-code-page"');
      expect(html).toContain(`data-slot="${skeleton}"`);
      expect(html).not.toContain('data-slot="thread-page"');
      expect(html).not.toContain("<textarea");
    }
    expect(renderAt("/threads/th-abc", <Ton618Routes />)).toContain('data-slot="thread-page"');
  });

  test("Ton618Routes activates bot mode immediately while loading on both /captains/:id and /workstreams/:id (zero layout shift)", () => {
    // Loading state (no thread detail cached yet): both routes render ThreadPage in bot mode
    // (no header usage skeleton; captain footer strip rendered right away).
    const capLoading = renderAt("/captains/cap-loading", <Ton618Routes />);
    expect(capLoading).toContain('data-slot="thread-page"');
    expect(capLoading).toContain('data-slot="composer-footer-strip"');
    expect(capLoading).not.toContain('data-slot="thread-usage-trigger"');

    const wsLoading = renderAt("/workstreams/ws-loading", <Ton618Routes />);
    expect(wsLoading).toContain('data-slot="thread-page"');
    expect(wsLoading).toContain('data-slot="composer-footer-strip"');
    expect(wsLoading).not.toContain('data-slot="thread-usage-trigger"');

    // Legacy /bots/:id while loading shows skeleton instead of prematurely running ThreadPage effects
    const legacyLoading = renderAt("/bots/legacy-loading?draft=hello", <Ton618Routes />);
    expect(legacyLoading).toContain('data-slot="legacy-bot-redirect"');
    expect(legacyLoading).not.toContain('data-slot="thread-page"');

    // Cached thread detail for /captains/:id and /workstreams/:id renders normally with no redirect
    const capDetail: ThreadDetail = { thread: cap, turns: [], blocks: [], latestSeq: 0 };
    const wsDetail: ThreadDetail = { thread: ws, turns: [], blocks: [], latestSeq: 0 };

    expect(
      renderAt("/captains/cap-1", <Ton618Routes />, [[queryKeys.threads.detail("cap-1"), capDetail]]),
    ).toContain('data-slot="thread-page"');
    expect(
      renderAt("/workstreams/ws-1", <Ton618Routes />, [[queryKeys.threads.detail("ws-1"), wsDetail]]),
    ).toContain('data-slot="thread-page"');
  });
});
