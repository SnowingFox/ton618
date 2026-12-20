import * as React from "react";
import { Download, History, RotateCcw } from "lucide-react";
import { useApi, type DriveEntry, type DriveEntryVersion } from "@ton618/core";
import {
  Button,
  Popover,
  PopoverContent,
  PopoverHeader,
  PopoverTitle,
  PopoverTrigger,
  cn,
} from "@ton618/ui";
import { formatRelativeTime } from "../common/format";
import { formatDriveBytes } from "./drive-model";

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
 * lists revisions with author/hash/size and aligns Viewing / Preview, Download, and Restore
 * on one baseline as `@ton618/ui` ghost Buttons.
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
  const api = useApi();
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
              "h-7 gap-1 rounded-[5px] border-[0.5px] px-1.5 font-mono text-[11px] tabular-nums [&_svg:not([class*='size-'])]:size-3",
              activeVersion !== null
                ? "border-border-2 text-foreground"
                : "border-border-1 bg-secondary/50 text-muted-foreground-1 hover:bg-secondary hover:text-foreground",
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
        <div className="flex max-h-72 flex-col gap-0.5 overflow-y-auto">
          {versions.length === 0 ? (
            <p className="px-1.5 py-2 text-caption text-muted-foreground-3">
              No recorded versions yet.
            </p>
          ) : (
            versions.map((ver) => {
              const isLatest = ver.version === entry.version;
              const isViewing = (activeVersion ?? entry.version) === ver.version;
              const downloadHref = api.driveFileUrl(captainId, entry.path, {
                version: ver.version,
                sha: ver.sha256 || undefined,
                download: true,
              });
              return (
                <div
                  key={ver.id}
                  data-slot="drive-version-row"
                  className={cn(
                    "flex flex-col gap-1 rounded-md border-[0.5px] px-2 py-1.5 transition-colors duration-fast ease-out-quint",
                    isViewing
                      ? "border-border-2 bg-secondary/70"
                      : "border-transparent hover:bg-secondary/40",
                  )}
                >
                  <div className="flex items-center gap-1.5">
                    <span className="font-mono text-caption font-medium text-foreground tabular-nums">
                      v{ver.version}
                    </span>
                    {isLatest && (
                      <span className="rounded-[4px] bg-secondary px-1 py-px text-[10px] font-medium text-muted-foreground-1">
                        Current
                      </span>
                    )}
                    <span className="ml-auto text-micro text-muted-foreground-3 tabular-nums">
                      {formatDriveBytes(ver.sizeBytes)}
                    </span>
                  </div>
                  <div className="flex items-center gap-1.5 text-micro text-muted-foreground-2">
                    <span className="truncate">{ver.authorName || ver.authorKind || "System"}</span>
                    <span aria-hidden="true" className="text-muted-foreground-3">·</span>
                    <span className="shrink-0 tabular-nums">{formatRelativeTime(ver.createdAt)}</span>
                    <span aria-hidden="true" className="text-muted-foreground-3">·</span>
                    <span className="shrink-0 font-mono text-[10px] text-muted-foreground-3">
                      {ver.sha256.slice(0, 7)}
                    </span>
                  </div>
                  {ver.note && (
                    <p className="truncate text-micro text-muted-foreground-1">{ver.note}</p>
                  )}
                  <div
                    data-slot="drive-version-actions"
                    className="-mx-1.5 flex items-center gap-0.5 pt-0.5"
                  >
                    <Button
                      type="button"
                      variant="ghost"
                      size="xs"
                      data-slot="drive-version-action"
                      onClick={() => {
                        onSelectVersion(isLatest ? null : ver.version);
                        setOpen(false);
                      }}
                      className={cn(
                        "h-6 px-1.5 text-micro",
                        isViewing && "text-foreground",
                      )}
                    >
                      {isViewing ? "Viewing" : "Preview"}
                    </Button>
                    <Button
                      variant="ghost"
                      size="xs"
                      nativeButton={false}
                      data-slot="drive-version-action"
                      className="h-6 gap-1 px-1.5 text-micro [&_svg:not([class*='size-'])]:size-3"
                      render={<a href={downloadHref} download={entry.name} />}
                    >
                      <Download aria-hidden="true" />
                      Download
                    </Button>
                    {canEdit && !isLatest && (
                      <Button
                        type="button"
                        variant="ghost"
                        size="xs"
                        data-slot="drive-version-action"
                        disabled={restoring}
                        onClick={() => {
                          onRestoreVersion(ver.version);
                          setOpen(false);
                        }}
                        className="ml-auto h-6 gap-1 px-1.5 text-micro text-foreground [&_svg:not([class*='size-'])]:size-3"
                      >
                        <RotateCcw aria-hidden="true" />
                        Restore
                      </Button>
                    )}
                  </div>
                </div>
              );
            })
          )}
        </div>
      </PopoverContent>
    </Popover>
  );
}
