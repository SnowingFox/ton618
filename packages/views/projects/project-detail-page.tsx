import * as React from "react";
import { useParams, useSearchParams } from "react-router-dom";
import {
  Check,
  ChevronRight,
  Cloud,
  Copy,
  FileCode2,
  FileText,
  FolderGit2,
  GitBranch,
  GitCommitHorizontal,
  MessageSquare,
  MessageSquarePlus,
  Pin,
  PinOff,
  RefreshCw,
  Search,
  Server,
  Settings,
} from "lucide-react";
import {
  useDeleteProject,
  usePlatform,
  useProject,
  useProjectFile,
  useProjectFiles,
  useProjectOverview,
  useTargets,
  useThreads,
  useUpdateProject,
  useCanChangeWorkspaceConfig,
  ADMIN_ONLY_HINT,
  type HarnessId,
  type Project,
  type ProjectCommit,
  type Thread,
} from "@ton618/core";
import {
  Badge,
  Button,
  CodeBlock,
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
  DotGridLoader,
  HarnessLogo,
  Input,
  Markdown,
  SettingsCard,
  SettingsRow,
  SettingsSection,
  Skeleton,
  Tabs,
  TabsContent,
  TabsList,
  TabsTrigger,
  Textarea,
  Tooltip,
  TooltipContent,
  TooltipTrigger,
  cn,
  copyText,
  toast,
} from "@ton618/ui";
import {
  HARNESS_META,
  HARNESS_ORDER,
  compactPath,
  formatCostUsd,
  formatRelativeTime,
  getHarnessLabel,
  getThreadStatusMeta,
} from "../common/format";
import { DeviceOfflineNotice, isDeviceOfflineError } from "../common/device-offline-notice";
import { AdminOnlyNote } from "../common/admin-only-note";
import { AppLink, useNavigation } from "../navigation";
import { TopBar } from "../shell/topbar";
import { useDebouncedValue } from "./combobox";
import { ProjectEnvironmentTab } from "./project-environment-tab";
import {
  ProjectMonogram,
  authorInitials,
  detectCodeLanguage,
  formatCompactAge,
  formatFileSize,
  stripMarkdownInline,
  useLaunchProjectThread,
  usePinnedProjects,
} from "./project-ui";

type ProjectTab =
  | "readme"
  | "threads"
  | "commits"
  | "files"
  | "environment"
  | "settings";

const VALID_TABS = new Set<ProjectTab>([
  "readme",
  "threads",
  "commits",
  "files",
  "environment",
  "settings",
]);

function normalizeTab(raw: string | null): ProjectTab {
  if (raw && VALID_TABS.has(raw as ProjectTab)) {
    return raw as ProjectTab;
  }
  return "readme";
}

function CommitRow({ commit }: { commit: ProjectCommit }): React.JSX.Element {
  const [copied, setCopied] = React.useState(false);

  const handleCopyHash = async () => {
    if (await copyText(commit.hash)) {
      setCopied(true);
      window.setTimeout(() => setCopied(false), 1400);
    }
  };

  return (
    <div className="flex items-center gap-3 px-4 py-2.5 transition-colors hover:bg-row-hover">
      <span
        title={commit.authorName}
        className="grid size-6 shrink-0 place-items-center rounded-full bg-secondary text-[10px] font-semibold text-muted-foreground-1"
      >
        {authorInitials(commit.authorName)}
      </span>
      <div className="min-w-0 flex-1">
        <p className="truncate text-caption font-medium text-foreground">
          {commit.subject}
        </p>
        <p className="mt-0.5 truncate text-micro text-muted-foreground-3">
          {commit.authorName}
        </p>
      </div>
      <button
        type="button"
        onClick={handleCopyHash}
        title={`Copy full commit SHA (${commit.hash})`}
        className="inline-flex h-6 shrink-0 cursor-pointer items-center gap-1 rounded-md border-[0.5px] border-border-1 px-2 font-mono text-[11px] text-muted-foreground-1 transition-colors hover:bg-secondary hover:text-foreground"
      >
        <span>{commit.shortHash}</span>
        {copied ? (
          <Check className="size-3 text-success" />
        ) : (
          <Copy className="size-2.5 opacity-60" />
        )}
      </button>
      <span
        title={commit.authoredAt}
        className="w-10 shrink-0 text-right text-micro text-muted-foreground-3 tabular-nums"
      >
        {formatCompactAge(commit.authoredAt)}
      </span>
    </div>
  );
}

function ProjectThreadRow({ thread }: { thread: Thread }): React.JSX.Element {
  const meta = getThreadStatusMeta(thread.status);
  return (
    <AppLink
      to={`/threads/${thread.id}`}
      className="flex items-center gap-3 px-4 py-2.5 transition-colors hover:bg-row-hover"
    >
      <span className="flex size-5 shrink-0 items-center justify-center">
        <HarnessLogo harness={thread.harness} size={14} />
      </span>
      <div className="min-w-0 flex-1">
        <div className="flex items-center gap-2">
          <span className="truncate text-caption font-medium text-foreground">
            {thread.title || "Untitled thread"}
          </span>
          {meta.tone === "working" && (
            <DotGridLoader size={8} label={meta.label} />
          )}
          {meta.tone === "needs-you" && (
            <Badge variant="secondary" className="text-[10px]">
              {meta.label}
            </Badge>
          )}
          {meta.tone === "error" && (
            <Badge variant="destructive" className="text-[10px]">
              {meta.label}
            </Badge>
          )}
        </div>
        <div className="mt-0.5 flex items-center gap-2 text-micro text-muted-foreground-3">
          <span>{getHarnessLabel(thread.harness)}</span>
          {thread.branch && (
            <span className="inline-flex items-center gap-0.5 font-mono">
              <GitBranch className="size-2.5" />
              {thread.branch}
            </span>
          )}
          {thread.totalCostUsd !== undefined && thread.totalCostUsd > 0 && (
            <span className="tabular-nums">{formatCostUsd(thread.totalCostUsd)}</span>
          )}
        </div>
      </div>
      <span className="shrink-0 text-micro text-muted-foreground-3 tabular-nums">
        {formatRelativeTime(thread.lastActivityAt)}
      </span>
    </AppLink>
  );
}

function ProjectFilesTab({
  project,
  initialPath,
  onUseCloud,
}: {
  project: Project;
  initialPath?: string;
  /** Start a thread on a cloud machine instead (shown when the project's device is offline). */
  onUseCloud?: () => void;
}): React.JSX.Element {
  const platform = usePlatform();
  const [filter, setFilter] = React.useState("");
  const debouncedFilter = useDebouncedValue(filter, 180);
  const [selectedPath, setSelectedPath] = React.useState<string | undefined>(
    initialPath,
  );
  const [showRawMarkdown, setShowRawMarkdown] = React.useState(false);
  const [copied, setCopied] = React.useState(false);

  const filesQuery = useProjectFiles(project.id, debouncedFilter || undefined);
  const files = React.useMemo(() => filesQuery.data ?? [], [filesQuery.data]);

  React.useEffect(() => {
    if (!selectedPath && files.length > 0) {
      const readme = files.find((f) => /^readme\.md$/i.test(f.path));
      setSelectedPath(readme?.path ?? files[0]!.path);
    }
  }, [files, selectedPath]);

  const fileQuery = useProjectFile(project.id, selectedPath);
  const fileData = fileQuery.data;
  const isMarkdown = Boolean(
    selectedPath && /\.(md|mdx|markdown)$/i.test(selectedPath),
  );
  const language = selectedPath ? detectCodeLanguage(selectedPath) : undefined;

  const handleCopyContent = async () => {
    if (!fileData?.content) return;
    if (await copyText(fileData.content)) {
      setCopied(true);
      window.setTimeout(() => setCopied(false), 1400);
    }
  };

  return (
    <div className="grid grid-cols-1 gap-4 lg:grid-cols-[1fr_260px]">
      {/* Left file preview */}
      <div className="flex min-w-0 flex-col overflow-hidden rounded-[var(--radius-card)] border-[0.5px] border-card-hairline bg-card shadow-card">
        <div className="flex h-10 items-center justify-between gap-2 border-b-[0.5px] border-border-1 px-4">
          <div className="flex min-w-0 items-center gap-2">
            <FileText className="size-3.5 shrink-0 text-muted-foreground-3" />
            <span className="truncate font-mono text-caption text-foreground">
              {selectedPath ?? "Select a file"}
            </span>
            {fileData && (
              <span className="shrink-0 text-micro text-muted-foreground-3 tabular-nums">
                {formatFileSize(fileData.size)}
              </span>
            )}
          </div>
          <div className="flex shrink-0 items-center gap-1">
            {isMarkdown && fileData && !fileData.binary && (
              <Button
                type="button"
                variant="ghost"
                size="xs"
                onClick={() => setShowRawMarkdown((v) => !v)}
              >
                {showRawMarkdown ? "Preview" : "Raw"}
              </Button>
            )}
            {fileData && !fileData.binary && fileData.content && (
              <Button
                type="button"
                variant="ghost"
                size="xs"
                onClick={handleCopyContent}
              >
                {copied ? (
                  <Check className="size-3 text-success" />
                ) : (
                  <Copy className="size-3" />
                )}
                <span>{copied ? "Copied" : "Copy"}</span>
              </Button>
            )}
          </div>
        </div>

        <div className="min-h-[360px] max-h-[600px] overflow-auto">
          {!selectedPath ? (
            <div className="flex h-full items-center justify-center p-8 text-caption text-muted-foreground-3">
              Choose a file on the right to inspect its contents.
            </div>
          ) : fileQuery.isLoading ? (
            <div className="flex flex-col gap-2 p-5">
              <Skeleton className="h-4 w-3/4" />
              <Skeleton className="h-4 w-full" />
              <Skeleton className="h-4 w-5/6" />
            </div>
          ) : fileQuery.error ? (
            project.targetId && isDeviceOfflineError(fileQuery.error) ? (
              <div className="p-6">
                <DeviceOfflineNotice
                  onUseCloud={project.repoUrl ? () => onUseCloud?.() : undefined}
                />
              </div>
            ) : (
              <div className="p-6 text-caption text-destructive">
                {fileQuery.error.message}
              </div>
            )
          ) : fileData?.binary ? (
            <div className="p-8 text-center text-caption text-muted-foreground-2">
              Binary file ({formatFileSize(fileData.size)}) — preview unavailable.
            </div>
          ) : fileData ? (
            <div className="flex flex-col">
              {fileData.truncated && (
                <div className="border-b-[0.5px] border-border-1 px-4 py-1.5 text-micro text-muted-foreground-2">
                  Showing first 256 KB of {formatFileSize(fileData.size)}.
                </div>
              )}
              {isMarkdown && !showRawMarkdown ? (
                <div className="px-6 py-5">
                  <Markdown
                    mode="full"
                    onUrlClick={(url) => void platform.openExternal(url)}
                  >
                    {fileData.content}
                  </Markdown>
                </div>
              ) : (
                <div className="p-3">
                  <CodeBlock
                    code={fileData.content}
                    language={language}
                    mode="full"
                    className="my-0"
                  />
                </div>
              )}
            </div>
          ) : null}
        </div>
      </div>

      {/* Right file list */}
      <div className="flex max-h-[600px] flex-col overflow-hidden rounded-[var(--radius-card)] border-[0.5px] border-card-hairline bg-card shadow-card">
        <div className="border-b-[0.5px] border-border-1 p-2">
          <div className="relative">
            <Search className="pointer-events-none absolute top-1/2 left-2.5 size-3 -translate-y-1/2 text-muted-foreground-3" />
            <input
              type="text"
              value={filter}
              onChange={(e) => setFilter(e.target.value)}
              placeholder="Filter files..."
              className="h-7 w-full rounded-md border-[0.5px] border-border-2 bg-field-bg pr-2 pl-7 text-micro text-foreground outline-none placeholder:text-muted-foreground-3 focus:border-ring"
            />
          </div>
        </div>
        <div className="min-h-0 flex-1 overflow-y-auto p-1.5">
          {filesQuery.isLoading ? (
            <div className="flex flex-col gap-1.5 p-2">
              <Skeleton className="h-5 w-full" />
              <Skeleton className="h-5 w-4/5" />
              <Skeleton className="h-5 w-3/4" />
            </div>
          ) : files.length === 0 ? (
            <p className="px-2 py-4 text-center text-micro text-muted-foreground-3">
              No files found
            </p>
          ) : (
            <div className="flex flex-col gap-0.5">
              {files.map((entry) => {
                const active = entry.path === selectedPath;
                return (
                  <button
                    key={entry.path}
                    type="button"
                    onClick={() => {
                      setSelectedPath(entry.path);
                      setShowRawMarkdown(false);
                    }}
                    title={entry.path}
                    className={cn(
                      "flex w-full cursor-pointer items-center gap-1.5 rounded-md px-2 py-1 text-left font-mono text-[11.5px] transition-colors",
                      active
                        ? "bg-row-active font-medium text-foreground"
                        : "text-muted-foreground-1 hover:bg-row-hover hover:text-foreground",
                    )}
                  >
                    <FileCode2 className="size-3 shrink-0 text-muted-foreground-3" />
                    <span className="truncate">{entry.path}</span>
                  </button>
                );
              })}
            </div>
          )}
        </div>
      </div>
    </div>
  );
}

const ACCENT_SWATCHES = [
  "",
  "#2563eb",
  "#0f766e",
  "#7c3aed",
  "#d97706",
  "#dc2626",
  "#059669",
];

function ProjectSettingsTab({
  project,
  onDeleted,
}: {
  project: Project;
  onDeleted: () => void;
}): React.JSX.Element {
  const updateProject = useUpdateProject();
  const deleteProject = useDeleteProject();
  // TON-126: harness, instructions, setup script and delete affect every member's agents here.
  const { canChange: isAdmin } = useCanChangeWorkspaceConfig();

  const [name, setName] = React.useState(project.name);
  const [description, setDescription] = React.useState(project.description ?? "");
  const [defaultBranch, setDefaultBranch] = React.useState(
    project.defaultBranch ?? "",
  );
  const [defaultHarness, setDefaultHarness] = React.useState<HarnessId>(
    project.defaultHarness ?? "claude-code",
  );
  const [setupScript, setSetupScript] = React.useState(project.setupScript ?? "");
  const [instructions, setInstructions] = React.useState(
    project.instructions ?? "",
  );
  const [color, setColor] = React.useState(project.color ?? "");
  const [confirmDeleteOpen, setConfirmDeleteOpen] = React.useState(false);

  React.useEffect(() => {
    setName(project.name);
    setDescription(project.description ?? "");
    setDefaultBranch(project.defaultBranch ?? "");
    setDefaultHarness(project.defaultHarness ?? "claude-code");
    setSetupScript(project.setupScript ?? "");
    setInstructions(project.instructions ?? "");
    setColor(project.color ?? "");
  }, [project]);

  const handleSave = (e: React.FormEvent) => {
    e.preventDefault();
    if (!name.trim()) {
      toast.error("Project name is required");
      return;
    }
    updateProject.mutate(
      {
        id: project.id,
        patch: {
          name: name.trim(),
          description: description.trim(),
          defaultBranch: defaultBranch.trim(),
          color,
          ...(isAdmin ? { defaultHarness, setupScript, instructions } : {}),
        },
      },
      {
        onSuccess: () => toast.success("Project settings saved"),
        onError: (err) => toast.error(err.message),
      },
    );
  };

  const handleDelete = () => {
    deleteProject.mutate(project.id, {
      onSuccess: () => {
        setConfirmDeleteOpen(false);
        toast.success(`Deleted project "${project.name}"`);
        onDeleted();
      },
      onError: (err) => toast.error(err.message),
    });
  };

  return (
    <div className="flex flex-col gap-6">
      <form onSubmit={handleSave} className="flex flex-col gap-6">
        <SettingsSection
          title="General"
          description="Identity, repository branch, and default coding agent."
        >
          <SettingsCard>
            <SettingsRow
              title="Name"
              description="Displayed in navigation, project cards, and thread headers."
              className="flex-col items-stretch gap-2.5 sm:flex-row sm:items-center"
              control={
                <Input
                  id="proj-name"
                  aria-label="Name"
                  value={name}
                  onChange={(e) => setName(e.target.value)}
                  className="w-full sm:w-64"
                />
              }
            />
            <SettingsRow
              title="Default branch"
              description="Base branch used when creating new threads or worktrees."
              className="flex-col items-stretch gap-2.5 sm:flex-row sm:items-center"
              control={
                <Input
                  id="proj-branch"
                  aria-label="Default branch"
                  value={defaultBranch}
                  onChange={(e) => setDefaultBranch(e.target.value)}
                  placeholder="main"
                  className="w-full font-mono sm:w-64"
                />
              }
            />
            <SettingsRow
              title="Description"
              description="Short summary shown in project cards and hover previews."
              stacked
              control={
                <Input
                  id="proj-desc"
                  aria-label="Description"
                  value={description}
                  onChange={(e) => setDescription(e.target.value)}
                  placeholder="Short summary shown in project cards and hover previews"
                />
              }
            />
            <SettingsRow
              title="Default harness"
              description={
                isAdmin
                  ? "Pre-selected coding agent for new threads in this project."
                  : <>Pre-selected coding agent for new threads in this project. <span className="text-muted-foreground-3">{ADMIN_ONLY_HINT}.</span></>
              }
              className="flex-col items-stretch gap-2.5 sm:flex-row sm:items-center"
              control={
                <div className="inline-flex w-fit rounded-md bg-secondary p-0.5">
                  {HARNESS_ORDER.map((h) => {
                    const active = defaultHarness === h;
                    return (
                      <button
                        key={h}
                        type="button"
                        aria-pressed={active}
                        disabled={!isAdmin}
                        onClick={() => setDefaultHarness(h)}
                        className={cn(
                          "inline-flex h-7 cursor-pointer items-center gap-1.5 rounded-[calc(var(--radius-button)-2px)] px-2.5 text-caption font-medium transition-colors outline-none focus-visible:ring-2 focus-visible:ring-ring/25 disabled:cursor-default",
                          !isAdmin && !active && "opacity-50",
                          active
                            ? "bg-card text-foreground shadow-plate"
                            : "text-muted-foreground-1 hover:text-foreground",
                        )}
                      >
                        <HarnessLogo harness={h} size={13} />
                        <span>{HARNESS_META[h].label}</span>
                      </button>
                    );
                  })}
                </div>
              }
            />
            <SettingsRow
              title="Monogram accent"
              description="Subtle tint applied to the project badge."
              control={
                <div className="flex items-center gap-2">
                  {ACCENT_SWATCHES.map((swatch) => {
                    const selected = color === swatch;
                    return (
                      <button
                        key={swatch || "neutral"}
                        type="button"
                        aria-label={swatch ? `Color ${swatch}` : "Neutral"}
                        aria-pressed={selected}
                        onClick={() => setColor(swatch)}
                        style={swatch ? { backgroundColor: swatch } : undefined}
                        className={cn(
                          "size-5 cursor-pointer rounded-full border-[0.5px] transition-transform outline-none",
                          !swatch && "bg-secondary",
                          selected
                            ? "scale-110 border-transparent ring-2 ring-foreground/65 ring-offset-2 ring-offset-card"
                            : "border-border-2 hover:scale-105",
                        )}
                      />
                    );
                  })}
                </div>
              }
            />
          </SettingsCard>
        </SettingsSection>

        <SettingsSection
          title="Context & environment"
          description="Instructions and bootstrap commands applied to new threads."
        >
          <SettingsCard>
            <SettingsRow
              title="System instructions"
              description="Optional conventions injected into every thread in this project."
              stacked
              control={
                <Textarea
                  id="proj-instructions"
                  aria-label="System instructions"
                  rows={4}
                  readOnly={!isAdmin}
                  disabled={!isAdmin}
                  value={instructions}
                  onChange={(e) => setInstructions(e.target.value)}
                  placeholder="Optional conventions injected into every thread in this project..."
                />
              }
            />
            <SettingsRow
              title="Setup script"
              description="Optional shell command run when initializing a new worktree."
              stacked
              control={
                <Textarea
                  id="proj-setup"
                  aria-label="Setup script"
                  rows={2}
                  readOnly={!isAdmin}
                  disabled={!isAdmin}
                  value={setupScript}
                  onChange={(e) => setSetupScript(e.target.value)}
                  placeholder="Optional shell command run when initializing a new worktree..."
                  className="font-mono text-caption"
                />
              }
            />
            <div className="flex items-center justify-between gap-3 px-4 py-3">
              {isAdmin ? <span /> : <AdminOnlyNote />}
              <Button type="submit" size="sm" disabled={updateProject.isPending}>
                {updateProject.isPending ? "Saving..." : "Save changes"}
              </Button>
            </div>
          </SettingsCard>
        </SettingsSection>
      </form>

      {isAdmin && (
      <SettingsSection title="Danger zone">
        <SettingsCard>
          <SettingsRow
            title="Delete project"
            description="Removes the project registration from Ton618. Local files and git history on disk are never deleted."
            control={
              <Button
                type="button"
                variant="destructiveGhost"
                size="sm"
                disabled={deleteProject.isPending}
                onClick={() => setConfirmDeleteOpen(true)}
              >
                Delete project
              </Button>
            }
          />
        </SettingsCard>
      </SettingsSection>
      )}

      <Dialog open={confirmDeleteOpen} onOpenChange={setConfirmDeleteOpen}>
        <DialogContent>
          <DialogHeader>
            <DialogTitle>Delete {project.name}?</DialogTitle>
            <DialogDescription>
              Removes this project registration from Ton618. Local files, git
              history, and existing thread records are never deleted.
            </DialogDescription>
          </DialogHeader>
          <DialogFooter>
            <Button
              type="button"
              variant="outline"
              size="sm"
              onClick={() => setConfirmDeleteOpen(false)}
            >
              Cancel
            </Button>
            <Button
              type="button"
              variant="destructive"
              size="sm"
              disabled={deleteProject.isPending}
              onClick={handleDelete}
            >
              {deleteProject.isPending ? "Deleting…" : "Delete project"}
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>
    </div>
  );
}

export function ProjectDetailPage(): React.JSX.Element {
  const { projectId } = useParams<{ projectId: string }>();
  const [searchParams, setSearchParams] = useSearchParams();
  const nav = useNavigation();
  const platform = usePlatform();
  const launchThread = useLaunchProjectThread();
  const { pinnedSet, togglePin } = usePinnedProjects();

  const activeTab = normalizeTab(searchParams.get("tab"));
  const setTab = (next: ProjectTab) => {
    setSearchParams(
      (prev) => {
        const copy = new URLSearchParams(prev);
        if (next === "readme") copy.delete("tab");
        else copy.set("tab", next);
        return copy;
      },
      { replace: true },
    );
  };

  const projectQuery = useProject(projectId);
  const targetsQuery = useTargets();
  const threadsQuery = useThreads(
    projectId ? { projectId, archived: false, limit: 100 } : undefined,
    { enabled: Boolean(projectId) },
  );
  const overviewQuery = useProjectOverview(
    projectId,
    { commitLimit: 40, summaryOnly: false },
    { enabled: Boolean(projectId), staleTime: 30_000 },
  );

  const project = projectQuery.data;
  const target = React.useMemo(
    () => (targetsQuery.data ?? []).find((t) => t.id === project?.targetId),
    [targetsQuery.data, project?.targetId],
  );
  const overview = overviewQuery.data;
  // A device project whose device is offline: say so with one fix instead of the raw error.
  // Cloud projects (no targetId) never show a device error.
  const deviceOffline = Boolean(
    project?.targetId &&
      (isDeviceOfflineError(overview?.error) || isDeviceOfflineError(overviewQuery.error)),
  );
  const overviewError = deviceOffline ? undefined : overview?.error;
  const threads = threadsQuery.data ?? [];
  const pinned = Boolean(project && pinnedSet.has(project.id));

  if (projectQuery.isLoading) {
    return (
      <div className="flex min-h-0 flex-1 flex-col">
        <TopBar title="Project" />
        <div className="mx-auto flex w-full max-w-4xl flex-col gap-4 px-6 py-8">
          <Skeleton className="h-12 w-72" />
          <Skeleton className="h-8 w-full" />
          <Skeleton className="h-64 w-full rounded-xl" />
        </div>
      </div>
    );
  }

  if (!project) {
    return (
      <div className="flex min-h-0 flex-1 flex-col">
        <TopBar title="Project not found" />
        <div className="flex flex-1 flex-col items-center justify-center gap-3 px-6 text-center">
          <FolderGit2 className="size-8 text-muted-foreground-3" />
          <p className="text-label font-medium text-foreground">
            Project not found
          </p>
          <Button size="sm" variant="outline" onClick={() => nav.push("/projects")}>
            Back to Projects
          </Button>
        </div>
      </div>
    );
  }

  const description =
    project.description?.trim() ||
    (overview?.readmeExcerpt ? stripMarkdownInline(overview.readmeExcerpt) : "") ||
    (project.targetId ? compactPath(project.cwd) : repoSlugOf(project.repoUrl));
  const branch = overview?.branch || project.defaultBranch;

  return (
    <div
      data-slot="project-detail-page"
      className="flex min-h-0 flex-1 flex-col"
    >
      <TopBar
        title={
          <nav
            aria-label="Breadcrumb"
            className="flex min-w-0 items-center gap-1.5 text-caption"
          >
            <AppLink
              to="/projects"
              className="text-muted-foreground-2 transition-colors hover:text-foreground"
            >
              Projects
            </AppLink>
            {target && (
              <>
                <ChevronRight className="size-3 shrink-0 text-muted-foreground-3" />
                <span className="truncate text-muted-foreground-2">
                  {target.name}
                </span>
              </>
            )}
            <ChevronRight className="size-3 shrink-0 text-muted-foreground-3" />
            <span className="flex min-w-0 items-center gap-1.5 font-medium text-foreground">
              <ProjectMonogram
                name={project.name}
                color={project.color}
                size="xs"
              />
              <span className="truncate">{project.name}</span>
            </span>
          </nav>
        }
        actions={
          <div className="flex items-center gap-1">
            <Tooltip>
              <TooltipTrigger
                render={
                  <Button
                    type="button"
                    variant="ghost"
                    size="icon-xs"
                    aria-label={pinned ? "Unpin project" : "Pin project"}
                    onClick={() => togglePin(project.id)}
                  />
                }
              >
                {pinned ? (
                  <PinOff className="size-3.5" />
                ) : (
                  <Pin className="size-3.5" />
                )}
              </TooltipTrigger>
              <TooltipContent side="bottom">
                {pinned ? "Unpin project" : "Pin project"}
              </TooltipContent>
            </Tooltip>

            <Tooltip>
              <TooltipTrigger
                render={
                  <Button
                    type="button"
                    variant="ghost"
                    size="icon-xs"
                    aria-label="Refresh project metadata"
                    onClick={() => void overviewQuery.refetch()}
                  />
                }
              >
                <RefreshCw
                  className={cn(
                    "size-3.5",
                    overviewQuery.isFetching && "animate-spin",
                  )}
                />
              </TooltipTrigger>
              <TooltipContent side="bottom">Refresh</TooltipContent>
            </Tooltip>

            <Tooltip>
              <TooltipTrigger
                render={
                  <Button
                    type="button"
                    variant="ghost"
                    size="icon-xs"
                    aria-label="Project settings"
                    onClick={() => setTab("settings")}
                  />
                }
              >
                <Settings className="size-3.5" />
              </TooltipTrigger>
              <TooltipContent side="bottom">Project settings</TooltipContent>
            </Tooltip>

            <Button size="sm" onClick={() => launchThread(project)}>
              <MessageSquarePlus className="size-3.5" />
              <span>New Thread</span>
            </Button>
          </div>
        }
      />

      <div className="min-h-0 flex-1 overflow-y-auto px-6 py-7">
        <div className="mx-auto flex w-full max-w-4xl flex-col gap-6">
          {/* Project Hero Header */}
          <header className="flex items-start gap-4">
            <ProjectMonogram
              name={project.name}
              color={project.color}
              size="lg"
            />
            <div className="min-w-0 flex-1">
              <h1 className="truncate text-[20px] leading-tight font-semibold tracking-[-0.02em] text-foreground">
                {project.name}
              </h1>
              <p className="mt-1 text-caption leading-relaxed text-muted-foreground-1">
                {description}
              </p>
              <div className="mt-2.5 flex flex-wrap items-center gap-x-3 gap-y-1 text-micro text-muted-foreground-2">
                {target ? (
                  <span className="inline-flex items-center gap-1.5">
                    <Server className="size-3 text-muted-foreground-3" />
                    <span>{target.name}</span>
                  </span>
                ) : !project.targetId ? (
                  <span className="inline-flex items-center gap-1.5">
                    <Cloud className="size-3 text-muted-foreground-3" />
                    <span>Cloud machines</span>
                  </span>
                ) : null}
                <span className="inline-flex items-center font-mono text-muted-foreground-2">
                  {project.targetId ? compactPath(project.cwd) : repoSlugOf(project.repoUrl)}
                </span>
                {branch && (
                  <span className="inline-flex items-center gap-1 font-mono text-muted-foreground-2">
                    <GitBranch className="size-3 text-muted-foreground-3" />
                    <span>{branch}</span>
                    {overview?.dirty && (
                      <span
                        title="Uncommitted changes"
                        className="ml-0.5 size-1.5 rounded-full bg-warning"
                      />
                    )}
                  </span>
                )}
                {project.defaultHarness && (
                  <span className="inline-flex items-center gap-1.5">
                    <HarnessLogo harness={project.defaultHarness} size={11} />
                    <span>{getHarnessLabel(project.defaultHarness)}</span>
                  </span>
                )}
              </div>
            </div>
          </header>

          {/* Underline section tabs */}
          <Tabs
            value={activeTab}
            onValueChange={(v) => setTab(normalizeTab(String(v)))}
            className="gap-5"
          >
            <div className="border-b-[0.5px] border-border-1">
              <TabsList variant="line" className="h-9 gap-5 p-0">
                <TabsTrigger value="readme" className="px-0.5 pb-2">
                  README
                </TabsTrigger>
                <TabsTrigger value="threads" className="px-0.5 pb-2">
                  <span>Threads</span>
                  {threads.length > 0 && (
                    <span className="text-micro text-muted-foreground-3 tabular-nums">
                      {threads.length}
                    </span>
                  )}
                </TabsTrigger>
                <TabsTrigger value="commits" className="px-0.5 pb-2">
                  <span>Commits</span>
                  {overview && overview.totalCommits !== undefined && overview.totalCommits > 0 && (
                    <span className="text-micro text-muted-foreground-3 tabular-nums">
                      {overview.totalCommits}
                    </span>
                  )}
                </TabsTrigger>
                <TabsTrigger value="files" className="px-0.5 pb-2">
                  <span>Files</span>
                  {overview && overview.filesCount !== undefined && overview.filesCount > 0 && (
                    <span className="text-micro text-muted-foreground-3 tabular-nums">
                      {overview.filesCount}
                    </span>
                  )}
                </TabsTrigger>
                <TabsTrigger value="environment" className="px-0.5 pb-2">
                  Dev environment
                </TabsTrigger>
                <TabsTrigger value="settings" className="px-0.5 pb-2">
                  Settings
                </TabsTrigger>
              </TabsList>
            </div>

            {/* README tab */}
            <TabsContent value="readme">
              <div className="overflow-hidden rounded-[var(--radius-card)] border-[0.5px] border-card-hairline bg-card shadow-card">
                <div className="flex h-10 items-center justify-between border-b-[0.5px] border-border-1 px-5">
                  <span className="font-mono text-caption text-muted-foreground-2">
                    {overview?.readmePath ?? "README.md"}
                  </span>
                  <button
                    type="button"
                    onClick={() => setTab("files")}
                    className="cursor-pointer text-caption text-muted-foreground-2 transition-colors hover:text-foreground"
                  >
                    Browse files
                  </button>
                </div>

                {overviewQuery.isLoading ? (
                  <div className="flex flex-col gap-3 p-6">
                    <Skeleton className="h-6 w-48" />
                    <Skeleton className="h-4 w-full" />
                    <Skeleton className="h-4 w-5/6" />
                    <Skeleton className="h-4 w-4/6" />
                  </div>
                ) : overview?.readmeContent ? (
                  <div className="px-6 py-5">
                    <Markdown
                      mode="full"
                      onUrlClick={(url) => void platform.openExternal(url)}
                    >
                      {overview.readmeContent}
                    </Markdown>
                  </div>
                ) : (
                  <div className="flex flex-col items-center justify-center gap-2.5 px-6 py-12 text-center">
                    <FileText className="size-7 text-muted-foreground-3" />
                    <p className="text-caption font-medium text-foreground">
                      {deviceOffline
                        ? "Your device is offline."
                        : (overviewError ?? "No README found in this project")}
                    </p>
                    {deviceOffline ? (
                      <DeviceOfflineNotice
                        message={
                          project.repoUrl
                            ? "Open it on a cloud machine, or reconnect the device."
                            : "Reconnect the device to read this folder."
                        }
                        onUseCloud={
                          project.repoUrl ? () => launchThread(project, { cloud: true }) : undefined
                        }
                        className="max-w-md justify-center"
                      />
                    ) : (
                    <>
                    <p className="text-micro text-muted-foreground-2">
                      Browse project files or start a new thread to explore the
                      repository.
                    </p>
                    <div className="mt-1 flex items-center gap-2">
                      <Button
                        size="xs"
                        variant="outline"
                        onClick={() => setTab("files")}
                      >
                        Browse files
                      </Button>
                      <Button size="xs" onClick={() => launchThread(project)}>
                        New Thread
                      </Button>
                    </div>
                    </>
                    )}
                  </div>
                )}
              </div>
            </TabsContent>

            {/* Threads tab */}
            <TabsContent value="threads">
              <div className="overflow-hidden rounded-[var(--radius-card)] border-[0.5px] border-card-hairline bg-card shadow-card">
                <div className="flex h-10 items-center justify-between border-b-[0.5px] border-border-1 px-4">
                  <span className="text-caption font-medium text-muted-foreground-1">
                    {threads.length}{" "}
                    {threads.length === 1 ? "thread" : "threads"}
                  </span>
                  <Button
                    size="xs"
                    variant="ghost"
                    onClick={() => launchThread(project)}
                  >
                    <MessageSquarePlus className="size-3" />
                    <span>New thread</span>
                  </Button>
                </div>
                {threads.length === 0 ? (
                  <div className="flex flex-col items-center justify-center gap-2 py-12 text-center">
                    <MessageSquare className="size-7 text-muted-foreground-3" />
                    <p className="text-caption text-muted-foreground-2">
                      No threads in this project yet.
                    </p>
                    <Button size="xs" onClick={() => launchThread(project)}>
                      Start first thread
                    </Button>
                  </div>
                ) : (
                  <div className="divide-y-[0.5px] divide-border-1">
                    {threads.map((thread) => (
                      <ProjectThreadRow key={thread.id} thread={thread} />
                    ))}
                  </div>
                )}
              </div>
            </TabsContent>

            {/* Commits tab */}
            <TabsContent value="commits">
              <div className="overflow-hidden rounded-[var(--radius-card)] border-[0.5px] border-card-hairline bg-card shadow-card">
                <div className="flex h-10 items-center justify-between border-b-[0.5px] border-border-1 px-4">
                  <span className="flex items-center gap-1.5 text-caption font-medium text-muted-foreground-1">
                    <GitCommitHorizontal className="size-3.5 text-muted-foreground-2" />
                    <span>
                      Recent commits
                      {branch ? ` on ${branch}` : ""}
                    </span>
                  </span>
                  {overview?.totalCommits !== undefined &&
                    overview.totalCommits > 0 && (
                      <span className="text-micro text-muted-foreground-3 tabular-nums">
                        {overview.totalCommits} total
                      </span>
                    )}
                </div>

                {overviewQuery.isLoading ? (
                  <div className="flex flex-col gap-2.5 p-4">
                    <Skeleton className="h-8 w-full" />
                    <Skeleton className="h-8 w-full" />
                    <Skeleton className="h-8 w-full" />
                  </div>
                ) : overview && overview.commits.length > 0 ? (
                  <div className="divide-y-[0.5px] divide-border-1">
                    {overview.commits.map((commit) => (
                      <CommitRow key={commit.hash} commit={commit} />
                    ))}
                  </div>
                ) : (
                  <div className="flex flex-col items-center justify-center gap-1.5 py-12 text-center">
                    <GitCommitHorizontal className="size-7 text-muted-foreground-3" />
                    <p className="text-caption text-muted-foreground-2">
                      {overview?.isGitRepo === false
                        ? "This directory is not a git repository."
                        : deviceOffline
                          ? "Your device is offline."
                          : overviewError || "No commits found."}
                    </p>
                  </div>
                )}
              </div>
            </TabsContent>

            {/* Files tab */}
            <TabsContent value="files">
              <ProjectFilesTab
                project={project}
                initialPath={overview?.readmePath}
                onUseCloud={() => launchThread(project, { cloud: true })}
              />
            </TabsContent>

            {/* Dev environment tab (cloud machine recipe) */}
            <TabsContent value="environment">
              {activeTab === "environment" && <ProjectEnvironmentTab project={project} />}
            </TabsContent>

            {/* Settings tab */}
            <TabsContent value="settings">
              <ProjectSettingsTab
                project={project}
                onDeleted={() => nav.push("/projects")}
              />
            </TabsContent>
          </Tabs>
        </div>
      </div>
    </div>
  );
}

/** owner/name of a GitHub repo URL (the URL itself otherwise). */
function repoSlugOf(url?: string): string {
  if (!url) return "";
  const m = /github\.com[:/]([\w.-]+)\/([\w.-]+?)(?:\.git)?\/?$/i.exec(url);
  return m ? `${m[1]}/${m[2]}` : url;
}
