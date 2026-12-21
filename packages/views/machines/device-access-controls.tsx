import * as React from "react";
import { useAuthMe, type PairedDevice } from "@ton618/core";
import { SegmentedControl, SegmentedControlItem } from "@ton618/ui";

export type DeviceAccess = PairedDevice["access"];

export const ACCESS_HELP = "Personal: only you. Shared: everyone in the workspace.";

export const SCOPE_HINT: Record<DeviceAccess, string> = {
  personal: "Only you can use it.",
  shared: "Everyone in the workspace can use it.",
};

export function AccessToggle({
  value,
  onChange,
  disabled,
  sharedDisabled,
  size = "sm",
}: {
  value: DeviceAccess;
  onChange: (next: DeviceAccess) => void;
  disabled?: boolean;
  /** Members can't share devices (the server refuses); admins can. */
  sharedDisabled?: boolean;
  size?: "sm" | "md";
}): React.JSX.Element {
  return (
    <SegmentedControl aria-label="Access">
      {(
        [
          { id: "personal", label: "Personal" },
          { id: "shared", label: "Shared" },
        ] as const
      ).map((opt) => (
        <SegmentedControlItem
          key={opt.id}
          size={size === "sm" ? "sm" : "default"}
          active={value === opt.id}
          disabled={disabled || (opt.id === "shared" && sharedDisabled && value !== "shared")}
          title={
            opt.id === "shared" && sharedDisabled && value !== "shared"
              ? "Only admins can share devices"
              : undefined
          }
          onClick={() => value !== opt.id && onChange(opt.id)}
        >
          {opt.label}
        </SegmentedControlItem>
      ))}
    </SegmentedControl>
  );
}

/** Whether the caller may manage this device (rename, revoke, update): its owner when it is
 * personal, else admins and whoever added it. Mirrors canManageDevice on the server. */
export function useCanManageDevice(
  device: Pick<PairedDevice, "access" | "kind" | "ownerUserId">,
): boolean {
  const me = useAuthMe();
  const isAdmin = useCanShareDevices();
  const data = me.data;
  if (!data) return false;
  if (data.kind === "local_owner") return true;
  const personal = device.kind !== "pool" && device.access !== "shared" && Boolean(device.ownerUserId);
  const mine = Boolean(data.userId) && device.ownerUserId === data.userId;
  return personal ? mine : isAdmin || mine;
}

/** Whether the caller may share devices (admins, owners, the local owner). */
export function useCanShareDevices(): boolean {
  const me = useAuthMe();
  const data = me.data;
  if (!data) return false;
  if (data.kind === "local_owner") return true;
  const wsId = data.activeWorkspaceId || data.workspaceId;
  const role = data.workspaces?.find((w) => w.id === wsId)?.role ?? data.role;
  return role === "owner" || role === "admin";
}
