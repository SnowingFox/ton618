/**
 * The real thread routes in a real browser (TON-219), with a link to the page outside of it like the
 * sidebar's. HTTP and the sockets are mocked by the test.
 */
import { createIndexedDbSnapshotCache } from "../../../core/platform/snapshot-cache";
import * as React from "react";
import { createRoot } from "react-dom/client";
import { BrowserRouter } from "react-router-dom";
import {
  CoreProvider, createDefaultQueryClient, queryKeys, useComposerStore, useShellStore, useThreadStreamStore,
  type StreamEvent, type Thread, type ThreadStatus,
} from "@ton618/core";
import { Toaster } from "@ton618/ui";
import { ThreadEntityChip } from "../../entities";
import { WebNavigationProvider } from "../../navigation/web";
import { Ton618Routes } from "../../routes";

const queryClient = createDefaultQueryClient();
queryClient.setDefaultOptions({ queries: { retry: false } });
const platform = {
  snapshotCache: createIndexedDbSnapshotCache(),
  isDesktop: false, os: "macos" as const, apiBaseUrl: location.origin, wsBaseUrl: location.origin.replace("http", "ws"), openExternal: (url: string) => { window.externalUrl = url; },
};

declare global {
  interface Window {
    /** Set by a test that sends workspace events itself. */
    liveWorkspace?: boolean;
    externalUrl?: string;
    tabs: {
      event: (threadId: string, event: StreamEvent) => void;
      crew: (captainId: string, members: Thread[]) => void;
      /** A `thread.updated` from the workspace socket, as the list receives it. */
      status: (threadId: string, status: ThreadStatus) => void;
      /** What a click on a subagent's card asks for. */
      subagent: (threadId: string) => void;
      /** The page composer's plan mode and permissions. */
      composer: () => unknown[];
      startPlanMode: () => void;
    };
  }
}
let seq = 1000;
window.tabs = {
  crew: (captainId, members) => void queryClient.setQueryData(queryKeys.captains.crew(captainId), members),
  event: (threadId, event) => useThreadStreamStore.getState().applyEvent(threadId, ++seq, new Date().toISOString(), event),
  subagent: (threadId) => useShellStore.getState().openRightPanel({ kind: "subagent", threadId, taskId: "task-1" }),
  composer: () => [useComposerStore.getState().planMode, useComposerStore.getState().permissionMode],
  startPlanMode: () => useComposerStore.getState().setPlanMode(true),
  status: (threadId, status) => void queryClient.setQueriesData<Thread[]>({ queryKey: [...queryKeys.threads.all, "list"] }, (list) =>
    Array.isArray(list) ? list.map((t) => (t.id === threadId ? { ...t, status } : t)) : list),
};

createRoot(document.getElementById("root")!).render(
  <CoreProvider platform={platform} queryClient={queryClient} autoConnectWorkspaceEvents={Boolean(window.liveWorkspace)}>
    <BrowserRouter>
      <WebNavigationProvider>
        <div className="flex h-dvh flex-col">
          <nav data-slot="outside">
            <ThreadEntityChip thread={{ id: "th-b", code: "TH-2", title: "Fix uploads" }} />
          </nav>
          <Ton618Routes />
        </div>
        <Toaster position="bottom-right" />
      </WebNavigationProvider>
    </BrowserRouter>
  </CoreProvider>,
);
