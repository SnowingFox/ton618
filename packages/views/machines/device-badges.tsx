/**
 * The small visual vocabulary shared by the Devices list and the Device settings drawer
 * (TON-331, Capy list anatomy from owner/2026-12-21/issues.html):
 *
 * - `DeviceKindBadge`: a soft squircle holding the device-kind glyph (Mac, Linux, SSH, Cloud).
 * - `DeviceStatus`: a dot and a quiet word (Online, Offline, Available).
 * - `DeviceScopePill`: the 20px hairline pill issues.html uses for row badges.
 */
import * as React from "react";
import { Cloud, Laptop, LockKeyhole, Monitor, Server, SquareTerminal, Users } from "lucide-react";
import type { PairedDevice } from "@ton618/core";
import { cn } from "@ton618/ui";

export type DeviceKind = "mac" | "linux" | "windows" | "ssh" | "cloud" | "local";

const KIND_ICON: Record<DeviceKind, typeof Laptop> = {
  mac: Laptop,
  linux: Server,
  windows: Monitor,
  ssh: SquareTerminal,
  cloud: Cloud,
  local: Monitor,
};

export function deviceKindOf(device: Pick<PairedDevice, "kind" | "os">): DeviceKind {
  if (device.kind === "ssh") return "ssh";
  if (device.os === "linux") return "linux";
  if (device.os === "windows") return "windows";
  return "mac";
}

export function DeviceKindBadge({
  kind,
  size = "md",
  className,
}: {
  kind: DeviceKind;
  size?: "md" | "lg";
  className?: string;
}): React.JSX.Element {
  const Icon = KIND_ICON[kind];
  return (
    <span
      aria-hidden
      data-slot="device-kind-badge"
      className={cn(
        "flex shrink-0 items-center justify-center border-[0.5px] border-border-1 bg-secondary/70 text-muted-foreground-1 dark:bg-secondary/60",
        size === "lg" ? "size-8 rounded-[8px]" : "size-7 rounded-[7px]",
        className,
      )}
    >
      <Icon className={size === "lg" ? "size-4" : "size-[15px]"} strokeWidth={1.6} />
    </span>
  );
}

export function DeviceStatus({
  online,
  label,
  className,
}: {
  online: boolean;
  label: string;
  className?: string;
}): React.JSX.Element {
  return (
    <span
      data-slot="device-status"
      data-online={online ? "" : undefined}
      className={cn("inline-flex shrink-0 items-center gap-1.5 text-caption text-muted-foreground-2", className)}
    >
      <span
        aria-hidden
        className={cn(
          "size-1.5 shrink-0 rounded-full",
          online ? "bg-emerald-500/85 shadow-[0_0_0_2px_color-mix(in_oklch,var(--color-emerald-500)_16%,transparent)]" : "bg-muted-foreground-3/70",
        )}
      />
      <span className={cn("whitespace-nowrap", online && "text-muted-foreground-1")}>{label}</span>
    </span>
  );
}

/** Row and header pill: 20px, hairline, card fill, 11px, like the issues.html badges. */
export function DeviceScopePill({ scope, className }: { scope: string; className?: string }): React.JSX.Element {
  const Icon = scope === "Personal" ? LockKeyhole : scope === "This computer" ? Monitor : Users;
  return (
    <span
      data-slot="device-scope-pill"
      className={cn(
        "inline-flex h-5 shrink-0 items-center gap-1 rounded-full border-[0.5px] border-border-2 bg-card px-2 text-micro whitespace-nowrap text-muted-foreground-1",
        className,
      )}
    >
      <Icon className="-ml-0.5 size-3 text-icon-muted" strokeWidth={1.7} />
      {scope}
    </span>
  );
}
