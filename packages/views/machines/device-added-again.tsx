import * as React from "react";
import type { PairedDevice } from "@ton618/core";
import { cn } from "@ton618/ui";

/** Why a computer that was here before is listed as a new device, and what to do (TON-367). */
export function addedAgainText(device: Pick<PairedDevice, "addedAgain">): string | null {
  const again = device.addedAgain;
  if (!again) return null;
  const projects = "To use its projects here, open Projects and choose Add a machine.";
  return again.reason === "old_daemon"
    ? `Added as a new device: its ton618-daemon was too old to keep the earlier entry. ${again.updateTo ? `Update it to ${again.updateTo} or newer so this doesn't happen again. ` : ""}${projects}`
    : `Added as a new device: it couldn't prove it is the earlier entry. ${projects}`;
}

export function DeviceAddedAgain({
  device,
  className,
}: {
  device: Pick<PairedDevice, "addedAgain">;
  className?: string;
}): React.JSX.Element | null {
  const text = addedAgainText(device);
  return text ? (
    <p data-slot="device-added-again" className={cn("text-caption text-muted-foreground-1", className)}>
      {text}
    </p>
  ) : null;
}
