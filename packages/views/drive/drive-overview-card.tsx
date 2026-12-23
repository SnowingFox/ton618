import * as React from "react";
import {
  File,
  FileCode2,
  FileImage,
  FileText,
} from "lucide-react";
import { useApi, useDriveSummary, type DriveEntry } from "@ton618/core";
import { Pressable, Skeleton, cn } from "@ton618/ui";
import { formatRelativeTime } from "../common/format";
import {
  classifyDriveEntry,
  formatDriveBytes,
  partitionOverviewDrive,
} from "./drive-model";
import { OVERVIEW_BAR, SECTION_BAR } from "../workspace-panel/section-bar";
import { OverviewOpenAction, OverviewSection } from "../workspace-panel/overview-section";

export interface DriveOverviewCardProps {
  captainId: string;
  /** Opens the Drive tab at the root. */
  onOpenDrive?: () => void;
  /** Opens a specific Drive file directly in the Drive tab's preview pane. */
  onOpenFile?: (path: string) => void;
  className?: string;
}

function DriveMiniIcon({ entry }: { entry: DriveEntry }): React.JSX.Element {
  const cat = classifyDriveEntry(entry);
  const cls = "size-4 shrink-0 text-muted-foreground-2";
  switch (cat) {
    case "image":
      return <FileImage className={cls} aria-hidden="true" />;
    case "markdown":
    case "pdf":
      return <FileText className={cls} aria-hidden="true" />;
    case "text":
      return <FileCode2 className={cls} aria-hidden="true" />;
    default:
      return <File className={cls} aria-hidden="true" />;
  }
}

function DriveOverviewCardSkeleton({ className }: { className?: string }): React.JSX.Element {
  return (
    <section
      data-slot="drive-overview-card"
      aria-hidden="true"
      className={cn("flex flex-col gap-0.5", className)}
    >
      <div className={cn(OVERVIEW_BAR, SECTION_BAR)}>
        <Skeleton className="h-3.5 w-12 rounded-[3px]" />
        <Skeleton className="ml-auto h-3 w-24 rounded-[3px]" />
      </div>
      <div className="flex flex-col gap-1.5 rounded-lg p-2">
        <div className="grid grid-cols-4 gap-1.5">
          {Array.from({ length: 4 }, (_, i) => (
            <Skeleton key={i} className="aspect-[4/3] w-full rounded-md" />
          ))}
        </div>
        <Skeleton className="h-5 w-full rounded-[4px]" />
        <Skeleton className="h-5 w-4/5 rounded-[4px]" />
        <Skeleton className="h-5 w-3/5 rounded-[4px]" />
      </div>
    </section>
  );
}

/**
 * Reusable Captain Drive card for the right-pane Overview (shared by personal Captains and
 * Workstreams; UI-REVIEW B): thumbnails row, max 3 recent files, and a quiet "Open Drive" action
 * with no usage bar on Overview.
 */
export function DriveOverviewCard({
  captainId,
  onOpenDrive,
  onOpenFile,
  className,
}: DriveOverviewCardProps): React.JSX.Element | null {
  const api = useApi();
  const query = useDriveSummary(captainId);

  const summary = query.data;
  const { images, rows } = React.useMemo(
    () => partitionOverviewDrive(summary?.recent ?? [], 4, 3),
    [summary?.recent],
  );

  if (query.isLoading) {
    return <DriveOverviewCardSkeleton className={className} />;
  }
  if (query.error || !summary) {
    return null;
  }

  const count = summary.fileCount || summary.folderCount;
  const meta = summary.fileCount
    ? formatDriveBytes(summary.usedBytes)
    : summary.folderCount
      ? count === 1 ? "folder" : "folders"
      : null;

  return (
    <OverviewSection
      data-slot="drive-overview-card"
      label="Drive"
      count={count}
      empty={rows.length === 0}
      className={className}
      actions={
        <>
          {meta && <span className="text-caption text-muted-foreground-2 tabular-nums">{meta}</span>}
          {onOpenDrive && <OverviewOpenAction label="Open Drive" onOpen={onOpenDrive} />}
        </>
      }
    >
      <div data-slot="drive-overview-body" className="flex flex-col overflow-hidden rounded-lg">
        {images.length > 0 && (
          <div
            data-slot="drive-overview-thumbs"
            className={cn(
              "grid gap-1.5 p-2",
              images.length === 1
                ? "grid-cols-1"
                : images.length === 2
                  ? "grid-cols-2"
                  : images.length === 3
                    ? "grid-cols-3"
                    : "grid-cols-4",
            )}
          >
            {images.map((img) => {
              const src = api.driveFileUrl(captainId, img.path, { version: img.version });
              return (
                <Pressable
                  key={img.id}
                  type="button"
                  title={img.path}
                  onClick={() => (onOpenFile ? onOpenFile(img.path) : onOpenDrive?.())}
                  className="relative aspect-[4/3] w-full overflow-hidden rounded-md hover:brightness-95 focus-visible:ring-inset"
                >
                  <img
                    src={src}
                    alt={img.name}
                    loading="lazy"
                    decoding="async"
                    className={cn(
                      "size-full",
                      img.name.toLowerCase().endsWith(".svg")
                        ? "object-contain p-1"
                        : "object-cover",
                    )}
                  />
                </Pressable>
              );
            })}
          </div>
        )}

        <div data-slot="drive-overview-recent" className="flex flex-col">
          {rows.map((entry) => (
            <Pressable
              key={entry.id}
              type="button"
              title={entry.path}
              onClick={() => (onOpenFile ? onOpenFile(entry.path) : onOpenDrive?.())}
              className="flex h-8 w-full items-center gap-2 rounded-md px-2 text-left hover:bg-row-hover focus-visible:ring-inset"
            >
              <DriveMiniIcon entry={entry} />
              <span className="min-w-0 flex-1 truncate text-label text-foreground">
                {entry.name}
              </span>
              {entry.version > 1 && (
                <span className="shrink-0 rounded-[4px] bg-secondary px-1 py-px font-mono text-[10px] leading-none text-muted-foreground-2 tabular-nums">
                  v{entry.version}
                </span>
              )}
              <span className="shrink-0 text-micro text-muted-foreground-3 tabular-nums">
                {formatDriveBytes(entry.sizeBytes)}
              </span>
              <span className="hidden shrink-0 text-micro text-muted-foreground-3 tabular-nums sm:inline">
                {formatRelativeTime(entry.updatedAt)}
              </span>
            </Pressable>
          ))}
        </div>
      </div>
    </OverviewSection>
  );
}
