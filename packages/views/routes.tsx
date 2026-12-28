import type * as React from "react";
import { Navigate, Route, Routes, useLocation, useParams } from "react-router-dom";
import {
  isThreadCode,
  queryKeys,
  useCore,
  useThread,
  type CaptainCard,
  type FleetSummary,
  type WorkstreamCard,
} from "@ton618/core";
import { AdminLayout } from "./admin/admin-layout";
import { AutomationDetailPage } from "./automations/automation-detail-page";
import { AutomationsBoard, AutomationsPage } from "./automations/automations-page";
import { sandboxesPath } from "./cloud/cloud-model";
import { CaptainPage } from "./captains/captain-page";
import { FleetPage } from "./captains/fleet-page";
import { HomePage } from "./home/home-page";
import { IssuesPage } from "./issues/issues-page";
import { MachinesPage } from "./machines/machines-page";
import {
  resolveThreadRouteRedirect,
  type ThreadRouteTarget,
} from "./navigation";
import { ProjectDetailPage } from "./projects/project-detail-page";
import { ProjectsPage } from "./projects/projects-page";
import { SettingsLayout } from "./settings/settings-layout";
import { ThreadCodePage } from "./thread/thread-code-page";
import { ThreadPage } from "./thread/thread-page";
import { ChatTranscriptSkeleton } from "./thread/chat-transcript-skeleton";
import { ThreadsListPage } from "./threads/threads-page";
import { CaptainsPage } from "./outcomes/captains-page";
import { WorkstreamsPage } from "./workstreams/workstreams-page";

/**
 * Synchronously peeks already-populated captain/workstream list caches so legacy `/bots/:id`
 * and mismatched `/captains/:wsId` <-> `/workstreams/:capId` URLs can redirect immediately
 * without waiting for a separate thread fetch when metadata is already in memory.
 */
function resolveCachedBotRouteTarget(
  queryClient: ReturnType<typeof useCore>["queryClient"],
  threadId: string,
): ThreadRouteTarget | undefined {
  const workstreams = queryClient.getQueryData<WorkstreamCard[]>(queryKeys.workstreams.all);
  const ws = workstreams?.find((w) => w.id === threadId);
  if (ws) return { id: ws.id, isCaptain: true, captainKind: "workstream" };

  const captains = queryClient.getQueryData<CaptainCard[]>(queryKeys.captains.all);
  const cap = captains?.find((c) => c.id === threadId);
  if (cap) return { id: cap.id, isCaptain: true, captainKind: cap.captainKind };

  const connectorAgents = queryClient.getQueryData<CaptainCard[]>(queryKeys.captains.connectors);
  const conn = connectorAgents?.find((c) => c.id === threadId);
  if (conn) return { id: conn.id, isCaptain: true, captainKind: "connector" };

  const fleet = queryClient.getQueryData<FleetSummary>(queryKeys.fleet.summary());
  const fleetCap = fleet?.captains.find((c) => c.id === threadId);
  if (fleetCap) return { id: fleetCap.id, isCaptain: true, captainKind: fleetCap.captainKind };

  return undefined;
}

/** The chat routes take a thread's short code too; the chat itself always opens under the id. */
function ByThreadId({ children }: { children: React.ReactNode }): React.ReactNode {
  const { threadId } = useParams<{ threadId: string }>();
  return threadId && isThreadCode(threadId) ? <ThreadCodePage key={threadId} code={threadId} /> : children;
}

/** A captain or workstream IS a thread; opening one through `/threads/:id` lands on its canonical chat URL. */
function ThreadRoute(): React.JSX.Element {
  const { threadId } = useParams<{ threadId: string }>();
  const location = useLocation();
  const detail = useThread(threadId);
  const redirect = resolveThreadRouteRedirect({
    routeKind: "thread",
    threadId,
    thread: detail.data?.thread,
    search: location.search,
    hash: location.hash,
  });
  if (redirect) {
    return <Navigate to={redirect} replace />;
  }
  return <ThreadPage />;
}

/**
 * Canonical `/captains/:threadId` and `/workstreams/:threadId` chat routes.
 * Renders `CaptainPage` immediately while loading (zero layout shift), and canonicalizes
 * mismatched `/captains/:wsId` <-> `/workstreams/:capId` (or non-captain threads) via `replace`
 * once thread metadata loads, preserving query params and hash.
 */
function BotChatRoute({
  expected,
}: {
  expected: "captain" | "workstream";
}): React.JSX.Element {
  const { threadId } = useParams<{ threadId: string }>();
  const location = useLocation();
  const { queryClient } = useCore();
  const detail = useThread(threadId);
  const thread =
    detail.data?.thread ??
    (threadId ? resolveCachedBotRouteTarget(queryClient, threadId) : undefined);

  const redirect = resolveThreadRouteRedirect({
    routeKind: expected,
    threadId,
    thread,
    search: location.search,
    hash: location.hash,
  });
  if (redirect) {
    return <Navigate to={redirect} replace />;
  }
  return <CaptainPage />;
}

/**
 * Legacy `/bots/:threadId` links redirect (`replace`) to `/workstreams/:threadId`,
 * `/captains/:threadId`, or `/threads/:threadId` once thread metadata loads, preserving query
 * params and hash so old shared links never 404.
 */
function LegacyBotRedirect(): React.JSX.Element {
  const { threadId } = useParams<{ threadId: string }>();
  const location = useLocation();
  const { queryClient } = useCore();
  const detail = useThread(threadId);

  const thread =
    detail.data?.thread ??
    (threadId ? resolveCachedBotRouteTarget(queryClient, threadId) : undefined);
  const redirect = resolveThreadRouteRedirect({
    routeKind: "legacy-bot",
    threadId,
    thread,
    isError: detail.isError,
    search: location.search,
    hash: location.hash,
  });
  if (redirect) {
    return <Navigate to={redirect} replace />;
  }

  return (
    <div
      data-slot="legacy-bot-redirect"
      className="flex h-full min-h-0 w-full flex-col"
    >
      <ChatTranscriptSkeleton />
    </div>
  );
}

/**
 * Cloud machines are operator-only now (TON-204): old `/devices/:id` and `/machines/:id` links
 * land on Devices. Operators find machines under Admin.
 */
function MachineRedirect(): React.JSX.Element {
  return <Navigate to="/devices" replace />;
}

/** The Cloud page moved into Settings › Usage. Its links are in messages and bookmarks. */
function SandboxesRedirect(): React.JSX.Element {
  return <Navigate to={sandboxesPath(useParams<{ sandboxId?: string }>().sandboxId)} replace />;
}

/** /automations/new?template=<id>: the list with the New automation dialog open, prefilled. */
function NewAutomationRoute(): React.JSX.Element {
  return <AutomationsPage newFromTemplate />;
}

function AutomationRoute(): React.JSX.Element {
  const { automationId } = useParams<{ automationId: string }>();
  return <AutomationDetailPage key={automationId} automationId={automationId ?? ""} />;
}

/** `/captains/outcomes/:ref`: one outcome's detail inside the Captains page. */
function OutcomeDetailRoute(): React.JSX.Element {
  const { outcomeRef } = useParams<{ outcomeRef: string }>();
  return <CaptainsPage tab="outcomes" outcomeRef={outcomeRef} />;
}

export function Ton618Routes(): React.JSX.Element {
  return (
    <Routes>
      <Route path="/" element={<Navigate to="/new" replace />} />
      <Route path="/new" element={<HomePage />} />
      <Route path="/threads" element={<ThreadsListPage />} />
      <Route path="/threads/:threadId" element={<ByThreadId><ThreadRoute /></ByThreadId>} />
      <Route path="/bots/:threadId" element={<ByThreadId><LegacyBotRedirect /></ByThreadId>} />
      <Route path="/bots" element={<Navigate to="/captains" replace />} />
      <Route path="/automations" element={<AutomationsPage />} />
      <Route path="/automations/new" element={<NewAutomationRoute />} />
      <Route path="/automations/:automationId" element={<AutomationRoute />} />
      <Route path="/captains" element={<CaptainsPage tab="captains" />} />
      <Route path="/captains/connectors" element={<CaptainsPage tab="connectors" />} />
      <Route path="/captains/outcomes" element={<CaptainsPage tab="outcomes" />} />
      <Route path="/captains/outcomes/:outcomeRef" element={<OutcomeDetailRoute />} />
      <Route path="/captains/automations" element={<CaptainsPage tab="automations" automationsBoard={<AutomationsBoard showTemplates />} />} />
      <Route path="/captains/:threadId" element={<ByThreadId><BotChatRoute expected="captain" /></ByThreadId>} />
      <Route path="/fleet" element={<FleetPage />} />
      <Route path="/workstreams" element={<WorkstreamsPage />} />
      <Route path="/workstreams/:threadId" element={<ByThreadId><BotChatRoute expected="workstream" /></ByThreadId>} />
      <Route path="/issues" element={<IssuesPage />} />
      <Route path="/projects" element={<ProjectsPage />} />
      <Route path="/projects/:projectId" element={<ProjectDetailPage />} />
      <Route path="/devices" element={<MachinesPage />} />
      <Route path="/devices/cloud/:sandboxId?" element={<SandboxesRedirect />} />
      <Route path="/devices/:machineId" element={<MachineRedirect />} />
      <Route path="/machines" element={<Navigate to="/devices" replace />} />
      <Route path="/machines/:machineId" element={<MachineRedirect />} />
      <Route path="/devboxes" element={<Navigate to="/devices" replace />} />
      <Route path="/settings/*" element={<SettingsLayout />} />
      <Route path="/admin/*" element={<AdminLayout />} />
      <Route path="*" element={<Navigate to="/new" replace />} />
    </Routes>
  );
}
