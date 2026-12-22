import * as React from "react";
import { DotGridLoader, TextShimmer, cn } from "@ton618/ui";

/** Shared status copy for interactive cloud machine tabs (Shell + Desktop, UI-REVIEW A8). */
export const MACHINE_STATE_COPY = {
  waking: "Waking machine",
  restoring: "Restoring files",
  connectingShell: "Connecting to shell",
  connectingDesktop: "Connecting to desktop",
} as const;

/** The line for a shell `status` frame: waking, restoring files, or connecting. */
export function shellStageLabel(stage: string | undefined): string {
  if (stage === "waking") return MACHINE_STATE_COPY.waking;
  return stage === "restoring" ? MACHINE_STATE_COPY.restoring : MACHINE_STATE_COPY.connectingShell;
}

export interface MachineConnectingStateProps {
  /** One calm line: "Waking machine", "Connecting to shell", "Connecting to desktop". */
  label: string;
  dataSlot?: string;
  className?: string;
}

/**
 * Shared waking/connecting state for Shell and Desktop tabs (UI-REVIEW A8):
 * pixel DotGridLoader + one line of TextShimmer on the pane surface, no icon tile,
 * no subtitle, no "sandbox" wording.
 */
export function MachineConnectingState({
  label,
  dataSlot = "machine-connecting",
  className,
}: MachineConnectingStateProps): React.JSX.Element {
  return (
    <div
      data-slot={dataSlot}
      className={cn(
        "flex flex-1 flex-col items-center justify-center px-6 text-center",
        className,
      )}
    >
      <div className="flex items-center gap-2 text-[13px] text-muted-foreground-1">
        <DotGridLoader size={11} label={label} className="text-muted-foreground-2" />
        <TextShimmer tone="secondary">{label}</TextShimmer>
      </div>
    </div>
  );
}
