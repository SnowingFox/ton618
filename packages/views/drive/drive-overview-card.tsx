import * as React from "react";
import {
  ChevronRight,
  File,
  FileCode2,
  FileImage,
  FileText,
  HardDrive,
} from "lucide-react";
import { useApi, useDriveSummary, type DriveEntry } from "@ton618/core";
import { Button, Pressable, Skeleton, cn } from "@ton618/ui";
import { formatRelativeTime } from "../common/format";
import {
  classifyDriveEntry,
  formatDriveBytes,
  partitionOverviewDrive,
} from "./drive-model";
import { SECTION_BAR, SECTION_BAR_INTERACTIVE } from "../workspace-panel/section-bar";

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
  const cls = "size-3.5 shrink-0 text-muted-foreground-2";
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
      className={cn("flex flex-col gap-1.5", className)}
    >
      <div className={cn("flex h-8 w-full items-center gap-2 rounded-lg px-2.5", SECTION_BAR)}>
        <Skeleton className="size-3.5 rounded-[3px]" />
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

  const hasFiles = summary.fileCount > 0;
  const hasFolders = summary.folderCount > 0;
  const headerMeta = hasFiles
    ? `${summary.fileCount} ${summary.fileCount === 1 ? "file" : "files"} · ${formatDriveBytes(summary.usedBytes)}`
    : hasFolders
      ? `${summary.folderCount} ${summary.folderCount === 1 ? "folder" : "folders"}`
      : "Open Drive";

  return (
    <section data-slot="drive-overview-card" className={cn("flex flex-col gap-1.5", className)}>
      <Pressable
        type="button"
        data-slot="drive-overview-header"
        onClick={() => onOpenDrive?.()}
        className={cn("flex h-8 w-full shrink-0 cursor-pointer items-center gap-2 rounded-lg px-2.5 text-left text-label font-medium text-foreground transition-colors focus-visible:ring-2 focus-visible:ring-ring/25", SECTION_BAR_INTERACTIVE)}
      >
        <HardDrive className="size-3.5 shrink-0 text-muted-foreground-2" aria-hidden="true" />
        <span>Drive</span>
        <span className="ml-auto truncate text-caption font-normal text-muted-foreground-2 tabular-nums">
          {headerMeta}
        </span>
        <ChevronRight className="size-3.5 shrink-0 text-muted-foreground-2" aria-hidden="true" />
      </Pressable>

      {hasFiles && (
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
                  <Button
                    key={img.id}
                    type="button"
                    variant="ghost"
                    title={img.path}
                    onClick={() => (onOpenFile ? onOpenFile(img.path) : onOpenDrive?.())}
                    className="group relative aspect-[4/3] h-auto w-full overflow-hidden rounded-md border-[0.5px] border-border-1 bg-secondary/45 p-0 hover:bg-secondary/45 active:brightness-100"
                  >
                    <img
                      src={src}
                      alt={img.name}
                      loading="lazy"
                      decoding="async"
                      className={cn(
                        "size-full transition-transform duration-150 ease-out group-hover:scale-[1.04] motion-reduce:transition-none motion-reduce:group-hover:scale-100",
                        img.name.toLowerCase().endsWith(".svg")
                          ? "object-contain p-1"
                          : "object-cover",
                      )}
                    />
                  </Button>
                );
              })}
            </div>
          )}

          {rows.length > 0 && (
            <div
              data-slot="drive-overview-recent"
              className={cn(
                "flex flex-col divide-y-[0.5px] divide-border-1/70",
                images.length > 0 && "border-t-[0.5px] border-border-1/80",
              )}
            >
              {rows.map((entry) => (
                <Button
                  key={entry.id}
                  type="button"
                  variant="ghost"
                  size="sm"
                  title={entry.path}
                  onClick={() => (onOpenFile ? onOpenFile(entry.path) : onOpenDrive?.())}
                  className="h-8 w-full justify-start gap-2 rounded-none border-0 bg-transparent px-2.5 text-left font-normal hover:bg-row-hover active:brightness-100"
                >
                  <DriveMiniIcon entry={entry} />
                  <span className="min-w-0 flex-1 truncate text-caption text-foreground">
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
                </Button>
              ))}
            </div>
          )}

          <div
            data-slot="drive-overview-footer"
            className="flex items-center justify-end border-t-[0.5px] border-border-1/80 px-1.5 py-1"
          >
            <Button
              type="button"
              variant="ghost"
              size="xs"
              data-slot="drive-overview-open"
              onClick={() => onOpenDrive?.()}
              className="h-6 gap-1 px-1.5 text-caption text-muted-foreground-2 hover:text-foreground [&_svg:not([class*='size-'])]:size-3"
            >
              Open Drive
              <ChevronRight aria-hidden="true" />
            </Button>
          </div>
        </div>
      )}
    </section>
  );
}
