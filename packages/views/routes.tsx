import type * as React from "react";
import { Navigate, Route, Routes, useParams } from "react-router-dom";
import { useThread } from "@ton618/core";
import { AdminLayout } from "./admin/admin-layout";
import { AutomationDetailPage } from "./automations/automation-detail-page";
import { AutomationsBoard, AutomationsPage } from "./automations/automations-page";
import { CloudHistoryPage } from "./cloud/cloud-history-page";
import { CaptainPage } from "./captains/captain-page";
import { FleetPage } from "./captains/fleet-page";
import { HomePage } from "./home/home-page";
import { IssuesPage } from "./issues/issues-page";
import { MachinesPage } from "./machines/machines-page";
import { ProjectDetailPage } from "./projects/project-detail-page";
import { ProjectsPage } from "./projects/projects-page";
import { SettingsLayout } from "./settings/settings-layout";
import { ThreadPage } from "./thread/thread-page";
import { ThreadsListPage } from "./threads/threads-page";
import { CaptainsPage } from "./outcomes/captains-page";
import { WorkstreamsPage } from "./workstreams/workstreams-page";

/** A bot (captain) IS a thread; opening one through /threads/:id lands on its bot view. */
function ThreadRoute(): React.JSX.Element {
  const { threadId } = useParams<{ threadId: string }>();
  const detail = useThread(threadId);
  if (threadId && detail.data?.thread.isCaptain) {
    return <Navigate to={`/bots/${threadId}`} replace />;
  }
  return <ThreadPage />;
}

/**
 * Cloud machines are operator-only now (TON-204): old `/devices/:id` and `/machines/:id` links
 * land on Devices. Operators find machines under Admin.
 */
function MachineRedirect(): React.JSX.Element {
  return <Navigate to="/devices" replace />;
}

/** /automations/new?template=<id>: the list with the New automation dialog open, prefilled. */
function NewAutomationRoute(): React.JSX.Element {
  return <AutomationsPage newFromTemplate />;
}

function AutomationRoute(): React.JSX.Element {
  const { automationId } = useParams<{ automationId: string }>();
  return <AutomationDetailPage key={automationId} automationId={automationId ?? ""} />;
}

/** Old `/captains/:id` links keep working. */
function CaptainRedirect(): React.JSX.Element {
  const { threadId } = useParams<{ threadId: string }>();
  return <Navigate to={threadId ? `/bots/${threadId}` : "/fleet"} replace />;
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
      <Route path="/threads/:threadId" element={<ThreadRoute />} />
      <Route path="/bots/:threadId" element={<CaptainPage />} />
      <Route path="/bots" element={<Navigate to="/fleet" replace />} />
      <Route path="/automations" element={<AutomationsPage />} />
      <Route path="/automations/new" element={<NewAutomationRoute />} />
      <Route path="/automations/:automationId" element={<AutomationRoute />} />
      <Route path="/captains" element={<CaptainsPage tab="captains" />} />
      <Route path="/captains/outcomes" element={<CaptainsPage tab="outcomes" />} />
      <Route path="/captains/outcomes/:outcomeRef" element={<OutcomeDetailRoute />} />
      <Route path="/captains/automations" element={<CaptainsPage tab="automations" automationsBoard={<AutomationsBoard showTemplates />} />} />
      <Route path="/captains/:threadId" element={<CaptainRedirect />} />
      <Route path="/fleet" element={<FleetPage />} />
      <Route path="/workstreams" element={<WorkstreamsPage />} />
      <Route path="/issues" element={<IssuesPage />} />
      <Route path="/projects" element={<ProjectsPage />} />
      <Route path="/projects/:projectId" element={<ProjectDetailPage />} />
      <Route path="/devices" element={<MachinesPage />} />
      <Route path="/devices/cloud" element={<CloudHistoryPage />} />
      <Route path="/devices/cloud/:sandboxId" element={<CloudHistoryPage />} />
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
