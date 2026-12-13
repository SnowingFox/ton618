import type * as React from "react";
import { Navigate, Route, Routes, useParams } from "react-router-dom";
import { useThread } from "@ton618/core";
import { AdminLayout } from "./admin/admin-layout";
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

/** A bot (captain) IS a thread; opening one through /threads/:id lands on its bot view. */
function ThreadRoute(): React.JSX.Element {
  const { threadId } = useParams<{ threadId: string }>();
  const detail = useThread(threadId);
  if (threadId && detail.data?.thread.isCaptain) {
    return <Navigate to={`/bots/${threadId}`} replace />;
  }
  return <ThreadPage />;
}

/** Old `/machines/:id` links land on the same device under `/devices`. */
function MachineRedirect(): React.JSX.Element {
  const { machineId } = useParams<{ machineId: string }>();
  return <Navigate to={machineId ? `/devices/${machineId}` : "/devices"} replace />;
}

/** Old `/captains/:id` links keep working. */
function CaptainRedirect(): React.JSX.Element {
  const { threadId } = useParams<{ threadId: string }>();
  return <Navigate to={threadId ? `/bots/${threadId}` : "/fleet"} replace />;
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
      <Route path="/captains/:threadId" element={<CaptainRedirect />} />
      <Route path="/captains" element={<Navigate to="/fleet" replace />} />
      <Route path="/fleet" element={<FleetPage />} />
      <Route path="/issues" element={<IssuesPage />} />
      <Route path="/projects" element={<ProjectsPage />} />
      <Route path="/projects/:projectId" element={<ProjectDetailPage />} />
      <Route path="/devices" element={<MachinesPage />} />
      <Route path="/devices/:machineId" element={<MachinesPage />} />
      <Route path="/machines" element={<Navigate to="/devices" replace />} />
      <Route path="/machines/:machineId" element={<MachineRedirect />} />
      <Route path="/devboxes" element={<Navigate to="/devices" replace />} />
      <Route path="/settings/*" element={<SettingsLayout />} />
      <Route path="/admin/*" element={<AdminLayout />} />
      <Route path="*" element={<Navigate to="/new" replace />} />
    </Routes>
  );
}
