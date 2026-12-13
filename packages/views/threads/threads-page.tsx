import * as React from "react";
import {
  Archive,
  ArchiveRestore,
  Pin,
  PinOff,
  Plus,
  Search,
  Trash2,
} from "lucide-react";
import {
  useDeleteThread,
  useProjects,
  useThreads,
  useUpdateThread,
  type HarnessId,
  type Thread,
  type ThreadStatus,
} from "@ton618/core";
import {
  Badge,
  Button,
  HarnessLogo,
  Input,
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
  TextShimmer,
  cn,
  toast,
  ModelName,
} from "@ton618/ui";
import {
  formatCostUsd,
  formatRelativeTime,
  getHarnessLabel,
  getThreadStatusMeta,
  HARNESS_ORDER,
} from "../common/format";
import { AppLink, useNavigation } from "../navigation";
import { filterUserThreads } from "../shell/sidebar-grouping";
import { TopBar } from "../shell/topbar";

export function ThreadsListPage(): React.JSX.Element {
  const nav = useNavigation();
  const [search, setSearch] = React.useState("");
  const [harnessFilter, setHarnessFilter] = React.useState<string>("all");
  const [statusFilter, setStatusFilter] = React.useState<string>("all");
  const [projectFilter, setProjectFilter] = React.useState<string>("all");
  const [showArchived, setShowArchived] = React.useState(false);

  const projectsQuery = useProjects();
  const threadsQuery = useThreads({
    archived: showArchived,
    limit: 100,
  });

  const updateThread = useUpdateThread();
  const deleteThread = useDeleteThread();

  const projects = projectsQuery.data ?? [];
  const threads = threadsQuery.data ?? [];

  const filtered = React.useMemo(() => {
    const q = search.trim().toLowerCase();
    // Only the user's own threads: bot sessions (captains, crew) are managed by the bot.
    return (showArchived ? threads.filter((t) => !t.isCaptain) : filterUserThreads(threads)).filter((t) => {
      if (harnessFilter !== "all" && t.harness !== harnessFilter) return false;
      if (statusFilter !== "all" && t.status !== statusFilter) return false;
      if (projectFilter !== "all" && t.projectId !== projectFilter) return false;
      if (q) {
        const matchesTitle = t.title.toLowerCase().includes(q);
        const matchesModel = t.modelKey.toLowerCase().includes(q);
        const matchesCwd = t.cwd.toLowerCase().includes(q);
        if (!matchesTitle && !matchesModel && !matchesCwd) return false;
      }
      return true;
    });
  }, [threads, search, harnessFilter, statusFilter, projectFilter]);

  const handleToggleArchive = (thread: Thread) => {
    updateThread.mutate(
      { id: thread.id, patch: { archived: !thread.archived } },
      {
        onSuccess: () =>
          toast.success(
            thread.archived ? "Restored thread" : "Archived thread",
          ),
        onError: (err) => toast.error(err.message),
      },
    );
  };

  const handleTogglePin = (thread: Thread) => {
    updateThread.mutate(
      { id: thread.id, patch: { pinned: !thread.pinned } },
      { onError: (err) => toast.error(err.message) },
    );
  };

  const handleDelete = (thread: Thread) => {
    deleteThread.mutate(thread.id, {
      onSuccess: () => toast.success("Thread deleted"),
      onError: (err) => toast.error(err.message),
    });
  };

  return (
    <div data-slot="threads-list-page" className="flex min-h-0 flex-1 flex-col">
      <TopBar
        title="Threads"
        actions={
          <div className="flex items-center gap-1.5">
            <Button
              type="button"
              variant={showArchived ? "secondary" : "ghost"}
              size="sm"
              onClick={() => setShowArchived((v) => !v)}
            >
              <Archive className="size-3.5" />
              <span>{showArchived ? "Showing Archived" : "Archive"}</span>
            </Button>
            <Button size="sm" onClick={() => nav.push("/new")}>
              <Plus className="size-3.5" />
              <span>New Thread</span>
            </Button>
          </div>
        }
      />

      <div className="min-h-0 flex-1 overflow-y-auto px-6 py-5">
        <div className="mx-auto flex w-full max-w-4xl flex-col gap-4">
          {/* Filter Bar */}
          <div className="flex flex-wrap items-center gap-2">
            <div className="relative min-w-[200px] flex-1">
              <Search className="pointer-events-none absolute top-1/2 left-2.5 size-3.5 -translate-y-1/2 text-muted-foreground-2" />
              <Input
                value={search}
                onChange={(e) => setSearch(e.target.value)}
                placeholder="Filter by title, model, or path…"
                className="pl-8"
              />
            </div>

            <Select
              value={harnessFilter}
              onValueChange={(v) => setHarnessFilter(v ?? "all")}
            >
              <SelectTrigger size="sm" className="w-36">
                <SelectValue>
                  {harnessFilter === "all"
                    ? "All harnesses"
                    : getHarnessLabel(harnessFilter as HarnessId)}
                </SelectValue>
              </SelectTrigger>
              <SelectContent>
                <SelectItem value="all">All harnesses</SelectItem>
                {HARNESS_ORDER.map((id) => (
                  <SelectItem key={id} value={id}>
                    {getHarnessLabel(id)}
                  </SelectItem>
                ))}
              </SelectContent>
            </Select>

            <Select
              value={statusFilter}
              onValueChange={(v) => setStatusFilter(v ?? "all")}
            >
              <SelectTrigger size="sm" className="w-36">
                <SelectValue>
                  {statusFilter === "all"
                    ? "All statuses"
                    : getThreadStatusMeta(statusFilter as ThreadStatus).label}
                </SelectValue>
              </SelectTrigger>
              <SelectContent>
                <SelectItem value="all">All statuses</SelectItem>
                <SelectItem value="running">Running</SelectItem>
                <SelectItem value="awaiting_approval">Needs approval</SelectItem>
                <SelectItem value="awaiting_plan">Plan review</SelectItem>
                <SelectItem value="idle">Idle</SelectItem>
                <SelectItem value="error">Error</SelectItem>
              </SelectContent>
            </Select>

            {projects.length > 0 && (
              <Select
                value={projectFilter}
                onValueChange={(v) => setProjectFilter(v ?? "all")}
              >
                <SelectTrigger size="sm" className="w-40">
                  <SelectValue>
                    {projectFilter === "all"
                      ? "All projects"
                      : (projects.find((p) => p.id === projectFilter)?.name ??
                        "Project")}
                  </SelectValue>
                </SelectTrigger>
                <SelectContent>
                  <SelectItem value="all">All projects</SelectItem>
                  {projects.map((p) => (
                    <SelectItem key={p.id} value={p.id}>
                      {p.name}
                    </SelectItem>
                  ))}
                </SelectContent>
              </Select>
            )}
          </div>

          {/* List */}
          {filtered.length === 0 ? (
            <div className="rounded-[var(--radius-card)] border-[0.5px] border-card-hairline bg-card px-6 py-14 text-center text-caption text-muted-foreground-2 shadow-card">
              {threadsQuery.isLoading
                ? "Loading threads…"
                : "No threads match your filters."}
            </div>
          ) : (
            <div className="divide-y-[0.5px] divide-border-1 overflow-hidden rounded-[var(--radius-card)] border-[0.5px] border-card-hairline bg-card shadow-card">
              {filtered.map((thread) => {
                const statusMeta = getThreadStatusMeta(thread.status);
                const project = projects.find((p) => p.id === thread.projectId);
                return (
                  <div
                    key={thread.id}
                    className="group/row flex items-center gap-3 px-4 py-3 transition-colors hover:bg-card-hover"
                  >
                    <AppLink
                      to={
                        thread.isCaptain
                          ? `/bots/${thread.id}`
                          : `/threads/${thread.id}`
                      }
                      className="flex min-w-0 flex-1 items-center gap-3 outline-none"
                    >
                      <div className="relative flex size-7 shrink-0 items-center justify-center rounded-md bg-secondary">
                        <HarnessLogo harness={thread.harness} size={14} />
                        <span
                          className={cn(
                            "absolute -right-0.5 -bottom-0.5 size-2 rounded-full ring-2 ring-card",
                            statusMeta.dotClass,
                            statusMeta.pulse && "animate-pulse",
                          )}
                        />
                      </div>

                      <div className="min-w-0 flex-1">
                        <div className="flex items-center gap-2">
                          {statusMeta.tone === "working" ? (
                            <TextShimmer
                              tone="primary"
                              className="truncate text-label font-medium"
                            >
                              {thread.title || "Untitled thread"}
                            </TextShimmer>
                          ) : (
                            <span className="truncate text-label font-medium text-foreground">
                              {thread.title || "Untitled thread"}
                            </span>
                          )}
                          {thread.isCaptain && (
                            <span className="shrink-0 rounded-sm bg-secondary px-1 text-[10px] leading-4 font-medium text-muted-foreground-1">
                              Bot
                            </span>
                          )}
                          {thread.pinned && (
                            <Pin className="size-3 shrink-0 text-primary-ink" />
                          )}
                          {project && (
                            <Badge variant="secondary" className="hidden sm:inline-flex">
                              {project.name}
                            </Badge>
                          )}
                        </div>
                        <div className="mt-0.5 flex flex-wrap items-center gap-2 text-micro text-muted-foreground-2">
                          <ModelName name={thread.modelKey} size={11} nameClassName="font-mono" />
                          {thread.branch && (
                            <span className="font-mono">· {thread.branch}</span>
                          )}
                          {thread.totalCostUsd !== undefined &&
                            thread.totalCostUsd > 0 && (
                              <span className="tabular-nums">
                                · {formatCostUsd(thread.totalCostUsd)}
                              </span>
                            )}
                        </div>
                      </div>
                    </AppLink>

                    <span className="shrink-0 text-micro text-muted-foreground-3 tabular-nums">
                      {formatRelativeTime(thread.lastActivityAt)}
                    </span>

                    <div className="flex shrink-0 items-center gap-0.5 opacity-0 transition-opacity group-hover/row:opacity-100">
                      <Button
                        type="button"
                        variant="ghost"
                        size="icon-xs"
                        aria-label={thread.pinned ? "Unpin" : "Pin"}
                        onClick={() => handleTogglePin(thread)}
                      >
                        {thread.pinned ? (
                          <PinOff className="size-3.5" />
                        ) : (
                          <Pin className="size-3.5" />
                        )}
                      </Button>
                      <Button
                        type="button"
                        variant="ghost"
                        size="icon-xs"
                        aria-label={thread.archived ? "Restore" : "Archive"}
                        onClick={() => handleToggleArchive(thread)}
                      >
                        {thread.archived ? (
                          <ArchiveRestore className="size-3.5" />
                        ) : (
                          <Archive className="size-3.5" />
                        )}
                      </Button>
                      <Button
                        type="button"
                        variant="ghost"
                        size="icon-xs"
                        aria-label="Delete"
                        onClick={() => handleDelete(thread)}
                      >
                        <Trash2 className="size-3.5 text-destructive" />
                      </Button>
                    </div>
                  </div>
                );
              })}
            </div>
          )}
        </div>
      </div>
    </div>
  );
}
