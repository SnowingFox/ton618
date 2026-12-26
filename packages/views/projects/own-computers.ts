import { useAuthMe, useBootstrap, useDevices, useTargets, type ExecutionTarget, type PairedDevice } from "@ton618/core";
import { isMachineTarget } from "../devboxes/devbox-utils";

/** The computer that the server itself runs on (db.DefaultLocalTargetID). */
const EMBEDDED_TARGET = "local-target";

/**
 * The computers on which this person may add a folder: their own (TON-537). On somebody else's, Git would work with the sign-in
 * of its owner. A computer whose device isn't in the list (yet) is nobody's here: a shared one can come before its device does.
 * `embedded`: the server is somebody's local one, so the computer it runs on is theirs. It is no paired device.
 */
export function ownComputers(targets: readonly ExecutionTarget[], devices: readonly PairedDevice[], userId: string | undefined, embedded: boolean): ExecutionTarget[] {
  const byNode = new Map(devices.map((d) => [d.nodeId, d]));
  return targets
    .filter((t) => {
      if (isMachineTarget(t)) return false;
      const device = byNode.get(t.nodeId);
      if (!device) return embedded && t.id === EMBEDDED_TARGET;
      return !device.revokedAt && device.kind !== "pool" && Boolean(userId) && device.ownerUserId === userId;
    })
    .sort((a, b) => Number(b.status === "online") - Number(a.status === "online") || Number(Boolean(b.isDefault)) - Number(Boolean(a.isDefault)) || a.name.localeCompare(b.name));
}

/** The others that the server lets this person use: the workspace's, and those that somebody shares with them. */
export function sharedComputers(targets: readonly ExecutionTarget[], devices: readonly PairedDevice[], own: readonly ExecutionTarget[]): ExecutionTarget[] {
  const gone = new Set(devices.filter((d) => d.revokedAt || d.kind === "pool").map((d) => d.nodeId));
  return targets
    .filter((t) => !isMachineTarget(t) && (t.kind === "local" || t.kind === "ssh") && !gone.has(t.nodeId) && !own.some((o) => o.id === t.id))
    .sort((a, b) => Number(b.status === "online") - Number(a.status === "online") || a.name.localeCompare(b.name));
}

/** `shared`: the other computers that the person may use. For an explicit choice only. */
export function useOwnComputers(): { computers: ExecutionTarget[]; shared: ExecutionTarget[]; loading: boolean; failed: boolean; retry: () => void } {
  const targets = useTargets();
  const devices = useDevices({ staleTime: 30_000 });
  const me = useAuthMe();
  const bootstrap = useBootstrap();
  const reads = [targets, devices, me, bootstrap];
  const failed = reads.some((r) => r.isError && !r.data); // what was read before still counts
  const known = targets.data && devices.data && me.data && bootstrap.data;
  const computers = known ? ownComputers(targets.data, devices.data, me.data.userId, bootstrap.data.authMode !== "jwt") : [];
  return {
    computers,
    shared: known ? sharedComputers(targets.data, devices.data, computers) : [],
    loading: !failed && reads.some((r) => !r.data),
    failed,
    retry: () => reads.forEach((r) => void (r.data || r.refetch())),
  };
}
