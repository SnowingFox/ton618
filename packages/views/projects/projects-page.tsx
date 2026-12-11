import * as React from "react";
import {
  FolderGit2,
  GitBranch,
  MessageSquare,
  MessageSquarePlus,
  Pin,
  PinOff,
  Plus,
  Search,
  Server,
  Trash2,
  X,
} from "lucide-react";
import {
  useDeleteProject,
  useProjects,
  useTargets,
  useThreads,
  type ExecutionTarget,
  type Project,
  type Thread,
} from "@ton618/core";
import {
  Button,
  DotGridLoader,
  Tooltip,
  TooltipContent,
  TooltipTrigger,
  cn,
  toast,
} from "@ton618/ui";
import { compactPath } from "../common/format";
import { useNavigation } from "../navigation";
import { TopBar } from "../shell/topbar";
import { AddProjectDialog } from "./add-project-dialog";
import {
  ProjectMonogram,
  formatActiveAgo,
  useLaunchProjectThread,
  usePinnedProjects,
} from "./project-ui";

interface ProjectStats {
  threadCount: number;
  workingCount: number;
  lastActivityAt: string;
}

interface ProjectSection {
  key: string;
  label: string;
  projects: Project[];
}

function buildProjectStats(
  projects: readonly Project[],
  threads: readonly Thread[],
): Map<string, ProjectStats> {
  const stats = new Map<string, ProjectStats>();
  for (const project of projects) {
    stats.set(project.id, {
      threadCount: 0,
      workingCount: 0,
      lastActivityAt: project.updatedAt,
    });
  }
  for (const thread of threads) {
    if (thread.archived || !thread.projectId) continue;
    const entry = stats.get(thread.projectId);
    if (!entry) continue;
    entry.threadCount += 1;
    if (thread.status === "running") {
      entry.workingCount += 1;
    }
    const threadMs = Date.parse(thread.lastActivityAt);
    const prevMs = Date.parse(entry.lastActivityAt);
    if (!Number.isNaN(threadMs) && (Number.isNaN(prevMs) || threadMs > prevMs)) {
      entry.lastActivityAt = thread.lastActivityAt;
    }
  }
  return stats;
}

function groupProjectsBySection(
  projects: readonly Project[],
  targetsById: ReadonlyMap<string, ExecutionTarget>,
  statsById: ReadonlyMap<string, ProjectStats>,
  pinnedSet: ReadonlySet<string>,
): ProjectSection[] {
  const sortByActivity = (list: Project[]) =>
    [...list].sort((a, b) => {
      const aMs = Date.parse(statsById.get(a.id)?.lastActivityAt ?? a.updatedAt) || 0;
      const bMs = Date.parse(statsById.get(b.id)?.lastActivityAt ?? b.updatedAt) || 0;
      if (bMs !== aMs) return bMs - aMs;
      return a.name.localeCompare(b.name, undefined, { sensitivity: "base" });
    });

  const pinned = sortByActivity(projects.filter((p) => pinnedSet.has(p.id)));
  const rest = projects.filter((p) => !pinnedSet.has(p.id));

  const sections: ProjectSection[] = [];
  if (pinned.length > 0) {
    sections.push({ key: "__pinned__", label: "Pinned", projects: pinned });
  }

  const byTarget = new Map<string, { label: string; projects: Project[] }>();
  for (const project of rest) {
    const target = targetsById.get(project.targetId);
    const key = target?.id ?? project.targetId ?? "local";
    const label = target?.name ?? "Personal";
    let bucket = byTarget.get(key);
    if (!bucket) {
      bucket = { label, projects: [] };
      byTarget.set(key, bucket);
    }
    bucket.projects.push(project);
  }

  for (const [key, bucket] of byTarget) {
    sections.push({
      key,
      label: bucket.label,
      projects: sortByActivity(bucket.projects),
    });
  }

  return sections;
}

interface ProjectCardProps {
  project: Project;
  target?: ExecutionTarget;
  stats: ProjectStats;
  pinned: boolean;
  onOpen: () => void;
  onTogglePin: () => void;
  onNewThread: () => void;
  onDelete: () => void;
}

function ProjectCard({
  project,
  target,
  stats,
  pinned,
  onOpen,
  onTogglePin,
  onNewThread,
  onDelete,
}: ProjectCardProps): React.JSX.Element {
  const activeLabel = formatActiveAgo(stats.lastActivityAt);
  const subtitle = project.description?.trim() || compactPath(project.cwd);

  return (
    <div
      role="button"
      tabIndex={0}
      data-slot="project-card"
      onClick={onOpen}
      onKeyDown={(e) => {
        if (e.key === "Enter" || e.key === " ") {
          e.preventDefault();
          onOpen();
        }
      }}
      className="group/project-card relative flex cursor-pointer flex-col justify-between gap-3 rounded-[var(--radius-card)] border-[0.5px] border-card-hairline bg-card p-4 text-left shadow-card transition-colors outline-none hover:bg-card-hover focus-visible:ring-2 focus-visible:ring-ring/25"
    >
      {/* Top row: Monogram + Title + Description */}
      <div className="flex items-start gap-3">
        <ProjectMonogram name={project.name} color={project.color} size="md" />
        <div className="min-w-0 flex-1">
          <div className="flex items-center justify-between gap-1.5">
            <div className="flex min-w-0 items-center gap-1.5">
              <h3 className="truncate text-label font-semibold text-foreground">
                {project.name}
              </h3>
              <FolderGit2 className="size-3.5 shrink-0 text-muted-foreground-3" />
            </div>

            {/* Subtle hover actions */}
            <div
              onClick={(e) => e.stopPropagation()}
              className="flex shrink-0 items-center gap-0.5 opacity-0 transition-opacity duration-100 group-focus-within/project-card:opacity-100 group-hover/project-card:opacity-100"
            >
              <Tooltip>
                <TooltipTrigger
                  render={
                    <button
                      type="button"
                      aria-label={pinned ? `Unpin ${project.name}` : `Pin ${project.name}`}
                      onClick={onTogglePin}
                      className={cn(
                        "inline-flex size-6 cursor-pointer items-center justify-center rounded-md transition-colors hover:bg-secondary hover:text-foreground",
                        pinned ? "text-foreground" : "text-muted-foreground-2",
                      )}
                    />
                  }
                >
                  {pinned ? <PinOff className="size-3" /> : <Pin className="size-3" />}
                </TooltipTrigger>
                <TooltipContent side="top">
                  {pinned ? "Unpin" : "Pin"}
                </TooltipContent>
              </Tooltip>

              <Tooltip>
                <TooltipTrigger
                  render={
                    <button
                      type="button"
                      aria-label={`New thread in ${project.name}`}
                      onClick={onNewThread}
                      className="inline-flex size-6 cursor-pointer items-center justify-center rounded-md text-muted-foreground-2 transition-colors hover:bg-secondary hover:text-foreground"
                    />
                  }
                >
                  <MessageSquarePlus className="size-3" />
                </TooltipTrigger>
                <TooltipContent side="top">New thread</TooltipContent>
              </Tooltip>

              <Tooltip>
                <TooltipTrigger
                  render={
                    <button
                      type="button"
                      aria-label={`Delete ${project.name}`}
                      onClick={onDelete}
                      className="inline-flex size-6 cursor-pointer items-center justify-center rounded-md text-muted-foreground-2 transition-colors hover:bg-destructive-soft hover:text-destructive"
                    />
                  }
                >
                  <Trash2 className="size-3" />
                </TooltipTrigger>
                <TooltipContent side="top">Delete project</TooltipContent>
              </Tooltip>
            </div>
          </div>

          <p className="mt-1 line-clamp-2 text-caption leading-snug text-muted-foreground-2">
            {subtitle}
          </p>
        </div>
      </div>

      {/* Footer row: Active time + branch + thread count */}
      <div className="flex items-center justify-between gap-2 pt-0.5 text-micro text-muted-foreground-3">
        <div className="flex min-w-0 items-center gap-2">
          {stats.workingCount > 0 ? (
            <span className="inline-flex items-center gap-1.5 font-medium text-foreground/80">
              <DotGridLoader size={8} label="Working" />
              <span>{stats.workingCount} running</span>
            </span>
          ) : (
            <span className="truncate tabular-nums">{activeLabel}</span>
          )}
          {project.defaultBranch && (
            <span className="hidden items-center gap-0.5 truncate font-mono text-muted-foreground-3/85 sm:inline-flex">
              <GitBranch className="size-2.5 shrink-0" />
              <span className="truncate">{project.defaultBranch}</span>
            </span>
          )}
          {target && target.kind !== "local" && (
            <span className="hidden items-center gap-0.5 truncate sm:inline-flex">
              <Server className="size-2.5 shrink-0" />
              <span className="truncate">{target.name}</span>
            </span>
          )}
        </div>

        <span
          title={`${stats.threadCount} ${stats.threadCount === 1 ? "thread" : "threads"}`}
          className="inline-flex shrink-0 items-center gap-1 tabular-nums text-muted-foreground-2"
        >
          <MessageSquare className="size-3" />
          <span>{stats.threadCount}</span>
        </span>
      </div>
    </div>
  );
}

export function ProjectsPage(): React.JSX.Element {
  const nav = useNavigation();
  const projectsQuery = useProjects();
  const targetsQuery = useTargets();
  const threadsQuery = useThreads({ archived: false, limit: 200 });
  const deleteProject = useDeleteProject();
  const launchThread = useLaunchProjectThread();
  const { pinnedSet, togglePin } = usePinnedProjects();

  const [addOpen, setAddOpen] = React.useState(false);
  const [search, setSearch] = React.useState("");

  const projects = React.useMemo(
    () => (projectsQuery.data ?? []).filter((p) => !p.archived),
    [projectsQuery.data],
  );
  const targets = React.useMemo(
    () => targetsQuery.data ?? [],
    [targetsQuery.data],
  );
  const targetsById = React.useMemo(
    () => new Map(targets.map((t) => [t.id, t])),
    [targets],
  );
  const threads = React.useMemo(
    () => threadsQuery.data ?? [],
    [threadsQuery.data],
  );

  const statsById = React.useMemo(
    () => buildProjectStats(projects, threads),
    [projects, threads],
  );

  const filteredProjects = React.useMemo(() => {
    const q = search.trim().toLowerCase();
    if (!q) return projects;
    return projects.filter((p) => {
      const targetName = targetsById.get(p.targetId)?.name ?? "";
      return (
        p.name.toLowerCase().includes(q) ||
        (p.description ?? "").toLowerCase().includes(q) ||
        p.cwd.toLowerCase().includes(q) ||
        (p.defaultBranch ?? "").toLowerCase().includes(q) ||
        targetName.toLowerCase().includes(q)
      );
    });
  }, [projects, search, targetsById]);

  const sections = React.useMemo(
    () =>
      groupProjectsBySection(
        filteredProjects,
        targetsById,
        statsById,
        pinnedSet,
      ),
    [filteredProjects, targetsById, statsById, pinnedSet],
  );

  const handleDelete = (project: Project) => {
    deleteProject.mutate(project.id, {
      onSuccess: () => toast.success(`Deleted project "${project.name}"`),
      onError: (err) => toast.error(err.message),
    });
  };

  return (
    <div data-slot="projects-page" className="flex min-h-0 flex-1 flex-col">
      <TopBar
        title="Projects"
        actions={
          <Button size="sm" onClick={() => setAddOpen(true)}>
            <Plus className="size-3.5" />
            <span>New Project</span>
          </Button>
        }
      />

      <div className="min-h-0 flex-1 overflow-y-auto px-6 py-6">
        <div className="mx-auto flex w-full max-w-4xl flex-col gap-6">
          {/* Full-width project search bar */}
          {projects.length > 0 && (
            <div className="relative">
              <Search className="pointer-events-none absolute top-1/2 left-3 size-3.5 -translate-y-1/2 text-muted-foreground-3" />
              <input
                type="text"
                value={search}
                onChange={(e) => setSearch(e.target.value)}
                placeholder="Search all projects..."
                aria-label="Search all projects"
                className="h-9 w-full rounded-lg border-[0.5px] border-border-2 bg-card pr-8 pl-9 text-caption text-foreground shadow-plate transition-colors outline-none placeholder:text-muted-foreground-3 focus:border-ring focus:ring-2 focus:ring-ring/20"
              />
              {search && (
                <button
                  type="button"
                  aria-label="Clear search"
                  onClick={() => setSearch("")}
                  className="absolute top-1/2 right-2 inline-flex size-5 -translate-y-1/2 cursor-pointer items-center justify-center rounded text-muted-foreground-3 hover:bg-secondary hover:text-foreground"
                >
                  <X className="size-3" />
                </button>
              )}
            </div>
          )}

          {projects.length === 0 ? (
            <div className="flex flex-col items-center justify-center gap-3 rounded-xl border border-dashed border-border-2 bg-card/50 py-16 text-center">
              <FolderGit2 className="size-8 text-muted-foreground-3" />
              <div className="flex flex-col gap-0.5">
                <p className="text-label font-medium text-foreground">
                  No projects yet
                </p>
                <p className="text-caption text-muted-foreground-2">
                  Register repositories across Local, SSH Devbox, or Docker
                  targets to browse READMEs, commits, files, and threads.
                </p>
              </div>
              <Button size="sm" onClick={() => setAddOpen(true)}>
                <Plus className="size-3.5" />
                <span>New Project</span>
              </Button>
            </div>
          ) : sections.length === 0 ? (
            <div className="flex flex-col items-center justify-center gap-2 rounded-xl border border-dashed border-border-1 py-12 text-center">
              <p className="text-caption text-muted-foreground-2">
                No projects match &ldquo;{search}&rdquo;.
              </p>
              <Button variant="ghost" size="xs" onClick={() => setSearch("")}>
                Clear search
              </Button>
            </div>
          ) : (
            <div className="flex flex-col gap-6">
              {sections.map((section) => (
                <section key={section.key} className="flex flex-col gap-2.5">
                  <div className="flex items-center justify-between border-b border-border-1 pb-1.5">
                    <h2 className="text-caption font-medium text-muted-foreground-2">
                      {section.label}
                    </h2>
                    <span className="text-micro text-muted-foreground-3 tabular-nums">
                      {section.projects.length}
                    </span>
                  </div>
                  <div className="grid grid-cols-1 gap-3 md:grid-cols-2 lg:grid-cols-3">
                    {section.projects.map((project) => (
                      <ProjectCard
                        key={project.id}
                        project={project}
                        target={targetsById.get(project.targetId)}
                        stats={
                          statsById.get(project.id) ?? {
                            threadCount: 0,
                            workingCount: 0,
                            lastActivityAt: project.updatedAt,
                          }
                        }
                        pinned={pinnedSet.has(project.id)}
                        onOpen={() => nav.push(`/projects/${project.id}`)}
                        onTogglePin={() => togglePin(project.id)}
                        onNewThread={() => launchThread(project)}
                        onDelete={() => handleDelete(project)}
                      />
                    ))}
                  </div>
                </section>
              ))}
            </div>
          )}
        </div>
      </div>

      <AddProjectDialog
        open={addOpen}
        onOpenChange={setAddOpen}
        onCreated={(created) => nav.push(`/projects/${created.id}`)}
      />
    </div>
  );
}
