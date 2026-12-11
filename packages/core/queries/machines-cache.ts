/**
 * Pure cache reducers for cloud machines, devices and prebuilds. The workspace event
 * handler and the mutation hooks share them so a WS frame and an HTTP response that
 * describe the same change land in the cache the same way.
 */
import type {
  DevicePairing,
  MachineDetail,
  Prebuild,
} from "../protocol/machines";

/**
 * A machine as cached by the UI: the server's detail plus the absolute moment the idle
 * timer runs out. `sleepsInSeconds` is relative to when the server answered, so it is
 * pinned to a wall-clock deadline the moment it arrives; a countdown then never jumps
 * back when an unrelated row in the same list updates.
 */
export interface MachineView extends MachineDetail {
  /** Client-only: epoch ms when an idle machine goes to sleep (null/undefined: not idle). */
  sleepsAtMs?: number | null;
  /** Client-only: placeholder inserted by `useCreateMachine` until the server answers. */
  optimistic?: boolean;
}

export function ingestMachine(
  machine: MachineDetail,
  nowMs: number = Date.now(),
): MachineView {
  const secs = machine.sleepsInSeconds;
  return {
    ...machine,
    sleepsAtMs:
      typeof secs === "number" && Number.isFinite(secs)
        ? nowMs + Math.max(0, secs) * 1000
        : null,
  };
}

/** Accepts both full details and the occasional empty 204 from an action route. */
export function isMachineDetail(value: unknown): value is MachineDetail {
  return Boolean(
    value &&
      typeof value === "object" &&
      typeof (value as MachineDetail).id === "string" &&
      typeof (value as MachineDetail).state === "string",
  );
}

/**
 * Merge `next` into an existing cached machine. List rows omit instances, checkpoints and
 * metrics, so a lighter payload never wipes what the detail view already loaded.
 */
export function mergeMachine(
  prev: MachineView | undefined,
  next: MachineView,
): MachineView {
  if (!prev) return next;
  // Spread `next` (not `{ ...prev, ...next }`) so server-cleared `omitempty` fields
  // (`error`, `stateReason`, `keepAwakeUntil`, `sleptAt`, ...) disappear immediately,
  // while preserving detail-only fields omitted from list rows.
  return {
    ...next,
    instances: next.instances ?? prev.instances,
    checkpoints: next.checkpoints ?? prev.checkpoints,
    latestMetrics: next.latestMetrics ?? prev.latestMetrics,
    threadIds: next.threadIds ?? prev.threadIds,
    optimistic: undefined,
  };
}

/**
 * Upsert into a machine list. Rows keep their position (stable ordering); a new machine is
 * appended. `projectId` scopes a filtered list (`?projectId=`): rows of other projects are
 * left out, and a row that moved away from the project is dropped.
 */
export function upsertMachineInList(
  list: readonly MachineView[] | undefined,
  machine: MachineView,
  projectId?: string,
): MachineView[] | undefined {
  if (!Array.isArray(list)) return list as undefined;
  const belongs = !projectId || machine.projectId === projectId;
  const idx = list.findIndex((m) => m.id === machine.id);
  if (idx === -1) {
    return belongs ? [...list, machine] : (list as MachineView[]);
  }
  if (!belongs || machine.state === "deleted") {
    return list.filter((m) => m.id !== machine.id);
  }
  const copy = [...list];
  copy[idx] = mergeMachine(copy[idx], machine);
  return copy;
}

export function removeMachineFromList(
  list: readonly MachineView[] | undefined,
  machineId: string,
): MachineView[] | undefined {
  if (!Array.isArray(list)) return list as undefined;
  if (!list.some((m) => m.id === machineId)) return list as MachineView[];
  return list.filter((m) => m.id !== machineId);
}

/** Swap an optimistic placeholder for the server's row (or drop it when the row is already in). */
export function replaceOptimisticMachine(
  list: readonly MachineView[] | undefined,
  placeholderId: string,
  machine: MachineView | null,
): MachineView[] | undefined {
  if (!Array.isArray(list)) return list as undefined;
  const without = list.filter((m) => m.id !== placeholderId);
  if (!machine) return without;
  const placeholderIdx = list.findIndex((m) => m.id === placeholderId);
  if (without.some((m) => m.id === machine.id)) {
    return upsertMachineInList(without, machine);
  }
  const copy = [...without];
  copy.splice(placeholderIdx === -1 ? copy.length : placeholderIdx, 0, machine);
  return copy;
}

/** Prebuild history is newest first; a prebuild that changes keeps its place. */
export function upsertPrebuildInList(
  list: readonly Prebuild[] | undefined,
  prebuild: Prebuild,
): Prebuild[] | undefined {
  if (!Array.isArray(list)) return list as undefined;
  const idx = list.findIndex((p) => p.id === prebuild.id);
  if (idx === -1) {
    // A newly current prebuild supersedes the old one for the same tier.
    const demoted = prebuild.isCurrent
      ? list.map((p) =>
          p.isCurrent && p.sizeTier === prebuild.sizeTier && p.provider === prebuild.provider
            ? { ...p, isCurrent: false }
            : p,
        )
      : list;
    return [prebuild, ...demoted];
  }
  const copy = [...list];
  copy[idx] = mergePrebuild(copy[idx], prebuild);
  return copy;
}

/** Event payloads usually omit the build log; keep the one already loaded. */
export function mergePrebuild(
  prev: Prebuild | undefined,
  next: Prebuild,
): Prebuild {
  if (!prev) return next;
  return { ...prev, ...next, log: next.log ?? prev.log };
}

/** Pending pairing requests only: anything decided or expired leaves the list. */
export function applyPairingToList(
  list: readonly DevicePairing[] | undefined,
  pairing: DevicePairing,
): DevicePairing[] | undefined {
  if (!Array.isArray(list)) return list as undefined;
  const without = list.filter((p) => p.id !== pairing.id);
  if (pairing.status !== "pending") return without;
  const idx = list.findIndex((p) => p.id === pairing.id);
  if (idx === -1) return [...without, pairing];
  const copy = [...list];
  copy[idx] = pairing;
  return copy;
}
