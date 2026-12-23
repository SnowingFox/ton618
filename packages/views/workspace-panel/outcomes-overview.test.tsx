import { describe, expect, test } from "bun:test";
import * as React from "react";
import { renderToStaticMarkup } from "react-dom/server";
import { MemoryRouter } from "react-router-dom";
import {
  CoreProvider,
  createDefaultQueryClient,
  queryKeys,
  type FleetSummary,
  type Outcome,
  type PlatformAdapter,
} from "@ton618/core";
import { TooltipProvider } from "@ton618/ui";
import { WebNavigationProvider } from "../navigation/web";
import { CaptainsCanvas } from "../outcomes/captains-page";
import { OutcomeCommandStatus } from "../thread/outcome-command";
import { OutcomesSummaryRow, OutcomesTab, outcomeDecisions, useOutcomeDecisions } from "./outcomes-tab";

const PLATFORM: PlatformAdapter = {
  isDesktop: false,
  os: "web",
  apiBaseUrl: "http://127.0.0.1:1",
  wsBaseUrl: "ws://127.0.0.1:1",
  openExternal: () => undefined,
};

const AT = "2026-12-21T10:00:00Z";

function makeOutcome(over: Partial<Outcome>): Outcome {
  return {
    id: over.id ?? over.code ?? "oc-1",
    code: "OC-1",
    captainId: "cap-1",
    title: "Keep required CI under 5 minutes",
    metric: "PR required-CI p90",
    unit: "min",
    direction: "lower",
    kind: "one_time",
    baseline: 7.9,
    target: 5,
    current: 6.4,
    weekChange: -1.5,
    progress: 0.52,
    status: "running",
    budget: {
      oneTimeUsd: 40,
      totalUsd: 40,
      spentUsd: 12,
      leftUsd: 28,
      approved: true,
    },
    tasks: [],
    readings: [],
    links: [],
    createdAt: AT,
    updatedAt: AT,
    canManage: true,
    ...over,
  };
}

function renderWithOutcomes(outcomes: Outcome[], node: React.ReactElement): string {
  const client = createDefaultQueryClient();
  const active = outcomes.filter((o) => o.status !== "completed" && o.status !== "stopped" && o.status !== "dismissed");
  const closed = outcomes.filter((o) => o.status === "completed" || o.status === "stopped");
  client.setQueryData(queryKeys.outcomes.list({ captainId: "cap-1", status: "active" }), active);
  client.setQueryData(queryKeys.outcomes.list({ captainId: "cap-1", status: "closed" }), closed);
  client.setQueryData(queryKeys.outcomes.list({ status: "open" }), active.filter((o) => o.status !== "proposed"));
  return renderToStaticMarkup(
    <MemoryRouter>
      <CoreProvider platform={PLATFORM} queryClient={client} autoConnectWorkspaceEvents={false}>
        <WebNavigationProvider>
          <TooltipProvider>{node}</TooltipProvider>
        </WebNavigationProvider>
      </CoreProvider>
    </MemoryRouter>,
  );
}

describe("Overview OutcomesSummaryRow with multiple open outcomes (TON-336)", () => {
  test("keeps the empty Outcomes header enabled without a disclosure or closed rows", () => {
    const html = renderWithOutcomes(
      [makeOutcome({ id: "oc-1", code: "OC-1", status: "completed" })],
      <OutcomesSummaryRow captainId="cap-1" onOpen={() => undefined} />,
    );
    expect(html).toContain(">Outcomes<");
    expect(html).toContain(">0<");
    expect(html).not.toContain("aria-expanded");
    expect(html).not.toContain('disabled="');
    expect(html).not.toContain("data-outcome=");
  });

  test("renders the title, measurement and status without a budget section", () => {
    const html = renderWithOutcomes(
      [makeOutcome({ id: "oc-1", code: "OC-1", metric: "PR required-CI p90" })],
      <OutcomesSummaryRow captainId="cap-1" onOpen={() => undefined} />,
    );
    expect(html).toContain('data-slot="outcomes-overview"');
    expect(html).toContain(">Outcomes<");
    expect(html).toContain('data-outcome="OC-1"');
    expect(html).toContain("Keep required CI under 5 minutes");
    expect(html).toContain("6.4 of 5 min");
    expect(html).not.toContain("$12.00 of $40");
    expect(html).not.toContain("Limits");
    expect(html).not.toContain("outcome-trend");
  });

  test("renders Outcomes count and every open outcome row while excluding closed and proposed outcomes", () => {
    const oc1 = makeOutcome({
      id: "oc-1",
      code: "OC-1",
      metric: "PR required-CI p90",
      current: 6.4,
      target: 5,
      unit: "min",
      status: "running",
      updatedAt: "2026-12-21T10:00:00Z",
    });
    const oc2 = makeOutcome({
      id: "oc-2",
      code: "OC-2",
      metric: "Open in_review issues",
      current: 19,
      target: 5,
      unit: "issues",
      status: "paused_budget",
      budget: {
        oneTimeUsd: 15,
        totalUsd: 15,
        spentUsd: 16,
        leftUsd: 0,
        approved: true,
        pendingRequest: { id: "req-b2", oneTimeUsd: 20, requestedAt: AT },
      },
      tasks: [
        { key: "t1", title: "Triage", status: "done" },
        { key: "t2", title: "Review", status: "in_progress" },
      ],
      updatedAt: "2026-12-21T11:00:00Z",
    });
    const oc3Proposed = makeOutcome({
      id: "oc-3",
      code: "OC-3",
      metric: "Proposed only",
      status: "proposed",
    });
    const oc4Closed = makeOutcome({
      id: "oc-4",
      code: "OC-4",
      metric: "Completed goal",
      status: "completed",
    });

    const html = renderWithOutcomes(
      [oc1, oc2, oc3Proposed, oc4Closed],
      <OutcomesSummaryRow captainId="cap-1" onOpen={() => undefined} />,
    );
    expect(html).toContain(">Outcomes<");
    expect(html).toContain(">2<");
    expect(html).toContain('data-outcome="OC-1"');
    expect(html).toContain('data-outcome="OC-2"');
    expect(html).toContain("6.4 of 5 min");
    expect(html).toContain("19 of 5 issues");
    expect(html).not.toContain("budget-spent");
    expect(html).toContain("1/2 plan");
    expect(html).toContain("Paused · budget");
    expect(html).not.toContain('data-outcome="OC-3"');
    expect(html).not.toContain('data-outcome="OC-4"');
  });
});

describe("OutcomesTab with multiple open outcomes (TON-336)", () => {
  test("renders cards for every open outcome and keeps Track a goal visible", () => {
    const oc1 = makeOutcome({ id: "oc-1", code: "OC-1", metric: "PR required-CI p90" });
    const oc2 = makeOutcome({ id: "oc-2", code: "OC-2", metric: "Open in_review issues", unit: "issues", current: 12, target: 3 });
    const html = renderWithOutcomes(
      [oc1, oc2],
      <OutcomesTab captainId="cap-1" focus={null} onFocus={() => undefined} />,
    );
    expect(html).toContain("PR required-CI p90");
    expect(html).toContain("Open in_review issues");
    expect(html).toContain('data-slot="outcomes-track-goal"');
    expect(html).toContain("Track a goal");
  });
});

describe("Needs you with multiple outcomes having pending decisions (TON-336)", () => {
  test("outcomeDecisions surfaces every pending decision across multiple outcomes", () => {
    const oc1 = makeOutcome({
      id: "oc-1",
      code: "OC-1",
      title: "CI speed",
      metric: "PR required-CI p90",
      status: "paused_budget",
      budget: {
        oneTimeUsd: 20,
        totalUsd: 20,
        spentUsd: 22,
        leftUsd: 0,
        approved: true,
        pendingRequest: { id: "req-paused", oneTimeUsd: 20, requestedAt: AT, threadId: "cap-1", turnId: "turn-1" },
      },
    });
    const oc2 = makeOutcome({
      id: "oc-2",
      code: "OC-2",
      title: "Clear review queue",
      metric: "in_review issues",
      status: "proposed",
      budget: { oneTimeUsd: 0, totalUsd: 0, spentUsd: 0, leftUsd: 0, approved: false },
      pendingApproval: {
        id: "req-approve-2",
        tiers: [{ oneTimeUsd: 15, label: "Full", suggested: true }],
        requestedAt: AT,
        threadId: "cap-1",
        turnId: "turn-2",
      },
    });
    const oc3 = makeOutcome({
      id: "oc-3",
      code: "OC-3",
      title: "Drop flaky tests",
      metric: "Flaky tests",
      status: "met_monitoring",
      pendingCompletion: { summary: "Down to 0 flakes", at: AT },
    });

    const decisions = outcomeDecisions([oc1, oc2, oc3]);
    expect(decisions.map((d) => `${d.code}:${d.kind}`)).toEqual([
      "OC-1:paused",
      "OC-2:approve",
      "OC-3:complete",
    ]);
    expect(decisions[0]?.card).toEqual({ threadId: "cap-1", turnId: "turn-1" });
    expect(decisions[1]?.card).toEqual({ threadId: "cap-1", turnId: "turn-2" });

    expect(new Set(decisions.map((d) => d.key)).size).toBe(3);
    expect(decisions.map((d) => d.title)).toEqual([
      "PR required-CI p90: paused, budget used up",
      "Approve goal: Clear review queue",
      "Flaky tests: ready to complete",
    ]);
  });
});

function DecisionsProbe({ captainId }: { captainId: string }): React.JSX.Element {
  const decisions = useOutcomeDecisions(captainId);
  return <div data-slot="decisions-probe">{decisions.map((d) => `${d.code}:${d.kind}`).join(",")}</div>;
}

describe("L1: panel and Needs you fetch active outcomes separately from closed history", () => {
  test("Overview, OutcomesTab and useOutcomeDecisions read status=active even when status=all is crowded with 100 completed rows", () => {
    const client = createDefaultQueryClient();
    const completed100 = Array.from({ length: 100 }, (_, i) =>
      makeOutcome({ id: `done-${i}`, code: `OC-${100 + i}`, metric: `Done ${i}`, status: "completed" }),
    );
    const activeOpen = [
      makeOutcome({
        id: "oc-paused",
        code: "OC-1",
        metric: "Paused metric",
        status: "paused_budget",
        budget: {
          oneTimeUsd: 20,
          totalUsd: 20,
          spentUsd: 22,
          leftUsd: 0,
          approved: true,
          pendingRequest: { id: "req-1", oneTimeUsd: 20, requestedAt: AT },
        },
      }),
      makeOutcome({ id: "oc-run", code: "OC-2", metric: "Running metric", status: "running" }),
    ];
    // Simulate status=all filled with 100 completed outcomes, while status=active holds the 2 active outcomes.
    client.setQueryData(queryKeys.outcomes.list({ captainId: "cap-1", status: "all" }), completed100);
    client.setQueryData(queryKeys.outcomes.list({ captainId: "cap-1", status: "active" }), activeOpen);
    client.setQueryData(queryKeys.outcomes.list({ captainId: "cap-1", status: "closed" }), completed100);

    const wrap = (node: React.ReactElement) =>
      renderToStaticMarkup(
        <MemoryRouter>
          <CoreProvider platform={PLATFORM} queryClient={client} autoConnectWorkspaceEvents={false}>
            <WebNavigationProvider>
              <TooltipProvider>{node}</TooltipProvider>
            </WebNavigationProvider>
          </CoreProvider>
        </MemoryRouter>,
      );

    const overviewHtml = wrap(<OutcomesSummaryRow captainId="cap-1" onOpen={() => undefined} />);
    expect(overviewHtml).toContain('data-outcome="OC-1"');
    expect(overviewHtml).toContain('data-outcome="OC-2"');
    expect(overviewHtml).toContain("Paused · budget");

    const tabHtml = wrap(<OutcomesTab captainId="cap-1" focus={null} onFocus={() => undefined} />);
    expect(tabHtml).toContain("Paused metric");
    expect(tabHtml).toContain("Running metric");
    expect(tabHtml).toContain("Earlier");

    const decisionsHtml = wrap(<DecisionsProbe captainId="cap-1" />);
    expect(decisionsHtml).toContain("OC-1:paused");
  });

  test("OutcomeCommandStatus finds linked running goal at row 101 via active list and retains link when closed via kickoff lookup", () => {
    const client = createDefaultQueryClient();
    const newer100 = Array.from({ length: 100 }, (_, i) =>
      makeOutcome({ id: `r-${i}`, code: `OC-${i + 2}`, metric: `Other ${i}`, status: "running" }),
    );
    const oldestLinked = makeOutcome({
      id: "oc-1",
      code: "OC-1",
      metric: "CI p90",
      status: "running",
      kickoffThreadId: "cap-1",
      kickoffTurnId: "turn-kick-1",
    });

    // status=all only has the 100 newer rows (OC-1 fell off row 100), while status=active has all 101.
    client.setQueryData(queryKeys.outcomes.list({ captainId: "cap-1", status: "all" }), newer100);
    client.setQueryData(queryKeys.outcomes.list({ captainId: "cap-1", status: "active" }), [...newer100, oldestLinked]);

    const wrap = (node: React.ReactElement) =>
      renderToStaticMarkup(
        <MemoryRouter>
          <CoreProvider platform={PLATFORM} queryClient={client} autoConnectWorkspaceEvents={false}>
            <WebNavigationProvider>
              <TooltipProvider>{node}</TooltipProvider>
            </WebNavigationProvider>
          </CoreProvider>
        </MemoryRouter>,
      );

    const activeHtml = wrap(
      <OutcomeCommandStatus captainId="cap-1" captainName="Ops" turnId="turn-kick-1" />,
    );
    expect(activeHtml).toContain("Tracking");
    expect(activeHtml).toContain("OC-1");
    expect(activeHtml).not.toContain("will research and propose");

    // Once OC-1 closes, it leaves status=active and is beyond row 100 of status=all,
    // so OutcomeCommandStatus falls back to the kickoffTurnId lookup and keeps the link.
    const closedLinked = makeOutcome({ ...oldestLinked, status: "completed" });
    const clientClosed = createDefaultQueryClient();
    clientClosed.setQueryData(queryKeys.outcomes.list({ captainId: "cap-1", status: "all" }), newer100);
    clientClosed.setQueryData(queryKeys.outcomes.list({ captainId: "cap-1", status: "active" }), newer100);
    clientClosed.setQueryData(
      queryKeys.outcomes.list({ captainId: "cap-1", status: "all", kickoffTurnId: "turn-kick-1", kickoffSteerId: "" }),
      [closedLinked],
    );

    const closedHtml = renderToStaticMarkup(
      <MemoryRouter>
        <CoreProvider platform={PLATFORM} queryClient={clientClosed} autoConnectWorkspaceEvents={false}>
          <WebNavigationProvider>
            <TooltipProvider>
              <OutcomeCommandStatus captainId="cap-1" captainName="Ops" turnId="turn-kick-1" />
            </TooltipProvider>
          </WebNavigationProvider>
        </CoreProvider>
      </MemoryRouter>,
    );
    expect(closedHtml).toContain("Tracking");
    expect(closedHtml).toContain("OC-1");
    expect(closedHtml).not.toContain("will research and propose");
  });

  test("CI-vs-storage bubbles never misattribute CI proposal to an earlier unanswered storage command", () => {
    const client = createDefaultQueryClient();
    const ciProposal = makeOutcome({
      id: "oc-7",
      code: "OC-7",
      metric: "CI p90",
      status: "proposed",
      kickoffThreadId: "cap-1",
      kickoffTurnId: "turn-ci",
    });
    const unlinkedExtra = makeOutcome({
      id: "oc-8",
      code: "OC-8",
      metric: "CI p90",
      status: "proposed",
      kickoffThreadId: "",
      kickoffTurnId: "",
    });
    client.setQueryData(queryKeys.outcomes.list({ captainId: "cap-1", status: "active" }), [ciProposal, unlinkedExtra]);
    client.setQueryData(
      queryKeys.outcomes.list({ captainId: "cap-1", status: "all", kickoffTurnId: "turn-storage", kickoffSteerId: "" }),
      [],
    );

    const renderBubble = (turnId: string) =>
      renderToStaticMarkup(
        <MemoryRouter>
          <CoreProvider platform={PLATFORM} queryClient={client} autoConnectWorkspaceEvents={false}>
            <WebNavigationProvider>
              <TooltipProvider>
                <OutcomeCommandStatus captainId="cap-1" captainName="Ops" turnId={turnId} />
              </TooltipProvider>
            </WebNavigationProvider>
          </CoreProvider>
        </MemoryRouter>,
      );

    const ciHtml = renderBubble("turn-ci");
    expect(ciHtml).toContain("Proposed");
    expect(ciHtml).toContain("OC-7");
    expect(ciHtml).toContain("CI p90");

    const storageHtml = renderBubble("turn-storage");
    expect(storageHtml).not.toContain("OC-7");
    expect(storageHtml).not.toContain("OC-8");
    expect(storageHtml).not.toContain("CI p90");
    expect(storageHtml).toContain("will research and propose");
  });
});

describe("CaptainsCanvas shows every open outcome on a captain card (TON-336)", () => {
  test("renders both open outcomes under the same captain", () => {
    const client = createDefaultQueryClient();
    const fleet: FleetSummary = {
      captains: [
        {
          id: "cap-1",
          code: "TH-1",
          workspaceId: "ws-1",
          targetId: "tgt-1",
          cwd: "/tmp",
          title: "Ops",
          harness: "claude-code",
          modelKey: "claude-opus-5-5",
          routeId: "magpie",
          effort: "high",
          status: "idle",
          isCaptain: true,
          createdAt: AT,
          updatedAt: AT,
          lastActivityAt: AT,
          crewCount: 0,
          openCrewCount: 0,
          needsYou: false,
        },
      ],
      threads: [],
      totalThreads: 1,
      workingCount: 0,
      waitingCount: 0,
      needsAttentionCount: 0,
      idleCount: 1,
      activeTasks: [],
    };
    const outcomes = [
      makeOutcome({ id: "oc-1", code: "OC-1", metric: "PR required-CI p90" }),
      makeOutcome({ id: "oc-2", code: "OC-2", metric: "Open in_review issues", unit: "issues", current: 10, target: 3 }),
    ];
    client.setQueryData(queryKeys.fleet.summary(), fleet);
    client.setQueryData(queryKeys.outcomes.list({ status: "open" }), outcomes);

    const html = renderToStaticMarkup(
      <MemoryRouter>
        <CoreProvider platform={PLATFORM} queryClient={client} autoConnectWorkspaceEvents={false}>
          <WebNavigationProvider>
            <TooltipProvider>
              <CaptainsCanvas />
            </TooltipProvider>
          </WebNavigationProvider>
        </CoreProvider>
      </MemoryRouter>,
    );
    expect(html.match(/data-slot="captain-canvas-outcome"/g)?.length).toBe(2);
    expect(html).toContain("PR required-CI p90");
    expect(html).toContain("Open in_review issues");
  });
});
