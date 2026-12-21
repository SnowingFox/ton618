import { expect, test } from "bun:test";
import { renderToStaticMarkup } from "react-dom/server";
import {
  CoreProvider,
  createDefaultQueryClient,
  queryKeys,
  type Issue,
  type PlatformAdapter,
  type Thread,
  type WorkstreamCard,
} from "@ton618/core";
import { TooltipProvider } from "@ton618/ui";
import { NavigationProvider, type NavigationAdapter } from "../navigation";
import { IssueWorkstreamSection } from "./issue-detail/issue-workstream-section";
import { WorkstreamPinnedIssue } from "./workstream-pinned-issue";
import { overviewSectionsWithoutPinned, pinnedTrackingIssue, workstreamTrackingIssue } from "./workstream-pinned-issue-model";
import { issueWorkstreamRoom } from "./issue-detail/issue-workstream-model";

const platform: PlatformAdapter = {
  isDesktop: false, os: "web", apiBaseUrl: "http://127.0.0.1:1", wsBaseUrl: "ws://127.0.0.1:1",
  openExternal: () => undefined,
};
const at = "2026-12-21T12:00:00Z";
const issue = (over: Partial<Issue>): Issue => ({
  id: "i", workspaceId: "w", code: "ATL-1", number: 1, title: "Tracking", status: "in_progress",
  priority: "normal", createdAt: at, updatedAt: at, ...over,
}) as Issue;

const tracker = issue({ id: "t", code: "ATL-1", title: "Release checklist", workstreamId: "room", captainId: "room", assignedThreadId: "room" });
const crewIssue = issue({ id: "c", code: "ATL-2", title: "Ship docs", captainId: "room" });
const waiting = issue({ id: "n", code: "ATL-3", title: "Pick a name", captainId: "room", status: "needs_you" });

test("the tracking issue is found by its room and left out of the lists below", () => {
  expect(workstreamTrackingIssue([crewIssue, tracker], "room")?.id).toBe("t");
  expect(workstreamTrackingIssue([crewIssue], "room")).toBeUndefined();
  expect(workstreamTrackingIssue([tracker], undefined)).toBeUndefined();
  // An issue merely labelled for another room is not this room's tracker.
  expect(workstreamTrackingIssue([issue({ id: "x", workstreamId: "other", captainId: "room" })], "room")).toBeUndefined();

  const sections = overviewSectionsWithoutPinned([tracker, crewIssue, waiting], [] as Thread[], tracker);
  expect(sections.inProgress.map((i) => i.id)).toEqual(["c"]);
  expect(sections.needsYouIssues.map((i) => i.id)).toEqual(["n"]);
  const needsYouTracker = { ...tracker, status: "needs_you" as const };
  const lifted = overviewSectionsWithoutPinned([needsYouTracker, waiting], [] as Thread[], needsYouTracker);
  expect(lifted.needsYouIssues.map((i) => i.id)).toEqual(["n"]);
});

const nav: NavigationAdapter = {
  pathname: "/", searchParams: new URLSearchParams(), hash: "",
  push: () => undefined, replace: () => undefined, back: () => undefined, forward: () => undefined,
};

function wrap(node: React.ReactNode, setup?: (client: ReturnType<typeof createDefaultQueryClient>) => void) {
  const client = createDefaultQueryClient();
  setup?.(client);
  return renderToStaticMarkup(
    <CoreProvider platform={platform} queryClient={client} autoConnectWorkspaceEvents={false}>
      <NavigationProvider adapter={nav}>
        <TooltipProvider>{node}</TooltipProvider>
      </NavigationProvider>
    </CoreProvider>,
  );
}

const ctx = { bot: { id: "room", name: "Release room" }, crew: new Map(), onOpenIssue: () => undefined };

test("Overview pins the tracking issue with the normal issue row and a pin glyph", () => {
  const html = wrap(<WorkstreamPinnedIssue issue={tracker} loading={false} ctx={ctx} />);
  expect(html).toContain('data-slot="workstream-pinned-issue"');
  expect(html).toContain('data-slot="issue-overview-row"');
  expect(html).toContain("Release checklist");
  expect(html).toContain("ATL-1");
  expect(html).toContain('aria-label="Pinned"');
  expect(html).toContain("lucide-pin");
});

test("the pinned row keeps its footprint while loading and disappears without a tracker", () => {
  const loading = wrap(<WorkstreamPinnedIssue issue={undefined} loading ctx={ctx} />);
  expect(loading).toContain('data-slot="workstream-pinned-issue-loading"');
  expect(loading).toContain('aria-hidden="true"');
  expect(wrap(<WorkstreamPinnedIssue issue={undefined} loading={false} ctx={ctx} />)).toBe("");
});

test("issue detail names the bound Workstream and links to it", () => {
  const room = { id: "room", title: "Release room", code: "TH-9", members: [] } as unknown as WorkstreamCard;
  const html = wrap(<IssueWorkstreamSection issue={tracker} />, (client) =>
    client.setQueryData(queryKeys.workstreams.all, [room]),
  );
  expect(html).toContain('data-slot="issue-workstream"');
  expect(html).toContain(">Workstream<");
  expect(html).toContain('href="/workstreams/room"');
  expect(html).toContain("Release room");
  expect(html).toContain("TH-9");
  // Ordinary issues have no Workstream section.
  expect(wrap(<IssueWorkstreamSection issue={crewIssue} />)).toBe("");
});

test("an older tracker off the loaded page is pinned from its fetched copy (review L2)", () => {
  const page = Array.from({ length: 250 }, (_, i) => issue({ id: `n${i}`, code: `ATL-${i + 10}`, captainId: "room" }));
  expect(pinnedTrackingIssue(page, "room", undefined)).toBeUndefined();
  expect(pinnedTrackingIssue(page, "room", tracker)?.id).toBe("t");
  // A fetched issue for another room is never pinned here.
  expect(pinnedTrackingIssue(page, "room", { ...tracker, workstreamId: "other" })).toBeUndefined();
  // The page copy wins when present (fresher list data).
  const fresher = { ...tracker, status: "in_review" as const };
  expect(pinnedTrackingIssue([fresher], "room", tracker)?.status).toBe("in_review");
});

test("an archived Workstream keeps its stored title; lost access says so (review L3)", () => {
  const archived = { id: "room", title: "Roadmap", code: "TH-7", archived: true, members: [] } as unknown as WorkstreamCard;
  expect(issueWorkstreamRoom("room", [], archived, null)).toMatchObject({ state: "archived", title: "Roadmap", code: "TH-7" });
  expect(issueWorkstreamRoom("room", [], undefined, { status: 404 })).toMatchObject({ state: "unavailable" });
  const html = wrap(<IssueWorkstreamSection issue={tracker} />, (client) => {
    client.setQueryData(queryKeys.workstreams.all, []);
    client.setQueryData(queryKeys.workstreams.detail("room"), archived);
  });
  expect(html).toContain("Roadmap");
  expect(html).toContain(">archived<");
  expect(html).toContain('data-archived="true"');
  expect(html).not.toContain("Untitled");
});

test("a 404 on refetch drops a cached archived link; a transient error keeps it (review v2 L3)", () => {
  const archived = { id: "room", title: "Roadmap", code: "TH-7", archived: true, members: [] } as unknown as WorkstreamCard;
  // React Query keeps the earlier data alongside the new error.
  expect(issueWorkstreamRoom("room", [], archived, { status: 404 })).toMatchObject({ state: "unavailable" });
  expect(issueWorkstreamRoom("room", [], archived, { status: 403 })).toMatchObject({ state: "unavailable" });
  expect(issueWorkstreamRoom("room", [], archived, { status: 502 })).toMatchObject({ state: "archived", title: "Roadmap" });
  expect(issueWorkstreamRoom("room", [], archived, new Error("network"))).toMatchObject({ state: "archived" });
  // A room still in the reader's active list is never hidden by a stale detail error.
  const active = { ...archived, archived: false } as WorkstreamCard;
  expect(issueWorkstreamRoom("room", [active], archived, { status: 404 })).toMatchObject({ state: "active" });
});
