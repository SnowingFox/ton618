import * as React from "react";
import { useWorkstream, type WorkstreamDetail } from "@ton618/core";
import { Skeleton } from "@ton618/ui";

/**
 * Workstream Overview header (TON-228 / TON-240 / TON-242):
 * People live in `WorkstreamHeaderPeople`, and Lark group binding lives in the header `⋯` menu
 * (backed by the workspace-level Lark bot on the Workstreams page). Overview keeps only work
 * sections (and Drive when embedded via `includeDrive`).
 */

export type WorkstreamDriveCard = React.ComponentType<{
  captainId: string;
  onOpenDrive?: () => void;
  className?: string;
}>;
let driveCard: WorkstreamDriveCard | null = null;
export function registerWorkstreamDriveCard(card: WorkstreamDriveCard | null): void {
  driveCard = card;
}

/** Retained as a no-op seam for backwards compatibility; Chat group no longer renders in Overview. */
export type WorkstreamChatCard = React.ComponentType<{
  workstream: WorkstreamDetail;
  className?: string;
}>;
export function registerWorkstreamChatCard(_card: WorkstreamChatCard | null): void {
  // Chat group moved out of Workstream Overview into the header ⋯ menu (TON-242).
}

export function WorkstreamOverviewHeader({
  workstreamId,
  onOpenDrive,
  includeDrive = true,
}: {
  workstreamId: string;
  onOpenDrive?: () => void;
  includeDrive?: boolean;
}): React.JSX.Element | null {
  const Drive = driveCard;
  const showDrive = Boolean(includeDrive && Drive);
  const query = useWorkstream(workstreamId, { enabled: showDrive, refetchInterval: 20_000 });
  if (!showDrive) return null;
  const ws = query.data;
  if (!ws) {
    return (
      <div data-slot="workstream-overview-loading" aria-hidden="true" className="flex flex-col gap-3">
        <div className="flex flex-col gap-2 rounded-xl border-[0.5px] border-border-1 bg-card px-3 py-2.5">
          <Skeleton className="h-3 w-16 rounded-[3px]" />
          <Skeleton className="h-3.5 w-[72%] rounded-[3px]" />
        </div>
      </div>
    );
  }
  return (
    <div data-slot="workstream-overview" className="flex flex-col gap-3">
      {Drive && <Drive captainId={ws.id} onOpenDrive={onOpenDrive} />}
    </div>
  );
}
