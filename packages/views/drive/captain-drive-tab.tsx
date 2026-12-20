import * as React from "react";
import {
  ArrowLeft,
  Check,
  ChevronRight,
  Copy,
  Download,
  ExternalLink,
  File,
  FileCode2,
  FileImage,
  FileText,
  Folder,
  FolderPlus,
  HardDrive,
  History,
  LayoutGrid,
  Link2,
  List,
  MoreHorizontal,
  Pencil,
  RotateCcw,
  Search,
  Trash2,
  Upload,
  X,
} from "lucide-react";
import {
  buildDriveFilePath,
  useApi,
  useCreateDriveFolder,
  useDeleteDriveEntry,
  useDriveEntries,
  useDriveFileText,
  useDriveStat,
  useMoveDriveEntry,
  usePlatform,
  useRestoreDriveVersion,
  useUploadDriveFile,
  type DriveEntry,
  type DriveEntryVersion,
} from "@ton618/core";
import {
  Button,
  CodeViewer,
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
  DotGridLoader,
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
  Input,
  Markdown,
  MarkdownImageResolverProvider,
  Popover,
  PopoverContent,
  PopoverHeader,
  PopoverTitle,
  PopoverTrigger,
  Skeleton,
  cn,
  copyText,
  isServerAssetSrc,
  parseDriveFileHref,
  threadImageUrl,
  toast,
} from "@ton618/ui";
import { formatRelativeTime } from "../common/format";
import {
  MAX_DRIVE_TEXT_PREVIEW_BYTES,
  OWNER_UPLOADS_DIR,
  buildDriveBreadcrumbs,
  classifyDriveEntry,
  driveCodeLanguage,
  driveEntryDisplayName,
  driveExtensionBadge,
  driveMarkdownSnippet,
  driveParentPath,
  driveQuotaRatio,
  formatDriveBytes,
  isOwnerUploadsEntry,
  isVirtualOwnerUploadsEntry,
  withOwnerUploadsFolder,
} from "./drive-model";

export interface CaptainDriveTabProps {
  captainId: string;
  /** Optional path to open directly in the preview pane (e.g. from Overview or transcript link). */
  initialPath?: string | null;
  onInitialPathHandled?: () => void;
  /** When false, hides upload / new folder / move / restore / delete controls (read-only viewer). */
  canEdit?: boolean;
  className?: string;
}

type DriveViewMode = "grid" | "list";

const MAX_CLIENT_UPLOAD_BYTES = 100 * 1024 * 1024;

function DriveCategoryIcon({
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

function DriveBrowserSkeleton({ mode }: { mode: DriveViewMode }): React.JSX.Element {
  if (mode === "grid") {
    return (
      <div
        data-slot="drive-grid-skeleton"
        aria-hidden="true"
        className="grid grid-cols-[repeat(auto-fill,minmax(126px,1fr))] gap-2 p-3"
      >
        {Array.from({ length: 6 }, (_, i) => (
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

/* -------------------------------------------------------------------------- */
/* Version History Popover                                                    */
/* -------------------------------------------------------------------------- */

function VersionHistoryPopover({
  captainId,
  entry,
  versions,
  activeVersion,
  canEdit,
  onSelectVersion,
  onRestoreVersion,
  restoring,
}: {
  captainId: string;
  entry: DriveEntry;
  versions: DriveEntryVersion[];
  activeVersion: number | null;
  canEdit: boolean;
  onSelectVersion: (version: number | null) => void;
  onRestoreVersion: (version: number) => void;
  restoring: boolean;
}): React.JSX.Element {
  const api = useApi();
  const [open, setOpen] = React.useState(false);
  const shownVersion = activeVersion ?? entry.version;

  return (
    <Popover open={open} onOpenChange={setOpen}>
      <PopoverTrigger
        render={
          <button
            type="button"
            data-slot="drive-version-trigger"
            title="Version history"
            className={cn(
              "inline-flex h-7 shrink-0 cursor-pointer items-center gap-1 rounded-[5px] border-[0.5px] px-1.5 font-mono text-[11px] tabular-nums outline-none transition-colors focus-visible:ring-1 focus-visible:ring-ring/40",
              activeVersion !== null
                ? "border-border-2 bg-secondary text-foreground"
                : "border-border-1 bg-secondary/50 text-muted-foreground-1 hover:bg-secondary hover:text-foreground",
            )}
          />
        }
      >
        <History className="size-3 shrink-0" aria-hidden="true" />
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
                    "flex flex-col gap-1 rounded-md border-[0.5px] px-2 py-1.5 transition-colors",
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
                  <div className="flex items-center gap-1 pt-0.5">
                    <button
                      type="button"
                      onClick={() => {
                        onSelectVersion(isLatest ? null : ver.version);
                        setOpen(false);
                      }}
                      className="inline-flex h-6 cursor-pointer items-center rounded-[4px] px-1.5 text-micro font-medium text-muted-foreground-1 transition-colors hover:bg-secondary hover:text-foreground"
                    >
                      {isViewing ? "Viewing" : "Preview"}
                    </button>
                    <a
                      href={downloadHref}
                      download={entry.name}
                      className="inline-flex h-6 items-center gap-1 rounded-[4px] px-1.5 text-micro font-medium text-muted-foreground-1 transition-colors hover:bg-secondary hover:text-foreground"
                    >
                      <Download className="size-2.5" aria-hidden="true" />
                      Download
                    </a>
                    {canEdit && !isLatest && (
                      <button
                        type="button"
                        disabled={restoring}
                        onClick={() => {
                          onRestoreVersion(ver.version);
                          setOpen(false);
                        }}
                        className="ml-auto inline-flex h-6 cursor-pointer items-center gap-1 rounded-[4px] px-1.5 text-micro font-medium text-foreground transition-colors hover:bg-secondary disabled:opacity-50"
                      >
                        <RotateCcw className="size-2.5" aria-hidden="true" />
                        Restore
                      </button>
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

/* -------------------------------------------------------------------------- */
/* File Preview Pane                                                          */
/* -------------------------------------------------------------------------- */

function DriveFilePreviewPane({
  captainId,
  path,
  initialVersion,
  canEdit,
  onBack,
  onSelectPath,
  onRequestMove,
  onDelete,
}: {
  captainId: string;
  path: string;
  initialVersion?: number | null;
  canEdit: boolean;
  onBack: () => void;
  onSelectPath: (nextPath: string, version?: number | null) => void;
  onRequestMove: (entry: DriveEntry) => void;
  onDelete: (entry: DriveEntry) => void;
}): React.JSX.Element {
  const api = useApi();
  const platform = usePlatform();
  const statQuery = useDriveStat(captainId, path);
  const restoreMutation = useRestoreDriveVersion();
  const [previewVersion, setPreviewVersion] = React.useState<number | null>(initialVersion ?? null);
  const [mdMode, setMdMode] = React.useState<"rendered" | "raw">("rendered");
  const [copiedLink, setCopiedLink] = React.useState(false);
  const [lightboxOpen, setLightboxOpen] = React.useState(false);

  React.useEffect(() => {
    setPreviewVersion(initialVersion ?? null);
    setMdMode("rendered");
    setLightboxOpen(false);
  }, [path, initialVersion]);

  const entry = statQuery.data?.entry;
  const versions = statQuery.data?.versions ?? [];
  const activeVersionRecord = React.useMemo(
    () =>
      previewVersion !== null
        ? versions.find((v) => v.version === previewVersion) ?? null
        : null,
    [previewVersion, versions],
  );

  const effectiveSize = activeVersionRecord?.sizeBytes ?? entry?.sizeBytes ?? 0;
  const effectiveMime = activeVersionRecord?.mimeType ?? entry?.mimeType ?? "";
  const effectiveSha = activeVersionRecord?.sha256 ?? entry?.sha256 ?? "";
  const category = entry
    ? classifyDriveEntry({ ...entry, mimeType: effectiveMime })
    : "binary";

  const needsTextFetch =
    Boolean(entry) &&
    (category === "markdown" || category === "text") &&
    effectiveSize <= MAX_DRIVE_TEXT_PREVIEW_BYTES;

  const textQuery = useDriveFileText(captainId, path, previewVersion ?? undefined, {
    enabled: needsTextFetch,
  });

  const effectiveVersion = previewVersion ?? entry?.version;
  const fileUrl = api.driveFileUrl(captainId, path, {
    version: effectiveVersion,
    sha: effectiveSha || undefined,
  });
  const downloadUrl = api.driveFileUrl(captainId, path, {
    version: effectiveVersion,
    sha: effectiveSha || undefined,
    download: true,
  });
  const canonicalPathUrl = buildDriveFilePath(captainId, path, {
    version: previewVersion ?? undefined,
  });

  const resolveMarkdownImage = React.useCallback(
    (src: string) => threadImageUrl(api.baseUrl, captainId, src, captainId),
    [api.baseUrl, captainId],
  );

  const handlePreviewUrlClick = React.useCallback(
    (url: string) => {
      const driveRef = parseDriveFileHref(url);
      if (driveRef && driveRef.captainId === captainId && !driveRef.download) {
        onSelectPath(driveRef.path, driveRef.version ?? null);
        return;
      }
      const resolved = isServerAssetSrc(url)
        ? `${api.baseUrl.replace(/\/+$/, "")}${url}`
        : url;
      void platform.openExternal(resolved);
    },
    [api.baseUrl, captainId, onSelectPath, platform],
  );

  const handleCopyLink = async () => {
    if (await copyText(canonicalPathUrl)) {
      setCopiedLink(true);
      toast.success("Copied Drive link");
      window.setTimeout(() => setCopiedLink(false), 1500);
    }
  };

  const handleCopyMarkdown = async () => {
    if (!entry) return;
    const snippet = driveMarkdownSnippet(entry, canonicalPathUrl);
    if (await copyText(snippet)) {
      toast.success("Copied Markdown embed");
    }
  };

  const handleRestore = (version: number) => {
    restoreMutation.mutate(
      { captainId, path, version },
      {
        onSuccess: (restored) => {
          setPreviewVersion(null);
          toast.success(`Restored v${version} as v${restored.version}`);
        },
        onError: (err) => toast.error(err.message || "Couldn't restore version"),
      },
    );
  };

  return (
    <div data-slot="drive-preview-pane" className="flex min-h-0 flex-1 flex-col overflow-hidden">
      {/* Preview header bar */}
      <div className="flex h-10 shrink-0 items-center gap-1.5 border-b-[0.5px] border-border-1 px-2.5">
        <Button
          type="button"
          variant="ghost"
          size="icon-sm"
          aria-label="Back to Drive"
          onClick={onBack}
          className="size-7 shrink-0"
        >
          <ArrowLeft className="size-3.5" />
        </Button>

        <div className="min-w-0 flex-1">
          <div className="truncate text-label font-medium text-foreground" title={path}>
            {entry?.name ?? path.split("/").pop() ?? path}
          </div>
        </div>

        {entry && (
          <VersionHistoryPopover
            captainId={captainId}
            entry={entry}
            versions={versions}
            activeVersion={previewVersion}
            canEdit={canEdit}
            onSelectVersion={setPreviewVersion}
            onRestoreVersion={handleRestore}
            restoring={restoreMutation.isPending}
          />
        )}

        <Button
          type="button"
          variant="ghost"
          size="icon-sm"
          aria-label="Copy link"
          title="Copy Drive link"
          onClick={() => void handleCopyLink()}
          className="size-7 shrink-0"
        >
          {copiedLink ? <Check className="size-3.5 text-success" /> : <Link2 className="size-3.5" />}
        </Button>

        <a
          href={downloadUrl}
          download={entry?.name}
          aria-label="Download file"
          title="Download"
          className="inline-flex size-7 shrink-0 items-center justify-center rounded-md text-muted-foreground-2 transition-colors hover:bg-secondary hover:text-foreground"
        >
          <Download className="size-3.5" />
        </a>

        {entry && (
          <DropdownMenu>
            <DropdownMenuTrigger
              render={
                <Button
                  type="button"
                  variant="ghost"
                  size="icon-sm"
                  aria-label="More file actions"
                  className="size-7 shrink-0"
                />
              }
            >
              <MoreHorizontal className="size-3.5" />
            </DropdownMenuTrigger>
            <DropdownMenuContent align="end" className="w-48">
              <DropdownMenuItem onClick={() => void handleCopyMarkdown()}>
                <Copy aria-hidden="true" />
                Copy Markdown
              </DropdownMenuItem>
              <DropdownMenuItem onClick={() => void platform.openExternal(fileUrl)}>
                <ExternalLink aria-hidden="true" />
                Open raw file
              </DropdownMenuItem>
              {canEdit && (
                <>
                  <DropdownMenuSeparator />
                  <DropdownMenuItem onClick={() => onRequestMove(entry)}>
                    <Pencil aria-hidden="true" />
                    Rename or move
                  </DropdownMenuItem>
                  <DropdownMenuItem
                    variant="destructive"
                    onClick={() => onDelete(entry)}
                  >
                    <Trash2 aria-hidden="true" />
                    Delete
                  </DropdownMenuItem>
                </>
              )}
            </DropdownMenuContent>
          </DropdownMenu>
        )}
      </div>

      {/* Historical version banner */}
      {entry && previewVersion !== null && (
        <div className="flex items-center gap-2 border-b-[0.5px] border-border-1 bg-secondary/45 px-3 py-1.5 text-caption text-muted-foreground-1">
          <span className="min-w-0 flex-1 truncate tabular-nums">
            Viewing version <span className="font-mono font-medium text-foreground">v{previewVersion}</span>
          </span>
          <button
            type="button"
            onClick={() => setPreviewVersion(null)}
            className="cursor-pointer rounded-[4px] px-1.5 py-0.5 text-micro font-medium text-muted-foreground-1 hover:bg-secondary hover:text-foreground"
          >
            Latest (v{entry.version})
          </button>
          {canEdit && (
            <button
              type="button"
              disabled={restoreMutation.isPending}
              onClick={() => handleRestore(previewVersion)}
              className="cursor-pointer rounded-[4px] bg-secondary px-1.5 py-0.5 text-micro font-medium text-foreground hover:bg-secondary-hover disabled:opacity-50"
            >
              Restore
            </button>
          )}
        </div>
      )}

      {/* Preview body */}
      <div className="min-h-0 flex-1 overflow-y-auto p-3">
        {statQuery.isLoading ? (
          <div className="flex flex-col gap-2.5" aria-hidden="true">
            <Skeleton className="h-56 w-full rounded-lg" />
            <Skeleton className="h-4 w-2/3 rounded-[3px]" />
          </div>
        ) : statQuery.error || !entry ? (
          <div className="flex flex-col items-center justify-center gap-2 rounded-lg border-[0.5px] border-border-1 bg-card/50 px-4 py-10 text-center">
            <p className="text-label font-medium text-foreground">Couldn't load file</p>
            <p className="text-caption text-muted-foreground-2">
              {statQuery.error?.message || "This artifact may have been moved or deleted."}
            </p>
            <Button type="button" variant="outline" size="sm" onClick={onBack}>
              Back to Drive
            </Button>
          </div>
        ) : category === "image" ? (
          <div className="flex flex-col gap-3">
            <button
              type="button"
              onClick={() => setLightboxOpen(true)}
              aria-label={`Zoom ${entry.name}`}
              className="group relative flex min-h-[180px] w-full cursor-zoom-in items-center justify-center overflow-hidden rounded-lg border-[0.5px] border-border-1 bg-secondary/35 p-2 outline-none focus-visible:ring-1 focus-visible:ring-ring/40"
            >
              <img
                src={fileUrl}
                alt={entry.name}
                className="block max-h-[460px] max-w-full rounded-[4px] object-contain transition-opacity duration-150"
              />
            </button>
            <Dialog open={lightboxOpen} onOpenChange={setLightboxOpen}>
              <DialogContent
                showCloseButton
                className="max-h-[92dvh] w-max max-w-[min(94vw,1600px)] overflow-auto p-0 sm:max-w-[min(94vw,1600px)]"
              >
                <DialogTitle className="sr-only">{entry.name}</DialogTitle>
                {lightboxOpen && (
                  <img
                    src={fileUrl}
                    alt={entry.name}
                    className="block max-h-[92dvh] max-w-full object-contain"
                  />
                )}
              </DialogContent>
            </Dialog>
          </div>
        ) : category === "markdown" ? (
          <div className="flex flex-col gap-2">
            <div className="flex items-center justify-end gap-1">
              <div className="inline-flex h-7 items-center rounded-md border-[0.5px] border-border-1 bg-secondary/45 p-0.5">
                <button
                  type="button"
                  onClick={() => setMdMode("rendered")}
                  className={cn(
                    "h-6 cursor-pointer rounded-[4px] px-2 text-micro font-medium transition-colors",
                    mdMode === "rendered"
                      ? "bg-card text-foreground shadow-2xs"
                      : "text-muted-foreground-2 hover:text-foreground",
                  )}
                >
                  Preview
                </button>
                <button
                  type="button"
                  onClick={() => setMdMode("raw")}
                  className={cn(
                    "h-6 cursor-pointer rounded-[4px] px-2 text-micro font-medium transition-colors",
                    mdMode === "raw"
                      ? "bg-card text-foreground shadow-2xs"
                      : "text-muted-foreground-2 hover:text-foreground",
                  )}
                >
                  Source
                </button>
              </div>
            </div>
            {effectiveSize > MAX_DRIVE_TEXT_PREVIEW_BYTES ? (
              <LargePreviewFallback entry={entry} downloadUrl={downloadUrl} />
            ) : textQuery.isLoading ? (
              <div className="flex flex-col gap-2 rounded-lg border-[0.5px] border-border-1 bg-card/60 p-3">
                <Skeleton className="h-4 w-1/2" />
                <Skeleton className="h-3.5 w-full" />
                <Skeleton className="h-3.5 w-5/6" />
              </div>
            ) : textQuery.error ? (
              <p className="text-caption text-muted-foreground-2">{textQuery.error.message}</p>
            ) : mdMode === "rendered" ? (
              <MarkdownImageResolverProvider resolve={resolveMarkdownImage}>
                <div className="rounded-lg border-[0.5px] border-border-1 bg-card/65 p-3.5 text-caption leading-[1.65] text-foreground">
                  {textQuery.data?.trim() ? (
                    <Markdown onUrlClick={handlePreviewUrlClick}>
                      {textQuery.data}
                    </Markdown>
                  ) : (
                    <span className="text-muted-foreground-3">(empty)</span>
                  )}
                </div>
              </MarkdownImageResolverProvider>
            ) : (
              <div className="overflow-hidden rounded-lg border-[0.5px] border-border-1 bg-card/65">
                <CodeViewer code={textQuery.data ?? ""} language="markdown" wrap />
              </div>
            )}
          </div>
        ) : category === "pdf" ? (
          <DrivePdfPreview
            captainId={captainId}
            path={path}
            name={entry.name}
            version={effectiveVersion}
            openExternalUrl={fileUrl}
            onOpenExternal={(u) => void platform.openExternal(u)}
          />
        ) : category === "text" ? (
          effectiveSize > MAX_DRIVE_TEXT_PREVIEW_BYTES ? (
            <LargePreviewFallback entry={entry} downloadUrl={downloadUrl} />
          ) : textQuery.isLoading ? (
            <div className="flex flex-col gap-2 rounded-lg border-[0.5px] border-border-1 bg-card/60 p-3">
              <Skeleton className="h-3.5 w-full" />
              <Skeleton className="h-3.5 w-4/5" />
              <Skeleton className="h-3.5 w-11/12" />
            </div>
          ) : textQuery.error ? (
            <p className="text-caption text-muted-foreground-2">{textQuery.error.message}</p>
          ) : (
            <div className="overflow-hidden rounded-lg border-[0.5px] border-border-1 bg-card/65">
              <CodeViewer
                code={textQuery.data ?? ""}
                language={driveCodeLanguage(entry.name)}
                wrap
              />
            </div>
          )
        ) : (
          <div className="flex flex-col items-center justify-center gap-3 rounded-lg border-[0.5px] border-border-1 bg-card/55 px-6 py-10 text-center">
            <div className="flex size-12 items-center justify-center rounded-xl border-[0.5px] border-border-1 bg-secondary/50">
              <DriveCategoryIcon entry={entry} className="size-5 text-muted-foreground-1" />
            </div>
            <div className="flex flex-col gap-0.5">
              <span className="text-label font-medium text-foreground">{entry.name}</span>
              <span className="text-caption text-muted-foreground-2 tabular-nums">
                {effectiveMime || "application/octet-stream"} · {formatDriveBytes(effectiveSize)}
              </span>
            </div>
            <a
              href={downloadUrl}
              download={entry.name}
              className="inline-flex h-7 items-center gap-1.5 rounded-[5px] border-[0.5px] border-border-2 bg-button px-2.5 text-caption font-medium text-foreground transition-colors hover:bg-button-hover"
            >
              <Download className="size-3.5" aria-hidden="true" />
              Download file
            </a>
          </div>
        )}

        {/* Quiet metadata strip */}
        {entry && (
          <div className="mt-3 flex flex-wrap items-center gap-x-2.5 gap-y-1 rounded-md border-[0.5px] border-border-1/80 bg-secondary/25 px-2.5 py-2 text-micro text-muted-foreground-2">
            <span className="font-mono text-muted-foreground-1">{entry.path}</span>
            <span aria-hidden="true" className="text-muted-foreground-3">·</span>
            <span className="tabular-nums">{formatDriveBytes(effectiveSize)}</span>
            {effectiveMime && (
              <>
                <span aria-hidden="true" className="text-muted-foreground-3">·</span>
                <span>{effectiveMime}</span>
              </>
            )}
            {effectiveSha && (
              <>
                <span aria-hidden="true" className="text-muted-foreground-3">·</span>
                <span className="font-mono">{effectiveSha.slice(0, 10)}</span>
              </>
            )}
            {(entry.authorName || entry.authorKind) && (
              <>
                <span aria-hidden="true" className="text-muted-foreground-3">·</span>
                <span>by {entry.authorName || entry.authorKind}</span>
              </>
            )}
            <span aria-hidden="true" className="text-muted-foreground-3">·</span>
            <span className="tabular-nums">Updated {formatRelativeTime(entry.updatedAt)}</span>
          </div>
        )}
      </div>
    </div>
  );
}

function DrivePdfPreview({
  captainId,
  path,
  name,
  version,
  openExternalUrl,
  onOpenExternal,
}: {
  captainId: string;
  path: string;
  name: string;
  version?: number;
  openExternalUrl: string;
  onOpenExternal: (url: string) => void;
}): React.JSX.Element {
  const api = useApi();
  const [blobUrl, setBlobUrl] = React.useState<string | null>(null);
  const [error, setError] = React.useState<string | null>(null);

  React.useEffect(() => {
    const controller = new AbortController();
    let created: string | null = null;
    setBlobUrl(null);
    setError(null);
    api
      .fetchDriveFileBytes(captainId, path, { version, signal: controller.signal })
      .then(({ bytes }) => {
        if (controller.signal.aborted) return;
        const copy = new Uint8Array(bytes.byteLength);
        copy.set(bytes);
        const blob = new Blob([copy.buffer], { type: "application/pdf" });
        created = URL.createObjectURL(blob);
        setBlobUrl(created);
      })
      .catch((err) => {
        if (controller.signal.aborted) return;
        setError(err instanceof Error ? err.message : "Couldn't load PDF preview");
      });
    return () => {
      controller.abort();
      if (created) URL.revokeObjectURL(created);
    };
  }, [api, captainId, path, version]);

  return (
    <div className="flex flex-col gap-2">
      {error ? (
        <div className="flex flex-col items-center justify-center gap-2 rounded-lg border-[0.5px] border-border-1 bg-card/55 px-4 py-10 text-center">
          <p className="text-caption text-muted-foreground-2">{error}</p>
        </div>
      ) : !blobUrl ? (
        <Skeleton className="h-[520px] w-full rounded-lg" />
      ) : (
        <iframe
          src={blobUrl}
          title={name}
          className="h-[520px] w-full rounded-lg border-[0.5px] border-border-1 bg-card"
        />
      )}
      <div className="flex items-center justify-end">
        <Button
          type="button"
          variant="outline"
          size="sm"
          onClick={() => onOpenExternal(openExternalUrl)}
        >
          <ExternalLink className="size-3.5" aria-hidden="true" />
          Open PDF
        </Button>
      </div>
    </div>
  );
}

function LargePreviewFallback({
  entry,
  downloadUrl,
}: {
  entry: DriveEntry;
  downloadUrl: string;
}): React.JSX.Element {
  return (
    <div className="flex flex-col items-center justify-center gap-2.5 rounded-lg border-[0.5px] border-border-1 bg-card/55 px-6 py-10 text-center">
      <p className="text-label font-medium text-foreground">File is too large for inline preview</p>
      <p className="text-caption text-muted-foreground-2 tabular-nums">
        {entry.name} ({formatDriveBytes(entry.sizeBytes)})
      </p>
      <a
        href={downloadUrl}
        download={entry.name}
        className="inline-flex h-7 items-center gap-1.5 rounded-[5px] border-[0.5px] border-border-2 bg-button px-2.5 text-caption font-medium text-foreground transition-colors hover:bg-button-hover"
      >
        <Download className="size-3.5" aria-hidden="true" />
        Download full file
      </a>
    </div>
  );
}

/* -------------------------------------------------------------------------- */
/* Captain Drive Tab                                                          */
/* -------------------------------------------------------------------------- */

/**
 * Reusable Captain Drive tab (shared by personal Captains and Workstreams):
 * Grid/List view toggle, breadcrumb path navigation, full-panel drag & drop upload,
 * inline preview pane (images + lightbox, markdown, PDF, text/code), copy link/markdown,
 * download, rename/move, delete, and version history popover.
 */
export function CaptainDriveTab({
  captainId,
  initialPath,
  onInitialPathHandled,
  canEdit = true,
  className,
}: CaptainDriveTabProps): React.JSX.Element {
  const api = useApi();
  const [currentDir, setCurrentDir] = React.useState("");
  const [selectedPath, setSelectedPath] = React.useState<string | null>(null);
  const [selectedVersion, setSelectedVersion] = React.useState<number | null>(null);
  const [viewMode, setViewMode] = React.useState<DriveViewMode>("grid");
  const [searchOpen, setSearchOpen] = React.useState(false);
  const [searchQuery, setSearchQuery] = React.useState("");
  const [newFolderOpen, setNewFolderOpen] = React.useState(false);
  const [newFolderName, setNewFolderName] = React.useState("");
  const [moveTarget, setMoveTarget] = React.useState<DriveEntry | null>(null);
  const [moveDest, setMoveDest] = React.useState("");
  const [dragActive, setDragActive] = React.useState(false);
  const dragDepthRef = React.useRef(0);
  const fileInputRef = React.useRef<HTMLInputElement>(null);
  const [uploadStatus, setUploadStatus] = React.useState<{
    name: string;
    progress: number;
  } | null>(null);

  // Reset folder/selection when switching captains BEFORE applying any initialPath for the new captain.
  const prevCaptainRef = React.useRef(captainId);
  React.useEffect(() => {
    if (prevCaptainRef.current !== captainId) {
      prevCaptainRef.current = captainId;
      setCurrentDir("");
      setSelectedPath(null);
      setSelectedVersion(null);
      setSearchQuery("");
      setSearchOpen(false);
    }
    if (!initialPath) return;
    const clean = initialPath.replace(/\\/g, "/").replace(/^\/+|\/+$/g, "");
    if (!clean) return;
    setCurrentDir(driveParentPath(clean));
    setSelectedPath(clean);
    setSelectedVersion(null);
    onInitialPathHandled?.();
  }, [captainId, initialPath, onInitialPathHandled]);

  const trimmedQuery = searchQuery.trim();
  const listParams = React.useMemo(
    () => ({
      path: trimmedQuery ? "" : currentDir,
      recursive: Boolean(trimmedQuery),
      q: trimmedQuery || undefined,
    }),
    [currentDir, trimmedQuery],
  );
  const listQuery = useDriveEntries(captainId, listParams);
  const uploadMutation = useUploadDriveFile();
  const createFolderMutation = useCreateDriveFolder();
  const moveMutation = useMoveDriveEntry();
  const deleteMutation = useDeleteDriveEntry();

  const entries = listQuery.data?.entries ?? [];
  const isMissingOwnerDir =
    currentDir === OWNER_UPLOADS_DIR &&
    !trimmedQuery &&
    Boolean(listQuery.error) &&
    ((listQuery.error as { status?: number })?.status === 404 ||
      /not found/i.test(listQuery.error?.message ?? ""));
  const visibleEntries = React.useMemo(
    () =>
      !trimmedQuery && currentDir === "" && listQuery.data
        ? withOwnerUploadsFolder(entries, captainId)
        : entries,
    [trimmedQuery, currentDir, listQuery.data, entries, captainId],
  );
  const breadcrumbs = React.useMemo(() => buildDriveBreadcrumbs(currentDir), [currentDir]);

  const uploadFiles = React.useCallback(
    async (fileList: FileList | File[]) => {
      if (!canEdit) return;
      const files = Array.from(fileList);
      if (files.length === 0) return;

      let uploadedCount = 0;
      let lastUploadedName = "";
      for (const file of files) {
        if (file.size > MAX_CLIENT_UPLOAD_BYTES) {
          toast.error(`${file.name} exceeds the 100 MiB Drive limit`);
          continue;
        }
        const destPath = currentDir ? `${currentDir}/${file.name}` : file.name;
        setUploadStatus({ name: file.name, progress: 0 });
        try {
          await uploadMutation.mutateAsync({
            captainId,
            file,
            path: destPath,
            name: file.name,
            onProgress: (fraction) =>
              setUploadStatus({ name: file.name, progress: Math.round(fraction * 100) }),
          });
          uploadedCount += 1;
          lastUploadedName = file.name;
        } catch (err) {
          toast.error(err instanceof Error ? err.message : `Couldn't upload ${file.name}`);
        }
      }
      setUploadStatus(null);
      if (uploadedCount === 1) {
        toast.success(`Uploaded ${lastUploadedName || "file"}`);
      } else if (uploadedCount > 1) {
        toast.success(`Uploaded ${uploadedCount} files`);
      }
    },
    [canEdit, captainId, currentDir, uploadMutation],
  );

  const handleDragEnter = (e: React.DragEvent) => {
    if (!canEdit || !e.dataTransfer.types.includes("Files")) return;
    e.preventDefault();
    dragDepthRef.current += 1;
    setDragActive(true);
  };

  const handleDragLeave = (e: React.DragEvent) => {
    if (!canEdit) return;
    e.preventDefault();
    dragDepthRef.current = Math.max(0, dragDepthRef.current - 1);
    if (dragDepthRef.current === 0) setDragActive(false);
  };

  const handleDragOver = (e: React.DragEvent) => {
    if (!canEdit || !e.dataTransfer.types.includes("Files")) return;
    e.preventDefault();
    e.dataTransfer.dropEffect = "copy";
  };

  const handleDrop = (e: React.DragEvent) => {
    if (!canEdit) return;
    e.preventDefault();
    dragDepthRef.current = 0;
    setDragActive(false);
    if (e.dataTransfer.files?.length) {
      void uploadFiles(e.dataTransfer.files);
    }
  };

  const handleCreateFolder = (e: React.FormEvent) => {
    e.preventDefault();
    const cleanName = newFolderName.trim().replace(/^\/+|\/+$/g, "");
    if (!cleanName) return;
    const targetPath = currentDir ? `${currentDir}/${cleanName}` : cleanName;
    createFolderMutation.mutate(
      { captainId, path: targetPath },
      {
        onSuccess: () => {
          setNewFolderName("");
          setNewFolderOpen(false);
          toast.success(`Created folder ${cleanName}`);
        },
        onError: (err) => toast.error(err.message || "Couldn't create folder"),
      },
    );
  };

  const openMoveDialog = (entry: DriveEntry) => {
    setMoveTarget(entry);
    setMoveDest(entry.path);
  };

  const handleConfirmMove = (e: React.FormEvent) => {
    e.preventDefault();
    if (!moveTarget) return;
    const next = moveDest.trim().replace(/^\/+|\/+$/g, "");
    if (!next || next === moveTarget.path) {
      setMoveTarget(null);
      return;
    }
    moveMutation.mutate(
      { captainId, from: moveTarget.path, to: next },
      {
        onSuccess: (moved) => {
          if (selectedPath === moveTarget.path) setSelectedPath(moved.path);
          setMoveTarget(null);
          toast.success(`Moved to ${moved.path}`);
        },
        onError: (err) => toast.error(err.message || "Couldn't move entry"),
      },
    );
  };

  const handleDeleteEntry = (entry: DriveEntry) => {
    deleteMutation.mutate(
      { captainId, path: entry.path, recursive: entry.kind === "folder" },
      {
        onSuccess: () => {
          if (selectedPath === entry.path) setSelectedPath(null);
          toast.success(`Removed ${entry.name}`);
        },
        onError: (err) => toast.error(err.message || `Couldn't delete ${entry.name}`),
      },
    );
  };

  const handleCopyEntryLink = async (entry: DriveEntry) => {
    const url = buildDriveFilePath(captainId, entry.path);
    if (await copyText(url)) {
      toast.success("Copied Drive link");
    }
  };

  const handleCopyEntryMarkdown = async (entry: DriveEntry) => {
    const url = buildDriveFilePath(captainId, entry.path);
    if (await copyText(driveMarkdownSnippet(entry, url))) {
      toast.success("Copied Markdown embed");
    }
  };

  const usedBytes = listQuery.data?.usedBytes ?? 0;
  const workspaceUsedBytes = listQuery.data?.workspaceUsedBytes ?? 0;
  const quotaBytes = listQuery.data?.quotaBytes ?? 0;
  const quotaPct = Math.round(driveQuotaRatio(workspaceUsedBytes, quotaBytes) * 100);

  return (
    <div
      data-slot="captain-drive-tab"
      onDragEnter={handleDragEnter}
      onDragLeave={handleDragLeave}
      onDragOver={handleDragOver}
      onDrop={handleDrop}
      className={cn("relative flex min-h-0 flex-1 flex-col overflow-hidden", className)}
    >
      <input
        ref={fileInputRef}
        type="file"
        multiple
        className="sr-only"
        onChange={(e) => {
          if (e.target.files?.length) {
            void uploadFiles(e.target.files);
            e.target.value = "";
          }
        }}
      />

      {selectedPath ? (
        <DriveFilePreviewPane
          captainId={captainId}
          path={selectedPath}
          initialVersion={selectedVersion}
          canEdit={canEdit}
          onBack={() => {
            setSelectedPath(null);
            setSelectedVersion(null);
          }}
          onSelectPath={(nextPath, nextVersion) => {
            setCurrentDir(driveParentPath(nextPath));
            setSelectedPath(nextPath);
            setSelectedVersion(nextVersion ?? null);
          }}
          onRequestMove={openMoveDialog}
          onDelete={handleDeleteEntry}
        />
      ) : (
        <>
          {/* Top toolbar: breadcrumbs + controls (28px controls, hairline chrome) */}
          <div className="flex h-10 shrink-0 items-center gap-1.5 border-b-[0.5px] border-border-1 px-2.5">
            <nav
              aria-label="Drive path"
              data-slot="drive-breadcrumbs"
              className="flex min-w-0 flex-1 items-center gap-0.5 overflow-x-auto no-scrollbar"
            >
              {breadcrumbs.map((crumb, idx) => {
                const isLast = idx === breadcrumbs.length - 1;
                return (
                  <React.Fragment key={crumb.path || "__root"}>
                    {idx > 0 && (
                      <ChevronRight
                        className="size-3 shrink-0 text-muted-foreground-3"
                        aria-hidden="true"
                      />
                    )}
                    <button
                      type="button"
                      onClick={() => {
                        setCurrentDir(crumb.path);
                        setSearchQuery("");
                      }}
                      className={cn(
                        "inline-flex h-6 max-w-[140px] shrink-0 cursor-pointer items-center gap-1 rounded-[4px] px-1.5 text-caption outline-none transition-colors hover:bg-secondary/70 focus-visible:ring-1 focus-visible:ring-ring/40",
                        isLast
                          ? "font-medium text-foreground"
                          : "text-muted-foreground-2 hover:text-foreground",
                      )}
                    >
                      {idx === 0 && (
                        <HardDrive className="size-3 shrink-0 text-muted-foreground-2" aria-hidden="true" />
                      )}
                      <span className="truncate">{crumb.label}</span>
                    </button>
                  </React.Fragment>
                );
              })}
            </nav>

            <div className="flex shrink-0 items-center gap-1">
              <Button
                type="button"
                variant={searchOpen ? "secondary" : "ghost"}
                size="icon-sm"
                aria-label="Search Drive"
                title="Search Drive"
                onClick={() => {
                  setSearchOpen((v) => {
                    if (v) setSearchQuery("");
                    return !v;
                  });
                }}
                className="size-7"
              >
                <Search className="size-3.5" />
              </Button>

              {/* Grid / List toggle */}
              <div
                role="group"
                aria-label="View layout"
                data-slot="drive-view-toggle"
                className="inline-flex h-7 items-center rounded-[5px] border-[0.5px] border-border-1 bg-secondary/45 p-0.5"
              >
                <button
                  type="button"
                  aria-label="Grid view"
                  aria-pressed={viewMode === "grid"}
                  onClick={() => setViewMode("grid")}
                  className={cn(
                    "inline-flex size-6 cursor-pointer items-center justify-center rounded-[4px] transition-colors",
                    viewMode === "grid"
                      ? "bg-card text-foreground shadow-2xs"
                      : "text-muted-foreground-2 hover:text-foreground",
                  )}
                >
                  <LayoutGrid className="size-3.5" />
                </button>
                <button
                  type="button"
                  aria-label="List view"
                  aria-pressed={viewMode === "list"}
                  onClick={() => setViewMode("list")}
                  className={cn(
                    "inline-flex size-6 cursor-pointer items-center justify-center rounded-[4px] transition-colors",
                    viewMode === "list"
                      ? "bg-card text-foreground shadow-2xs"
                      : "text-muted-foreground-2 hover:text-foreground",
                  )}
                >
                  <List className="size-3.5" />
                </button>
              </div>

              {canEdit && (
                <>
                  <Popover open={newFolderOpen} onOpenChange={setNewFolderOpen}>
                    <PopoverTrigger
                      render={
                        <Button
                          type="button"
                          variant="ghost"
                          size="icon-sm"
                          aria-label="New folder"
                          title="New folder"
                          className="size-7"
                        />
                      }
                    >
                      <FolderPlus className="size-3.5" />
                    </PopoverTrigger>
                    <PopoverContent align="end" className="w-64 p-2.5">
                      <form onSubmit={handleCreateFolder} className="flex flex-col gap-2">
                        <span className="text-caption font-medium text-foreground">New folder</span>
                        <Input
                          value={newFolderName}
                          onChange={(e) => setNewFolderName(e.target.value)}
                          placeholder="renders"
                          autoFocus
                          className="h-7 text-caption"
                        />
                        <div className="flex items-center justify-end gap-1.5">
                          <Button
                            type="button"
                            variant="ghost"
                            size="xs"
                            onClick={() => setNewFolderOpen(false)}
                          >
                            Cancel
                          </Button>
                          <Button
                            type="submit"
                            variant="plate"
                            size="xs"
                            disabled={!newFolderName.trim() || createFolderMutation.isPending}
                          >
                            Create
                          </Button>
                        </div>
                      </form>
                    </PopoverContent>
                  </Popover>

                  <Button
                    type="button"
                    variant="outline"
                    size="sm"
                    onClick={() => fileInputRef.current?.click()}
                    disabled={Boolean(uploadStatus)}
                    className="h-7 px-2 text-caption"
                  >
                    <Upload className="size-3.5" aria-hidden="true" />
                    <span>Upload</span>
                  </Button>
                </>
              )}
            </div>
          </div>

          {/* Inline search bar */}
          {searchOpen && (
            <div className="flex items-center gap-1.5 border-b-[0.5px] border-border-1 bg-secondary/20 px-2.5 py-1.5">
              <Search className="size-3.5 shrink-0 text-muted-foreground-3" aria-hidden="true" />
              <input
                type="text"
                value={searchQuery}
                onChange={(e) => setSearchQuery(e.target.value)}
                placeholder="Filter files across Drive…"
                autoFocus
                className="h-6 min-w-0 flex-1 bg-transparent text-caption text-foreground outline-none placeholder:text-muted-foreground-3"
              />
              {searchQuery && (
                <button
                  type="button"
                  aria-label="Clear search"
                  onClick={() => setSearchQuery("")}
                  className="inline-flex size-5 cursor-pointer items-center justify-center rounded text-muted-foreground-3 hover:text-foreground"
                >
                  <X className="size-3" />
                </button>
              )}
            </div>
          )}

          {/* Active upload status strip */}
          {uploadStatus && (
            <div className="flex items-center gap-2 border-b-[0.5px] border-border-1 bg-secondary/35 px-3 py-1.5 text-caption text-foreground">
              <DotGridLoader size={9} label="Uploading" className="shrink-0" />
              <span className="min-w-0 flex-1 truncate">Uploading {uploadStatus.name}…</span>
              <span className="shrink-0 font-mono text-micro text-muted-foreground-2 tabular-nums">
                {uploadStatus.progress}%
              </span>
            </div>
          )}

          {/* Main browser area */}
          <div className="min-h-0 flex-1 overflow-y-auto">
            {listQuery.isLoading ? (
              <DriveBrowserSkeleton mode={viewMode} />
            ) : listQuery.error && !isMissingOwnerDir ? (
              <div className="flex flex-col items-center justify-center gap-2 px-4 py-12 text-center">
                <p className="text-label font-medium text-foreground">Couldn't load Drive</p>
                <p className="text-caption text-muted-foreground-2">{listQuery.error.message}</p>
                <Button type="button" variant="outline" size="sm" onClick={() => void listQuery.refetch()}>
                  Retry
                </Button>
              </div>
            ) : visibleEntries.length === 0 ? (
              <div
                data-slot="drive-empty-state"
                className="flex flex-col items-center justify-center gap-2.5 px-5 py-12 text-center"
              >
                <div className="flex size-10 items-center justify-center rounded-xl border-[0.5px] border-border-1 bg-secondary/45">
                  <HardDrive className="size-4 text-muted-foreground-2" aria-hidden="true" />
                </div>
                <div className="flex flex-col gap-0.5">
                  <p className="text-label font-medium text-foreground">
                    {trimmedQuery
                      ? "No matching artifacts"
                      : currentDir === OWNER_UPLOADS_DIR
                        ? "No owner uploads yet"
                        : currentDir
                          ? "This folder is empty"
                          : "Captain Drive is empty"}
                  </p>
                  <p className="max-w-[260px] text-caption text-muted-foreground-2">
                    {trimmedQuery
                      ? `Nothing matched "${trimmedQuery}".`
                      : currentDir === OWNER_UPLOADS_DIR
                        ? "Images and files pasted into this captain's chat land here automatically under owner/YYYY-MM-DD/."
                        : "Drop images or reports here, or upload from an agent with ton drive put."}
                  </p>
                </div>
                {!trimmedQuery && canEdit && (
                  <Button
                    type="button"
                    variant="outline"
                    size="sm"
                    onClick={() => fileInputRef.current?.click()}
                  >
                    <Upload className="size-3.5" aria-hidden="true" />
                    Upload files
                  </Button>
                )}
              </div>
            ) : viewMode === "grid" ? (
              <div
                data-slot="drive-grid"
                className="grid grid-cols-[repeat(auto-fill,minmax(126px,1fr))] gap-2 p-3"
              >
                {visibleEntries.map((entry) => {
                  const cat = classifyDriveEntry(entry);
                  const isFolder = cat === "folder";
                  const isOwnerFolder = isOwnerUploadsEntry(entry);
                  const isVirtual = isVirtualOwnerUploadsEntry(entry);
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
                      data-owner-uploads={isOwnerFolder ? "true" : undefined}
                      className="group relative flex flex-col overflow-hidden rounded-lg border-[0.5px] border-border-1 bg-card/60 transition-[border-color,background-color] duration-150 hover:border-border-2 hover:bg-card"
                    >
                      <button
                        type="button"
                        onClick={() => {
                          if (isFolder) {
                            setCurrentDir(entry.path);
                            setSearchQuery("");
                          } else {
                            setSelectedPath(entry.path);
                            setSelectedVersion(null);
                          }
                        }}
                        title={isOwnerFolder ? `${displayName} (owner/)` : entry.path}
                        className="flex flex-1 cursor-pointer flex-col text-left outline-none focus-visible:ring-1 focus-visible:ring-ring/40"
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
                          ) : isFolder ? (
                            <Folder className="size-7 text-muted-foreground-2/80" aria-hidden="true" />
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
                          {!isFolder && entry.version > 1 && (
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
                            {isOwnerFolder
                              ? entry.updatedAt
                                ? `owner/ · ${formatRelativeTime(entry.updatedAt)}`
                                : "owner/"
                              : isFolder
                                ? formatRelativeTime(entry.updatedAt)
                                : `${formatDriveBytes(entry.sizeBytes)} · ${formatRelativeTime(entry.updatedAt)}`}
                          </span>
                        </div>
                      </button>

                      {/* Quiet hover menu */}
                      {!isVirtual && (
                        <div className="absolute top-1 right-1 opacity-0 transition-opacity group-focus-within:opacity-100 group-hover:opacity-100">
                          <EntryActionMenu
                            captainId={captainId}
                            entry={entry}
                            canEdit={canEdit}
                            onCopyLink={handleCopyEntryLink}
                            onCopyMarkdown={handleCopyEntryMarkdown}
                            onMove={openMoveDialog}
                            onDelete={handleDeleteEntry}
                          />
                        </div>
                      )}
                    </div>
                  );
                })}
              </div>
            ) : (
              <div
                data-slot="drive-list"
                className="flex flex-col divide-y-[0.5px] divide-border-1/70 px-2 py-1.5"
              >
                {visibleEntries.map((entry) => {
                  const cat = classifyDriveEntry(entry);
                  const isFolder = cat === "folder";
                  const isOwnerFolder = isOwnerUploadsEntry(entry);
                  const isVirtual = isVirtualOwnerUploadsEntry(entry);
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
                      data-slot="drive-list-row"
                      data-owner-uploads={isOwnerFolder ? "true" : undefined}
                      className="group flex h-10 items-center gap-2 rounded-md px-1.5 transition-colors hover:bg-row-hover"
                    >
                      <button
                        type="button"
                        onClick={() => {
                          if (isFolder) {
                            setCurrentDir(entry.path);
                            setSearchQuery("");
                          } else {
                            setSelectedPath(entry.path);
                            setSelectedVersion(null);
                          }
                        }}
                        title={isOwnerFolder ? `${displayName} (owner/)` : entry.path}
                        className="flex min-w-0 flex-1 cursor-pointer items-center gap-2 text-left outline-none"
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
                            <DriveCategoryIcon
                              entry={entry}
                              className="size-3.5 text-muted-foreground-2"
                            />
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
                          {isFolder ? "Folder" : formatDriveBytes(entry.sizeBytes)}
                        </span>
                        {entry.updatedAt && (
                          <span className="hidden shrink-0 text-micro text-muted-foreground-3 tabular-nums sm:inline">
                            {formatRelativeTime(entry.updatedAt)}
                          </span>
                        )}
                      </button>

                      {!isVirtual && (
                        <div className="flex shrink-0 items-center gap-0.5 opacity-0 transition-opacity group-focus-within:opacity-100 group-hover:opacity-100">
                          {!isFolder && (
                            <button
                              type="button"
                              aria-label={`Copy link for ${entry.name}`}
                              title="Copy link"
                              onClick={() => void handleCopyEntryLink(entry)}
                              className="inline-flex size-6 cursor-pointer items-center justify-center rounded-[4px] text-muted-foreground-2 hover:bg-secondary hover:text-foreground"
                            >
                              <Link2 className="size-3" />
                            </button>
                          )}
                          <EntryActionMenu
                            captainId={captainId}
                            entry={entry}
                            canEdit={canEdit}
                            onCopyLink={handleCopyEntryLink}
                            onCopyMarkdown={handleCopyEntryMarkdown}
                            onMove={openMoveDialog}
                            onDelete={handleDeleteEntry}
                          />
                        </div>
                      )}
                    </div>
                  );
                })}
              </div>
            )}
          </div>

          {/* Quiet quota footer — fixed height + matching skeleton while loading (zero layout shift) */}
          <div
            data-slot="drive-quota-footer"
            className="flex h-8 shrink-0 items-center gap-2.5 border-t-[0.5px] border-border-1 bg-secondary/20 px-3 text-micro text-muted-foreground-3 tabular-nums"
          >
            {listQuery.isLoading ? (
              <>
                <Skeleton className="h-2.5 w-24 rounded-[3px]" />
                <Skeleton className="h-1 flex-1 rounded-full" />
                <Skeleton className="h-2.5 w-20 rounded-[3px]" />
              </>
            ) : listQuery.data ? (
              <>
                <span className="shrink-0">{formatDriveBytes(usedBytes)} in this Drive</span>
                {quotaBytes > 0 && (
                  <>
                    <div className="h-1 flex-1 overflow-hidden rounded-full bg-secondary">
                      <div
                        className="h-full rounded-full bg-foreground/35 transition-[width] duration-200 ease-out motion-reduce:transition-none"
                        style={{ width: `${Math.max(quotaPct, workspaceUsedBytes > 0 ? 2 : 0)}%` }}
                      />
                    </div>
                    <span className="shrink-0">
                      {formatDriveBytes(workspaceUsedBytes)} / {formatDriveBytes(quotaBytes)}
                    </span>
                  </>
                )}
              </>
            ) : null}
          </div>
        </>
      )}

      {/* Drag & drop overlay */}
      {dragActive && canEdit && (
        <div
          data-slot="drive-drop-overlay"
          className="pointer-events-none absolute inset-2 z-20 flex flex-col items-center justify-center gap-2 rounded-xl border border-dashed border-foreground/30 bg-background/85 backdrop-blur-[2px]"
        >
          <Upload className="size-5 text-foreground/80" aria-hidden="true" />
          <p className="text-label font-medium text-foreground">
            Drop files to upload{currentDir ? ` to /${currentDir}` : ""}
          </p>
          <p className="text-micro text-muted-foreground-2">Up to 100 MiB per file</p>
        </div>
      )}

      {/* Rename / Move dialog */}
      <Dialog open={Boolean(moveTarget)} onOpenChange={(open) => !open && setMoveTarget(null)}>
        <DialogContent className="sm:max-w-[380px]">
          <form onSubmit={handleConfirmMove} className="flex flex-col gap-3">
            <DialogHeader>
              <DialogTitle>Rename or move</DialogTitle>
              <DialogDescription>
                Enter the new path inside this captain's Drive.
              </DialogDescription>
            </DialogHeader>
            <Input
              value={moveDest}
              onChange={(e) => setMoveDest(e.target.value)}
              placeholder="renders/home.png"
              autoFocus
              className="h-8 font-mono text-caption"
            />
            <DialogFooter>
              <Button
                type="button"
                variant="outline"
                size="sm"
                onClick={() => setMoveTarget(null)}
              >
                Cancel
              </Button>
              <Button
                type="submit"
                variant="plate"
                size="sm"
                disabled={!moveDest.trim() || moveMutation.isPending}
              >
                Save path
              </Button>
            </DialogFooter>
          </form>
        </DialogContent>
      </Dialog>
    </div>
  );
}

function EntryActionMenu({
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
          <button
            type="button"
            aria-label={`Actions for ${entry.name}`}
            onClick={(e) => e.stopPropagation()}
            className="inline-flex size-6 cursor-pointer items-center justify-center rounded-[4px] bg-card/85 text-muted-foreground-2 backdrop-blur-xs transition-colors hover:bg-secondary hover:text-foreground"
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
