import type { QueryClient } from "@tanstack/react-query";
import type {
  CloudAdminOverview,
  CloudProjectSnapshots,
  CloudSandbox,
  CloudSandboxDetail,
  CloudSandboxPage,
  CloudThreadUsage,
} from "../protocol/cloud";
import type { WorkspaceEvent } from "../protocol/events";
import type {
  DevicePairing,
  Environment,
  MachineDetail,
  Prebuild,
} from "../protocol/machines";
import { SHARED_THREAD_FIELDS, wasSharedSandbox } from "../protocol/cloud-shared-threads";
import type { ExecutionTarget } from "../protocol/targets";
import {
  applyPairingToList,
  ingestMachine,
  mergeMachine,
  mergePrebuild,
  removeMachineFromList,
  upsertMachineInList,
  upsertPrebuildInList,
  type MachineView,
} from "./machines-cache";
import { invalidateSharedContextWorkspaceEvent } from "./memory-keys";
import { queryKeys } from "./query-key-factory";

/**
 * Write one machine into every cached list (each scoped by its `?projectId=`) and its
 * detail entry. Returns the cached view.
 */
export function writeMachineToCache(
  queryClient: QueryClient,
  machine: MachineDetail,
  nowMs: number = Date.now(),
): MachineView {
  const view = ingestMachine(machine, nowMs);
  for (const [key] of queryClient.getQueriesData<MachineView[]>({
    queryKey: queryKeys.machines.lists(),
  })) {
    const scope = typeof key[2] === "string" && key[2] ? key[2] : undefined;
    queryClient.setQueryData<MachineView[]>(key, (prev) =>
      upsertMachineInList(prev, view, scope),
    );
  }
  queryClient.setQueryData<MachineView>(
    queryKeys.machines.detail(machine.id),
    (prev) => (prev ? mergeMachine(prev, view) : view),
  );
  return view;
}

export function removeMachineFromCache(
  queryClient: QueryClient,
  machineId: string,
): void {
  queryClient.setQueriesData<MachineView[]>(
    { queryKey: queryKeys.machines.lists() },
    (prev) => removeMachineFromList(prev, machineId),
  );
  queryClient.removeQueries({ queryKey: queryKeys.machines.detail(machineId) });
  queryClient.removeQueries({
    predicate: (query) =>
      query.queryKey[0] === "machines" &&
      (query.queryKey[1] === "events" || query.queryKey[1] === "metrics") &&
      query.queryKey[2] === machineId,
  });
}

/** Prebuild history, the prebuild's own entry and the environment's current prebuild. */
export function writePrebuildToCache(
  queryClient: QueryClient,
  prebuild: Prebuild,
): void {
  queryClient.setQueryData<Prebuild[]>(
    queryKeys.environments.prebuilds(prebuild.environmentId),
    (prev) => upsertPrebuildInList(prev, prebuild),
  );
  queryClient.setQueryData<Prebuild>(
    queryKeys.environments.prebuild(prebuild.id),
    (prev) => (prev ? mergePrebuild(prev, prebuild) : prev),
  );
  queryClient.setQueriesData<Environment>(
    { queryKey: ["environments", "project"] },
    (prev) => {
      if (!prev || prev.id !== prebuild.environmentId) return prev;
      const current = prev.currentPrebuild;
      if (current?.id === prebuild.id) {
        return { ...prev, currentPrebuild: mergePrebuild(current, prebuild) };
      }
      if (prebuild.isCurrent) {
        return { ...prev, currentPrebuild: prebuild };
      }
      return prev;
    },
  );
}

function applyPairingEvent(
  queryClient: QueryClient,
  pairing: DevicePairing | undefined,
): void {
  if (pairing) {
    queryClient.setQueryData<DevicePairing[]>(
      queryKeys.devices.pairings(),
      (prev) => applyPairingToList(prev, pairing),
    );
  }
  void queryClient.invalidateQueries({ queryKey: queryKeys.devices.pairings() });
  void queryClient.invalidateQueries({ queryKey: queryKeys.devices.setupKeys() });
  if (!pairing || pairing.status === "approved" || pairing.status === "claimed") {
    void queryClient.invalidateQueries({ queryKey: queryKeys.devices.list() });
    void queryClient.invalidateQueries({ queryKey: queryKeys.nodes.all });
  }
}

/** The event says nothing about the other threads of a shared sandbox (TON-430): what was read before stays until the next read. */
function keepSharedThreads(prev: CloudSandbox | null | undefined, sb: CloudSandbox): CloudSandbox {
  if (prev?.id !== sb.id) return sb;
  const known = SHARED_THREAD_FIELDS.filter((key) => prev[key] !== undefined).map((key) => [key, prev[key]] as const);
  if (known.length === 0) return sb;
  const out: CloudSandbox = { ...sb, ...Object.fromEntries(known) };
  // It passed to one of the others: that one is not beside itself.
  if (sb.threadId) return { ...out, sharedWith: out.sharedWith?.filter((t) => t.id !== sb.threadId), noThread: undefined };
  return out;
}

/**
 * The thread's live sandbox after a cloud_sandbox.updated (TON-209). A thread has one live
 * sandbox at a time, so a live sandbox always wins (a new one after an idle kill whose end we
 * missed included). An ended one clears only itself; an older sandbox never replaces a newer one.
 */
export function nextThreadSandbox(
  prev: CloudSandbox | null | undefined,
  sb: CloudSandbox,
): CloudSandbox | null | undefined {
  const ended = sb.state === "killed" || sb.state === "failed";
  if (prev && prev.id !== sb.id) {
    if (ended) return prev;
    const older = Date.parse(sb.requestedAt) < Date.parse(prev.requestedAt);
    const prevLive = prev.state !== "killed" && prev.state !== "failed";
    if (older && prevLive) return prev;
    return sb;
  }
  return ended ? null : sb;
}

export function applyMachineOrCloudWorkspaceEvent(
  queryClient: QueryClient,
  event: WorkspaceEvent,
): boolean {
  switch (event.type) {
    case "machine.updated": {
      if (event.machine) {
        const knownTarget =
          !event.machine.targetId ||
          (queryClient.getQueryData<ExecutionTarget[]>(queryKeys.targets.all) ?? []).some(
            (t) => t.id === event.machine?.targetId,
          );
        writeMachineToCache(queryClient, event.machine);
        // A new machine brings its execution target with it.
        if (!knownTarget) {
          void queryClient.invalidateQueries({ queryKey: queryKeys.targets.all });
        }
      } else {
        void queryClient.invalidateQueries({ queryKey: queryKeys.machines.lists() });
        void queryClient.invalidateQueries({
          queryKey: queryKeys.machines.detail(event.machineId),
        });
      }
      // The status timeline on the detail view.
      void queryClient.invalidateQueries({
        queryKey: ["machines", "events", event.machineId],
      });
      return true;
    }

    case "machine.deleted": {
      removeMachineFromCache(queryClient, event.machineId);
      void queryClient.invalidateQueries({ queryKey: queryKeys.targets.all });
      return true;
    }

    case "prebuild.updated": {
      if (event.prebuild) {
        writePrebuildToCache(queryClient, event.prebuild);
      } else {
        void queryClient.invalidateQueries({
          queryKey: queryKeys.environments.prebuilds(event.environmentId),
        });
        void queryClient.invalidateQueries({
          queryKey: ["environments", "project"],
        });
      }
      return true;
    }

    case "device.pairing": {
      applyPairingEvent(queryClient, event.pairing);
      return true;
    }

    case "cloud_sandbox.updated": {
      // Patch the row everywhere it is cached (lists, detail, the thread's live sandbox), then
      // refetch lists (filters by state) and the config (running count). Details refetch for
      // the new timeline rows the event does not carry.
      const sb = event.sandbox;
      if (sb) {
        queryClient.setQueriesData<CloudSandboxPage>({ queryKey: ["cloud", "sandboxes"] }, (prev) =>
          prev && Array.isArray(prev.sandboxes)
            ? { ...prev, sandboxes: prev.sandboxes.map((item) => (item.id === sb.id ? keepSharedThreads(item, sb) : item)) }
            : prev,
        );
        queryClient.setQueryData<CloudSandboxDetail>(queryKeys.cloud.detail(sb.id), (prev) =>
          prev ? { ...prev, sandbox: keepSharedThreads(prev.sandbox, sb) } : prev,
        );
        if (sb.threadId) {
          // The thread's live sandbox follows the newest one (a new sandbox after an idle kill
          // replaces the ended one without a reload, TON-209). A late event about an older
          // sandbox never overwrites a newer one; its end clears only itself.
          const before = queryClient.getQueryData<CloudSandbox | null>(queryKeys.cloud.thread(sb.threadId));
          // A save or the push at the end of a turn is over: the copy that goes back to a device may be another one now.
          if (before && (before.savedAt !== sb.savedAt || before.failure !== sb.failure || (before.busy && !sb.busy))) {
            void queryClient.invalidateQueries({ queryKey: queryKeys.cloud.threadChanges(sb.threadId) });
          }
          queryClient.setQueryData<CloudSandbox | null>(queryKeys.cloud.thread(sb.threadId), (prev) => {
            const next = nextThreadSandbox(prev, sb);
            return next && next !== prev ? keepSharedThreads(prev, next) : next;
          });
          queryClient.setQueryData<CloudThreadUsage>(queryKeys.cloud.threadUsage(sb.threadId), (prev) => {
            if (!prev) return prev;
            const latest = prev.latest;
            if (latest && latest.id !== sb.id && Date.parse(sb.requestedAt) < Date.parse(latest.requestedAt)) return prev;
            return { ...prev, latest: keepSharedThreads(latest, sb) };
          });
          void queryClient.invalidateQueries({ queryKey: queryKeys.cloud.threadUsage(sb.threadId) });
          // A new use can be the first one of another thread, and this event doesn't say whose it is.
          if (before && (wasSharedSandbox(before) || (before.id === sb.id && before.useCount !== sb.useCount))) void queryClient.invalidateQueries({ queryKey: queryKeys.cloud.thread(sb.threadId) });
        }
        // Another thread still shows it: it can have moved out, and this event names only the one it belongs to now.
        void queryClient.invalidateQueries({
          queryKey: ["cloud", "thread"],
          predicate: ({ queryKey: [, , thread], state }) => thread !== sb.threadId && (state.data as CloudSandbox | null | undefined)?.id === sb.id,
        });
        void queryClient.invalidateQueries({ queryKey: queryKeys.cloud.detail(sb.id) });
        void queryClient.invalidateQueries({ queryKey: queryKeys.cloud.adminSandbox(sb.id) });
      } else if (event.threadId) {
        void queryClient.invalidateQueries({ queryKey: queryKeys.cloud.thread(event.threadId) });
        void queryClient.invalidateQueries({ queryKey: queryKeys.cloud.threadUsage(event.threadId) });
      }
      void queryClient.invalidateQueries({ queryKey: queryKeys.cloud.lists() });
      void queryClient.invalidateQueries({ queryKey: queryKeys.cloud.memory() });
      invalidateSharedContextWorkspaceEvent(queryClient, { type: "sandbox_preview.updated", threadId: sb?.threadId ?? event.threadId });
      void queryClient.invalidateQueries({ queryKey: ["cloud", "admin-sandboxes"] });
      void queryClient.invalidateQueries({ queryKey: queryKeys.cloud.config() });
      return true;
    }

    case "cloud_service.updated": {
      const svc = event.cloudService;
      if (svc) {
        queryClient.setQueryData<CloudAdminOverview>(queryKeys.cloud.admin(), (prev) =>
          prev
            ? {
                ...prev,
                providers: prev.providers.map((p) => ({
                  ...p,
                  services: p.services.map((item) => (item.id === svc.id ? svc : item)),
                })),
              }
            : prev,
        );
      } else {
        void queryClient.invalidateQueries({ queryKey: queryKeys.cloud.admin() });
      }
      void queryClient.invalidateQueries({ queryKey: queryKeys.cloud.config() });
      return true;
    }

    case "cloud_snapshot.updated": {
      // Snapshots are shared by every project on the repo: patch each project's list.
      const snap = event.cloudSnapshot;
      for (const projectId of event.projectIds ?? []) {
        queryClient.setQueryData<CloudProjectSnapshots>(queryKeys.cloud.snapshots(projectId), (prev) => {
          if (!prev || !snap) return prev;
          const rest = prev.snapshots.filter((item) => item.id !== snap.id);
          if (event.deleted) return { ...prev, snapshots: rest };
          const idx = prev.snapshots.findIndex((item) => item.id === snap.id);
          const snapshots =
            idx >= 0 ? prev.snapshots.map((item) => (item.id === snap.id ? snap : item)) : [...rest, snap];
          snapshots.sort((a, b) => Number(b.isDefaultBranch) - Number(a.isDefaultBranch) || a.branch.localeCompare(b.branch));
          return { ...prev, snapshots };
        });
        if (snap) void queryClient.invalidateQueries({ queryKey: queryKeys.cloud.snapshotLog(projectId, snap.id) });
      }
      return true;
    }

    default:
      return false;
  }
}
