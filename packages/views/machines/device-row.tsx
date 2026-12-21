import * as React from "react";
import { ChevronRight } from "lucide-react";
import { type ExecutionTarget, type NodeInfo, type PairedDevice } from "@ton618/core";
import { Pressable, Skeleton, cn } from "@ton618/ui";
import { deviceRowView, displayVersion, sshHostAddress } from "./add-device-model";
import { isPersonalDevice } from "./device-access-controls";
import { DeviceKindBadge, DeviceScopePill, DeviceStatus, deviceKindOf, type DeviceKind } from "./device-badges";
import { osLabel } from "./device-pairing";

export function deviceScopeLabel(device: PairedDevice) {
  if (isPersonalDevice(device)) return "Personal";
  if (device.access !== "selected") return "Workspace";
  const count = device.memberCount ?? device.memberUserIds?.length ?? 0;
  if (!count) return "Admins only";
  return count === 1 ? "1 person" : `${count} people`;
}

/** `macOS · v0.2.8`, `SSH · deploy@staging.example.org`: the quiet line beside the name. */
export function deviceSubtitle(device: PairedDevice): string {
  if (device.kind === "ssh") return `SSH · ${sshHostAddress(device.ssh) || device.hostname}`;
  const os = osLabel(device.os).split(" · ")[0];
  return [os, displayVersion(device.version)].filter(Boolean).join(" · ");
}

export function DeviceRow({ device, onOpen }: { device: PairedDevice; onOpen: () => void }) {
  const view = deviceRowView(device, null);
  return (
    <DeviceLine
      kind={deviceKindOf(device)}
      name={device.name}
      status={view.label}
      online={device.online}
      meta={deviceSubtitle(device)}
      scope={deviceScopeLabel(device)}
      onOpen={onOpen}
    />
  );
}

export function LocalRow({
  target,
  node,
  onOpen,
}: {
  target: ExecutionTarget;
  node?: NodeInfo;
  onOpen: () => void;
}) {
  const online = (node?.status ?? target.status) === "online";
  return (
    <DeviceLine
      kind="local"
      online={online}
      name={target.name}
      status={online ? "Online" : "Offline"}
      meta={osLabel(node?.os, node?.arch)}
      scope={node?.embedded ? "This computer" : "Workspace"}
      onOpen={onOpen}
    />
  );
}

/**
 * One device row (Capy list anatomy): squircle kind badge, name with its platform line right
 * beside it, and a tight right cluster of status, scope pill and chevron. Below 640px the
 * platform line drops under the name and the status moves with it.
 */
function DeviceLine({
  name,
  kind,
  online,
  status,
  meta,
  scope,
  onOpen,
}: {
  name: string;
  kind: DeviceKind;
  online: boolean;
  status: string;
  meta: string;
  scope: string;
  onOpen: () => void;
}) {
  return (
    <Pressable
      data-slot="device-row"
      onClick={onOpen}
      className="group flex h-11 w-full min-w-0 items-center gap-2.5 rounded-[6px] px-2.5 text-left transition-colors duration-100 hover:bg-row-hover focus-visible:bg-row-hover max-sm:h-13"
    >
      <DeviceKindBadge kind={kind} />
      <span className="flex min-w-0 flex-1 flex-col gap-0.5 sm:flex-row sm:items-baseline sm:gap-2">
        <span className="min-w-0 shrink truncate text-label font-medium text-foreground">{name}</span>
        <span className="flex min-w-0 items-center gap-1.5 text-caption text-muted-foreground-2">
          <DeviceStatus online={online} label={status} className="sm:hidden" />
          {meta && (
            <>
              <span aria-hidden className="text-muted-foreground-3 sm:hidden">
                ·
              </span>
              <span className="min-w-0 truncate tabular-nums">{meta}</span>
            </>
          )}
        </span>
      </span>
      <span className="flex shrink-0 items-center gap-3">
        <DeviceStatus online={online} label={status} className="w-[72px] max-sm:hidden" />
        <span className="flex justify-end sm:w-[100px]">
          <DeviceScopePill scope={scope} />
        </span>
        <ChevronRight
          className={cn(
            "size-3.5 shrink-0 text-muted-foreground-3 transition-colors duration-100 group-hover:text-muted-foreground-1",
          )}
        />
      </span>
    </Pressable>
  );
}

export function DeviceRowSkeleton() {
  return (
    <div className="flex h-11 items-center gap-2.5 px-2.5 max-sm:h-13" aria-hidden>
      <Skeleton className="size-7 rounded-[7px]" />
      <Skeleton className="h-3.5 w-36" />
      <Skeleton className="hidden h-3 w-24 sm:block" />
      <Skeleton className="ml-auto h-3 w-14 max-sm:hidden" />
      <Skeleton className="h-5 w-[76px] rounded-full" />
      <Skeleton className="size-3.5" />
    </div>
  );
}
