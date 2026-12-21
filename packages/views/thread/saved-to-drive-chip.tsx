import { Pressable } from "@ton618/ui";
import * as React from "react";
import { HardDrive } from "lucide-react";
import type { TurnAttachment } from "@ton618/core";

/** Extract unique Captain Drive paths recorded on a message's attachments, preserving order. */
export function collectSavedDrivePaths(
  attachments: readonly TurnAttachment[],
): string[] {
  const seen = new Set<string>();
  const paths: string[] = [];
  for (const att of attachments) {
    const p = att.drivePath?.trim();
    if (!p || seen.has(p)) continue;
    seen.add(p);
    paths.push(p);
  }
  return paths;
}

export interface SavedToDriveChipProps {
  attachments: readonly TurnAttachment[];
  /** Open the Captain Drive tab focused on the saved file. */
  onOpenDrivePath?: (drivePath: string) => void;
}

/**
 * Quiet pill shown under inline attachments that were automatically saved into Captain Drive
 * (`owner/YYYY-MM-DD/<name>`, TON-239). Clicking opens the file in the Captain Drive tab.
 */
export function SavedToDriveChip({
  attachments,
  onOpenDrivePath,
}: SavedToDriveChipProps): React.JSX.Element | null {
  const paths = React.useMemo(
    () => collectSavedDrivePaths(attachments),
    [attachments],
  );
  if (paths.length === 0) return null;

  const label =
    paths.length === 1 ? "Saved to Drive" : `Saved ${paths.length} to Drive`;
  const title =
    paths.length === 1
      ? `Saved to Captain Drive: ${paths[0]}`
      : `Saved to Captain Drive:\n${paths.join("\n")}`;

  const chipClass =
    "inline-flex h-5 max-w-full items-center gap-1 rounded-full border-[0.5px] border-border-1 bg-card/75 px-2 text-[10.5px] font-medium text-muted-foreground-2 [[data-mine=true]_&]:border-white/25 [[data-mine=true]_&]:bg-white/15 [[data-mine=true]_&]:text-chat-bubble-mine-foreground/95";

  if (!onOpenDrivePath) {
    return (
      <div className="mb-1.5 flex flex-wrap items-center gap-1">
        <span data-slot="saved-to-drive-chip" title={title} className={chipClass}>
          <HardDrive className="size-2.5 shrink-0" aria-hidden="true" />
          <span className="truncate">{label}</span>
        </span>
      </div>
    );
  }

  return (
    <div className="mb-1.5 flex flex-wrap items-center gap-1">
      <Pressable
        type="button"
        data-slot="saved-to-drive-chip"
        title={title}
        onClick={(e) => {
          e.stopPropagation();
          onOpenDrivePath(paths[0]!);
        }}
        className={`${chipClass} cursor-pointer outline-none transition-colors hover:border-border-2 hover:bg-card hover:text-foreground focus-visible:ring-1 focus-visible:ring-ring/40 [[data-mine=true]_&]:hover:border-white/35 [[data-mine=true]_&]:hover:bg-white/25 [[data-mine=true]_&]:hover:text-chat-bubble-mine-foreground`}
      >
        <HardDrive className="size-2.5 shrink-0" aria-hidden="true" />
        <span className="truncate">{label}</span>
      </Pressable>
    </div>
  );
}
