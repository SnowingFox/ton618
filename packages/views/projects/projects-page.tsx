import * as React from "react";
import {
  ChevronRight,
  Cloud,
  Folder,
  Link2,
  Lock,
  MessageSquare,
  Pin,
  Plus,
  Search,
  Settings2,
  SlidersHorizontal,
  X,
} from "lucide-react";
import {
  projectPlaceProblem,
  useAddProjectLocation,
  useGitHostTokens,
  useProjects,
  useRemoveProjectLocation,
  useTargets,
  useThreads,
  type ExecutionTarget,
  type Project,
} from "@ton618/core";
import {
  Button,
  Collapse,
  DotGridLoader,
  FlipGroup,
  GitHubLogo,
  Skeleton,
  Tooltip,
  TooltipContent,
  TooltipTrigger,
  Ton618Mark,
  cn,
  toast,
} from "@ton618/ui";
import { compactPath } from "../common/format";
import { DevboxKindIcon } from "../devboxes/devbox-kind-icon";
import { getDevboxKind } from "../devboxes/devbox-utils";
import { useNavigation } from "../navigation";
import { compareProjectsStable } from "../shell/sidebar-grouping";
import { HeaderIconButton, TopBar } from "../shell/topbar";
import { NewProjectDialog } from "./new-project-dialog";
import { DEVICE_ONLY_HINT } from "./project-access-model";
import {
  isCloudProject,
  locationSummary,
  projectLocations,
  projectSourceLabel,
  userCloudReadinessForProject,
  type LocationLike,
} from "./new-project-model";
import { ProjectGlyph, formatCompactAge, usePinnedProjects } from "./project-ui";

interface ProjectStats {
  threadCount: number;
  workingCount: number;
  lastActivityAt: string;
}

function buildStats(projects: readonly Project[], threads: readonly { projectId?: string; archived?: boolean; status: string; lastActivityAt: string }[]) {
  const stats = new Map<string, ProjectStats>();
  for (const p of projects) stats.set(p.id, { threadCount: 0, workingCount: 0, lastActivityAt: p.updatedAt });
  for (const t of threads) {
    if (t.archived || !t.projectId) continue;
    const s = stats.get(t.projectId);
    if (!s) continue;
    s.threadCount += 1;
    if (t.status === "running") s.workingCount += 1;
    if ((Date.parse(t.lastActivityAt) || 0) > (Date.parse(s.lastActivityAt) || 0)) s.lastActivityAt = t.lastActivityAt;
  }
  return stats;
}

/** Pinned first, then the stable sidebar order (sortOrder, then creation). */
export function orderProjects(projects: readonly Project[], pinned: ReadonlySet<string>): Project[] {
  return [...projects].sort((a, b) => {
    const ap = pinned.has(a.id);
    const bp = pinned.has(b.id);
    if (ap !== bp) return ap ? -1 : 1;
    return compareProjectsStable(a, b);
  });
}

export function matchesProject(p: Project, q: string, targetName: (id: string) => string | undefined): boolean {
  const query = q.trim().toLowerCase();
  if (!query) return true;
  const hay = [
    p.name,
    p.description ?? "",
    p.repoUrl ?? "",
    p.cwd,
    ...projectLocations(p).flatMap((l) => [l.path, targetName(l.targetId) ?? ""]),
    ...(p.folders ?? []).flatMap((f) => [f.name, ...f.paths.map((x) => x.path)]),
  ]
    .join("\n")
    .toLowerCase();
  return hay.includes(query);
}

export function ProjectsPage(): React.JSX.Element {
  const nav = useNavigation();
  const projectsQuery = useProjects();
  const targetsQuery = useTargets();
  const threadsQuery = useThreads({ archived: false, limit: 200 });
  const gitHostTokens = useGitHostTokens({ retry: false, staleTime: 30_000 }).data;
  const addLocation = useAddProjectLocation();
  const { pinnedSet, togglePin } = usePinnedProjects();

  const [newOpen, setNewOpen] = React.useState(false);
  const [addFor, setAddFor] = React.useState<Project | null>(null);
  const [search, setSearch] = React.useState("");
  // Search lives behind a small header icon (owner follow-up 2): it opens a borderless field.
  const [searchOpen, setSearchOpen] = React.useState(false);
  const [expanded, setExpanded] = React.useState<Record<string, boolean>>({});
  const searchRef = React.useRef<HTMLInputElement>(null);
  const openSearch = React.useCallback(() => {
    setSearchOpen(true);
    requestAnimationFrame(() => searchRef.current?.focus());
  }, []);

  // "/" opens search (outside inputs).
  React.useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if (e.key !== "/" || e.metaKey || e.ctrlKey || e.altKey) return;
      const el = e.target as HTMLElement | null;
      if (el && (el.isContentEditable || /^(INPUT|TEXTAREA|SELECT)$/.test(el.tagName))) return;
      e.preventDefault();
      openSearch();
    };
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, [openSearch]);

  const projects = React.useMemo(() => (projectsQuery.data ?? []).filter((p) => !p.archived), [projectsQuery.data]);
  const targetsById = React.useMemo(() => new Map((targetsQuery.data ?? []).map((t) => [t.id, t])), [targetsQuery.data]);
  const targetName = React.useCallback((id: string) => targetsById.get(id)?.name, [targetsById]);
  const stats = React.useMemo(() => buildStats(projects, threadsQuery.data ?? []), [projects, threadsQuery.data]);
  const ordered = React.useMemo(() => orderProjects(projects, pinnedSet), [projects, pinnedSet]);
  const visible = React.useMemo(() => ordered.filter((p) => matchesProject(p, search, targetName)), [ordered, search, targetName]);

  const loading = projectsQuery.isPending;

  return (
    <div data-slot="projects-page" className="flex min-h-0 flex-1 flex-col">
      <TopBar
        title="Projects"
        actions={
          <>
            <HeaderIconButton label="Search" shortcut="/" pressed={searchOpen} onClick={() => (searchOpen ? (setSearch(""), setSearchOpen(false)) : openSearch())} data-slot="projects-search-toggle">
              <Search />
            </HeaderIconButton>
            <HeaderIconButton label="New project" onClick={() => setNewOpen(true)} data-slot="projects-new">
              <Plus />
            </HeaderIconButton>
          </>
        }
      />

      <div className="min-h-0 flex-1 overflow-y-auto px-3 py-4 sm:px-6 sm:py-6">
        <div className="mx-auto flex w-full max-w-4xl flex-col gap-3">
          <Collapse open={searchOpen || Boolean(search)}>
            <label className="flex h-8 items-center gap-2 border-b-[0.5px] border-border-1 px-1 text-caption">
              <Search className="size-3.5 shrink-0 text-muted-foreground-2" />
              <input
                ref={searchRef}
                type="text"
                value={search}
                onChange={(e) => setSearch(e.target.value)}
                onKeyDown={(e) => {
                  if (e.key === "Escape") {
                    e.preventDefault();
                    if (search) setSearch("");
                    else setSearchOpen(false);
                  }
                }}
                placeholder="Search projects"
                aria-label="Search projects"
                className="h-full min-w-0 flex-1 bg-transparent text-foreground outline-none placeholder:text-muted-foreground-2 max-sm:text-[16px]"
              />
              {search && (
                <button
                  type="button"
                  aria-label="Clear search"
                  onClick={() => setSearch("")}
                  className="inline-flex size-5 cursor-pointer items-center justify-center rounded-sm text-muted-foreground-3 hover:text-foreground"
                >
                  <X className="size-3" />
                </button>
              )}
            </label>
          </Collapse>

          {loading ? (
            <ProjectListSkeleton />
          ) : projects.length === 0 ? (
            <div className="flex flex-col items-center gap-3 py-16 text-caption text-muted-foreground-2">
              <Ton618Mark size={20} className="text-muted-foreground-3" />
              <span>No projects yet.</span>
              <Button size="xs" variant="ghost" onClick={() => setNewOpen(true)}>
                <Plus className="size-3" />
                New project
              </Button>
            </div>
          ) : (
            <div className="overflow-hidden">
              <div className="hidden h-8 items-center gap-3 border-b-[0.5px] border-border-1 px-3 text-micro text-muted-foreground-3 sm:flex">
                <span className="w-5 shrink-0" />
                <span className="w-4 shrink-0" />
                <span className="min-w-0 flex-[1.2]">Name</span>
                <span className="min-w-0 flex-1">Source</span>
                <span className="min-w-0 flex-1">Machines</span>
                <span className="w-16 shrink-0 text-right">Active</span>
                <span className="w-10 shrink-0 text-right">Threads</span>
              </div>
              <FlipGroup signature={visible.map((p) => p.id).join("|")} maxItems={60} className="flex flex-col">
                {visible.map((project) => (
                  <ProjectRow
                    key={project.id}
                    project={project}
                    cloudReady={userCloudReadinessForProject(project, gitHostTokens)}
                    stats={stats.get(project.id)}
                    pinned={pinnedSet.has(project.id)}
                    targetsById={targetsById}
                    expanded={Boolean(expanded[project.id])}
                    onToggle={() => setExpanded((m) => ({ ...m, [project.id]: !m[project.id] }))}
                    onOpen={(tab) => nav.push(`/projects/${project.id}${tab ? `?tab=${tab}` : ""}`)}
                    onTogglePin={() => togglePin(project.id)}
                    onAddMachine={() => setAddFor(project)}
                  />
                ))}
              </FlipGroup>
              {visible.length === 0 && (
                <div className="flex items-center justify-between px-4 py-3 text-caption text-muted-foreground-2">
                  <span>No project matches “{search}”.</span>
                  <Button size="xs" variant="ghost" onClick={() => setSearch("")}>
                    Clear
                  </Button>
                </div>
              )}
            </div>
          )}
        </div>
      </div>

      <NewProjectDialog
        open={newOpen || addFor !== null}
        onOpenChange={(next) => {
          if (!next) {
            setNewOpen(false);
            setAddFor(null);
          }
        }}
        addLocationFor={addFor}
        onAddLocation={(input) => addLocation.mutateAsync(input)}
        onCreated={(created) => {
          setExpanded((m) => ({ ...m, [created.id]: true }));
        }}
      />
    </div>
  );
}

function SourceCell({ project }: { project: Project }): React.JSX.Element {
  const src = projectSourceLabel(project);
  const icon =
    src.kind === "github" ? (
      <GitHubLogo size={12} className="shrink-0" />
    ) : src.kind === "gitlab" || src.kind === "git" ? (
      <Link2 className="size-3 shrink-0" />
    ) : (
      <Folder className="size-3 shrink-0" />
    );
  // Several folders (TON-194): "3 folders" (a repository: "acme/web + 2 folders"), names on hover.
  const folders = project.folders ?? [];
  const extra = folders.filter((f) => !f.primary).length;
  const names = folders.map((f) => f.name).join(", ");
  return (
    <span className="flex min-w-0 items-center gap-1.5 text-caption text-muted-foreground-2" title={extra > 0 ? names : undefined}>
      {icon}
      <span className="truncate">{extra > 0 && src.kind === "folder" ? `${folders.length} folders` : src.text}</span>
      {extra > 0 && src.kind !== "folder" && (
        <span className="shrink-0 text-muted-foreground-3">
          + {extra} {extra === 1 ? "folder" : "folders"}
        </span>
      )}
    </span>
  );
}

export function ProjectRow({
  project,
  cloudReady,
  stats,
  pinned,
  targetsById,
  expanded,
  onToggle,
  onOpen,
  onTogglePin,
  onAddMachine,
}: {
  project: Project;
  /** Per-user Cloud readiness hint (never persisted on the shared project row, M5b). */
  cloudReady?: boolean;
  stats?: ProjectStats;
  pinned: boolean;
  targetsById: ReadonlyMap<string, ExecutionTarget>;
  expanded: boolean;
  onToggle: () => void;
  onOpen: (tab?: string) => void;
  onTogglePin: () => void;
  onAddMachine: () => void;
}): React.JSX.Element {
  const locations = projectLocations(project);
  const cloud = isCloudProject(project, { cloudReady });
  const summary = locationSummary(project, (id) => targetsById.get(id)?.name, { cloudReady });
  const age = formatCompactAge(stats?.lastActivityAt ?? project.updatedAt);

  return (
    <div data-flip-key={project.id} data-slot="project-row" data-project-id={project.id} className="border-b-[0.5px] border-border-1 last:border-b-0">
      <div className="group/prow flex min-h-11 items-center gap-3 rounded-md px-3 transition-colors hover:bg-row-hover">
        <button
          type="button"
          aria-label={expanded ? `Hide where ${project.name} lives` : `Show where ${project.name} lives`}
          aria-expanded={expanded}
          data-slot="project-row-expand"
          onClick={onToggle}
          className="inline-flex size-5 shrink-0 cursor-pointer items-center justify-center rounded-sm text-muted-foreground-3 hover:bg-secondary hover:text-foreground"
        >
          <ChevronRight className={cn("size-3.5 transition-transform duration-[var(--motion-base)]", expanded && "rotate-90")} />
        </button>
        <button
          type="button"
          onClick={() => onOpen()}
          className="flex min-w-0 flex-1 cursor-pointer items-center gap-3 py-2 text-left outline-none focus-visible:underline"
        >
          <ProjectGlyph project={project} size={15} />
          <span className="flex min-w-0 flex-[1.2] flex-col">
            <span className="flex min-w-0 items-center gap-1.5">
              <span className="truncate text-label font-medium text-foreground">{project.name}</span>
              {pinned && <Pin className="size-3 shrink-0 text-muted-foreground-3" />}
              {project.onlyUserId && <Lock aria-label="Only you see this project" className="size-3 shrink-0 text-muted-foreground-3" />}
            </span>
            <span className="truncate text-micro text-muted-foreground-3 sm:hidden">{summary}</span>
          </span>
          <span className="hidden min-w-0 flex-1 sm:flex">
            <SourceCell project={project} />
          </span>
          <span className="hidden min-w-0 flex-1 sm:flex">
            <Tooltip>
              <TooltipTrigger
                render={<span className="flex min-w-0 items-center gap-1.5 text-caption text-muted-foreground-2" />}
              >
                {cloud && locations.length === 0 ? <Cloud className="size-3 shrink-0" /> : null}
                <span className="truncate">{summary}</span>
              </TooltipTrigger>
              {(locations.length > 1 || (cloud && locations.length > 0)) && (
                <TooltipContent side="top" className="flex flex-col items-start gap-0.5">
                  {cloud && <span>Cloud</span>}
                  {locations.map((l) => (
                    <span key={l.targetId}>
                      {targetsById.get(l.targetId)?.name ?? "Machine"} · {compactPath(l.path)}
                    </span>
                  ))}
                </TooltipContent>
              )}
            </Tooltip>
          </span>
          <span className="w-16 shrink-0 text-right text-caption text-muted-foreground-3 tabular-nums">
            {stats && stats.workingCount > 0 ? (
              <span className="inline-flex items-center justify-end gap-1.5 text-muted-foreground-1">
                <DotGridLoader size={8} label="Working" />
                {stats.workingCount}
              </span>
            ) : (
              age
            )}
          </span>
          <span className="hidden w-10 shrink-0 items-center justify-end gap-1 text-caption text-muted-foreground-2 tabular-nums sm:inline-flex">
            <MessageSquare className="size-3" />
            {stats?.threadCount ?? 0}
          </span>
        </button>
      </div>

      <Collapse open={expanded} unmountWhenClosed>
        <ProjectLocations
          project={project}
          locations={locations}
          cloud={cloud}
          targetsById={targetsById}
          pinned={pinned}
          onAddMachine={onAddMachine}
          onOpen={onOpen}
          onTogglePin={onTogglePin}
        />
      </Collapse>
    </div>
  );
}

function ProjectLocations({
  project,
  locations,
  cloud,
  targetsById,
  pinned,
  onAddMachine,
  onOpen,
  onTogglePin,
}: {
  project: Project;
  locations: LocationLike[];
  cloud: boolean;
  targetsById: ReadonlyMap<string, ExecutionTarget>;
  pinned: boolean;
  onAddMachine: () => void;
  onOpen: (tab?: string) => void;
  onTogglePin: () => void;
}): React.JSX.Element {
  const removeLocation = useRemoveProjectLocation();
  const [confirm, setConfirm] = React.useState<string | null>(null);

  const forget = (loc: LocationLike) => {
    if (loc.primary && confirm !== loc.targetId) {
      setConfirm(loc.targetId);
      return;
    }
    setConfirm(null);
    removeLocation.mutate(
      { projectId: project.id, targetId: loc.targetId },
      {
        onSuccess: () => toast.success(`Forgot ${project.name} on ${targetsById.get(loc.targetId)?.name ?? "that machine"}`),
        onError: (err) => toast.error(err.message),
      },
    );
  };

  return (
    <div data-slot="project-locations" className="flex flex-col gap-0.5 pt-0.5 pr-3 pb-2.5 pl-11 sm:pl-[68px]">
      {cloud && (
        <div className="flex h-8 items-center gap-2.5 text-caption">
          <Cloud className="size-3.5 shrink-0 text-muted-foreground-2" />
          <span className="text-foreground">Cloud</span>
          <span className="min-w-0 truncate font-mono text-micro text-muted-foreground-3">{project.machineCheckoutPath}</span>
        </div>
      )}
      {locations.map((loc) => {
        const target = targetsById.get(loc.targetId);
        const online = target?.status === "online";
        return (
          <div key={loc.targetId} data-slot="project-location" className="group/loc flex h-8 items-center gap-2.5 text-caption">
            {target ? (
              <DevboxKindIcon kind={getDevboxKind(target)} className="size-3.5 shrink-0 text-muted-foreground-2" />
            ) : (
              <Folder className="size-3.5 shrink-0 text-muted-foreground-2" />
            )}
            <span className="shrink-0 text-foreground">{target?.name ?? "Machine"}</span>
            <span
              title={online ? "Online" : "Offline"}
              className={cn("size-1.5 shrink-0 rounded-full", online ? "bg-success" : "bg-muted-foreground-3")}
            />
            <span className="min-w-0 flex-1 truncate font-mono text-micro text-muted-foreground-2">{compactPath(loc.path)}</span>
            {loc.primary && <span className="shrink-0 text-micro text-muted-foreground-3">Home</span>}
            {confirm === loc.targetId ? (
              <span className="flex shrink-0 items-center gap-1">
                <Button size="xs" variant="ghost" onClick={() => setConfirm(null)}>
                  Keep
                </Button>
                <Button size="xs" variant="outline" onClick={() => forget(loc)}>
                  Forget
                </Button>
              </span>
            ) : (
              <Tooltip>
                <TooltipTrigger
                  render={
                    <button
                      type="button"
                      aria-label={`Forget ${project.name} on ${target?.name ?? "this machine"}`}
                      onClick={() => forget(loc)}
                      disabled={removeLocation.isPending}
                      className="inline-flex size-6 shrink-0 cursor-pointer items-center justify-center rounded-md text-muted-foreground-3 opacity-0 transition-opacity group-hover/loc:opacity-100 hover:bg-secondary hover:text-foreground focus-visible:opacity-100 pointer-coarse:opacity-100"
                    />
                  }
                >
                  <X className="size-3" />
                </TooltipTrigger>
                <TooltipContent side="top">Forget (files stay)</TooltipContent>
              </Tooltip>
            )}
          </div>
        );
      })}
      <div className="flex flex-wrap items-center gap-1 pt-1">
        {projectPlaceProblem(project, {}) ? (
          <span className="text-micro text-muted-foreground-3">
            {project.targetId ? `${DEVICE_ONLY_HINT} until its Git address works` : "Its device was removed"}
          </span>
        ) : (
          <Button size="xs" variant="ghost" onClick={onAddMachine} className="-ml-2 text-muted-foreground-1">
            <Plus className="size-3" />
            Add a machine
          </Button>
        )}
        <span className="ml-auto flex items-center gap-1">
          <Button size="xs" variant="ghost" onClick={onTogglePin} className="text-muted-foreground-1">
            <Pin className="size-3" />
            {pinned ? "Unpin" : "Pin"}
          </Button>
          <Button size="xs" variant="ghost" onClick={() => onOpen("environment")} className="text-muted-foreground-1">
            <SlidersHorizontal className="size-3" />
            Setup
          </Button>
          <Button size="xs" variant="ghost" onClick={() => onOpen("settings")} className="text-muted-foreground-1">
            <Settings2 className="size-3" />
            Settings
          </Button>
        </span>
      </div>
    </div>
  );
}

const SKELETON_NAMES = ["34%", "22%", "40%", "28%"] as const;

function ProjectListSkeleton(): React.JSX.Element {
  return (
    <div aria-hidden="true" className="overflow-hidden">
      <div className="hidden h-8 border-b-[0.5px] border-border-1 sm:block" />
      {SKELETON_NAMES.map((w, i) => (
        <div key={i} className="flex min-h-11 items-center gap-3 border-b-[0.5px] border-border-1 px-3 last:border-b-0">
          <span className="size-5 shrink-0" />
          <Skeleton className="size-4 rounded-sm" />
          <span className="flex min-w-0 flex-[1.2]">
            <Skeleton className="h-3.5" style={{ width: w }} />
          </span>
          <span className="hidden min-w-0 flex-1 sm:flex">
            <Skeleton className="h-3 w-24" />
          </span>
          <span className="hidden min-w-0 flex-1 sm:flex">
            <Skeleton className="h-3 w-28" />
          </span>
          <Skeleton className="h-3 w-10" />
          <span className="hidden w-10 sm:block" />
        </div>
      ))}
    </div>
  );
}
