import * as React from "react";
import { DriveOverviewCard } from "../drive";
import { MemoryOverviewCard } from "../memory";

export interface BotSharedContextCardsProps {
  botId: string;
  hideDrive?: boolean;
  onOpenDrive?: (path?: string) => void;
  onOpenTab?: (tab: "integrations" | "flows" | "drive" | "memory") => void;
}

/** Shared context cards on Captain and Workstream Overview: Captain Drive (TON-222) and Memory (TON-245). */
export function BotSharedContextCards({
  botId,
  hideDrive = false,
  onOpenDrive,
  onOpenTab,
}: BotSharedContextCardsProps): React.JSX.Element {
  return (
    <>
      {!hideDrive && (
        <DriveOverviewCard
          captainId={botId}
          onOpenDrive={() => (onOpenDrive ? onOpenDrive() : onOpenTab?.("drive"))}
          onOpenFile={(path) => (onOpenDrive ? onOpenDrive(path) : onOpenTab?.("drive"))}
        />
      )}
      <MemoryOverviewCard
        captainId={botId}
        onOpenMemory={() => onOpenTab?.("memory")}
      />
    </>
  );
}
