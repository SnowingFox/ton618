import * as React from "react";
import { ChevronRight, Laptop, LockKeyhole, Monitor, Server, SquareTerminal, Users } from "lucide-react";
import { type ExecutionTarget, type NodeInfo, type PairedDevice } from "@ton618/core";
import { Pressable, Skeleton, cn } from "@ton618/ui";
import { deviceRowView, displayVersion, sshHostAddress } from "./add-device-model";
import { isPersonalDevice } from "./device-access-controls";
import { osLabel } from "./device-pairing";

export function deviceScopeLabel(device: PairedDevice) {
  if (isPersonalDevice(device)) return "Personal";
  if (device.access !== "selected") return "Workspace";
  const count = device.memberCount ?? device.memberUserIds?.length ?? 0;
  if (!count) return "Admins only";
  return count === 1 ? "1 person" : `${count} people`;
}

export function DeviceRow({ device, onOpen }: { device: PairedDevice; onOpen: () => void }) {
  const ssh = device.kind === "ssh";
  const platform = ssh ? sshHostAddress(device.ssh) || device.hostname : osLabel(device.os);
  const view = deviceRowView(device, null);
  return (
    <DeviceLine
      icon={ssh ? SquareTerminal : device.os === "linux" ? Server : Laptop}
      name={device.name}
      status={view.label}
      online={device.online}
      meta={ssh ? `SSH · ${platform}` : [platform, displayVersion(device.version), device.addedAgain && (device.addedAgain.reason === "old_daemon" ? "added again, update its daemon" : "added again")].filter(Boolean).join(" · ")}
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
      icon={Monitor}
      online={online}
      name={target.name}
      status={online ? "Online" : "Offline"}
      meta={osLabel(node?.os, node?.arch)}
      scope={node?.embedded ? "This computer" : "Workspace"}
      onOpen={onOpen}
    />
  );
}

function DeviceLine({
  name,
  icon: Icon,
  online,
  status,
  meta,
  scope,
  onOpen,
}: {
  name: string;
  icon: typeof Laptop;
  online: boolean;
  status: string;
  meta: string;
  scope: string;
  onOpen: () => void;
}) {
  const ScopeIcon = scope === "Personal" ? LockKeyhole : Users;
  return (
    <Pressable
      data-slot="device-row"
      onClick={onOpen}
      className="group flex h-11 w-full min-w-0 items-center gap-2.5 rounded-(--radius-card) px-2.5 text-left text-caption transition-colors hover:bg-section sm:gap-3 sm:px-3"
    >
      <Icon className="size-4 shrink-0 text-muted-foreground-1" strokeWidth={1.65} />
      <span className="flex min-w-0 flex-1 flex-col sm:flex-row sm:items-center sm:gap-3">
        <span className="min-w-0 truncate text-label font-medium sm:w-[clamp(140px,23vw,310px)]">{name}</span>
        <span className="flex min-w-0 items-center gap-1.5 text-muted-foreground-2 sm:w-28">
          <span
            aria-hidden
            className={cn(
              "size-1.5 shrink-0 rounded-full",
              online ? "bg-emerald-500/80" : "bg-muted-foreground-3/65",
            )}
          />
          <span className="truncate">{status}</span>
        </span>
        <span className="hidden min-w-0 flex-1 truncate text-muted-foreground-2 sm:block">{meta}</span>
      </span>
      <span className="inline-flex shrink-0 items-center gap-1.5 text-muted-foreground-2 sm:w-[108px]">
        {scope !== "This computer" && <ScopeIcon className="size-3.5" strokeWidth={1.6} />}
        {scope}
      </span>
      <ChevronRight className="size-3.5 shrink-0 text-muted-foreground-3 group-hover:text-foreground" />
    </Pressable>
  );
}

export function DeviceRowSkeleton() {
  return (
    <div className="flex h-11 items-center gap-3 px-3">
      <Skeleton className="size-4" />
      <Skeleton className="h-3.5 w-32" />
      <Skeleton className="ml-auto h-3 w-20" />
    </div>
  );
}
