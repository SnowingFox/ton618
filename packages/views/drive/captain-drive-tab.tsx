import * as React from "react";
import { Upload } from "lucide-react";
import {
  buildDriveFilePath,
  useCreateDriveFolder,
  useDeleteDriveEntry,
  isCaptainRefusal,
  useDriveEntries,
  useMoveDriveEntry,
  useUploadDriveFile,
  type DriveEntry,
} from "@ton618/core";
import {
  Button,
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
  Input,
  cn,
  copyText,
  toast,
} from "@ton618/ui";
import {
  DriveBrowserBody,
  DriveQuotaFooter,
  type DriveViewMode,
} from "./drive-browser-views";
import { PanelScrollArea } from "../workspace-panel/panel-scroll-area";
import { DriveFilePreviewPane } from "./drive-file-preview";
import {
  OWNER_UPLOADS_DIR,
  buildDriveBreadcrumbs,
  driveMarkdownSnippet,
  driveParentPath,
  withOwnerUploadsFolder,
} from "./drive-model";
import { DriveToolbar } from "./drive-toolbar";

export interface CaptainDriveTabProps {
  captainId: string;
  /** Optional path to open directly in the preview pane (e.g. from Overview or transcript link). */
  initialPath?: string | null;
  onInitialPathHandled?: () => void;
  onBackToFiles?: () => void;
  /** When false, hides upload / new folder / move / restore / delete controls (read-only viewer). */
  canEdit?: boolean;
  className?: string;
}

const MAX_CLIENT_UPLOAD_BYTES = 100 * 1024 * 1024;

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
  onBackToFiles,
  canEdit = true,
  className,
}: CaptainDriveTabProps): React.JSX.Element {
  const [currentDir, setCurrentDir] = React.useState("");
  const [selectedPath, setSelectedPath] = React.useState<string | null>(() => initialPath?.replace(/\\/g, "/").replace(/^\/+|\/+$/g, "") || null);
  const [selectedVersion, setSelectedVersion] = React.useState<number | null>(
    null,
  );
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
  const listQuery = useDriveEntries(captainId, listParams, { enabled: !selectedPath });
  const uploadMutation = useUploadDriveFile();
  const createFolderMutation = useCreateDriveFolder();
  const moveMutation = useMoveDriveEntry();
  const deleteMutation = useDeleteDriveEntry();

  // Lost access closes the open file and forgets the folder, before anything of them is drawn again.
  const refused = isCaptainRefusal(listQuery.error);
  React.useLayoutEffect(() => {
    if (!refused) return;
    setSelectedPath(null);
    setSelectedVersion(null);
    setCurrentDir("");
    setMoveTarget(null);
  }, [refused]);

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
  const breadcrumbs = React.useMemo(
    () => buildDriveBreadcrumbs(currentDir),
    [currentDir],
  );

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
              setUploadStatus({
                name: file.name,
                progress: Math.round(fraction * 100),
              }),
          });
          uploadedCount += 1;
          lastUploadedName = file.name;
        } catch (err) {
          toast.error(
            err instanceof Error ? err.message : `Couldn't upload ${file.name}`,
          );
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
          if (selectedPath === entry.path) {
            setSelectedPath(null);
            onBackToFiles?.();
          }
          toast.success(`Removed ${entry.name}`);
        },
        onError: (err) =>
          toast.error(err.message || `Couldn't delete ${entry.name}`),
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

  return (
    <div
      data-slot="captain-drive-tab"
      onDragEnter={handleDragEnter}
      onDragLeave={handleDragLeave}
      onDragOver={handleDragOver}
      onDrop={handleDrop}
      className={cn(
        "@container/drive relative flex min-h-0 flex-1 flex-col overflow-hidden",
        className,
      )}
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
          backLabel={onBackToFiles ? "Back to Files" : "Back to Drive"}
          onDirectory={(directory) => {
            setCurrentDir(directory);
            setSearchQuery("");
            setSelectedPath(null);
            setSelectedVersion(null);
          }}
          onBack={() => {
            if (onBackToFiles) return onBackToFiles();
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
          {onBackToFiles && (
            <Button variant="ghost" size="xs" onClick={onBackToFiles} className="m-1 w-fit">Back to Files</Button>
          )}
          <DriveToolbar
            breadcrumbs={breadcrumbs}
            onNavigateDir={(dirPath) => {
              setCurrentDir(dirPath);
              setSearchQuery("");
            }}
            searchOpen={searchOpen}
            onToggleSearch={() => {
              setSearchOpen((v) => {
                if (v) setSearchQuery("");
                return !v;
              });
            }}
            searchQuery={searchQuery}
            onSearchQueryChange={setSearchQuery}
            viewMode={viewMode}
            onViewModeChange={setViewMode}
            canEdit={canEdit}
            newFolderOpen={newFolderOpen}
            onNewFolderOpenChange={setNewFolderOpen}
            newFolderName={newFolderName}
            onNewFolderNameChange={setNewFolderName}
            createFolderPending={createFolderMutation.isPending}
            onCreateFolder={handleCreateFolder}
            uploadStatus={uploadStatus}
            onRequestUpload={() => fileInputRef.current?.click()}
          />

          {/* Main browser area */}
          <PanelScrollArea>
            <DriveBrowserBody
              captainId={captainId}
              viewMode={viewMode}
              loading={listQuery.isLoading}
              error={
                listQuery.error && !isMissingOwnerDir ? listQuery.error : null
              }
              entries={visibleEntries}
              currentDir={currentDir}
              trimmedQuery={trimmedQuery}
              canEdit={canEdit}
              onRetry={() => void listQuery.refetch()}
              onRequestUpload={() => fileInputRef.current?.click()}
              onOpenFolder={(folderPath) => {
                setCurrentDir(folderPath);
                setSearchQuery("");
              }}
              onOpenFile={(filePath) => {
                setSelectedPath(filePath);
                setSelectedVersion(null);
              }}
              onCopyLink={handleCopyEntryLink}
              onCopyMarkdown={handleCopyEntryMarkdown}
              onMove={openMoveDialog}
              onDelete={handleDeleteEntry}
            />
          </PanelScrollArea>

          {/* Quiet quota footer — fixed height, one line, bar only above 50% */}
          <DriveQuotaFooter
            loading={listQuery.isLoading}
            loaded={Boolean(listQuery.data)}
            usedBytes={usedBytes}
            workspaceUsedBytes={workspaceUsedBytes}
            quotaBytes={quotaBytes}
          />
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
          <p className="text-micro text-muted-foreground-2">
            Up to 100 MiB per file
          </p>
        </div>
      )}

      {/* Rename / Move dialog */}
      <Dialog
        open={Boolean(moveTarget)}
        onOpenChange={(open) => !open && setMoveTarget(null)}
      >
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
