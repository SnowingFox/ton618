import type * as React from "react";
import type { MachineDetail, MachineProviderId } from "@galaxia/core";
import { cn } from "@galaxia/ui";
import { machineStatusMeta, providerLabel } from "./machine-model";

type StatusInput = Pick<
  MachineDetail,
  "displayStatus" | "state" | "activeLeases" | "generation"
>;

export function MachineStatusDot({
  machine,
  className,
}: {
  machine: StatusInput;
  className?: string;
}): React.JSX.Element {
  const meta = machineStatusMeta(machine);
  return (
    <span
      data-slot="machine-status-dot"
      aria-label={meta.label}
      title={meta.description}
      className={cn("size-1.5 shrink-0 rounded-full", meta.dotClass, className)}
    />
  );
}

/** Dot + label ("● Sleeping"). The label slot has a fixed min width so rows line up. */
export function MachineStatusLabel({
  machine,
  className,
}: {
  machine: StatusInput;
  className?: string;
}): React.JSX.Element {
  const meta = machineStatusMeta(machine);
  return (
    <span
      data-slot="machine-status"
      title={meta.description}
      className={cn(
        "inline-flex shrink-0 items-center gap-1.5 text-caption",
        meta.tone === "error" ? "text-destructive" : "text-muted-foreground-1",
        className,
      )}
    >
      <span
        aria-hidden="true"
        className={cn("size-1.5 shrink-0 rounded-full", meta.dotClass)}
      />
      <span>{meta.label}</span>
    </span>
  );
}

export function ProviderBadge({
  provider,
  className,
}: {
  provider: MachineProviderId | string;
  className?: string;
}): React.JSX.Element {
  return (
    <span
      data-slot="machine-provider"
      className={cn(
        "inline-flex h-[18px] shrink-0 items-center rounded-full border-[0.5px] border-border-2 px-1.5 text-micro leading-none font-medium text-muted-foreground-1",
        className,
      )}
    >
      {providerLabel(provider)}
    </span>
  );
}

/**
 * Zero-width invisible text in the given typography: gives a skeleton line the exact line
 * box of the text it stands in for, so the loaded row has the same height.
 */
export function LineStrut({ className }: { className?: string }): React.JSX.Element {
  return (
    <span aria-hidden="true" className={cn("invisible inline-block w-0 overflow-hidden", className)}>
      x
    </span>
  );
}
