import type { QueryClient } from "@tanstack/react-query";
import type { BrowserHostStatus } from "../protocol/browser";
import type { WorkspaceEvent } from "../protocol/events";
import type { BackgroundJob } from "../protocol/fleet";
import type { QuotaStatus } from "../protocol/models";
import type {
  ExecutionTarget,
  NodeInfo,
  Thread,
  ThreadDetail,
} from "../protocol/targets";
import { invalidateSharedContextWorkspaceEvent } from "./memory-keys";
import { detailWithThread, forgetOpenThreads } from "./only-viewer-cache";
import { queryKeys } from "./query-key-factory";
import { isPanelIssueQuery, schedulePanelIssueRefresh } from "./issue-panel";
import { codeArrived } from "./thread-code";
import { refreshThreadFolders } from "./thread-folder-refresh";
import { resetThreadIssueAccess } from "./workstream-access";
import { resetSharedRefs } from "./shared-refs";
import { noteNodeStatus, readTargetsAgain } from "./target-status";
import { threadAccessChanged } from "./thread-access-change";
import { noteThreadQueue } from "./thread-queue-during-read";
import { scheduleThreadRefresh } from "./thread-refresh";
import { applyMachineOrCloudWorkspaceEvent } from "./workspace-event-machines";
import {
  applyWorkWorkspaceEvent,
  invalidateFlowsShowing,
  invalidateAnswerableIssues,
} from "./workspace-event-work";

export function applyWorkspaceEventToQueryClient(
  queryClient: QueryClient,
  event: WorkspaceEvent,
): void {
  switch (event.type) {
    case "job.started":
    case "job.progress":
    case "job.completed":
    case "job.failed": {
      const job = event.job;
      if (job) {
        queryClient.setQueryData<BackgroundJob[]>(queryKeys.jobs.all, (prev) => {
          const list = Array.isArray(prev) ? prev : [];
          const idx = list.findIndex((item) => item.id === job.id);
          if (idx === -1) return [job, ...list];
          const copy = [...list];
          copy[idx] = { ...copy[idx], ...job };
          return copy;
        });
      }
      if (event.type === "job.completed" || event.type === "job.failed") {
        // A harness install changes target capabilities.
        void queryClient.invalidateQueries({ queryKey: queryKeys.targets.all });
        void queryClient.invalidateQueries({ queryKey: queryKeys.models.all });
        void queryClient.invalidateQueries({ queryKey: queryKeys.bootstrap() });
      }
      break;
    }

    case "thread.created": {
      // A side thread (TON-163) lives in its parent's side panel, never in thread lists.
      if (event.thread.parentThreadId) {
        void queryClient.invalidateQueries({
          queryKey: queryKeys.threads.sideThreads(event.thread.parentThreadId),
        });
        break;
      }
      scheduleThreadRefresh(queryClient);
      break;
    }

    case "thread.updated": {
      // Shared cards follow access (TON-428): an id-only notice resets them (in
      // resetThreadIssueAccess); a full snapshot only when its sharing actually changed (M11).
      if (event.thread && threadAccessChanged(queryClient, event.threadId, event.thread)) {
        resetSharedRefs(queryClient, event.threadId);
        invalidateAnswerableIssues(queryClient);
      }
      if (!event.thread) resetThreadIssueAccess(queryClient, event.threadId);
      if (event.thread) {
        const patch = event.thread;
        queryClient.setQueryData<ThreadDetail>(
          queryKeys.threads.detail(event.threadId),
          (prev) => {
            if (!prev) return prev;
            return detailWithThread(prev, { ...prev.thread, ...patch });
          },
        );
      }
      // An id-only notice already restarted every thread read (resetThreadIssueAccess).
      if (event.thread) scheduleThreadRefresh(queryClient, event.threadId);
      if (event.thread?.captainKind === "workstream") {
        void queryClient.invalidateQueries({ queryKey: queryKeys.issues.all, predicate: (q) => !isPanelIssueQuery(q) });
        schedulePanelIssueRefresh(queryClient);
      }
      if (event.thread?.captainKind === "workstream" || event.thread?.isCaptain) {
        void queryClient.invalidateQueries({ queryKey: queryKeys.workstreams.all });
      }
      invalidateFlowsShowing(queryClient, { threadId: event.threadId, threadStatus: event.thread?.status });
      break;
    }

    case "thread.queue": {
      // A workstream's queued member messages (TON-228): the whole list, patched in place.
      const queuedMessages = event.queue ?? [];
      noteThreadQueue(queryClient, event.threadId, queuedMessages);
      queryClient.setQueryData<ThreadDetail>(
        queryKeys.threads.detail(event.threadId),
        (prev) => (prev ? { ...prev, queuedMessages } : prev),
      );
      break;
    }

    case "turn.reaction": {
      void queryClient.invalidateQueries({
        queryKey: queryKeys.reactions.turn(event.threadId, event.turnId),
      });
      break;
    }

    case "thread.checkout": {
      // Live clone / prepare progress: patch the thread in place (no refetch per percent).
      const checkoutStatus = event.checkout;
      queryClient.setQueryData<ThreadDetail>(
        queryKeys.threads.detail(event.threadId),
        (prev) =>
          prev ? { ...prev, thread: { ...prev.thread, checkoutStatus } } : prev,
      );
      queryClient.setQueriesData<Thread[]>(
        { queryKey: ["threads", "list"] },
        (prev) => {
          if (!Array.isArray(prev)) return prev;
          return prev.map((item) =>
            item.id === event.threadId ? { ...item, checkoutStatus } : item,
          );
        },
      );
      // A finished clone is the folder the thread had none of before.
      if (checkoutStatus?.phase === "ready") refreshThreadFolders(queryClient, { threadId: event.threadId });
      codeArrived(queryClient, event.threadId, checkoutStatus);
      break;
    }

    case "thread.deleted": {
      resetThreadIssueAccess(queryClient, event.threadId);
      break;
    }

    case "devices.changed": {
      // Projects redact the primary target and path of a device the caller lost, so mounted
      // project lists and detail headers refetch too (TON-331 L3).
      for (const queryKey of [
        queryKeys.devices.list(),
        queryKeys.modelConnections.computers,
        queryKeys.targets.all,
        queryKeys.nodes.all,
        queryKeys.bootstrap(),
        queryKeys.projects.all,
      ]) {
        void queryClient.invalidateQueries({ queryKey });
      }
      break;
    }

    case "target.status": {
      if (event.target?.nodeId) void queryClient.invalidateQueries({ queryKey: queryKeys.devices.list() });
      queryClient.setQueryData<ExecutionTarget[]>(
        queryKeys.targets.all,
        (prev) => {
          if (!Array.isArray(prev)) return prev;
          return prev.map((target) =>
            target.id === event.targetId
              ? { ...target, ...event.target, status: event.status }
              : target,
          );
        },
      );
      readTargetsAgain(queryClient, true);
      void queryClient.invalidateQueries({ queryKey: queryKeys.bootstrap() });
      refreshThreadFolders(queryClient, { targetId: event.targetId });
      break;
    }

    case "node.status": {
      if (event.status === "online") refreshThreadFolders(queryClient);
      queryClient.setQueryData<NodeInfo[]>(queryKeys.nodes.all, (prev) => {
        if (!Array.isArray(prev)) return prev;
        return prev.map((node) =>
          node.id === event.nodeId
            ? { ...node, ...event.node, status: event.status }
            : node,
        );
      });
      void queryClient.invalidateQueries({ queryKey: queryKeys.nodes.all });
      noteNodeStatus(queryClient, event.nodeId, event.status);
      void queryClient.invalidateQueries({ queryKey: queryKeys.modelConnections.computers });
      void queryClient.invalidateQueries({ queryKey: queryKeys.devices.list() });
      void queryClient.invalidateQueries({ queryKey: queryKeys.bootstrap() });
      break;
    }

    case "quota.updated": {
      if (event.quota) {
        const updated = event.quota;
        queryClient.setQueryData<QuotaStatus[]>(
          queryKeys.quotas.all,
          (prev) => {
            if (!Array.isArray(prev)) return prev;
            const idx = prev.findIndex(
              (item) =>
                item.targetId === updated.targetId &&
                item.provider === updated.provider,
            );
            if (idx === -1) {
              return [...prev, updated];
            }
            const copy = [...prev];
            copy[idx] = updated;
            return copy;
          },
        );
      }
      void queryClient.invalidateQueries({ queryKey: queryKeys.quotas.all });
      void queryClient.invalidateQueries({ queryKey: queryKeys.bootstrap() });
      break;
    }

    case "git.changed": {
      // A checkout moved underneath us (agent ran `git checkout -b`, `git worktree add`, ...).
      // Git data on this target is cheap to refetch and only re-runs for mounted queries.
      void queryClient.invalidateQueries({
        predicate: (query) => {
          const key = query.queryKey;
          return (
            key[0] === "targets" &&
            key[1] === event.targetId &&
            (key[2] === "branches" ||
              key[2] === "worktrees" ||
              key[2] === "head" ||
              key[2] === "git")
          );
        },
      });
      for (const threadId of event.threadIds ?? []) {
        void queryClient.invalidateQueries({
          queryKey: queryKeys.threads.git(threadId),
        });
      }
      break;
    }

    case "workspace.members_changed": {
      forgetOpenThreads(queryClient);
      void queryClient.invalidateQueries({ queryKey: ["workspaces"] });
      break;
    }

    case "projects.updated": {
      void queryClient.invalidateQueries({ queryKey: queryKeys.projects.all });
      refreshThreadFolders(queryClient);
      void queryClient.invalidateQueries({ queryKey: queryKeys.bootstrap() });
      break;
    }

    case "connectors.updated": {
      void queryClient.invalidateQueries({ queryKey: queryKeys.connectors.all });
      void queryClient.invalidateQueries({ queryKey: ["connectors", "groups"] });
      // The server also sends this when a QR setup session finishes: re-read open sessions so
      // the dialog flips at once instead of on its next poll.
      void queryClient.invalidateQueries({ queryKey: queryKeys.larkRegistration.all });
      break;
    }

    case "connector.account_linked":
    case "connector.account_unlinked": {
      void queryClient.invalidateQueries({ queryKey: ["connectors", "linked-accounts"] });
      void queryClient.invalidateQueries({ queryKey: ["connectors", "identities"] });
      break;
    }

    case "browser.tabs": {
      // The desktop host pushes its whole tab list; mirror it into the status query.
      const online = event.status !== "offline";
      const prev = queryClient.getQueryData<BrowserHostStatus>(
        queryKeys.browser.status(),
      );
      queryClient.setQueryData<BrowserHostStatus>(queryKeys.browser.status(), {
        connected: online,
        host: online ? prev?.host : undefined,
        tabs: event.tabs ?? [],
      });
      if (online && !prev?.host) {
        // A host just came online: fetch its info.
        void queryClient.invalidateQueries({
          queryKey: queryKeys.browser.status(),
        });
      }
      break;
    }

    case "providers.updated": {
      void queryClient.invalidateQueries({ queryKey: queryKeys.modelConnections.computers });
      void queryClient.invalidateQueries({
        queryKey: queryKeys.providers.all,
      });
      void queryClient.invalidateQueries({ queryKey: queryKeys.models.all });
      void queryClient.invalidateQueries({ queryKey: queryKeys.quotas.all });
      void queryClient.invalidateQueries({ queryKey: queryKeys.bootstrap() });
      break;
    }

    case "billing.updated": {
      // Metering tick, top-up or plan change: account, ledger and usage all move.
      void queryClient.invalidateQueries({ queryKey: queryKeys.billing.all });
      break;
    }

    case "drive.updated":
      // The first file can bring Billing on a server without limits, and Billing shows how much is stored.
      void queryClient.invalidateQueries({ queryKey: queryKeys.billing.limits() });
      invalidateSharedContextWorkspaceEvent(queryClient, event);
      break;

    case "memory.updated":
    case "sandbox_preview.updated": {
      invalidateSharedContextWorkspaceEvent(queryClient, event);
      break;
    }

    default: {
      if (applyMachineOrCloudWorkspaceEvent(queryClient, event)) return;
      applyWorkWorkspaceEvent(queryClient, event);
      break;
    }
  }
}
