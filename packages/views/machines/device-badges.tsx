/**
 * The small visual vocabulary of the Device settings drawer header and facts (TON-331):
 *
 * - `DeviceKindBadge`: a soft squircle holding the device-kind glyph (Mac, Linux, SSH, Cloud).
 * - `DeviceStatus`: a dot and a quiet word (Online, Offline, Available).
 */
import * as React from "react";
import { Cloud, Laptop, Monitor, Server, SquareTerminal } from "lucide-react";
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
