import * as React from "react";
import {
  Copy,
  Download,
  File,
  FileCode2,
  FileImage,
  FileText,
  Folder,
  HardDrive,
  Link2,
  MoreHorizontal,
  Pencil,
  Trash2,
  Upload,
} from "lucide-react";
import { useApi, type DriveEntry } from "@ton618/core";
import {
  Button,
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
  Skeleton,
  cn,
} from "@ton618/ui";
import { formatRelativeTime } from "../common/format";
import {
  OWNER_UPLOADS_DIR,
  classifyDriveEntry,
  driveEntryDisplayName,
  driveExtensionBadge,
  driveQuotaRatio,
  formatDriveBytes,
  formatDriveFolderCount,
  formatDriveFooterSummary,
  isOwnerUploadsEntry,
  isVirtualOwnerUploadsEntry,
  partitionDriveEntries,
  shouldShowDriveQuotaBar,
} from "./drive-model";

export type DriveViewMode = "grid" | "list";

export function DriveCategoryIcon({
  entry,
  className = "size-4 shrink-0 text-muted-foreground-2",
}: {
  entry: Pick<DriveEntry, "kind" | "name" | "path" | "mimeType">;
  className?: string;
}): React.JSX.Element {
  const cat = classifyDriveEntry(entry);
  switch (cat) {
    case "folder":
      return <Folder className={className} aria-hidden="true" />;
    case "image":
      return <FileImage className={className} aria-hidden="true" />;
    case "markdown":
    case "pdf":
      return <FileText className={className} aria-hidden="true" />;
    case "text":
      return <FileCode2 className={className} aria-hidden="true" />;
    default:
      return <File className={className} aria-hidden="true" />;
  }
}

export function DriveBrowserSkeleton({ mode }: { mode: DriveViewMode }): React.JSX.Element {
  if (mode === "grid") {
    return (
      <div data-slot="drive-grid-skeleton" aria-hidden="true" className="flex flex-col gap-3 p-3">
        <div className="grid grid-cols-1 gap-1.5 @lg/drive:grid-cols-2">
          {Array.from({ length: 3 }, (_, i) => (
            <div
              key={i}
              className="flex h-11 items-center gap-2.5 rounded-lg border-[0.5px] border-border-1 bg-card/50 px-2.5"
            >
              <Skeleton className="size-4 shrink-0 rounded-[3px]" />
              <Skeleton className="h-3.5 flex-1 rounded-[3px]" />
              <Skeleton className="h-3 w-12 rounded-[3px]" />
            </div>
          ))}
        </div>
        <div className="grid grid-cols-[repeat(auto-fill,minmax(126px,1fr))] gap-2">
          {Array.from({ length: 4 }, (_, i) => (
            <div
              key={i}
              className="flex flex-col overflow-hidden rounded-lg border-[0.5px] border-border-1 bg-card/50"
            >
              <Skeleton className="aspect-[4/3] w-full rounded-none" />
              <div className="flex flex-col gap-1 p-2">
                <Skeleton className="h-3 w-4/5 rounded-[3px]" />
                <Skeleton className="h-2.5 w-1/2 rounded-[3px]" />
              </div>
            </div>
          ))}
        </div>
      </div>
    );
  }
  return (
    <div data-slot="drive-list-skeleton" aria-hidden="true" className="flex flex-col gap-1 p-3">
      {Array.from({ length: 6 }, (_, i) => (
        <div key={i} className="flex h-9 items-center gap-2.5 px-2">
          <Skeleton className="size-6 shrink-0 rounded-[4px]" />
          <Skeleton className="h-3.5 flex-1 rounded-[3px]" />
          <Skeleton className="h-3 w-12 rounded-[3px]" />
          <Skeleton className="h-3 w-10 rounded-[3px]" />
        </div>
      ))}
    </div>
  );
}

export interface DriveBrowserBodyProps {
  captainId: string;
  viewMode: DriveViewMode;
  loading: boolean;
  error: Error | null;
  entries: readonly DriveEntry[];
  currentDir: string;
  trimmedQuery: string;
  canEdit: boolean;
  onRetry: () => void;
  onRequestUpload: () => void;
  onOpenFolder: (path: string) => void;
  onOpenFile: (path: string) => void;
  onCopyLink: (entry: DriveEntry) => Promise<void>;
  onCopyMarkdown: (entry: DriveEntry) => Promise<void>;
  onMove: (entry: DriveEntry) => void;
  onDelete: (entry: DriveEntry) => void;
}

export function DriveBrowserBody({
  captainId,
  viewMode,
  loading,
  error,
  entries,
  currentDir,
  trimmedQuery,
  canEdit,
  onRetry,
  onRequestUpload,
  onOpenFolder,
  onOpenFile,
  onCopyLink,
  onCopyMarkdown,
  onMove,
  onDelete,
}: DriveBrowserBodyProps): React.JSX.Element {
  const api = useApi();

  if (loading) {
    return <DriveBrowserSkeleton mode={viewMode} />;
  }

  if (error) {
    return (
      <div
        data-slot="drive-error-state"
        className="flex flex-col items-center justify-center gap-1.5 px-5 py-12 text-center"
      >
        <div className="flex max-w-[300px] items-center gap-2 text-caption text-muted-foreground-2">
          <HardDrive className="size-3.5 shrink-0 text-muted-foreground-3" aria-hidden="true" />
          <span className="truncate" title={error.message}>
            Couldn't load Drive{error.message ? ` · ${error.message}` : ""}
          </span>
        </div>
        <Button type="button" variant="ghost" size="xs" onClick={onRetry}>
          Retry
        </Button>
      </div>
    );
  }

  if (entries.length === 0) {
    const emptyLine = trimmedQuery
      ? `Nothing matched "${trimmedQuery}".`
      : currentDir === OWNER_UPLOADS_DIR
        ? "No owner uploads yet. Pasted files land here automatically."
        : currentDir
          ? "This folder is empty."
          : "No files in Drive yet. Drop files here or run ton drive put.";
    return (
      <div
        data-slot="drive-empty-state"
        className="flex flex-col items-center justify-center gap-2 px-5 py-12 text-center"
      >
        <div className="flex max-w-[300px] items-center gap-2 text-caption text-muted-foreground-2">
          <HardDrive className="size-3.5 shrink-0 text-muted-foreground-3" aria-hidden="true" />
          <span>{emptyLine}</span>
        </div>
        {!trimmedQuery && canEdit && (
          <Button type="button" variant="ghost" size="xs" onClick={onRequestUpload}>
            <Upload className="size-3" aria-hidden="true" />
            Upload files
          </Button>
        )}
      </div>
    );
  }

  if (viewMode === "grid") {
    const { folders, files } = partitionDriveEntries(entries);
    return (
      <div className="flex flex-col gap-3 p-3">
        {folders.length > 0 && (
          <div
            data-slot="drive-folder-grid"
            className="grid grid-cols-1 gap-1.5 @lg/drive:grid-cols-2"
          >
            {folders.map((entry) => {
              const isOwnerFolder = isOwnerUploadsEntry(entry);
              const isVirtual = isVirtualOwnerUploadsEntry(entry);
              const displayName = driveEntryDisplayName(entry);
              const countLabel = formatDriveFolderCount(entry.itemCount);
              return (
                <div
                  key={entry.id}
                  data-slot="drive-folder-row"
                  data-owner-uploads={isOwnerFolder ? "true" : undefined}
                  className="group relative flex h-11 items-center rounded-lg border-[0.5px] border-border-1 bg-card/60 pr-1.5 transition-[border-color,background-color] duration-150 hover:border-border-2 hover:bg-card"
                >
                  <Button
                    type="button"
                    variant="ghost"
                    size="sm"
                    onClick={() => onOpenFolder(entry.path)}
                    title={isOwnerFolder ? `${displayName} (owner/)` : entry.path}
                    className="h-full min-w-0 flex-1 justify-start gap-2.5 rounded-lg border-0 bg-transparent px-2.5 text-left font-normal text-foreground hover:bg-transparent active:brightness-100"
                  >
                    <Folder className="size-4 shrink-0 text-muted-foreground-2" aria-hidden="true" />
                    <span className="min-w-0 flex-1 truncate text-caption font-medium text-foreground">
                      {trimmedQuery ? entry.path : displayName}
                    </span>
                    <span className="shrink-0 text-micro text-muted-foreground-3 tabular-nums">
                      {countLabel || (entry.updatedAt ? formatRelativeTime(entry.updatedAt) : "")}
                    </span>
                  </Button>
                  {!isVirtual && (
                    <div className="shrink-0 opacity-0 transition-opacity group-focus-within:opacity-100 group-hover:opacity-100">
                      <EntryActionMenu
                        captainId={captainId}
                        entry={entry}
                        canEdit={canEdit}
                        onCopyLink={onCopyLink}
                        onCopyMarkdown={onCopyMarkdown}
                        onMove={onMove}
                        onDelete={onDelete}
                      />
                    </div>
                  )}
                </div>
              );
            })}
          </div>
        )}

        {files.length > 0 && (
          <div
            data-slot="drive-grid"
            className="grid grid-cols-[repeat(auto-fill,minmax(126px,1fr))] gap-2"
          >
            {files.map((entry) => {
              const cat = classifyDriveEntry(entry);
              const displayName = driveEntryDisplayName(entry);
              const thumbSrc =
                cat === "image"
                  ? api.driveFileUrl(captainId, entry.path, {
                      version: entry.version,
                      sha: entry.sha256 || undefined,
                    })
                  : null;
              return (
                <div
                  key={entry.id}
                  data-slot="drive-grid-card"
                  className="group relative flex flex-col overflow-hidden rounded-lg border-[0.5px] border-border-1 bg-card/60 transition-[border-color,background-color] duration-150 hover:border-border-2 hover:bg-card"
                >
                  <Button
                    type="button"
                    variant="ghost"
                    onClick={() => onOpenFile(entry.path)}
                    title={entry.path}
                    className="h-auto w-full flex-1 flex-col items-stretch justify-start gap-0 rounded-none border-0 bg-transparent p-0 text-left font-normal whitespace-normal hover:bg-transparent active:brightness-100"
                  >
                    <div className="relative flex aspect-[4/3] w-full items-center justify-center overflow-hidden bg-secondary/40">
                      {thumbSrc ? (
                        <img
                          src={thumbSrc}
                          alt={entry.name}
                          loading="lazy"
                          decoding="async"
                          className={cn(
                            "size-full transition-transform duration-150 ease-out group-hover:scale-[1.03] motion-reduce:transition-none motion-reduce:group-hover:scale-100",
                            entry.name.toLowerCase().endsWith(".svg")
                              ? "object-contain p-1.5"
                              : "object-cover",
                          )}
                        />
                      ) : (
                        <div className="flex flex-col items-center gap-1">
                          <DriveCategoryIcon
                            entry={entry}
                            className="size-5 text-muted-foreground-2"
                          />
                          <span className="rounded-[4px] border-[0.5px] border-border-1 bg-card/85 px-1.5 py-px font-mono text-[9px] font-medium tracking-wide text-muted-foreground-2">
                            {driveExtensionBadge(entry.name)}
                          </span>
                        </div>
                      )}
                      {entry.version > 1 && (
                        <span className="absolute right-1.5 bottom-1.5 rounded-[4px] bg-background/85 px-1 py-px font-mono text-[10px] leading-none text-foreground backdrop-blur-xs tabular-nums">
                          v{entry.version}
                        </span>
                      )}
                    </div>
                    <div className="flex flex-col gap-0.5 px-2 py-1.5">
                      <span className="truncate text-caption font-medium text-foreground">
                        {displayName}
                      </span>
                      <span className="truncate text-micro text-muted-foreground-3 tabular-nums">
                        {`${formatDriveBytes(entry.sizeBytes)} · ${formatRelativeTime(entry.updatedAt)}`}
                      </span>
                    </div>
                  </Button>

                  <div className="absolute top-1 right-1 opacity-0 transition-opacity group-focus-within:opacity-100 group-hover:opacity-100">
                    <EntryActionMenu
                      captainId={captainId}
                      entry={entry}
                      canEdit={canEdit}
                      onCopyLink={onCopyLink}
                      onCopyMarkdown={onCopyMarkdown}
                      onMove={onMove}
                      onDelete={onDelete}
                    />
                  </div>
                </div>
              );
            })}
          </div>
        )}
      </div>
    );
  }

  return (
    <div
      data-slot="drive-list"
      className="flex flex-col divide-y-[0.5px] divide-border-1/70 px-2 py-1.5"
    >
      {entries.map((entry) => {
        const cat = classifyDriveEntry(entry);
        const isFolder = cat === "folder";
        const isOwnerFolder = isOwnerUploadsEntry(entry);
        const isVirtual = isVirtualOwnerUploadsEntry(entry);
        const displayName = driveEntryDisplayName(entry);
        const countLabel = isFolder ? formatDriveFolderCount(entry.itemCount) : "";
        const thumbSrc =
          cat === "image"
            ? api.driveFileUrl(captainId, entry.path, {
                version: entry.version,
                sha: entry.sha256 || undefined,
              })
            : null;
        return (
          <div
            key={entry.id}
            data-slot="drive-list-row"
            data-owner-uploads={isOwnerFolder ? "true" : undefined}
            className="group flex h-10 items-center gap-2 rounded-md px-1.5 transition-colors hover:bg-row-hover"
          >
            <Button
              type="button"
              variant="ghost"
              size="sm"
              onClick={() => (isFolder ? onOpenFolder(entry.path) : onOpenFile(entry.path))}
              title={isOwnerFolder ? `${displayName} (owner/)` : entry.path}
              className="h-full min-w-0 flex-1 justify-start gap-2 rounded-none border-0 bg-transparent px-0 text-left font-normal hover:bg-transparent active:brightness-100"
            >
              {thumbSrc ? (
                <img
                  src={thumbSrc}
                  alt=""
                  loading="lazy"
                  decoding="async"
                  className="size-6 shrink-0 rounded-[4px] border-[0.5px] border-border-1 object-cover"
                />
              ) : (
                <span className="flex size-6 shrink-0 items-center justify-center rounded-[4px] bg-secondary/55">
                  <DriveCategoryIcon entry={entry} className="size-3.5 text-muted-foreground-2" />
                </span>
              )}
              <div className="min-w-0 flex-1">
                <div className="flex items-center gap-1.5">
                  <span className="truncate text-caption font-medium text-foreground">
                    {trimmedQuery ? entry.path : displayName}
                  </span>
                  {!isFolder && entry.version > 1 && (
                    <span className="shrink-0 rounded-[4px] bg-secondary px-1 py-px font-mono text-[10px] leading-none text-muted-foreground-2 tabular-nums">
                      v{entry.version}
                    </span>
                  )}
                </div>
                {isOwnerFolder ? (
                  <div className="truncate font-mono text-micro text-muted-foreground-3">
                    owner/
                  </div>
                ) : entry.authorName ? (
                  <div className="truncate text-micro text-muted-foreground-3">
                    {entry.authorName}
                  </div>
                ) : null}
              </div>
              <span className="shrink-0 text-micro text-muted-foreground-3 tabular-nums">
                {isFolder ? countLabel || "Folder" : formatDriveBytes(entry.sizeBytes)}
              </span>
              {entry.updatedAt && (
                <span className="hidden shrink-0 text-micro text-muted-foreground-3 tabular-nums sm:inline">
                  {formatRelativeTime(entry.updatedAt)}
                </span>
              )}
            </Button>

            {!isVirtual && (
              <div className="flex shrink-0 items-center gap-0.5 opacity-0 transition-opacity group-focus-within:opacity-100 group-hover:opacity-100">
                {!isFolder && (
                  <Button
                    type="button"
                    variant="ghost"
                    size="icon-xs"
                    aria-label={`Copy link for ${entry.name}`}
                    title="Copy link"
                    onClick={() => void onCopyLink(entry)}
                    className="size-6 [&_svg:not([class*='size-'])]:size-3"
                  >
                    <Link2 />
                  </Button>
                )}
                <EntryActionMenu
                  captainId={captainId}
                  entry={entry}
                  canEdit={canEdit}
                  onCopyLink={onCopyLink}
                  onCopyMarkdown={onCopyMarkdown}
                  onMove={onMove}
                  onDelete={onDelete}
                />
              </div>
            )}
          </div>
        );
      })}
    </div>
  );
}

/**
 * Quiet Drive quota footer (UI-REVIEW B):
 * one line ("143 KB used · 2 GB limit"); progress bar renders only when workspace usage exceeds 50%.
 */
export function DriveQuotaFooter({
  loading,
  loaded,
  usedBytes,
  workspaceUsedBytes,
  quotaBytes,
}: {
  loading: boolean;
  loaded: boolean;
  usedBytes: number;
  workspaceUsedBytes: number;
  quotaBytes: number;
}): React.JSX.Element {
  const showBar = shouldShowDriveQuotaBar(workspaceUsedBytes, quotaBytes, usedBytes);
  const quotaPct = Math.round(driveQuotaRatio(Math.max(workspaceUsedBytes, usedBytes), quotaBytes) * 100);
  const workspaceHint =
    quotaBytes > 0 && workspaceUsedBytes > usedBytes
      ? `Workspace total: ${formatDriveBytes(workspaceUsedBytes)} / ${formatDriveBytes(quotaBytes)}`
      : undefined;

  return (
    <div
      data-slot="drive-quota-footer"
      className="flex h-8 shrink-0 items-center gap-2.5 border-t-[0.5px] border-border-1 bg-secondary/20 px-3 text-micro text-muted-foreground-3 tabular-nums"
    >
      {loading ? (
        <Skeleton className="h-2.5 w-36 rounded-[3px]" />
      ) : loaded ? (
        <>
          <span className="shrink-0" title={workspaceHint}>
            {formatDriveFooterSummary(usedBytes, quotaBytes)}
          </span>
          {showBar && (
            <div
              data-slot="drive-quota-bar"
              className="h-1 flex-1 overflow-hidden rounded-full bg-secondary"
            >
              <div
                className="h-full rounded-full bg-foreground/35 transition-[width] duration-200 ease-out motion-reduce:transition-none"
                style={{ width: `${Math.max(quotaPct, 51)}%` }}
              />
            </div>
          )}
        </>
      ) : null}
    </div>
  );
}

export function EntryActionMenu({
  captainId,
  entry,
  canEdit,
  onCopyLink,
  onCopyMarkdown,
  onMove,
  onDelete,
}: {
  captainId: string;
  entry: DriveEntry;
  canEdit: boolean;
  onCopyLink: (entry: DriveEntry) => Promise<void>;
  onCopyMarkdown: (entry: DriveEntry) => Promise<void>;
  onMove: (entry: DriveEntry) => void;
  onDelete: (entry: DriveEntry) => void;
}): React.JSX.Element | null {
  const api = useApi();
  const isFolder = entry.kind === "folder";
  if (isFolder && !canEdit) return null;
  const downloadHref = !isFolder
    ? api.driveFileUrl(captainId, entry.path, { download: true })
    : "";

  return (
    <DropdownMenu>
      <DropdownMenuTrigger
        render={
          <Button
            type="button"
            variant="ghost"
            size="icon-xs"
            aria-label={`Actions for ${entry.name}`}
            onClick={(e) => e.stopPropagation()}
            className="size-6 bg-card/85 text-muted-foreground-2 backdrop-blur-xs hover:bg-secondary hover:text-foreground"
          />
        }
      >
        <MoreHorizontal className="size-3.5" />
      </DropdownMenuTrigger>
      <DropdownMenuContent align="end" className="w-44">
        {!isFolder && (
          <>
            <DropdownMenuItem onClick={() => void onCopyLink(entry)}>
              <Link2 aria-hidden="true" />
              Copy link
            </DropdownMenuItem>
            <DropdownMenuItem onClick={() => void onCopyMarkdown(entry)}>
              <Copy aria-hidden="true" />
              Copy Markdown
            </DropdownMenuItem>
            <DropdownMenuItem
              onClick={() => {
                const a = document.createElement("a");
                a.href = downloadHref;
                a.download = entry.name;
                a.click();
              }}
            >
              <Download aria-hidden="true" />
              Download
            </DropdownMenuItem>
          </>
        )}
        {canEdit && (
          <>
            {!isFolder && <DropdownMenuSeparator />}
            <DropdownMenuItem onClick={() => onMove(entry)}>
              <Pencil aria-hidden="true" />
              Rename or move
            </DropdownMenuItem>
            <DropdownMenuItem variant="destructive" onClick={() => onDelete(entry)}>
              <Trash2 aria-hidden="true" />
              Delete
            </DropdownMenuItem>
          </>
        )}
      </DropdownMenuContent>
    </DropdownMenu>
  );
}
