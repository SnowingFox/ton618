import * as React from "react";
import {
  ChevronRight,
  FolderPlus,
  LayoutGrid,
  List,
  Search,
  Upload,
  X,
} from "lucide-react";
import {
  Button,
  DotGridLoader,
  Input,
  Popover,
  PopoverContent,
  PopoverTrigger,
  cn,
} from "@ton618/ui";
import type { DriveViewMode } from "./drive-browser-views";
import type { DriveBreadcrumb } from "./drive-model";

export interface DriveToolbarProps {
  breadcrumbs: readonly DriveBreadcrumb[];
  onNavigateDir: (path: string) => void;
  searchQuery: string;
  onSearchQueryChange: (query: string) => void;
  viewMode: DriveViewMode;
  onViewModeChange: (mode: DriveViewMode) => void;
  canEdit: boolean;
  newFolderOpen: boolean;
  onNewFolderOpenChange: (open: boolean) => void;
  newFolderName: string;
  onNewFolderNameChange: (name: string) => void;
  createFolderPending: boolean;
  onCreateFolder: (e: React.FormEvent) => void;
  uploadStatus: { name: string; progress: number } | null;
  onRequestUpload: () => void;
}

export function DriveToolbar({
  breadcrumbs,
  onNavigateDir,
  searchQuery,
  onSearchQueryChange,
  viewMode,
  onViewModeChange,
  canEdit,
  newFolderOpen,
  onNewFolderOpenChange,
  newFolderName,
  onNewFolderNameChange,
  createFolderPending,
  onCreateFolder,
  uploadStatus,
  onRequestUpload,
}: DriveToolbarProps): React.JSX.Element {
  const searchRef = React.useRef<HTMLInputElement>(null);
  const inSubfolder = breadcrumbs.length > 1;
  const nextViewMode: DriveViewMode = viewMode === "list" ? "grid" : "list";
  const viewToggleLabel = viewMode === "list" ? "Grid view" : "List view";

  return (
    <>
      {/* Sleek single-line Search drive bar + uniform 28px borderless icon actions (TON-609) */}
      <div
        data-slot="drive-toolbar"
        className="flex h-10 shrink-0 items-center gap-2 border-b-[0.5px] border-border-1 px-3"
      >
        <Search
          strokeWidth={1.75}
          className="size-3.5 shrink-0 text-muted-foreground-2"
          aria-hidden="true"
        />
        <Input
          ref={searchRef}
          type="text"
          value={searchQuery}
          onChange={(e) => onSearchQueryChange(e.target.value)}
          onKeyDown={(e) => {
            if (e.key === "Escape") onSearchQueryChange("");
          }}
          aria-label="Search drive"
          placeholder="Search drive"
          className="h-7 min-w-0 flex-1 rounded-none border-0 bg-transparent px-0 py-0 text-[13px] font-normal text-foreground shadow-none outline-none placeholder:text-muted-foreground-2 focus-visible:border-0 focus-visible:ring-0 focus-visible:shadow-none max-sm:text-base"
        />
        {searchQuery && (
          <Button
            type="button"
            variant="ghost"
            size="icon-xs"
            aria-label="Clear search"
            onClick={() => {
              onSearchQueryChange("");
              searchRef.current?.focus();
            }}
            className="size-6 text-muted-foreground-2 hover:text-foreground"
          >
            <X strokeWidth={1.75} className="size-3.5" />
          </Button>
        )}

        <div className="flex shrink-0 items-center gap-0.5">
          <Button
            type="button"
            variant="ghost"
            size="icon-sm"
            data-slot="drive-view-toggle"
            aria-label={viewToggleLabel}
            aria-pressed={viewMode === "grid"}
            title={viewMode === "list" ? "Switch to grid view" : "Switch to list view"}
            onClick={() => onViewModeChange(nextViewMode)}
            className="size-7 text-muted-foreground-2 hover:text-foreground"
          >
            {viewMode === "list" ? (
              <LayoutGrid strokeWidth={1.75} className="size-[15px]" />
            ) : (
              <List strokeWidth={1.75} className="size-[15px]" />
            )}
          </Button>

          {canEdit && (
            <>
              <Popover
                open={newFolderOpen}
                onOpenChange={onNewFolderOpenChange}
              >
                <PopoverTrigger
                  render={
                    <Button
                      type="button"
                      variant="ghost"
                      size="icon-sm"
                      aria-label="New folder"
                      title="New folder"
                      className="size-7 text-muted-foreground-2 hover:text-foreground"
                    />
                  }
                >
                  <FolderPlus strokeWidth={1.75} className="size-[15px]" />
                </PopoverTrigger>
                <PopoverContent align="end" className="w-60 p-2.5 flat-overlay">
                  <form onSubmit={onCreateFolder} className="flex flex-col gap-2">
                    <span className="text-caption font-medium text-foreground">
                      New folder
                    </span>
                    <Input
                      value={newFolderName}
                      onChange={(e) => onNewFolderNameChange(e.target.value)}
                      placeholder="renders"
                      autoFocus
                      className="h-7 text-caption"
                    />
                    <div className="flex items-center justify-end gap-1.5">
                      <Button
                        type="submit"
                        variant="plate"
                        size="xs"
                        disabled={!newFolderName.trim() || createFolderPending}
                      >
                        Create
                      </Button>
                    </div>
                  </form>
                </PopoverContent>
              </Popover>

              <Button
                type="button"
                variant="ghost"
                size="icon-sm"
                aria-label="Upload files"
                title="Upload files"
                onClick={onRequestUpload}
                disabled={Boolean(uploadStatus)}
                className="size-7 text-muted-foreground-2 hover:text-foreground"
              >
                <Upload strokeWidth={1.75} className="size-[15px]" aria-hidden="true" />
              </Button>
            </>
          )}
        </div>
      </div>

      {/* Compact inline breadcrumb bar — shown ONLY inside a subfolder */}
      {inSubfolder && (
        <nav
          aria-label="Drive path"
          data-slot="drive-breadcrumbs"
          className="flex h-8 shrink-0 items-center gap-0.5 overflow-x-auto border-b-[0.5px] border-border-1 px-2.5 no-scrollbar"
        >
          {breadcrumbs.map((crumb, idx) => {
            const isLast = idx === breadcrumbs.length - 1;
            return (
              <React.Fragment key={crumb.path || "__root"}>
                {idx > 0 && (
                  <ChevronRight
                    strokeWidth={1.75}
                    className="size-3 shrink-0 text-muted-foreground-3"
                    aria-hidden="true"
                  />
                )}
                <Button
                  type="button"
                  variant="ghost"
                  size="xs"
                  onClick={() => onNavigateDir(crumb.path)}
                  className={cn(
                    "h-6 max-w-[140px] px-1.5 text-[12px]",
                    isLast
                      ? "font-medium text-foreground"
                      : "font-normal text-muted-foreground-2 hover:text-foreground",
                  )}
                >
                  <span className="truncate">{crumb.label}</span>
                </Button>
              </React.Fragment>
            );
          })}
        </nav>
      )}

      {/* Active upload status strip */}
      {uploadStatus && (
        <div className="flex items-center gap-2 border-b-[0.5px] border-border-1 bg-secondary/35 px-3 py-1.5 text-caption text-foreground">
          <DotGridLoader size={9} label="Uploading" className="shrink-0" />
          <span className="min-w-0 flex-1 truncate">
            Uploading {uploadStatus.name}…
          </span>
          <span className="shrink-0 font-mono text-micro text-muted-foreground-2 tabular-nums">
            {uploadStatus.progress}%
          </span>
        </div>
      )}
    </>
  );
}
