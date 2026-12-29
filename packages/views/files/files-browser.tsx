import * as React from "react";
import { BookOpen, FolderGit2, HardDrive, ListFilter, RefreshCw } from "lucide-react";
import {
  isCaptainRefusal, useBotFiles, useDriveFolders, usePlatform, useTargets, useThreadAccess,
  type ExecutionTarget, type Thread, type ThreadFolder,
} from "@ton618/core";
import { Button, Pressable, cn } from "@ton618/ui";
import { DriveTree } from "../drive/drive-tree";
import { driveCaptainId } from "../thread/thread-images";
import { NoFolderState, useWorkspaceFilesState } from "../thread/workspace-files-availability";
import type { DocumentKind, DocumentRef } from "../workspace-panel/document-tab-ids";
import { FileSearchRow, useFileSearchFocus, useSettledQuery } from "./file-search-row";
import { FileTree, FileTreeSkeleton } from "./file-tree";
import { PROJECT_LIST_MAX, ProjectTree } from "./project-tree";
import { searchRows, searchTerms, type TreeRow } from "./tree-rows-model";
import { useOpenFolders, useScrollMemory } from "./tree-view-memory";

export interface FilesBrowserProps {
  threadId: string;
  thread?: Thread;
  /** Where the thread works; the project tree never shows another folder (TON-367). */
  folder: ThreadFolder;
  isBot: boolean;
  /** The document that is open. */
  selected?: DocumentRef | null;
  /** A folder of the project that should be in sight, once. */
  showFolder?: string | null;
  onFolderShown?: () => void;
  onOpen: (kind: DocumentKind, path: string, keep: boolean) => void;
  onMoved: (from: string, to: string | null) => void;
}

const OPEN: ReadonlySet<string> = new Set(["drive", "project", "home"]);
/** The longest word finds the fewest files. */
const longest = (query: string) => searchTerms(query).sort((a, b) => b.length - a.length)[0];

/** The name of a place whose files follow. A click folds them away. */
function SourceRow({ title, icon: Icon, open, onToggle, onRefresh, children }: {
  title: string;
  icon: React.ComponentType<{ className?: string; strokeWidth?: number }>;
  open: boolean;
  onToggle: () => void;
  onRefresh: () => void;
  children?: React.ReactNode;
}) {
  return (
    <div className="group/source relative flex h-7 items-center max-sm:h-[38px]">
      <Pressable aria-expanded={open} onClick={onToggle} className="flex h-full min-w-0 flex-1 items-center gap-1.5 rounded-md px-2 text-left text-[12.5px] text-foreground transition-colors duration-100 hover:bg-row-hover">
        <Icon strokeWidth={1.6} className="size-3.5 shrink-0 text-muted-foreground-2" />
        <span className="min-w-0 flex-1 truncate">{title}</span>
        <span className="flex shrink-0 items-center gap-1.5 transition-opacity duration-100 pointer-fine:group-hover/source:opacity-0 group-focus-within/source:opacity-0">{children}</span>
      </Pressable>
      <Button variant="ghost" size="icon-xs" aria-label={`Refresh ${title}`} title="Refresh" onClick={onRefresh} className="absolute right-1 size-5 text-muted-foreground-2 opacity-0 transition-opacity duration-100 hover:text-foreground focus-visible:opacity-100 group-hover/source:opacity-100 pointer-coarse:hidden">
        <RefreshCw strokeWidth={1.6} className="size-3" />
      </Button>
    </div>
  );
}

function Computer({ target, worktree }: { target: ExecutionTarget; worktree: boolean }) {
  return (
    <>
      {worktree && <span className="text-[11.5px] text-muted-foreground-2">Worktree</span>}
      <span data-slot="files-device-pill" className="inline-flex max-w-[140px] items-center gap-1.5 rounded-full border-[0.5px] border-border-2 bg-card px-2 py-0.5 text-[11.5px] text-foreground/85">
        <span aria-hidden="true" className={cn("size-1.5 shrink-0 rounded-full", target.status === "online" ? "bg-success" : "bg-muted-foreground-3")} />
        <span className="truncate">{target.name}</span>
      </span>
    </>
  );
}

/** One search and one tree for all files a thread can see: its captain's Drive, its folder, and the captain's home. */
export function FilesBrowser({ threadId, thread, folder, isBot, selected, showFolder, onFolderShown, onOpen, onMoved }: FilesBrowserProps): React.JSX.Element {
  const [search, setSearch] = React.useState("");
  const query = useSettledQuery(search);
  const typing = search.trim() !== query;
  const [changedOnly, setChangedOnly] = React.useState(false);
  const [folderInSight, setFolderInSight] = React.useState<string | null>(null);
  const searchRef = React.useRef<HTMLInputElement>(null);
  const scroller = React.useRef<HTMLDivElement>(null);
  useFileSearchFocus(threadId, searchRef);
  useScrollMemory(`files:${threadId}`, scroller);
  React.useEffect(() => {
    if (!showFolder) return;
    setFolderInSight(showFolder);
    onFolderShown?.();
  }, [showFolder, onFolderShown]);

  const { canEdit } = useThreadAccess(thread);
  const { open, toggle, add } = useOpenFolders(`sources:${threadId}`, OPEN);
  // A search shows every place, also one that is folded away: what comes next in the Drive should stay in sight.
  const leaveSearchForDrive = React.useCallback(() => { setSearch(""); add(["drive"]); }, [add]);
  const captainId = driveCaptainId(thread) ?? (isBot ? threadId : undefined);
  const targetId = thread?.targetId;
  const { data: targets } = useTargets();
  const target = targetId ? targets?.find((t) => t.id === targetId) : undefined;

  const all = useWorkspaceFilesState(targetId, folder, { limit: PROJECT_LIST_MAX, staleTime: 30_000 });
  // A folder that fits is searched here at once; of a larger one the server knows the rest.
  const partial = (all.filesQuery.data?.length ?? 0) >= PROJECT_LIST_MAX;
  const asked = useWorkspaceFilesState(partial && query ? targetId : undefined, folder, { limit: PROJECT_LIST_MAX, staleTime: 30_000, query: longest(query) });
  const files = partial && query ? { ...asked, noFolder: all.noFolder } : all;
  const [driveTop] = useDriveFolders(captainId, [""], { enabled: Boolean(captainId) });
  const home = useBotFiles(isBot ? threadId : undefined);

  const driveDenied = !captainId || isCaptainRefusal(driveTop?.error) || [403, 404].includes((driveTop?.error as { status?: number } | null)?.status ?? 0);
  const hasProject = Boolean(targetId && (!all.noFolder || !captainId || folder.byServer));
  const changes = all.gitQuery.data?.files.length ?? 0;
  const rootName = folder.cwd?.split(/[\\/]/).filter(Boolean).pop() || "Repository";
  const isMac = usePlatform().os === "macos";

  const homeRows = React.useMemo<TreeRow[]>(() => {
    const listed = home.data?.files ?? [];
    const rows: TreeRow[] = query
      ? searchRows(listed, query, 1, () => ({}))
      : listed.map(({ path }) => ({ type: "item", path, name: path, isDir: false, depth: 1, parent: null, expanded: false }));
    return rows.length > 0 ? rows : [{ type: "note", key: "none", depth: 1, text: query ? "No matches" : "No files yet" }];
  }, [home.data, query]);

  const shown = (source: string) => Boolean(query) || open.has(source);
  const pathOf = (...kinds: DocumentKind[]) => (selected && kinds.includes(selected.kind) ? selected.path : null);
  return (
    <div data-slot="files-browser" className="flex min-h-0 min-w-0 flex-1 flex-col">
      <FileSearchRow value={search} onChange={setSearch} inputRef={searchRef} placeholder="Search files" shortcut={isMac ? "⌘P" : "Ctrl P"}>
        {(changes > 0 || changedOnly) && (
          <Button size="icon-xs" variant="ghost" aria-label="Changed files only" title="Changed files only" aria-pressed={changedOnly} onClick={() => setChangedOnly(!changedOnly)} className="text-muted-foreground-2 hover:text-foreground aria-pressed:bg-secondary aria-pressed:text-foreground">
            <ListFilter strokeWidth={1.6} />
          </Button>
        )}
      </FileSearchRow>
      <div ref={scroller} data-slot="files-scroll" className="scroll-fade-y min-h-0 flex-1 overflow-y-auto overscroll-contain px-2 pt-1.5 pb-4">
        {!driveDenied && !changedOnly && (
          <section>
            <SourceRow title={isBot ? thread?.title || "Captain" : "Captain"} icon={HardDrive} open={shown("drive")} onToggle={() => toggle("drive")} onRefresh={() => void driveTop?.refetch()} />
            {shown("drive") && (
              <DriveTree captainId={captainId!} canEdit={isBot && canEdit} query={query} typing={typing} scroller={scroller} base={1} selected={pathOf("drive")} onOpen={(path, keep) => onOpen("drive", path, keep)} onMoved={onMoved} onLeaveSearch={leaveSearchForDrive} />
            )}
          </section>
        )}
        {hasProject && (
          <section>
            <SourceRow title={rootName} icon={FolderGit2} open={shown("project")} onToggle={() => toggle("project")} onRefresh={all.retry}>
              {target && <Computer target={target} worktree={Boolean(thread?.worktreePath)} />}
            </SourceRow>
            {shown("project") && (
              <ProjectTree files={files} folder={folder} viewKey={`project:${targetId}:${folder.cwd ?? ""}`} query={query} typing={typing} changedOnly={changedOnly} scroller={scroller}
                selected={pathOf("file", "diff")} show={folderInSight} onOpen={(path, keep) => onOpen("file", path, keep)} onOpenChanges={(path) => onOpen("diff", path, false)} />
            )}
          </section>
        )}
        {isBot && !changedOnly && (
          <section>
            <SourceRow title="Captain Home" icon={BookOpen} open={shown("home")} onToggle={() => toggle("home")} onRefresh={() => void home.refetch()} />
            {shown("home") && (home.error ? (
              <div className="flex h-7 items-center gap-1 px-2 text-[12.5px] text-muted-foreground-2">Couldn't load these files <Button size="xs" variant="ghost" onClick={() => void home.refetch()}>Retry</Button></div>
            ) : home.isLoading || typing ? <FileTreeSkeleton depth={1} /> : (
              <FileTree label="Captain Home" rows={homeRows} scroller={scroller} selected={pathOf("home")} onToggle={() => undefined} onOpen={(path, keep) => onOpen("home", path, keep)} />
            ))}
          </section>
        )}
        {!isBot && !hasProject && driveDenied && <NoFolderState size="sm" folder={folder} />}
      </div>
    </div>
  );
}
