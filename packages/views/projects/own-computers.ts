import { useAuthMe, useDevices, useTargets, type ExecutionTarget, type PairedDevice } from "@ton618/core";
import { isMachineTarget } from "../devboxes/devbox-utils";

/**
 * The computers on which this person may add a folder: their own (TON-537). On somebody else's, Git would work with the sign-in
 * of its owner. The computer that a local server runs on is no paired device, and only its person uses it.
 */
export function ownComputers(targets: readonly ExecutionTarget[], devices: readonly PairedDevice[], userId: string | undefined): ExecutionTarget[] {
  const byNode = new Map(devices.map((d) => [d.nodeId, d]));
  return targets
    .filter((t) => {
      if (isMachineTarget(t)) return false;
      const device = byNode.get(t.nodeId);
      if (!device) return t.kind === "local";
      return !device.revokedAt && device.kind !== "pool" && Boolean(userId) && device.ownerUserId === userId;
    })
    .sort((a, b) => Number(b.status === "online") - Number(a.status === "online") || Number(Boolean(b.isDefault)) - Number(Boolean(a.isDefault)) || a.name.localeCompare(b.name));
}

export function useOwnComputers(): { computers: ExecutionTarget[]; loading: boolean; failed: boolean; retry: () => void } {
  const targets = useTargets();
  const devices = useDevices({ staleTime: 30_000 });
  const me = useAuthMe();
  return {
    computers: targets.data && devices.data && me.data ? ownComputers(targets.data, devices.data, me.data.userId) : [],
    loading: targets.isPending || devices.isPending || me.isPending,
    failed: targets.isError || devices.isError,
    retry: () => {
      void targets.refetch();
      void devices.refetch();
    },
  };
}
