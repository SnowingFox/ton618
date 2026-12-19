import * as React from "react";
import {
  ArrowLeft,
  ArrowUpRight,
  Check,
  Copy,
  RefreshCw,
  RotateCw,
  Save,
  Search,
  X,
} from "lucide-react";
import {
  useBotFile,
  useBotFiles,
  usePlatform,
  useSaveBotFile,
  useTargetFile,
  type BotFileEntry,
  type Thread,
} from "@ton618/core";
import {
  Button,
  IconButton,
  Input,
  Markdown,
  Skeleton,
  Textarea,
  cn,
  copyText,
  sanitizeSvg,
  toast,
} from "@ton618/ui";
import { WorkspaceTreeList, fileIconForName } from "../thread/file-workspace";

export interface FilesTabProps {
  threadId: string;
  thread?: Thread;
  /** Target-validated working directory (never a cross-target local path). */
  cwd?: string;
  isBot: boolean;
  focusedBotFilePath?: string | null;
  onFocusBotFile: (path: string | null) => void;
  onOpenWorkspaceFile?: (path: string) => void;
  className?: string;
}

type BotFilesSectionKey = "rules" | "notes_memory" | "reports_renders";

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

function classifyBotFile(file: BotFileEntry): BotFilesSectionKey {
  if (
    file.path === "SOUL.md" ||
    file.path === "CREW.md" ||
    file.category === "rule"
  ) {
    return "rules";
  }
  if (
    file.path === "NOTES.md" ||
    file.path === "MEMORY.md" ||
    file.path.startsWith("memory/") ||
    file.category === "note" ||
    file.category === "memory"
  ) {
    return "notes_memory";
  }
  return "reports_renders";
}

/* -------------------------------------------------------------------------- */
/* Bot Home File Viewer & Editor                                              */
/* -------------------------------------------------------------------------- */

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
        <Button
          type="button" variant="ghost"
          size="xs"
          onClick={onBack}
          className="inline-flex h-6 cursor-pointer items-center gap-1 rounded-md px-1.5 text-micro font-medium text-muted-foreground-1 transition-colors hover:bg-secondary hover:text-foreground"
        >
          <ArrowLeft className="size-3" />
          <span>Back</span>
        </Button>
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
        <IconButton
          type="button"
          onClick={handleCopy} label="Copy file content" size="icon-xs"
          className="inline-flex size-6 shrink-0 cursor-pointer items-center justify-center rounded-md text-muted-foreground-2 hover:bg-secondary hover:text-foreground"
        >
          {copied ? <Check className="size-3" /> : <Copy className="size-3" />}
        </IconButton>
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
              <Button
                key={item.id}
                type="button" variant="ghost" shape="square"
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
              </Button>
            ))}
          </div>

          {mode === "edit" && (
            <div className="flex items-center gap-1.5">
              {dirty && (
                <Button
                  type="button" variant="ghost"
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
            type="button" variant="outline"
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

/* -------------------------------------------------------------------------- */
/* Bot Home Files List                                                        */
/* -------------------------------------------------------------------------- */

const BOT_FILE_SECTIONS: ReadonlyArray<{
  key: BotFilesSectionKey;
  label: string;
}> = [
  { key: "rules", label: "Rules" },
  { key: "notes_memory", label: "Notes & Memory" },
  { key: "reports_renders", label: "Reports & Renders" },
];

function BotHomeFilesList({
  botId,
  onSelectFile,
}: {
  botId: string;
  onSelectFile: (path: string) => void;
}): React.JSX.Element {
  const filesQuery = useBotFiles(botId);
  const [filter, setFilter] = React.useState("");

  const grouped = React.useMemo(() => {
    const q = filter.trim().toLowerCase();
    const map: Record<BotFilesSectionKey, BotFileEntry[]> = {
      rules: [],
      notes_memory: [],
      reports_renders: [],
    };
    for (const file of filesQuery.data?.files ?? []) {
      if (
        q &&
        !file.path.toLowerCase().includes(q) &&
        !file.name.toLowerCase().includes(q)
      ) {
        continue;
      }
      map[classifyBotFile(file)].push(file);
    }
    return map;
  }, [filesQuery.data?.files, filter]);

  if (filesQuery.isLoading) {
    return (
      <div className="flex flex-col gap-2" aria-hidden="true">
        {Array.from({ length: 5 }, (_, i) => (
          <Skeleton key={i} className="h-9 w-full rounded-md" />
        ))}
      </div>
    );
  }

  if (filesQuery.error && !filesQuery.data) {
    return (
      <div className="flex flex-col gap-2 rounded-lg border-[0.5px] border-dashed border-border-2 p-3">
        <p className="text-micro text-muted-foreground-2">
          {filesQuery.error.message || "Couldn't list bot files."}
        </p>
        <Button
          type="button" variant="outline"
          size="xs"
          className="self-start"
          onClick={() => void filesQuery.refetch()}
        >
          <RotateCw className="size-3" />
          Retry
        </Button>
      </div>
    );
  }

  const totalCount =
    grouped.rules.length +
    grouped.notes_memory.length +
    grouped.reports_renders.length;

  return (
    <div className="flex flex-col gap-2.5">
      <div className="flex items-center gap-1.5">
        <div className="relative flex min-w-0 flex-1 items-center">
          <Search className="pointer-events-none absolute left-2 size-3.5 text-muted-foreground-3" />
          <Input
            value={filter}
            onChange={(e) => setFilter(e.target.value)}
            placeholder="Filter bot files…"
            aria-label="Filter bot files"
            className="h-7 w-full rounded-md border-[0.5px] border-border-1 bg-card/60 pr-6 pl-7 text-caption text-foreground outline-none placeholder:text-muted-foreground-3 focus-visible:border-border-3"
          />
          {filter && (
            <IconButton
              type="button" label="Clear filter" size="icon-xs"
              onClick={() => setFilter("")}
              className="absolute right-1.5 inline-flex size-4 cursor-pointer items-center justify-center rounded-sm text-muted-foreground-3 hover:text-foreground"
            >
              <X className="size-3" />
            </IconButton>
          )}
        </div>
        <IconButton
          type="button" label="Refresh files" size="icon-sm"
          onClick={() => void filesQuery.refetch()}
          className="inline-flex size-7 shrink-0 cursor-pointer items-center justify-center rounded-md border-[0.5px] border-border-1 bg-card/60 text-muted-foreground-2 transition-colors hover:bg-secondary hover:text-foreground"
        >
          <RefreshCw className="size-3.5" />
        </IconButton>
      </div>

      {totalCount === 0 ? (
        <div className="rounded-lg border-[0.5px] border-dashed border-border-2 px-3 py-5 text-center text-micro text-muted-foreground-2">
          {filter.trim() ? "No matching bot files." : "No files in bot home yet."}
        </div>
      ) : (
        BOT_FILE_SECTIONS.map((sec) => {
          const items = grouped[sec.key];
          if (items.length === 0) return null;
          return (
            <section key={sec.key} className="flex flex-col gap-1">
              <div className="flex items-center gap-1.5 px-1 text-micro font-medium text-muted-foreground-2">
                <span>{sec.label}</span>
                <span className="text-muted-foreground-3 tabular-nums">
                  {items.length}
                </span>
              </div>
              <div className="flex flex-col gap-0.5">
                {items.map((file) => (
                  <Button
                    key={file.path}
                    type="button" variant="ghost" shape="square"
                    onClick={() => onSelectFile(file.path)}
                    className="group/bf flex w-full cursor-pointer items-center gap-2 rounded-md px-2 py-1.5 text-left transition-colors hover:bg-secondary/75"
                  >
                    {fileIconForName(file.path)}
                    <span className="flex min-w-0 flex-1 flex-col">
                      <span className="truncate font-mono text-micro font-medium text-foreground/90 group-hover/bf:text-foreground">
                        {file.path}
                      </span>
                      {file.excerpt?.trim() && (
                        <span className="truncate text-[11px] text-muted-foreground-3">
                          {file.excerpt.trim().split("\n")[0]}
                        </span>
                      )}
                    </span>
                    <span className="shrink-0 text-[10.5px] text-muted-foreground-3 tabular-nums">
                      {formatBytes(file.size)}
                    </span>
                  </Button>
                ))}
              </div>
            </section>
          );
        })
      )}

      {filesQuery.data?.home && (
        <span
          title={filesQuery.data.home}
          className="truncate px-1 font-mono text-[10px] text-muted-foreground-3"
        >
          {filesQuery.data.home}
        </span>
      )}
    </div>
  );
}

/* -------------------------------------------------------------------------- */
/* Project / Workspace Target Files List + Quick Preview                      */
/* -------------------------------------------------------------------------- */

function WorkspaceTargetFilesList({
  targetId,
  cwd,
  onOpenWorkspaceFile,
}: {
  targetId?: string;
  cwd?: string;
  onOpenWorkspaceFile?: (path: string) => void;
}): React.JSX.Element {
  const [previewPath, setPreviewPath] = React.useState<string | null>(null);
  const previewQuery = useTargetFile(
    targetId,
    cwd,
    previewPath ?? undefined,
    { enabled: Boolean(previewPath) },
  );

  if (!targetId || !cwd) {
    return (
      <div className="px-3 py-3">
        <div className="rounded-lg border-[0.5px] border-dashed border-border-2 px-3 py-5 text-center text-micro text-muted-foreground-2">
          No workspace directory attached to this thread.
        </div>
      </div>
    );
  }

  if (previewPath) {
    const file = previewQuery.data;
    return (
      <div className="flex flex-col gap-2 px-3 py-3">
        <div className="flex items-center gap-1.5">
          <Button
            type="button" variant="ghost"
            size="xs"
            onClick={() => setPreviewPath(null)}
            className="inline-flex h-6 cursor-pointer items-center gap-1 rounded-md px-1.5 text-micro font-medium text-muted-foreground-1 hover:bg-secondary hover:text-foreground"
          >
            <ArrowLeft className="size-3" />
            <span>Files</span>
          </Button>
          <span
            title={previewPath}
            className="min-w-0 flex-1 truncate font-mono text-micro font-medium text-foreground"
          >
            {previewPath}
          </span>
          {onOpenWorkspaceFile && (
            <Button
              type="button" variant="outline"
              size="xs"
              onClick={() => onOpenWorkspaceFile(previewPath)}
            >
              <span>Open in tab</span>
              <ArrowUpRight className="size-3" />
            </Button>
          )}
        </div>

        {previewQuery.isLoading ? (
          <Skeleton className="h-[220px] w-full rounded-lg" />
        ) : previewQuery.error || !file ? (
          <div className="rounded-lg border-[0.5px] border-dashed border-border-2 p-3 text-micro text-muted-foreground-2">
            {previewQuery.error?.message || "Couldn't read file."}
          </div>
        ) : file.binary ? (
          <div className="rounded-lg border-[0.5px] border-border-1 bg-card/60 p-3 text-micro text-muted-foreground-2">
            Binary file ({formatBytes(file.size)}).
          </div>
        ) : (
          <pre className="max-h-[60vh] overflow-auto rounded-lg border-[0.5px] border-border-1 bg-card/65 p-3 font-mono text-[11px] leading-[16px] text-foreground/90">
            {file.content}
          </pre>
        )}
      </div>
    );
  }

  return (
    <div className="flex min-h-0 flex-1 flex-col overflow-hidden">
      <WorkspaceTreeList
        targetId={targetId}
        cwd={cwd}
        selectedPath={previewPath}
        compact
        onSelectFile={(path) => {
          if (onOpenWorkspaceFile) onOpenWorkspaceFile(path);
          else setPreviewPath(path);
        }}
        onDoubleClickFile={onOpenWorkspaceFile}
      />
    </div>
  );
}

/* -------------------------------------------------------------------------- */
/* Files Tab                                                                  */
/* -------------------------------------------------------------------------- */

export function FilesTab({
  threadId,
  thread,
  cwd,
  isBot,
  focusedBotFilePath,
  onFocusBotFile,
  onOpenWorkspaceFile,
  className,
}: FilesTabProps): React.JSX.Element {
  const [scope, setScope] = React.useState<"bot" | "project">(
    isBot ? "bot" : "project",
  );

  // Switch automatically to Captain Home when an artifact card or external link targets a captain file.
  React.useEffect(() => {
    if (isBot && focusedBotFilePath) {
      setScope("bot");
    }
  }, [isBot, focusedBotFilePath]);

  const effectiveCwd = cwd || thread?.worktreePath || thread?.cwd;
  const showingProjectTree = !(isBot && scope === "bot");

  return (
    <div
      data-slot="workspace-files-tab"
      className={cn(
        "flex min-h-0 flex-1 flex-col",
        showingProjectTree ? "h-full overflow-hidden" : "gap-2.5 overflow-y-auto px-3 py-3",
        className,
      )}
    >
      {isBot && (
        <div
          className={cn(
            "flex shrink-0 items-center gap-1 rounded-md bg-secondary p-0.5",
            showingProjectTree && "mx-3 mt-3 mb-1",
          )}
        >
          {(
            [
              { id: "bot", label: "Captain Home" },
              { id: "project", label: "Project Files" },
            ] as const
          ).map((item) => (
            <Button
              key={item.id}
              type="button" variant="ghost" shape="square"
              aria-pressed={scope === item.id}
              onClick={() => setScope(item.id)}
              className={cn(
                "h-6 flex-1 cursor-pointer rounded-[5px] text-micro font-medium transition-colors",
                scope === item.id
                  ? "bg-popover text-foreground shadow-plate"
                  : "text-muted-foreground-1 hover:text-foreground",
              )}
            >
              {item.label}
            </Button>
          ))}
        </div>
      )}

      {isBot && scope === "bot" ? (
        focusedBotFilePath ? (
          <BotFileDetail
            botId={threadId}
            path={focusedBotFilePath}
            onBack={() => onFocusBotFile(null)}
          />
        ) : (
          <BotHomeFilesList
            botId={threadId}
            onSelectFile={(path) => onFocusBotFile(path)}
          />
        )
      ) : (
        <WorkspaceTargetFilesList
          targetId={thread?.targetId}
          cwd={effectiveCwd}
          onOpenWorkspaceFile={onOpenWorkspaceFile}
        />
      )}
    </div>
  );
}
