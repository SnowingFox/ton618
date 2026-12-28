import * as React from "react";
import {
  ArrowLeft,
  BookOpen,
  FolderGit2,
  HardDrive,
  ListFilter,
  Check,
  Copy,
  RefreshCw,
  RotateCw,
  Save,
  Search,
  X,
} from "lucide-react";
import {
  useDriveEntries,
  useBotFile,
  useBotFiles,
  usePlatform,
  useSaveBotFile,
  useTargets,
  useThreadAccess,
  type TargetFileEntry,
  type Thread,
  type ThreadFolder,
} from "@ton618/core";
import {
  Pressable, Button,
  Input,
  Kbd,
  Markdown,
  Skeleton,
  Textarea,
  cn,
  copyText,
  sanitizeSvg,
  toast,
} from "@ton618/ui";
import { CaptainDriveTab } from "../drive";
import { driveCaptainId } from "../thread/thread-images";
import { FileViewerColumn } from "../thread/workspace-file-viewer";
import { NoFolderState, WorkspaceFilesStateView, useWorkspaceFilesState } from "../thread/workspace-files-availability";
import { ContextFileTree } from "./context-file-tree";

export interface FilesTabProps {
  threadId: string;
  thread?: Thread;
  /** Where the thread works; the project tree never shows another folder (TON-367). */
  folder: ThreadFolder;
  isBot: boolean;
  focusedBotFilePath?: string | null;
  onFocusBotFile: (path: string | null) => void;
  onOpenWorkspaceFile?: (path: string) => void;
  className?: string;
}

function formatBytes(bytes: number | undefined): string {
  if (!bytes || bytes <= 0) return "0 B";
  if (bytes < 1024) return `${bytes} B`;
  if (bytes < 1024 * 1024) {
    return `${(bytes / 1024).toFixed(bytes < 10 * 1024 ? 1 : 0)} KB`;
  }
  return `${(bytes / (1024 * 1024)).toFixed(1)} MB`;
}

function fileExtension(path: string): string {
  const lower = path.toLowerCase();
  const idx = lower.lastIndexOf(".");
  return idx === -1 ? "" : lower.slice(idx + 1);
}

function BotFileDetail({
  botId,
  path,
  onBack,
}: {
  botId: string;
  path: string;
  onBack: () => void;
}): React.JSX.Element {
  const platform = usePlatform();
  const fileQuery = useBotFile(botId, path);
  const saveFile = useSaveBotFile();
  const [mode, setMode] = React.useState<"preview" | "edit">("preview");
  const [draft, setDraft] = React.useState<string>("");
  const [dirty, setDirty] = React.useState(false);
  const [copied, setCopied] = React.useState(false);

  const file = fileQuery.data;

  React.useEffect(() => {
    setMode("preview");
    setDirty(false);
  }, [path]);

  React.useEffect(() => {
    if (file && !dirty) {
      setDraft(file.content);
    }
  }, [file, dirty]);

  const handleSave = () => {
    if (!file || !file.editable) return;
    saveFile.mutate(
      { botId, path, content: draft },
      {
        onSuccess: () => {
          setDirty(false);
          toast.success(`${path} saved`);
        },
        onError: (err) => toast.error(err.message || `Couldn't save ${path}`),
      },
    );
  };

  const handleCopy = async () => {
    const text = mode === "edit" ? draft : (file?.content ?? "");
    if (!text) return;
    if (await copyText(text)) {
      setCopied(true);
      window.setTimeout(() => setCopied(false), 1500);
    }
  };

  const ext = fileExtension(path);

  const renderPreview = (content: string): React.JSX.Element => {
    if (ext === "md" || ext === "markdown" || ext === "mdx") {
      return (
        <div className="rounded-lg border-[0.5px] border-border-1 bg-card/65 p-3 text-caption leading-[1.6] text-foreground">
          {content.trim() ? (
            <Markdown onUrlClick={(url) => void platform.openExternal(url)}>
              {content}
            </Markdown>
          ) : (
            <span className="text-micro text-muted-foreground-3">(empty)</span>
          )}
        </div>
      );
    }

    if (ext === "svg") {
      const sanitized = sanitizeSvg(content);
      if ("error" in sanitized) {
        return (
          <div className="rounded-lg border-[0.5px] border-destructive/30 bg-destructive-soft/30 p-3 text-micro text-destructive">
            Couldn&apos;t safely preview SVG: {sanitized.error}
          </div>
        );
      }
      return (
        <div className="flex items-center justify-center overflow-auto rounded-lg border-[0.5px] border-border-1 bg-card p-3">
          <div
            className="max-w-full [&_svg]:h-auto [&_svg]:max-h-[420px] [&_svg]:max-w-full"
            dangerouslySetInnerHTML={{ __html: sanitized.svg }}
          />
        </div>
      );
    }

    if (ext === "html" || ext === "htm") {
      return (
        <iframe
          sandbox=""
          srcDoc={content}
          title={path}
          className="h-[420px] w-full rounded-lg border-[0.5px] border-border-1 bg-white"
        />
      );
    }

    return (
      <pre className="max-h-[60vh] overflow-auto rounded-lg border-[0.5px] border-border-1 bg-card/65 p-3 font-mono text-micro leading-[17px] break-words whitespace-pre-wrap text-foreground/90">
        {content.trim() ? content : "(empty)"}
      </pre>
    );
  };

  return (
    <div data-slot="bot-file-detail" className="flex flex-col gap-2.5">
      <div className="flex items-center gap-1.5">
        <Pressable
          type="button"
          onClick={onBack}
          className="inline-flex h-6 cursor-pointer items-center gap-1 rounded-md px-1.5 text-micro font-medium text-muted-foreground-1 transition-colors hover:bg-secondary hover:text-foreground"
        >
          <ArrowLeft className="size-3" />
          <span>Back</span>
        </Pressable>
        <span
          title={path}
          className="min-w-0 flex-1 truncate font-mono text-micro font-medium text-foreground"
        >
          {path}
        </span>
        {file && (
          <span className="shrink-0 text-[10.5px] text-muted-foreground-3 tabular-nums">
            {formatBytes(file.size)}
          </span>
        )}
        <Pressable
          type="button"
          onClick={handleCopy}
          aria-label="Copy file content"
          className="inline-flex size-6 shrink-0 cursor-pointer items-center justify-center rounded-md text-muted-foreground-2 hover:bg-secondary hover:text-foreground"
        >
          {copied ? <Check className="size-3" /> : <Copy className="size-3" />}
        </Pressable>
      </div>

      {file?.editable && (
        <div className="flex items-center justify-between gap-2">
          <div className="inline-flex items-center gap-0.5 rounded-md bg-secondary p-0.5">
            {(
              [
                { id: "preview", label: "Preview" },
                { id: "edit", label: "Edit" },
              ] as const
            ).map((item) => (
              <Pressable
                key={item.id}
                type="button"
                aria-pressed={mode === item.id}
                onClick={() => setMode(item.id)}
                className={cn(
                  "h-5.5 cursor-pointer rounded-[4px] px-2 text-[11px] font-medium transition-colors",
                  mode === item.id
                    ? "bg-popover text-foreground shadow-plate"
                    : "text-muted-foreground-1 hover:text-foreground",
                )}
              >
                {item.label}
              </Pressable>
            ))}
          </div>

          {mode === "edit" && (
            <div className="flex items-center gap-1.5">
              {dirty && (
                <Button
                  type="button"
                  variant="ghost"
                  size="xs"
                  onClick={() => {
                    setDraft(file.content);
                    setDirty(false);
                  }}
                >
                  Revert
                </Button>
              )}
              <Button variant="plate"
                type="button"
                size="xs"
                disabled={!dirty || saveFile.isPending}
                onClick={handleSave}
              >
                <Save className="size-3" />
                <span>{saveFile.isPending ? "Saving…" : "Save"}</span>
              </Button>
            </div>
          )}
        </div>
      )}

      {fileQuery.isLoading ? (
        <Skeleton className="h-[220px] w-full rounded-lg" />
      ) : fileQuery.error || !file ? (
        <div className="flex flex-col gap-2 rounded-lg border-[0.5px] border-dashed border-border-2 p-3">
          <p className="text-micro text-muted-foreground-2">
            {fileQuery.error?.message || "Couldn't read file."}
          </p>
          <Button
            type="button"
            variant="outline"
            size="xs"
            className="self-start"
            onClick={() => void fileQuery.refetch()}
          >
            <RotateCw className="size-3" />
            Retry
          </Button>
        </div>
      ) : mode === "edit" && file.editable ? (
        <div className="flex flex-col gap-1">
          <Textarea
            autoFocus
            value={draft}
            spellCheck={false}
            onChange={(e) => {
              setDraft(e.target.value);
              setDirty(e.target.value !== file.content);
            }}
            onKeyDown={(e) => {
              if (e.key === "Enter" && (e.metaKey || e.ctrlKey)) {
                e.preventDefault();
                handleSave();
              }
            }}
            aria-label={path}
            className="min-h-[280px] resize-y font-mono text-micro leading-[17px]"
          />
          <span className="text-[10.5px] text-muted-foreground-3">
            Press ⌘Enter to save changes.
          </span>
        </div>
      ) : (
        <>
          {renderPreview(file.content)}
          {file.truncated && (
            <span className="text-[10.5px] text-muted-foreground-3">
              Preview truncated for large file.
            </span>
          )}
        </>
      )}
    </div>
  );
}

const LIST_LIMIT = 2000;

function LoadError({ retry }: { retry: () => void }) {
  return <div className="flex items-center gap-2 py-1 pl-10 text-caption text-muted-foreground-2">
    Couldn't load files <Button size="xs" variant="ghost" onClick={retry}>Retry</Button>
  </div>;
}

/** Share one search field across the current repository, its captain's Drive and Captain Home. */
export function FilesTab({
  threadId, thread, folder, isBot, focusedBotFilePath, onFocusBotFile, onOpenWorkspaceFile, className,
}: FilesTabProps): React.JSX.Element {
  const [search, setSearch] = React.useState("");
  const [query, setQuery] = React.useState("");
  const [changedOnly, setChangedOnly] = React.useState(false);
  const [preview, setPreview] = React.useState<{ source: "repo" | "drive"; owner: string; path: string } | null>(null);
  const searchRef = React.useRef<HTMLInputElement>(null);
  const { canEdit } = useThreadAccess(thread);
  const captainId = driveCaptainId(thread) ?? (isBot ? threadId : undefined);
  const targetId = thread?.targetId;
  const botPath = isBot && focusedBotFilePath;
  const goBack = () => setPreview(null);
  React.useEffect(() => {
    const timer = window.setTimeout(() => setQuery(search.trim()), 140);
    return () => window.clearTimeout(timer);
  }, [search]);
  React.useEffect(() => { if (botPath) setPreview(null); }, [botPath]);

  const repo = useWorkspaceFilesState(targetId, folder, { limit: LIST_LIMIT, staleTime: 30_000, query: query || undefined });
  const drive = useDriveEntries(captainId, { recursive: true, limit: LIST_LIMIT, q: query || undefined }, { retry: false });
  const home = useBotFiles(isBot ? threadId : undefined);
  const status = React.useMemo(() => new Map((repo.gitQuery.data?.files ?? []).map((f) => [f.path, f.status])), [repo.gitQuery.data]);
  const files = React.useMemo(() => {
    const list = repo.filesQuery.data ?? [];
    return changedOnly ? list.filter((file) => status.has(file.path)) : list;
  }, [repo.filesQuery.data, status, changedOnly]);
  const driveFiles = React.useMemo<TargetFileEntry[]>(() => (drive.data?.entries ?? [])
    .map(({ path, name, kind }) => ({ path, name, isDir: kind === "folder" })), [drive.data]);
  const homeFiles = React.useMemo<TargetFileEntry[]>(() => (home.data?.files ?? [])
    .filter((file) => file.path.toLowerCase().includes(query.toLowerCase()))
    .map(({ path, name }) => ({ path, name, isDir: false })), [home.data, query]);
  const refresh = () => {
    if (targetId) repo.retry();
    if (captainId) void drive.refetch();
    if (isBot) void home.refetch();
  };
  const pending = search.trim() !== query;
  const hasRepo = Boolean(targetId && (!repo.noFolder || !captainId || folder.byServer));
  const driveDenied = [403, 404].includes((drive.error as { status?: number } | null)?.status ?? 0);
  const repoKey = JSON.stringify([targetId, folder.cwd]);
  const validPreview = preview?.source === "drive"
    ? captainId === preview.owner && !driveDenied
    : preview?.source === "repo" && preview.owner === repoKey && hasRepo;
  React.useEffect(() => {
    if (preview && !validPreview) setPreview(null);
  }, [preview, validPreview]);
  const targetsQuery = useTargets();
  const target = React.useMemo(
    () => (targetId ? (targetsQuery.data ?? []).find((t) => t.id === targetId) : undefined),
    [targetsQuery.data, targetId],
  );
  const root = folder.cwd?.split(/[\\/]/).filter(Boolean).pop();
  const iconClass = "size-[15px] shrink-0 stroke-[1.75] text-muted-foreground-2";
  const repoBadge = target ? (
    <span className="ml-auto inline-flex shrink-0 items-center gap-1.5">
      {thread?.worktreePath && (
        <span className="text-[11.5px] font-normal text-muted-foreground-2">Worktree</span>
      )}
      <span
        data-slot="files-device-pill"
        className="inline-flex max-w-[140px] items-center gap-1.5 rounded-full border-[0.5px] border-border-2 bg-card px-2 py-0.5 text-[11.5px] font-normal text-foreground/85"
      >
        <span
          aria-hidden="true"
          className={cn(
            "size-1.5 shrink-0 rounded-full",
            target.status === "online" ? "bg-success" : "bg-muted-foreground-3",
          )}
        />
        <span className="truncate">{target.name}</span>
      </span>
    </span>
  ) : undefined;
  return (
    <div data-slot="workspace-files-tab" className={cn("flex h-full min-h-0 min-w-0 flex-1 flex-col overflow-hidden", className)}>
      <div className={cn("min-h-0 flex-1 flex-col", validPreview || botPath ? "hidden" : "flex")}>
        <div className="flex h-10 shrink-0 items-center gap-2 border-b-[0.5px] border-border-1 px-3">
          <Search strokeWidth={1.75} className="size-3.5 shrink-0 text-muted-foreground-2" />
          <Input ref={searchRef} value={search} onChange={(e) => setSearch(e.target.value)}
            onKeyDown={(e) => { if (e.key === "Escape") setSearch(""); }}
            aria-label="Search files" placeholder="Search files"
            className="h-7 min-w-0 flex-1 rounded-none border-0 bg-transparent px-0 text-[13px] font-normal text-foreground shadow-none outline-none placeholder:text-muted-foreground-2 focus-visible:border-0 focus-visible:ring-0 focus-visible:shadow-none max-sm:text-base" />
          {search ? (
            <Button variant="ghost" size="icon-xs" aria-label="Clear search" className="text-muted-foreground-2 hover:text-foreground" onClick={() => { setSearch(""); searchRef.current?.focus(); }}><X strokeWidth={1.75} /></Button>
          ) : (
            <Kbd className="max-sm:hidden">⌘P</Kbd>
          )}
          <Button variant="ghost" size="icon-xs" aria-label="Refresh files" className="text-muted-foreground-2 hover:text-foreground" onClick={refresh}><RefreshCw strokeWidth={1.75} /></Button>
        </div>
        <div className="min-h-0 flex-1 overflow-y-auto px-2.5 py-2">
          {captainId && !driveDenied && <ContextFileTree title={`${isBot ? thread?.title || "Captain" : "Captain"} · Drive`}
            icon={<HardDrive strokeWidth={1.75} className={iconClass} />} query={query} entries={driveFiles} capped={driveFiles.length >= LIST_LIMIT}
            loading={drive.isLoading || pending} notice={drive.error && <LoadError retry={() => void drive.refetch()} />}
            onOpen={(path) => setPreview({ source: "drive", owner: captainId, path })} />}
          {hasRepo && <ContextFileTree title={root || "Repository"} icon={<FolderGit2 strokeWidth={1.75} className={iconClass} />}
            trailing={repoBadge}
            query={query} entries={files} git={status} capped={(repo.filesQuery.data?.length ?? 0) >= LIST_LIMIT}
            loading={repo.isLoading || pending}
            notice={repo.noFolder ? <NoFolderState folder={folder} size="sm" /> : repo.unavailable && (
              <WorkspaceFilesStateView state={repo.unavailable} machine={repo.machine} onRetry={repo.retry} size="sm" />
            )}
            actions={(status.size > 0 || changedOnly) && (
              <Button size="icon-xs" variant="ghost" aria-label="Changed files only" title="Changed files only" aria-pressed={changedOnly}
                className="text-muted-foreground-2 hover:text-foreground aria-pressed:bg-row-active aria-pressed:text-foreground" onClick={() => setChangedOnly(!changedOnly)}><ListFilter strokeWidth={1.75} /></Button>
            )}
            onOpen={(path) => onOpenWorkspaceFile ? onOpenWorkspaceFile(path) : setPreview({ source: "repo", owner: repoKey, path })} />}
          {isBot && <ContextFileTree title="Captain Home" icon={<BookOpen strokeWidth={1.75} className={iconClass} />} entries={homeFiles}
            query={query} loading={home.isLoading || pending} onOpen={onFocusBotFile}
            notice={home.error && <LoadError retry={() => void home.refetch()} />} />}
          {!isBot && !hasRepo && (!captainId || driveDenied) && <NoFolderState size="sm" folder={folder} />}
        </div>
      </div>
      {botPath ? (
        <div className="min-h-0 overflow-y-auto p-3"><BotFileDetail botId={threadId} path={botPath} onBack={() => onFocusBotFile(null)} /></div>
      ) : validPreview && preview?.source === "drive" && captainId ? (
        <CaptainDriveTab captainId={captainId} initialPath={preview.path} canEdit={isBot && canEdit} onBackToFiles={goBack} />
      ) : validPreview && preview?.source === "repo" && (
        <FileViewerColumn targetId={targetId} folder={folder} filePath={preview.path} treeRailOpen={false} onToggleTreeRail={goBack} />
      )}
    </div>
  );
}
