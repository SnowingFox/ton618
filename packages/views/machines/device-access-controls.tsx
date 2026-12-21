import * as React from "react";
import { Check, Globe, LockKeyhole, Plus, Search, Users, X } from "lucide-react";
import { useAuthMe, useCanChangeWorkspaceConfig, useWorkspaceMembers, type PairedDevice } from "@ton618/core";
import { Button, Input, Pressable, SegmentedControl, SegmentedControlItem, Skeleton, cn } from "@ton618/ui";
import { PersonAvatar } from "../automations/person-avatar";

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
    <div className="flex min-w-0 flex-col gap-3 text-caption">
      {allowPersonal && (
        <div className="flex flex-wrap items-center gap-2.5">
          <SegmentedControl aria-label="Device scope">
            <SegmentedControlItem active={personal} onClick={() => onChange(PERSONAL)}>
              <LockKeyhole /> Personal
            </SegmentedControlItem>
            <SegmentedControlItem active={!personal} onClick={() => personal && onChange({ access: "shared" })}>
              <Users /> Workspace
            </SegmentedControlItem>
          </SegmentedControl>
          {personal && <span className="text-muted-foreground-2">Only you</span>}
        </div>
      )}
      {!personal && (
        <div className="flex flex-col gap-1" role="group" aria-label="Workspace visibility">
          {(["shared", "selected"] as const).map((access) => {
            const active = value.access === access;
            const Icon = access === "selected" ? Users : Globe;
            return (
              <Pressable
                key={access}
                aria-pressed={active}
                onClick={() =>
                  !active && onChange(access === "selected" ? { access, memberUserIds: [] } : { access })
                }
                className={cn(
                  "flex h-8 items-center gap-2 rounded-md px-2 hover:bg-section",
                  active && "bg-section",
                )}
              >
                <Icon className="size-3.5 text-muted-foreground-1" />
                {access === "selected" ? "Specific people" : "Everyone in workspace"}
                {active && <Check className="ml-auto size-3.5" />}
              </Pressable>
            );
          })}
        </div>
      )}
      {value.access === "selected" && (
        <DeviceMemberPicker
          ids={value.memberUserIds ?? []}
          onChange={(memberUserIds) => onChange({ access: "selected", memberUserIds })}
        />
      )}
    </div>
  );
}

function DeviceMemberPicker({ ids, onChange }: { ids: string[]; onChange: (ids: string[]) => void }) {
  const { data: me } = useAuthMe();
  const members = useWorkspaceMembers(me?.activeWorkspaceId || me?.workspaceId);
  const [search, setSearch] = React.useState("");
  const query = search.trim().toLowerCase();
  const selected = new Set(ids);
  const rows = (members.data ?? [])
    .filter(
      (m) =>
        (m.role === "member" || selected.has(m.userId)) &&
        (!query || [m.name, m.email].some((field) => field.toLowerCase().includes(query))),
    )
    .sort((a, b) => Number(selected.has(b.userId)) - Number(selected.has(a.userId)));
  return (
    <div className="flex min-w-0 flex-col gap-2">
      <div className="relative">
        <Search className="pointer-events-none absolute top-2 left-2.5 size-3.5 text-muted-foreground-2" />
        <Input
          type="search"
          aria-label="Search workspace members"
          placeholder="Search by name or email"
          value={search}
          onChange={(e) => setSearch(e.target.value)}
          className="h-8 pl-8 text-caption"
        />
      </div>
      <div className="max-h-50 overflow-y-auto">
        {members.isLoading ? (
          <Skeleton className="h-9 w-full" />
        ) : members.isError ? (
          <Button variant="ghost" size="sm" onClick={() => void members.refetch()}>
            Retry loading members
          </Button>
        ) : rows.length === 0 ? (
          <p className="p-2 text-muted-foreground-2">{query ? "No matches" : "No other members to invite"}</p>
        ) : (
          rows.map((m) => {
            const included = selected.has(m.userId);
            const name = m.name || m.email;
            return (
              <Pressable
                key={m.userId}
                aria-label={`${included ? "Remove" : "Add"} ${name}`}
                onClick={() => {
                  onChange(included ? ids.filter((id) => id !== m.userId) : [...ids, m.userId]);
                  if (!included) setSearch("");
                }}
                className="flex h-10 w-full items-center gap-2.5 rounded-md px-2 text-left hover:bg-section"
              >
                <PersonAvatar size={23} url={m.avatarUrl} seed={m.userId} />
                <span className="min-w-0 flex-1 truncate">{name}</span>
                <span className="min-w-0 truncate text-muted-foreground-2">
                  {included ? "Invited" : m.name && m.email}
                </span>
                {included ? (
                  <X className="size-3.5 shrink-0" />
                ) : (
                  <Plus className="size-3.5 shrink-0 text-muted-foreground-2" />
                )}
              </Pressable>
            );
          })
        )}
      </div>
      <p className="text-caption text-muted-foreground-2">Workspace owners and admins always have access.</p>
    </div>
  );
}
