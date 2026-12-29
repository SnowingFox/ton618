import * as React from "react";
import { History } from "lucide-react";
import { type DriveEntry, type DriveEntryVersion } from "@ton618/core";
import {
  Button,
  Popover,
  PopoverContent,
  PopoverHeader,
  PopoverTitle,
  PopoverTrigger,
  cn,
} from "@ton618/ui";
import { DriveVersionList } from "./drive-version-list";

export interface VersionHistoryPopoverProps {
  captainId: string;
  entry: DriveEntry;
  versions: DriveEntryVersion[];
  activeVersion: number | null;
  canEdit: boolean;
  onSelectVersion: (version: number | null) => void;
  onRestoreVersion: (version: number) => void;
  restoring: boolean;
}

/**
 * Drive file version history popover (TON-222 / UI-REVIEW B):
 * a quiet button with the version that is shown, and the list behind it.
 */
export function VersionHistoryPopover({
  captainId,
  entry,
  versions,
  activeVersion,
  canEdit,
  onSelectVersion,
  onRestoreVersion,
  restoring,
}: VersionHistoryPopoverProps): React.JSX.Element {
  const [open, setOpen] = React.useState(false);
  const shownVersion = activeVersion ?? entry.version;

  return (
    <Popover open={open} onOpenChange={setOpen}>
      <PopoverTrigger
        render={
          <Button
            type="button"
            variant={activeVersion !== null ? "soft" : "ghost"}
            size="xs"
            data-slot="drive-version-trigger"
            title="Version history"
            className={cn(
              "h-7 gap-1 px-1.5 text-[11.5px] font-normal tabular-nums [&_svg:not([class*='size-'])]:size-3",
              activeVersion !== null
                ? "text-foreground"
                : "text-muted-foreground-1 hover:text-foreground",
            )}
          />
        }
      >
        <History aria-hidden="true" />
        <span>v{shownVersion}</span>
      </PopoverTrigger>
      <PopoverContent align="end" className="w-80 p-2" data-slot="drive-version-popover">
        <PopoverHeader className="flex flex-row items-center justify-between px-1 pb-1">
          <PopoverTitle className="text-caption font-medium text-foreground">
            Version history
          </PopoverTitle>
          <span className="text-micro text-muted-foreground-3 tabular-nums">
            {versions.length} {versions.length === 1 ? "revision" : "revisions"}
          </span>
        </PopoverHeader>
        <DriveVersionList
          captainId={captainId}
          entry={entry}
          versions={versions}
          activeVersion={activeVersion}
          canEdit={canEdit}
          onSelectVersion={(version) => { onSelectVersion(version); setOpen(false); }}
          onRestoreVersion={(version) => { onRestoreVersion(version); setOpen(false); }}
          restoring={restoring}
        />
      </PopoverContent>
    </Popover>
  );
}
