import { describe, expect, test } from "bun:test";
import * as React from "react";
import { renderToStaticMarkup } from "react-dom/server";
import { MemoryRouter } from "react-router-dom";
import {
  CoreProvider,
  createDefaultQueryClient,
  queryKeys,
  type CaptainCard,
  type FleetSummary,
  type PlatformAdapter,
  type ThreadStatus,
  type WorkstreamCard,
} from "@ton618/core";
import { TooltipProvider } from "@ton618/ui";
import { WebNavigationProvider } from "../navigation/web";
import { MainSidebar } from "../shell/sidebar";
import { SidebarWorkstreamsSection } from "../workstreams/workstream-sidebar-section";
import { SidebarCaptainsSection } from "./captain-sidebar-section";
import { FleetPage } from "./fleet-page";
import { needsAttention } from "./fleet-shared";

const PLATFORM: PlatformAdapter = {
  isDesktop: false,
  os: "web",
  apiBaseUrl: "http://127.0.0.1:1",
  wsBaseUrl: "ws://127.0.0.1:1",
  openExternal: () => undefined,
};

function renderWithState(
  pathname: string,
  element: React.ReactElement,
  entries: Array<[readonly unknown[], unknown]>,
): string {
  const qc = createDefaultQueryClient();
  for (const [key, data] of entries) qc.setQueryData(key, data);
  return renderToStaticMarkup(
    <MemoryRouter initialEntries={[pathname]}>
      <WebNavigationProvider>
        <CoreProvider platform={PLATFORM} queryClient={qc} autoConnectWorkspaceEvents={false}>
          <TooltipProvider>{element}</TooltipProvider>
        </CoreProvider>
      </WebNavigationProvider>
    </MemoryRouter>,
  );
}

const makeCaptain = (id: string, title: string, extra: Partial<CaptainCard> = {}): CaptainCard => ({
  id,
  workspaceId: "ws-1",
  targetId: "tgt-1",
  cwd: "/repo",
  title,
  harness: "claude-code",
  modelKey: "claude-opus-5-6",
  routeId: "default",
  effort: "high",
  status: "idle",
  isCaptain: true,
  crewCount: 0,
  openCrewCount: 0,
  needsYou: false,
  preview: "All quiet",
  lastActivityAt: "2026-12-28T10:00:00Z",
  createdAt: "2026-12-28T09:00:00Z",
  updatedAt: "2026-12-28T09:00:00Z",
  ...extra,
});

describe("TON-591: Fleet removes Needs you and error status does not count as Needs you", () => {
  test("needsAttention excludes error and includes only awaiting_* statuses", () => {
    const cases: Array<[ThreadStatus, boolean]> = [
      ["awaiting_approval", true],
      ["awaiting_plan", true],
      ["awaiting_question", true],
      ["error", false],
      ["running", false],
      ["idle", false],
      ["archived", false],
    ];
    for (const [status, want] of cases) {
      expect(needsAttention(status)).toBe(want);
    }
  });

  test("FleetPage omits Needs you stat card, section, filter tab, and captain tag; sorts Working -> Waiting -> Idle", () => {
    const cap = makeCaptain("cap-1", "ton618", {
      crewCount: 4,
      openCrewCount: 2,
      needsYou: true,
    });
    const summary: FleetSummary = {
      totalThreads: 4,
      workingCount: 1,
      waitingCount: 1,
      needsAttentionCount: 1,
      idleCount: 1,
      activeTasks: [],
      captains: [cap],
      threads: [
        {
          threadId: "th-idle",
          title: "Idle Thread",
          status: "idle",
          harness: "claude-code",
          activeTasksCount: 0,
          needsAttention: false,
          lastActivityAt: "2026-12-28T12:00:00Z",
          totalCostUsd: 0,
        },
        {
          threadId: "th-error",
          title: "Old Failed Thread",
          status: "error",
          harness: "codex",
          activeTasksCount: 0,
          needsAttention: false,
          lastPreview: "API timeout",
          lastActivityAt: "2026-12-28T11:30:00Z",
          totalCostUsd: 0,
        },
        {
          threadId: "th-waiting",
          title: "Waiting Thread",
          status: "awaiting_question",
          harness: "claude-code",
          activeTasksCount: 0,
          needsAttention: true,
          lastPreview: "Which branch?",
          lastActivityAt: "2026-12-28T11:00:00Z",
          totalCostUsd: 0,
        },
        {
          threadId: "th-working",
          title: "Working Thread",
          status: "running",
          harness: "claude-code",
          activeTasksCount: 0,
          needsAttention: false,
          lastActivityAt: "2026-12-28T10:00:00Z",
          totalCostUsd: 0,
        },
      ],
    };

    const html = renderWithState("/fleet", <FleetPage />, [
      [queryKeys.fleet.summary(), summary],
    ]);

    expect(html).not.toContain("Needs you");
    expect(html).toContain("Working");
    expect(html).toContain("Waiting");
    expect(html).toContain("Idle");
    expect(html).toContain("Old Failed Thread");
    expect(html).toContain("Error");

    // Sort order: Working -> Waiting -> Idle/Error (by lastActivityAt desc within rank 2).
    const posWorking = html.indexOf("Working Thread");
    const posWaiting = html.indexOf("Waiting Thread");
    const posIdle = html.indexOf("Idle Thread");
    const posError = html.indexOf("Old Failed Thread");
    expect(posWorking).toBeGreaterThan(-1);
    expect(posWorking).toBeLessThan(posWaiting);
    expect(posWaiting).toBeLessThan(posIdle);
    expect(posIdle).toBeLessThan(posError);
  });

  test("Sidebar Fleet nav shows only muted workingCount badge and never needsAttentionCount", () => {
    const baseEntries = (workingCount: number, needsAttentionCount: number): Array<[readonly unknown[], unknown]> => [
      [queryKeys.fleet.summary(), {
        totalThreads: 2,
        workingCount,
        waitingCount: needsAttentionCount,
        needsAttentionCount,
        idleCount: 0,
        activeTasks: [],
        threads: [],
        captains: [],
      } satisfies FleetSummary],
      [queryKeys.captains.all, []],
      [queryKeys.threads.all, []],
      [queryKeys.projects.all, []],
      [queryKeys.targets.all, []],
      [queryKeys.auth.whoami(), { userId: "u-1", name: "Lee", kind: "user", role: "owner", activeWorkspaceId: "ws-1" }],
      [queryKeys.bootstrap(), { workspace: { id: "ws-1", name: "Acme" }, projects: [] }],
    ];

    const noWorkingHtml = renderWithState("/fleet", <MainSidebar />, baseEntries(0, 4));
    expect(noWorkingHtml).not.toContain('title="Need you"');
    expect(noWorkingHtml).not.toContain('title="Working"');

    const workingHtml = renderWithState("/fleet", <MainSidebar />, baseEntries(3, 5));
    expect(workingHtml).not.toContain('title="Need you"');
    expect(workingHtml).toContain('title="Working"');
    expect(workingHtml).toContain(">3<");
    expect(workingHtml).not.toContain(">5<");
  });

  test("Captains and Workstreams sidebar rows do not show Crew needs you for error status", () => {
    const erroredCap = makeCaptain("cap-err", "arch", {
      status: "error",
      needsYou: false,
      preview: "Last turn failed",
    });
    const waitingCap = makeCaptain("cap-wait", "ton618", {
      status: "idle",
      needsYou: true,
      crewCount: 2,
      openCrewCount: 1,
    });
    const capsHtml = renderWithState("/captains/cap-err", <SidebarCaptainsSection threads={[]} />, [
      [queryKeys.captains.all, [erroredCap, waitingCap]],
    ]);
    // Only waitingCap counts in header badge (1), and erroredCap shows its preview instead of Crew needs you.
    expect(capsHtml).toContain("Last turn failed");
    expect(capsHtml).toContain("Crew needs you");
    expect(capsHtml).toContain(">1<");

    const onlyErroredCapsHtml = renderWithState("/captains/cap-err", <SidebarCaptainsSection threads={[]} />, [
      [queryKeys.captains.all, [erroredCap]],
    ]);
    expect(onlyErroredCapsHtml).not.toContain("Crew needs you");
    expect(onlyErroredCapsHtml).not.toContain('title="Needs you"');

    const erroredWS: WorkstreamCard = {
      ...makeCaptain("ws-err", "Release Room", {
        captainKind: "workstream",
        status: "error",
        needsYou: false,
        preview: "Deploy check failed",
      }),
      members: [],
    };
    const wsHtml = renderWithState("/workstreams/ws-err", <SidebarWorkstreamsSection threads={[]} />, [
      [queryKeys.workstreams.all, [erroredWS]],
    ]);
    expect(wsHtml).toContain("Deploy check failed");
    expect(wsHtml).not.toContain("Crew needs you");
    expect(wsHtml).not.toContain('title="Needs you"');
  });
});
