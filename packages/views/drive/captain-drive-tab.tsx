import * as React from "react";
import { FolderPlus, Upload } from "lucide-react";
import { isCaptainRefusal, useDriveFolders } from "@ton618/core";
import { Button } from "@ton618/ui";
import { FileSearchRow, useSettledQuery } from "../files/file-search-row";
import { useScrollMemory } from "../files/tree-view-memory";
import { DriveQuotaFooter } from "./drive-quota-footer";
import { DriveTree, type DriveTreeHandle } from "./drive-tree";
import { useDriveUploads } from "./use-drive-uploads";

export interface CaptainDriveTabProps {
  captainId: string;
  /** False leaves out everything that changes the Drive. */
  canEdit?: boolean;
  /** The open file. */
  selected?: string | null;
  /** A folder that should be in sight, once. */
  showFolder?: string | null;
  onFolderShown?: () => void;
  onOpen: (path: string, keep: boolean) => void;
  /** A file or folder got another path, or none; "" stands for the whole Drive. */
  onMoved: (from: string, to: string | null) => void;
}

/** A captain's or workstream's Drive: search, the tree of Files, uploads by drop or button, and what is used of it. */
export function CaptainDriveTab({ captainId, canEdit = true, selected, showFolder, onFolderShown, onOpen, onMoved }: CaptainDriveTabProps): React.JSX.Element {
  const [search, setSearch] = React.useState("");
  const query = useSettledQuery(search);
  const searchRef = React.useRef<HTMLInputElement>(null);
  const scroller = React.useRef<HTMLDivElement>(null);
  const picker = React.useRef<HTMLInputElement>(null);
  const pickFor = React.useRef("");
  const tree = React.useRef<DriveTreeHandle>(null);
  const uploads = useDriveUploads(captainId);
  useScrollMemory(`drive:${captainId}`, scroller);
  const [folderInSight, setFolderInSight] = React.useState<string | null>(null);
  React.useEffect(() => {
    if (!showFolder) return;
    setFolderInSight(showFolder);
    onFolderShown?.();
  }, [showFolder, onFolderShown]);

  const [top] = useDriveFolders(captainId, [""]);
  const refused = isCaptainRefusal(top?.error);

  const leaveSearch = React.useCallback(() => setSearch(""), []);
  const pick = (folder: string) => {
    pickFor.current = folder;
    picker.current?.click();
  };
  return (
    <div data-slot="captain-drive-tab" className="flex min-h-0 min-w-0 flex-1 flex-col overflow-hidden">
      <input ref={picker} type="file" multiple className="sr-only" tabIndex={-1} aria-hidden="true" onChange={(e) => {
        uploads.upload([...(e.target.files ?? [])], pickFor.current);
        e.target.value = "";
      }} />
      <FileSearchRow value={search} onChange={setSearch} inputRef={searchRef} placeholder="Search drive">
        {canEdit && !refused && (
          <>
            <Button variant="ghost" size="icon-xs" aria-label="New folder" title="New folder" className="text-muted-foreground-2 hover:text-foreground" onClick={() => tree.current?.newFolder()}><FolderPlus strokeWidth={1.6} /></Button>
            <Button variant="ghost" size="icon-xs" aria-label="Upload files" title="Upload files" className="text-muted-foreground-2 hover:text-foreground" onClick={() => pick("")}><Upload strokeWidth={1.6} /></Button>
          </>
        )}
      </FileSearchRow>
      <div ref={scroller} data-slot="drive-scroll" className="scroll-fade-y min-h-0 flex-1 overflow-y-auto overscroll-contain px-2 pt-1.5 pb-4">
        <DriveTree
          captainId={captainId} canEdit={canEdit} query={query} typing={search.trim() !== query} scroller={scroller} handle={tree}
          selected={selected ?? (folderInSight ? `${folderInSight}/.` : null)} onOpen={onOpen} onMoved={onMoved} onUpload={uploads.upload} onPickFiles={pick} onLeaveSearch={leaveSearch}
        />
      </div>
      <DriveQuotaFooter
        loading={Boolean(top?.isLoading)} loaded={Boolean(top?.data) && !refused} upload={uploads.state}
        usedBytes={top?.data?.usedBytes ?? 0} workspaceUsedBytes={top?.data?.workspaceUsedBytes ?? 0} quotaBytes={top?.data?.quotaBytes ?? 0}
      />
    </div>
  );
}
