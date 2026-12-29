import * as React from "react";
import { Download, RotateCcw } from "lucide-react";
import { useApi, type DriveEntry, type DriveEntryVersion } from "@ton618/core";
import { Button, cn } from "@ton618/ui";
import { formatRelativeTime } from "../common/format";
import { formatDriveBytes } from "./drive-model";

export interface DriveVersionListProps {
  captainId: string;
  entry: DriveEntry;
  versions: readonly DriveEntryVersion[];
  activeVersion: number | null;
  canEdit: boolean;
  /** Without it a version can't be shown from here. */
  onSelectVersion?: (version: number | null) => void;
  onRestoreVersion: (version: number) => void;
  restoring: boolean;
}

/** The versions of a Drive file, newest first: who wrote it, how large it is, and what can be done with it. */
export function DriveVersionList({ captainId, entry, versions, activeVersion, canEdit, onSelectVersion, onRestoreVersion, restoring }: DriveVersionListProps): React.JSX.Element {
  const api = useApi();
  return (
    <div className="flex max-h-72 min-w-0 flex-col gap-0.5 overflow-y-auto">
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
                "flex flex-col gap-1 rounded-md px-2 py-1.5 transition-colors duration-fast ease-out-quint",
                isViewing
                  ? "bg-secondary"
                  : "hover:bg-row-hover",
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
                {onSelectVersion && (
                  <Button
                    type="button"
                    variant="ghost"
                    size="xs"
                    data-slot="drive-version-action"
                    onClick={() => {
                      onSelectVersion(isLatest ? null : ver.version);
                    }}
                    className={cn(
                      "h-6 px-1.5 text-micro",
                      isViewing && "text-foreground",
                    )}
                  >
                    {isViewing ? "Viewing" : "Preview"}
                  </Button>
                )}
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
  );
}
