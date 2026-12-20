import * as React from "react";
import { PanelLeftClose, Pin, Plus, Search } from "lucide-react";
import {
  useBootstrap,
  useComposerStore,
  useCreateTargetWorktree,
  useDeleteThread,
  useFleetSummary,
  usePlatform,
  useProjects,
  useShellStore,
  useTargets,
  useThreads,
  useUpdateProject,
  useUpdateThread,
  useWhoAmI,
  type Project,
  type Thread,
} from "@ton618/core";
import {
  FlipGroup,
  Pressable,
  Ton618Mark,
  Tooltip,
  TooltipContent,
  TooltipTrigger,
  cn,
  toast,
} from "@ton618/ui";
import { SidebarCaptainsSection } from "../captains/captain-sidebar-section";
import { CLOUD_AUTO_TARGET_ID } from "../common/cloud-target";
import { sanitizeBranchName } from "../git/branch-picker-model";
import { DeleteWorktreeDialog } from "../git/delete-worktree-dialog";
import { SidebarJobsIndicator } from "../jobs/jobs-indicator";
import { AppLink, useNavigation } from "../navigation";
import { usePinnedProjects } from "../projects/project-ui";
import { SidebarMagpieCard } from "../setup/magpie-guide";
import { SidebarSetupCard } from "../setup/setup-checklist";
import { filterMyThreads } from "../threads/thread-ownership";
import { SectionErrorBoundary } from "./route-error-boundary";
import {
  computeProjectMove,
  groupSidebarThreads,
  isSidebarGroupCollapsed,
} from "./sidebar-grouping";
import {
  SIDEBAR_ALL_THREADS_PARAMS,
  SIDEBAR_MY_THREADS_PARAMS,
} from "./sidebar-params";
import { SIDEBAR_PRIMARY_NAV } from "./sidebar-primary-nav";
import {
  SidebarProjectGroupSection,
  useCollapsedProjectGroups,
} from "./sidebar-project-group";
import { SidebarScrollArea } from "./sidebar-scroll-area";
import {
  SidebarGroupsSkeleton,
  SidebarThreadRow,
  SidebarThreadRowSkeleton,
} from "./sidebar-thread-row";
import {
  SidebarAccountFooter,
  SidebarWorkspaceBrand,
} from "./sidebar-workspace-brand";
import { SidebarNewWorktreeDialog } from "./sidebar-worktree-dialogs";

export {
  SIDEBAR_ALL_THREADS_PARAMS,
  SIDEBAR_MY_THREADS_PARAMS,
  SidebarGroupsSkeleton,
  SidebarThreadRowSkeleton,
};

export interface MainSidebarProps {
  onCloseMobile?: () => void;
  className?: string;
}

export function MainSidebar({
  onCloseMobile,
  className,
}: MainSidebarProps): React.JSX.Element {
  const nav = useNavigation();
  const platform = usePlatform();
  const toggleSidebar = useShellStore((s) => s.toggleSidebar);
  const setCommandMenuOpen = useShellStore((s) => s.setCommandMenuOpen);
  const setSelectedProjectId = useComposerStore((s) => s.setSelectedProjectId);
  const setSelectedTargetId = useComposerStore((s) => s.setSelectedTargetId);
  const setSelectedBranch = useComposerStore((s) => s.setSelectedBranch);
  const setHarness = useComposerStore((s) => s.setHarness);
  const setModel = useComposerStore((s) => s.setModel);

  const bootstrapQuery = useBootstrap();
  const projectsQuery = useProjects();
  const targetsQuery = useTargets();
  // Captains (and their crew's live status) come from the whole workspace; the project groups,
  // Pinned and Conversations below show only my threads (TON-161). The Threads page has the rest.
  const threadsQuery = useThreads(SIDEBAR_ALL_THREADS_PARAMS);
  const myThreadsQuery = useThreads(SIDEBAR_MY_THREADS_PARAMS);
  const whoamiQuery = useWhoAmI();
  const fleetQuery = useFleetSummary();

  const updateThread = useUpdateThread();
  const updateProject = useUpdateProject();
  const deleteThread = useDeleteThread();
  const {
    collapsed: collapsedProjects,
    toggle: toggleProjectCollapsed,
    now: collapseNow,
  } = useCollapsedProjectGroups();
  const { pinnedSet: pinnedProjects, togglePin: toggleProjectPin } =
    usePinnedProjects();
  const activeThreadId = nav.pathname.startsWith("/threads/")
    ? (nav.pathname.slice("/threads/".length).split("/")[0] ?? null)
    : null;
  /** Explicit user choice first, else idle for 48h → collapsed (see isSidebarGroupCollapsed). */
  const isGroupCollapsed = (
    key: string,
    g: { latestActivityMs: number; threads: readonly Thread[] },
  ): boolean =>
    isSidebarGroupCollapsed({
      explicit: collapsedProjects[key],
      latestActivityMs: g.latestActivityMs,
      threads: g.threads,
      activeThreadId,
      now: collapseNow,
    });

  const projects = React.useMemo(
    () => projectsQuery.data ?? bootstrapQuery.data?.projects ?? [],
    [projectsQuery.data, bootstrapQuery.data?.projects],
  );
  const targetsById = React.useMemo(() => {
    const list = targetsQuery.data ?? bootstrapQuery.data?.targets ?? [];
    return new Map(list.map((t) => [t.id, t]));
  }, [targetsQuery.data, bootstrapQuery.data?.targets]);
  const cloudTargetIds = React.useMemo(() => {
    const set = new Set<string>();
    for (const [id, t] of targetsById) {
      if (t.machineId) set.add(id);
    }
    return set;
  }, [targetsById]);
  const threads = React.useMemo(
    () => threadsQuery.data ?? [],
    [threadsQuery.data],
  );
  // The server already scopes the list to me; the guard drops a teammate's thread that a
  // realtime `thread.created` patch drops into every list cache before the refetch lands.
  const myThreads = React.useMemo(
    () =>
      filterMyThreads(myThreadsQuery.data ?? [], whoamiQuery.data, {
        creatorOnly: true,
      }),
    [myThreadsQuery.data, whoamiQuery.data],
  );
  const { pinned, groups } = React.useMemo(
    () => groupSidebarThreads(myThreads, projects, pinnedProjects),
    [myThreads, projects, pinnedProjects],
  );
  const sidebarFlipSignature = React.useMemo(
    () =>
      [
        ...pinned.map((t) => t.id),
        "|",
        ...groups.flatMap((g) => [
          g.key,
          ...g.branches.flatMap((b) => [b.key, ...b.threads.map((t) => t.id)]),
        ]),
      ].join(","),
    [pinned, groups],
  );
  // First load only (`isPending` = no data yet). Grouping needs the projects too, else
  // threads would flash under "Conversations" before moving into their project.
  const groupsLoading =
    myThreadsQuery.isPending ||
    (projectsQuery.isPending && !bootstrapQuery.data?.projects);

  const fleetBadge = fleetQuery.data
    ? fleetQuery.data.needsAttentionCount > 0
      ? { value: fleetQuery.data.needsAttentionCount, strong: true }
      : fleetQuery.data.workingCount > 0
        ? { value: fleetQuery.data.workingCount, strong: false }
        : null
    : null;

  const handlePinToggle = (thread: Thread) => {
    updateThread.mutate(
      { id: thread.id, patch: { pinned: !thread.pinned } },
      {
        onError: (err) => toast.error(err.message),
      },
    );
  };

  const handleMoveProject = (project: Project, direction: -1 | 1) => {
    const position = computeProjectMove(projects, project.id, direction);
    if (position === null) return;
    updateProject.mutate(
      { id: project.id, patch: { sortOrder: position } },
      { onError: (err) => toast.error(err.message) },
    );
  };

  const handleDelete = (thread: Thread) => {
    const isCurrent = nav.pathname === `/threads/${thread.id}`;
    deleteThread.mutate(thread.id, {
      onSuccess: () => {
        toast.success("Thread deleted");
        if (isCurrent) {
          nav.push("/new");
        }
      },
      onError: (err) => toast.error(err.message),
    });
  };

  const createWorktree = useCreateTargetWorktree();
  const [newWorktreeProject, setNewWorktreeProject] =
    React.useState<Project | null>(null);
  const [newWorktreeBranch, setNewWorktreeBranch] = React.useState("");
  const [deleteWorktreeState, setDeleteWorktreeState] = React.useState<{
    project: Project;
    path: string;
    branch: string;
    threadIds: string[];
    hasRunning: boolean;
  } | null>(null);

  const handleCreateSidebarWorktree = () => {
    if (!newWorktreeProject) return;
    const branch = sanitizeBranchName(newWorktreeBranch);
    if (!branch) {
      toast.error("Enter a valid branch name");
      return;
    }
    createWorktree.mutate(
      {
        targetId: newWorktreeProject.targetId,
        input: {
          cwd: newWorktreeProject.cwd,
          branch,
          base: newWorktreeProject.defaultBranch || undefined,
          newBranch: true,
        },
      },
      {
        onSuccess: (wt) => {
          toast.success(`Created worktree (${wt.branch || branch})`);
          setSelectedProjectId(newWorktreeProject.id);
          setSelectedTargetId(newWorktreeProject.targetId);
          setSelectedBranch(wt.branch || branch);
          setNewWorktreeProject(null);
          setNewWorktreeBranch("");
          nav.push("/new");
          onCloseMobile?.();
        },
        onError: (err) => toast.error(err.message),
      },
    );
  };

  const handleNewThreadForProject = React.useCallback(
    (project: Project | null, branchOverride?: string) => {
      if (!project) {
        setSelectedProjectId(null);
        setSelectedBranch(null);
      } else {
        setSelectedProjectId(project.id);
        // A cloud project (no device) runs on a cloud machine.
        setSelectedTargetId(project.targetId || CLOUD_AUTO_TARGET_ID);
        setSelectedBranch(branchOverride ?? project.defaultBranch ?? null);
        if (project.defaultHarness) {
          setHarness(project.defaultHarness);
        }
        if (project.defaultModelKey && project.defaultRouteId) {
          setModel(project.defaultModelKey, project.defaultRouteId);
        }
      }
      nav.push("/new");
      onCloseMobile?.();
    },
    [
      nav,
      onCloseMobile,
      setHarness,
      setModel,
      setSelectedBranch,
      setSelectedProjectId,
      setSelectedTargetId,
    ],
  );

  const isMacDesktop = platform.isDesktop && platform.os === "macos";

  return (
    <aside
      data-slot="main-sidebar"
      className={cn(
        "flex h-full shrink-0 flex-col bg-chrome text-sidebar-foreground select-none",
        className,
      )}
    >
      {/* Header (h-11, traffic-light safe on macOS desktop) */}
      <div
        className={cn(
          "desktop-drag-region flex h-11 shrink-0 items-center justify-between gap-2 px-3",
          isMacDesktop && "pl-[74px]",
        )}
      >
        <SidebarWorkspaceBrand onCloseMobile={onCloseMobile} />

        <div className="desktop-no-drag flex items-center gap-0.5">
          <Tooltip>
            <TooltipTrigger
              render={
                <Pressable
                  type="button"
                  onClick={() => setCommandMenuOpen(true)}
                  aria-label="Search or run command"
                  className="inline-flex size-7 cursor-pointer items-center justify-center rounded-md text-muted-foreground-1 transition-colors hover:bg-secondary hover:text-foreground"
                />
              }
            >
              <Search className="size-3.5" />
            </TooltipTrigger>
            <TooltipContent side="bottom">Search (⌘K)</TooltipContent>
          </Tooltip>

          <Tooltip>
            <TooltipTrigger
              render={
                <Pressable
                  type="button"
                  onClick={() => {
                    // In the mobile drawer this only closes the drawer; it must
                    // not flip the persisted desktop sidebar state.
                    if (onCloseMobile) onCloseMobile();
                    else toggleSidebar();
                  }}
                  aria-label={onCloseMobile ? "Close menu" : "Collapse sidebar"}
                  className="inline-flex size-7 cursor-pointer items-center justify-center rounded-md text-muted-foreground-1 transition-colors hover:bg-secondary hover:text-foreground"
                />
              }
            >
              <PanelLeftClose className="size-3.5" />
            </TooltipTrigger>
            <TooltipContent side="bottom">Toggle sidebar (⌘B)</TooltipContent>
          </Tooltip>
        </div>
      </div>

      {/* Primary CTA */}
      <div className="px-2 pb-2">
        <AppLink
          to="/new"
          onClick={onCloseMobile}
          className="flex h-[var(--h-control-sm)] w-full items-center gap-2 rounded-md border-[0.5px] border-border-2 bg-button px-2 text-caption font-medium text-foreground shadow-plate transition-colors hover:bg-button-hover"
        >
          <Plus className="size-3.5 text-muted-foreground-1" />
          <span>New thread</span>
          <span className="ml-auto text-micro text-muted-foreground-3 pointer-coarse:hidden">
            ⌘N
          </span>
        </AppLink>
      </div>

      <SidebarScrollArea contentClassName="gap-3 px-2 pt-2.5 pb-4">
        <nav
          aria-label="Primary"
          className="flex flex-col gap-0.5 border-b-[0.5px] border-border-1 pb-2.5"
        >
          {SIDEBAR_PRIMARY_NAV.map((item) => {
            const Icon = item.icon;
            const active = item.match(nav.pathname);
            const badge = item.to === "/fleet" ? fleetBadge : null;
            return (
              <AppLink
                key={item.to}
                to={item.to}
                onClick={onCloseMobile}
                className={cn(
                  "flex h-[var(--h-menu-row)] items-center gap-2 rounded-md px-2 text-caption font-medium transition-colors",
                  active
                    ? "bg-row-active text-foreground"
                    : "text-muted-foreground-1 hover:bg-row-hover hover:text-foreground",
                )}
              >
                <Icon className="size-3.5 shrink-0" />
                <span className="truncate">{item.label}</span>
                {badge && (
                  <span
                    title={badge.strong ? "Need you" : "Working"}
                    className={cn(
                      "ml-auto inline-flex h-4 min-w-4 items-center justify-center rounded-full px-1 text-[10px] leading-none font-medium tabular-nums",
                      badge.strong
                        ? "bg-foreground text-background"
                        : "bg-secondary text-muted-foreground-1",
                    )}
                  >
                    {badge.value}
                  </span>
                )}
              </AppLink>
            );
          })}
        </nav>
        <SectionErrorBoundary>
          <SidebarCaptainsSection threads={threads} onNavigate={onCloseMobile} />
        </SectionErrorBoundary>
        {/* Rows glide when a thread moves or a new one lands (TON-161). The signature is only
            the order of ids: live status updates never measure anything. */}
        <FlipGroup signature={sidebarFlipSignature} className="flex flex-col gap-3">
          {!groupsLoading && pinned.length > 0 && (
            <div data-slot="sidebar-pinned" className="flex flex-col gap-0.5">
              <div className="flex h-6 items-center gap-1.5 pr-1 pl-2 text-micro font-medium text-muted-foreground-2">
                <Pin className="size-3 shrink-0 text-muted-foreground-2/85" />
                <span>Pinned</span>
              </div>
              {pinned.map((thread) => (
                <SidebarThreadRow
                  key={thread.id}
                  thread={thread}
                  active={nav.pathname === `/threads/${thread.id}`}
                  isCloud={cloudTargetIds.has(thread.targetId)}
                  onSelect={onCloseMobile}
                  onPinToggle={handlePinToggle}
                  onDelete={handleDelete}
                />
              ))}
            </div>
          )}

          {groupsLoading ? (
            <SidebarGroupsSkeleton />
          ) : groups.length === 0 ? (
            pinned.length === 0 && (
              <div className="flex items-center gap-2 px-2 py-3 text-micro text-muted-foreground-3">
                <Ton618Mark size={14} className="text-muted-foreground-3" />
                No threads yet
              </div>
            )
          ) : (
            groups.map((group) => (
              <SidebarProjectGroupSection
                key={group.key}
                group={group}
                target={
                  group.project?.targetId
                    ? targetsById.get(group.project.targetId)
                    : undefined
                }
                cloudTargetIds={cloudTargetIds}
                projectPinned={Boolean(
                  group.project && pinnedProjects.has(group.project.id),
                )}
                onToggleProjectPin={
                  group.project
                    ? () => toggleProjectPin(group.project!.id)
                    : undefined
                }
                activePathname={nav.pathname}
                collapsed={isGroupCollapsed(group.key, group)}
                onToggleCollapse={() =>
                  toggleProjectCollapsed(
                    group.key,
                    isGroupCollapsed(group.key, group),
                  )
                }
                isBranchCollapsed={(branch) =>
                  isGroupCollapsed(`${group.key}::${branch.key}`, branch)
                }
                onToggleBranch={(branch) => {
                  const key = `${group.key}::${branch.key}`;
                  toggleProjectCollapsed(key, isGroupCollapsed(key, branch));
                }}
                onMoveProject={
                  group.project
                    ? (direction) => handleMoveProject(group.project!, direction)
                    : undefined
                }
                canMoveUp={
                  group.project
                    ? computeProjectMove(projects, group.project.id, -1) !== null
                    : false
                }
                canMoveDown={
                  group.project
                    ? computeProjectMove(projects, group.project.id, 1) !== null
                    : false
                }
                onNewThread={handleNewThreadForProject}
                onNewWorktree={(proj) => {
                  setNewWorktreeBranch("");
                  setNewWorktreeProject(proj);
                }}
                onRemoveWorktree={(proj, wtPath, bName, ids, running) =>
                  setDeleteWorktreeState({
                    project: proj,
                    path: wtPath,
                    branch: bName,
                    threadIds: ids,
                    hasRunning: running,
                  })
                }
                onSelectThread={onCloseMobile}
                onPinToggle={handlePinToggle}
                onDelete={handleDelete}
              />
            ))
          )}
        </FlipGroup>
      </SidebarScrollArea>

      {/* Setup cards (TON-196): Finish setting up while steps remain, else the Magpie card
          when no subscription of yours is connected. Each shows only once its data is in. */}
      <SectionErrorBoundary>
        <SidebarSetupCard />
        <SidebarMagpieCard />
      </SectionErrorBoundary>

      {/* Background jobs, directly above the account footer. Credits never alert here: they
          only matter where billed work is chosen (composer) and on Usage (TON-92). */}
      <SectionErrorBoundary>
        <SidebarJobsIndicator className="pt-2" />
      </SectionErrorBoundary>

      {/* Account footer */}
      <SidebarAccountFooter onCloseMobile={onCloseMobile} />

      {/* Quick new worktree dialog */}
      <SidebarNewWorktreeDialog
        project={newWorktreeProject}
        branch={newWorktreeBranch}
        pending={createWorktree.isPending}
        onBranchChange={setNewWorktreeBranch}
        onClose={() => setNewWorktreeProject(null)}
        onSubmit={handleCreateSidebarWorktree}
      />

      {deleteWorktreeState && (
        <DeleteWorktreeDialog
          open={true}
          onOpenChange={(next) => {
            if (!next) setDeleteWorktreeState(null);
          }}
          targetId={deleteWorktreeState.project.targetId}
          repoCwd={deleteWorktreeState.project.cwd}
          worktree={{
            path: deleteWorktreeState.path,
            branch: deleteWorktreeState.branch,
          }}
          threadCount={deleteWorktreeState.threadIds.length}
          archiveThreadIds={deleteWorktreeState.threadIds}
          hasRunningThread={deleteWorktreeState.hasRunning}
          onDeleted={() => setDeleteWorktreeState(null)}
        />
      )}
    </aside>
  );
}
