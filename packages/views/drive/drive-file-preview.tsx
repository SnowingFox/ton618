import * as React from "react";
import {
  PanelLeft,
  Check,
  Copy,
  Download,
  ExternalLink,
  Link2,
  MoreHorizontal,
  Pencil,
  Trash2,
} from "lucide-react";
import {
  buildDriveFilePath,
  useApi,
  useDriveFileText,
  useDriveStat,
  usePlatform,
  useRestoreDriveVersion,
  type DriveEntry,
} from "@ton618/core";
import {
  Button,
  FileTypeIcon,
  CodeViewer,
  Dialog,
  DialogContent,
  DialogTitle,
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
  Markdown,
  MarkdownImageResolverProvider,
  Skeleton,
  cn,
  copyText,
  isServerAssetSrc,
  parseDriveFileHref,
  threadImageUrl,
  toast,
} from "@ton618/ui";
import { FileName } from "../common/file-name";
import { formatRelativeTime } from "../common/format";
import { DriveFileBreadcrumbs, DriveOutline, useDriveHeadings } from "./drive-document-navigation";
import { DriveCategoryIcon } from "./drive-browser-views";
import {
  MAX_DRIVE_TEXT_PREVIEW_BYTES,
  classifyDriveEntry,
  driveCodeLanguage,
  driveMarkdownSnippet,
  formatDriveBytes,
} from "./drive-model";
import { DrivePdfPreview, LargePreviewFallback } from "./drive-pdf-preview";
import { VersionHistoryPopover } from "./drive-version-popover";

export function DriveFilePreviewPane({
  captainId,
  path,
  initialVersion,
  canEdit,
  onBack,
  backLabel,
  onDirectory,
  onSelectPath,
  onRequestMove,
  onDelete,
}: {
  captainId: string;
  path: string;
  initialVersion?: number | null;
  canEdit: boolean;
  onBack: () => void;
  backLabel: string;
  onDirectory: (path: string) => void;
  onSelectPath: (nextPath: string, version?: number | null) => void;
  onRequestMove: (entry: DriveEntry) => void;
  onDelete: (entry: DriveEntry) => void;
}): React.JSX.Element {
  const api = useApi();
  const platform = usePlatform();
  const statQuery = useDriveStat(captainId, path);
  const restoreMutation = useRestoreDriveVersion();
  const [previewVersion, setPreviewVersion] = React.useState<number | null>(
    initialVersion ?? null,
  );
  const [mdMode, setMdMode] = React.useState<"rendered" | "raw">("rendered");
  const [copiedLink, setCopiedLink] = React.useState(false);
  const [lightboxOpen, setLightboxOpen] = React.useState(false);

  React.useEffect(() => {
    setPreviewVersion(initialVersion ?? null);
    setMdMode("rendered");
    setLightboxOpen(false);
  }, [path, initialVersion]);

  const entry = statQuery.error ? undefined : statQuery.data?.entry;
  const versions = entry ? statQuery.data?.versions ?? [] : [];
  const activeVersionRecord = React.useMemo(
    () =>
      previewVersion !== null
        ? (versions.find((v) => v.version === previewVersion) ?? null)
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

  const textQuery = useDriveFileText(
    captainId,
    path,
    previewVersion ?? undefined,
    { enabled: needsTextFetch },
  );

  const rendered = category === "markdown" && mdMode === "rendered";
  const { viewport, article, headings, jump } = useDriveHeadings(path, textQuery.data, rendered, previewVersion);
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
      if (url.startsWith("#")) {
        try { jump(decodeURIComponent(url.slice(1))); } catch { /* Invalid fragment. */ }
        return;
      }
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
    [api.baseUrl, captainId, onSelectPath, platform, jump],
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
        onError: (err) =>
          toast.error(err.message || "Couldn't restore version"),
      },
    );
  };

  return (
    <div
      data-slot="drive-preview-pane"
      className="flex min-h-0 flex-1 flex-col overflow-hidden"
    >
      <div className="flex h-9 shrink-0 items-center gap-1 px-2">
        <div className="mr-auto inline-flex h-7 min-w-0 items-center gap-1.5 rounded-md bg-secondary px-2 text-caption" title={path}>
          <FileTypeIcon name={entry?.name || path} className="size-3.5 shrink-0" />
          <FileName name={entry?.name ?? path.split("/").pop() ?? path} />
        </div>
        {category === "markdown" && (
          <Button variant="ghost" size="xs" className="h-6 shrink-0 text-micro" onClick={() => setMdMode(rendered ? "raw" : "rendered")}>
            {rendered ? "Source" : "Preview"}
          </Button>
        )}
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
          variant="ghost"
          size="icon-sm"
          nativeButton={false}
          aria-label="Download file"
          title="Download"
          className="size-7 shrink-0"
          disabled={!entry}
          render={<a href={entry ? downloadUrl : undefined} download={entry?.name} />}
        >
          <Download className="size-3.5" />
        </Button>

      </div>
      <div className="flex h-9 shrink-0 items-center gap-1 border-b-[0.5px] border-border-1 px-2">
        <Button variant="ghost" size="icon-sm" aria-label={backLabel} title={backLabel} onClick={onBack} className="size-7 shrink-0">
          <PanelLeft className="size-3.5" />
        </Button>
        <DriveFileBreadcrumbs path={path} onDirectory={onDirectory} />
        {rendered && <DriveOutline headings={headings} jump={jump} />}
        <Button
          type="button"
          variant="ghost"
          size="icon-sm"
          aria-label="Copy link"
          disabled={!entry}
          title="Copy Drive link"
          onClick={() => void handleCopyLink()}
          className="size-7 shrink-0"
        >
          {copiedLink ? (
            <Check className="size-3.5 text-success" />
          ) : (
            <Link2 className="size-3.5" />
          )}
        </Button>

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
              <DropdownMenuItem
                onClick={() => void platform.openExternal(fileUrl)}
              >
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
            Viewing version{" "}
            <span className="font-mono font-medium text-foreground">
              v{previewVersion}
            </span>
          </span>
          <Button
            type="button"
            variant="ghost"
            size="xs"
            onClick={() => setPreviewVersion(null)}
            className="h-6 px-1.5 text-micro"
          >
            Latest (v{entry.version})
          </Button>
          {canEdit && (
            <Button
              type="button"
              variant="soft"
              size="xs"
              disabled={restoreMutation.isPending}
              onClick={() => handleRestore(previewVersion)}
              className="h-6 px-1.5 text-micro"
            >
              Restore
            </Button>
          )}
        </div>
      )}

      {/* Preview body */}
      <div ref={viewport} data-slot="drive-reader" className={cn("min-h-0 min-w-0 flex-1 overflow-auto", !rendered && "p-3")}>
        {statQuery.isLoading ? (
          <div className="flex flex-col gap-2.5" aria-hidden="true">
            <Skeleton className="h-56 w-full rounded-lg" />
            <Skeleton className="h-4 w-2/3 rounded-[3px]" />
          </div>
        ) : statQuery.error || !entry ? (
          <div className="flex flex-col items-center justify-center gap-1.5 rounded-lg border-[0.5px] border-border-1 bg-card/50 px-4 py-10 text-center">
            <p className="text-caption text-muted-foreground-2">
              {statQuery.error?.message ||
                "This artifact may have been moved or deleted."}
            </p>
            <Button type="button" variant="ghost" size="xs" onClick={onBack}>
              {backLabel}
            </Button>
          </div>
        ) : category === "image" ? (
          <div className="flex flex-col gap-3">
            <Button
              type="button"
              variant="ghost"
              onClick={() => setLightboxOpen(true)}
              aria-label={`Zoom ${entry.name}`}
              className="group relative flex h-auto min-h-[180px] w-full cursor-zoom-in items-center justify-center overflow-hidden rounded-lg border-[0.5px] border-border-1 bg-secondary/35 p-2 hover:bg-secondary/45 active:brightness-100"
            >
              <img
                src={fileUrl}
                alt={entry.name}
                className="block max-h-[460px] max-w-full rounded-[4px] object-contain transition-opacity duration-150"
              />
            </Button>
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
          <div className={cn("min-w-0", rendered && "mx-auto w-full max-w-3xl px-4 py-5 @[420px]/drive:p-6")}>
            {effectiveSize > MAX_DRIVE_TEXT_PREVIEW_BYTES ? (
              <LargePreviewFallback entry={entry} downloadUrl={downloadUrl} />
            ) : textQuery.isLoading ? (
              <div className="flex flex-col gap-2">
                <Skeleton className="h-4 w-1/2" />
                <Skeleton className="h-3.5 w-full" />
                <Skeleton className="h-3.5 w-5/6" />
              </div>
            ) : textQuery.error ? (
              <p className="text-caption text-muted-foreground-2">
                {textQuery.error.message}
              </p>
            ) : mdMode === "rendered" ? (
              <MarkdownImageResolverProvider resolve={resolveMarkdownImage}>
                <article ref={article} className="min-w-0 text-foreground [overflow-wrap:anywhere] [&_img]:max-w-full [&_pre]:max-w-full [&_pre]:overflow-x-auto [&_h1]:text-[21px] [&_h2]:mt-7 [&_h2]:text-[17px] [&_h3]:mt-5 [&_h3]:text-[15px]">
                  {textQuery.data?.trim() ? (
                    <Markdown mode="full" onUrlClick={handlePreviewUrlClick}>
                      {textQuery.data}
                    </Markdown>
                  ) : (
                    <span className="text-muted-foreground-3">(empty)</span>
                  )}
                </article>
              </MarkdownImageResolverProvider>
            ) : (
              <div className="overflow-hidden rounded-lg border-[0.5px] border-border-1 bg-card/65">
                <CodeViewer
                  code={textQuery.data ?? ""}
                  language="markdown"
                  wrap
                />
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
            <div className="flex flex-col gap-2">
              <Skeleton className="h-3.5 w-full" />
              <Skeleton className="h-3.5 w-4/5" />
              <Skeleton className="h-3.5 w-11/12" />
            </div>
          ) : textQuery.error ? (
            <p className="text-caption text-muted-foreground-2">
              {textQuery.error.message}
            </p>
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
          <div className="flex flex-col items-center justify-center gap-2 rounded-lg border-[0.5px] border-border-1 bg-card/55 px-6 py-10 text-center">
            <div className="flex items-center gap-2 text-caption text-muted-foreground-2 tabular-nums">
              <DriveCategoryIcon
                entry={entry}
                className="size-3.5 text-muted-foreground-3"
              />
              <span className="font-medium text-foreground">{entry.name}</span>
              <span aria-hidden="true" className="text-muted-foreground-3">
                ·
              </span>
              <span>{effectiveMime || "application/octet-stream"}</span>
              <span aria-hidden="true" className="text-muted-foreground-3">
                ·
              </span>
              <span>{formatDriveBytes(effectiveSize)}</span>
            </div>
            <Button
              variant="ghost"
              size="xs"
              nativeButton={false}
              render={<a href={downloadUrl} download={entry.name} />}
            >
              <Download className="size-3" aria-hidden="true" />
              Download file
            </Button>
          </div>
        )}

        {/* The document path and version already appear in the reader header. */}
        {entry && !rendered && (
          <div className="mt-3 flex flex-wrap items-center gap-x-2.5 gap-y-1 rounded-md border-[0.5px] border-border-1/80 bg-secondary/25 px-2.5 py-2 text-micro text-muted-foreground-2">
            <span className="font-mono text-muted-foreground-1">
              {entry.path}
            </span>
            <span aria-hidden="true" className="text-muted-foreground-3">
              ·
            </span>
            <span className="tabular-nums">
              {formatDriveBytes(effectiveSize)}
            </span>
            {effectiveMime && (
              <>
                <span aria-hidden="true" className="text-muted-foreground-3">
                  ·
                </span>
                <span>{effectiveMime}</span>
              </>
            )}
            {effectiveSha && (
              <>
                <span aria-hidden="true" className="text-muted-foreground-3">
                  ·
                </span>
                <span className="font-mono">{effectiveSha.slice(0, 10)}</span>
              </>
            )}
            {(entry.authorName || entry.authorKind) && (
              <>
                <span aria-hidden="true" className="text-muted-foreground-3">
                  ·
                </span>
                <span>by {entry.authorName || entry.authorKind}</span>
              </>
            )}
            <span aria-hidden="true" className="text-muted-foreground-3">
              ·
            </span>
            <span className="tabular-nums">
              Updated {formatRelativeTime(entry.updatedAt)}
            </span>
          </div>
        )}
      </div>
    </div>
  );
}
