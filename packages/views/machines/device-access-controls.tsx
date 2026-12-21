import * as React from "react";
import { Check, Globe, LockKeyhole, Users } from "lucide-react";
import { useAuthMe, useCanChangeWorkspaceConfig, type PairedDevice } from "@ton618/core";
import { Pressable, SegmentedControl, SegmentedControlItem, SettingsCard, cn } from "@ton618/ui";
import { DeviceMemberPicker } from "./device-member-picker";

export type DeviceAccess = PairedDevice["access"];
export type DeviceSharing = { access: DeviceAccess; memberUserIds?: string[] };
export const PERSONAL: DeviceSharing = { access: "personal" };

export function currentSharingDraft(
  device: Pick<PairedDevice, "sharingVersion">,
  draft: (DeviceSharing & { sharingVersion?: number }) | undefined,
) {
  return draft?.sharingVersion === device.sharingVersion ? draft : undefined;
}

// Mounted inside Add Device. Every method, including the SSH command fallback,
// gets the exact same list without putting invitation state in a global store.
export const DeviceInvites = React.createContext<string[] | undefined>(undefined);

export function useCanShareDevices(): boolean {
  return useCanChangeWorkspaceConfig().canChange;
}

export function isPersonalDevice(device: Pick<PairedDevice, "access" | "kind">) {
  return device.kind !== "pool" && device.access === "personal";
}

export function useCanManageDevice(device: Pick<PairedDevice, "access" | "kind" | "ownerUserId">) {
  const { data } = useAuthMe();
  const admin = useCanShareDevices();
  return isPersonalDevice(device) ? Boolean(data?.userId && device.ownerUserId === data.userId) : admin;
}

/** One line under the scope: who can use the device with this choice. */
export function scopeCaption(access: DeviceAccess): string {
  if (access === "personal") return "Only you";
  return access === "selected" ? "People you choose" : "Everyone in the workspace";
}

/** Personal | Workspace: the Capy segmented track with a raised card segment. */
export function DeviceScopeTrack({
  value,
  onChange,
}: {
  value: DeviceSharing;
  onChange: (next: DeviceSharing) => void;
}): React.JSX.Element {
  const personal = value.access === "personal";
  const item =
    "h-full rounded-[5px] px-3 data-[active]:dark:shadow-[var(--sh-plate),inset_0_1px_0_rgb(255_255_255/0.04)]";
  return (
    <SegmentedControl
      aria-label="Device scope"
      className="h-8 rounded-[7px] border-[0.5px] border-border-1 bg-secondary/75 p-[2px]"
    >
      <SegmentedControlItem active={personal} className={item} onClick={() => onChange(PERSONAL)}>
        <LockKeyhole /> Personal
      </SegmentedControlItem>
      <SegmentedControlItem
        active={!personal}
        className={item}
        onClick={() => personal && onChange({ access: "shared" })}
      >
        <Users /> Workspace
      </SegmentedControlItem>
    </SegmentedControl>
  );
}

const AUDIENCE = {
  shared: { icon: Globe, title: "Everyone in workspace", hint: "Every current member can run threads on it." },
  selected: { icon: Users, title: "Specific people", hint: "Only the people you invite, plus admins." },
} as const;

/**
 * Everyone in workspace | Specific people, as divided radio rows inside a card, with the
 * member picker under Specific people. The rows carry a checkmark, never a grey bar.
 */
export function DeviceAudienceRows({
  value,
  onChange,
}: {
  value: DeviceSharing;
  onChange: (next: DeviceSharing) => void;
}): React.JSX.Element {
  return (
    <>
      <div role="radiogroup" aria-label="Workspace visibility" className="flex flex-col p-1.5">
        {(["shared", "selected"] as const).map((access) => {
          const active = value.access === access;
          const { icon: Icon, title, hint } = AUDIENCE[access];
          return (
            <Pressable
              key={access}
              role="radio"
              aria-checked={active}
              onClick={() =>
                !active && onChange(access === "selected" ? { access, memberUserIds: [] } : { access })
              }
              className="flex min-h-12 w-full items-center gap-3 rounded-[6px] px-2.5 py-2 text-left transition-colors duration-100 hover:bg-row-hover focus-visible:bg-row-hover"
            >
              <Icon
                aria-hidden
                className={cn("size-4 shrink-0", active ? "text-foreground" : "text-muted-foreground-2")}
                strokeWidth={1.6}
              />
              <span className="flex min-w-0 flex-1 flex-col gap-0.5">
                <span className={cn("text-label", active ? "font-medium text-foreground" : "text-foreground/90")}>
                  {title}
                </span>
                <span className="text-caption text-muted-foreground-2">{hint}</span>
              </span>
              <Check
                aria-hidden
                className={cn(
                  "size-4 shrink-0 text-foreground transition-opacity duration-150",
                  active ? "opacity-100" : "opacity-0",
                )}
                strokeWidth={2}
              />
            </Pressable>
          );
        })}
      </div>
      {value.access === "selected" && (
        <DeviceMemberPicker
          ids={value.memberUserIds ?? []}
          onChange={(memberUserIds) => onChange({ access: "selected", memberUserIds })}
        />
      )}
    </>
  );
}

/**
 * Scope for Add a device and the pairing dialogs: the track with a caption, then the audience
 * card once the device is shared. The settings drawer composes the same parts inside one card.
 */
export function DeviceScope({
  value,
  onChange,
  allowPersonal = true,
}: {
  value: DeviceSharing;
  onChange: (next: DeviceSharing) => void;
  allowPersonal?: boolean;
}) {
  const personal = value.access === "personal";
  return (
    <div className="flex min-w-0 flex-col gap-2.5 text-caption">
      {allowPersonal && (
        <div className="flex flex-wrap items-center gap-2.5">
          <DeviceScopeTrack value={value} onChange={onChange} />
          <span className="text-muted-foreground-2">{scopeCaption(value.access)}</span>
        </div>
      )}
      {!personal && (
        <SettingsCard className="divide-y-[0.5px]">
          <DeviceAudienceRows value={value} onChange={onChange} />
        </SettingsCard>
      )}
    </div>
  );
}
