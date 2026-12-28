import * as React from "react";
import {
  ChevronRight,
  FolderPlus,
  HardDrive,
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
  searchOpen: boolean;
  onToggleSearch: () => void;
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
  searchOpen,
  onToggleSearch,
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
  return (
    <>
      {/* Top toolbar: breadcrumbs + controls (28px controls, hairline chrome) */}
      <div className="flex h-10 shrink-0 items-center gap-1.5 border-b-[0.5px] border-border-1 px-3">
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
                    strokeWidth={1.6}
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
                    "h-6 max-w-[140px] gap-1.5 px-1.5 text-[12.5px] [&_svg]:stroke-[1.6] [&_svg:not([class*='size-'])]:size-3.5",
                    isLast
                      ? "font-medium text-foreground"
                      : "font-normal text-muted-foreground-2 hover:text-foreground",
                  )}
                >
                  {idx === 0 && (
                    <HardDrive
                      strokeWidth={1.6}
                      className="text-muted-foreground-2"
                      aria-hidden="true"
                    />
                  )}
                  <span className="truncate">{crumb.label}</span>
                </Button>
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
            onClick={onToggleSearch}
            className="size-7 text-muted-foreground-2 hover:text-foreground"
          >
            <Search strokeWidth={1.6} className="size-3.5" />
          </Button>

          {/* Grid / List toggle: borderless soft-grey pill track matching Capy 0.13.1 */}
          <div
            role="group"
            aria-label="View layout"
            data-slot="drive-view-toggle"
            className="inline-flex h-7 items-center rounded-md bg-secondary/60 p-0.5"
          >
            <Button
              type="button"
              variant="ghost"
              size="icon-xs"
              aria-label="Grid view"
              aria-pressed={viewMode === "grid"}
              onClick={() => onViewModeChange("grid")}
              className={cn(
                "size-6 rounded-[4px] border-0",
                viewMode === "grid"
                  ? "bg-card text-foreground hover:bg-card"
                  : "text-muted-foreground-2 hover:bg-transparent hover:text-foreground",
              )}
            >
              <LayoutGrid strokeWidth={1.6} className="size-3.5" />
            </Button>
            <Button
              type="button"
              variant="ghost"
              size="icon-xs"
              aria-label="List view"
              aria-pressed={viewMode === "list"}
              onClick={() => onViewModeChange("list")}
              className={cn(
                "size-6 rounded-[4px] border-0",
                viewMode === "list"
                  ? "bg-card text-foreground hover:bg-card"
                  : "text-muted-foreground-2 hover:bg-transparent hover:text-foreground",
              )}
            >
              <List strokeWidth={1.6} className="size-3.5" />
            </Button>
          </div>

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
                  <FolderPlus strokeWidth={1.6} className="size-3.5" />
                </PopoverTrigger>
                <PopoverContent align="end" className="w-64 p-2.5 flat-overlay">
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
                        type="button"
                        variant="ghost"
                        size="xs"
                        onClick={() => onNewFolderOpenChange(false)}
                      >
                        Cancel
                      </Button>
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
                size="sm"
                onClick={onRequestUpload}
                disabled={Boolean(uploadStatus)}
                className="h-7 px-2 text-[12.5px] font-medium text-muted-foreground-1 hover:bg-secondary hover:text-foreground"
              >
                <Upload strokeWidth={1.6} className="size-3.5" aria-hidden="true" />
                <span>Upload</span>
              </Button>
            </>
          )}
        </div>
      </div>

      {/* Inline search bar */}
      {searchOpen && (
        <div className="flex items-center gap-1.5 border-b-[0.5px] border-border-1 bg-secondary/20 px-2.5 py-1.5">
          <Search
            className="size-3.5 shrink-0 text-muted-foreground-3"
            aria-hidden="true"
          />
          <Input
            type="text"
            value={searchQuery}
            onChange={(e) => onSearchQueryChange(e.target.value)}
            placeholder="Filter files across Drive…"
            autoFocus
            className="h-6 min-w-0 flex-1 rounded-none border-0 bg-transparent px-0 py-0 text-caption text-foreground shadow-none outline-none focus-visible:border-0 focus-visible:shadow-none focus-visible:ring-0 placeholder:text-muted-foreground-3"
          />
          {searchQuery && (
            <Button
              type="button"
              variant="ghost"
              size="icon-xs"
              aria-label="Clear search"
              onClick={() => onSearchQueryChange("")}
              className="size-5 text-muted-foreground-3 hover:text-foreground [&_svg:not([class*='size-'])]:size-3"
            >
              <X />
            </Button>
          )}
        </div>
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
