import * as React from "react";
import {
  ArrowDown,
  ArrowUp,
  ChevronRight,
  FolderGit2,
  FolderTree,
  GitBranch,
  MessageSquare,
  MoreHorizontal,
  Pin,
  Plus,
  Trash2,
} from "lucide-react";
import {
  useProjectPRs,
  type ExecutionTarget,
  type Project,
  type PullRequestInfo,
  type Thread,
} from "@ton618/core";
import {
  Collapse,
  DotGridLoader,
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
  Pressable,
  Tooltip,
  TooltipContent,
  TooltipTrigger,
  cn,
} from "@ton618/ui";
import { PullRequestBadge } from "../git/pr-badge";
import { findPRForBranch } from "../git/pr-refs";
import { ProjectHoverCard } from "../projects/project-hover-card";
import {
  isLinkedWorktree,
  type SidebarBranchGroup,
  type SidebarProjectGroup,
} from "./sidebar-grouping";
import { SidebarThreadRow } from "./sidebar-thread-row";

const COLLAPSED_PROJECTS_STORAGE_KEY = "ton618.sidebar.projects.collapsed";

function readCollapsedProjectGroups(): Record<string, boolean> {
  if (typeof window === "undefined") return {};
  try {
    const raw = window.localStorage.getItem(COLLAPSED_PROJECTS_STORAGE_KEY);
    const parsed: unknown = raw ? JSON.parse(raw) : {};
    return parsed && typeof parsed === "object"
      ? (parsed as Record<string, boolean>)
      : {};
  } catch {
    return {};
  }
}

/**
 * Collapsed state of sidebar project and branch/worktree groups. Stored values are the
 * user's explicit choice (true = collapsed, false = expanded); a key with no stored value
 * falls back to `isSidebarGroupCollapsed` (idle for 48h → collapsed).
 */
export function useCollapsedProjectGroups() {
  const [collapsed, setCollapsed] = React.useState<Record<string, boolean>>(
    readCollapsedProjectGroups,
  );
  // Re-evaluate the idle rule every few minutes so groups collapse without a reload.
  const [now, setNow] = React.useState(() => Date.now());
  React.useEffect(() => {
    const timer = window.setInterval(() => setNow(Date.now()), 5 * 60_000);
    return () => window.clearInterval(timer);
  }, []);
  /** Set an explicit state for `key`; the caller passes what it currently shows. */
  const toggle = React.useCallback((key: string, currentlyCollapsed: boolean) => {
    setCollapsed((prev) => {
      const next = { ...prev, [key]: !currentlyCollapsed };
      try {
        window.localStorage.setItem(
          COLLAPSED_PROJECTS_STORAGE_KEY,
          JSON.stringify(next),
        );
      } catch {
        // ignore storage errors
      }
      return next;
    });
  }, []);
  return { collapsed, toggle, now };
}

interface SidebarBranchSectionProps {
  branch: SidebarBranchGroup;
  collapsed: boolean;
  onToggleCollapse: () => void;
  activePathname: string;
  cloudTargetIds: ReadonlySet<string>;
  onSelectThread?: () => void;
  onPinToggle: (thread: Thread) => void;
  onDelete: (thread: Thread) => void;
  onNewThreadOnBranch?: (branchName: string) => void;
  /**
   * Remove this branch group: its linked worktree when there is one (`worktreePath`), else just
   * the local branch; the group's threads are archived. Not offered for the default branch.
   */
  onRemoveWorktree?: (
    worktreePath: string,
    branchName: string,
    threadIds: string[],
    hasRunning: boolean,
  ) => void;
  /** The project's main checkout; a thread "worktree" equal to it is not removable. */
  projectCwd?: string | null;
  /** The project's default branch (never offered for deletion). */
  defaultBranch?: string | null;
  /** Pull Request matching this branch, if any. */
  branchPr?: PullRequestInfo;
}

/** Compact, collapsible branch sub-header (monospace) with its threads indented below. */
function SidebarBranchSection({
  branch,
  collapsed,
  onToggleCollapse,
  activePathname,
  cloudTargetIds,
  onSelectThread,
  onPinToggle,
  onDelete,
  onNewThreadOnBranch,
  onRemoveWorktree,
  projectCwd,
  defaultBranch,
  branchPr,
}: SidebarBranchSectionProps): React.JSX.Element {
  const panelId = React.useId();
  const name = branch.branch ?? "";
  const hasActive = branch.threads.some(
    (t) => activePathname === `/threads/${t.id}`,
  );
  const worktreePath = React.useMemo(
    () =>
      branch.threads
        .find((t) => isLinkedWorktree(t, projectCwd))
        ?.worktreePath?.trim(),
    [branch.threads, projectCwd],
  );
  const hasRunning = branch.threads.some((t) => t.status === "running");
  const isDefaultBranch =
    !name ||
    name === (defaultBranch?.trim() || "") ||
    (!defaultBranch?.trim() && (name === "main" || name === "master"));

  return (
    <div
      data-slot="sidebar-branch-group"
      data-branch={name}
      className="flex flex-col gap-0.5"
    >
      <div className="group/branch-header relative flex h-6 min-w-0 items-center gap-1 rounded-md pr-1 pl-2 transition-colors hover:bg-row-hover">
        <Pressable
          type="button"
          onClick={onToggleCollapse}
          aria-expanded={!collapsed}
          aria-controls={panelId}
          title={branch.inWorktree ? `${name} (isolated worktree)` : name}
          className="flex h-full min-w-0 flex-1 cursor-pointer items-center gap-1.5 text-left outline-none"
        >
          <GitBranch
            aria-label={branch.inWorktree ? "worktree branch" : "branch"}
            className="size-3 shrink-0 text-muted-foreground-3 transition-colors group-hover/branch-header:text-muted-foreground-2"
          />
          <span
            className={cn(
              "min-w-0 flex-1 truncate font-mono text-micro",
              hasActive && collapsed
                ? "font-medium text-foreground/85"
                : "text-muted-foreground-2 group-hover/branch-header:text-foreground/85",
            )}
          >
            {name}
          </span>
        </Pressable>

        <div className="flex h-4 shrink-0 items-center justify-end gap-1 group-has-[:focus-visible]/branch-header:hidden group-hover/branch-header:hidden">
          {branchPr && (
            <PullRequestBadge pr={branchPr} compact className="text-[10.5px]" />
          )}
          {collapsed && (
            <span className="text-micro text-muted-foreground-3 tabular-nums">
              {branch.threads.length}
            </span>
          )}
          <span className="pointer-events-none inline-flex size-4 items-center justify-center">
            <ChevronRight
              aria-hidden="true"
              className={cn(
                "size-3 text-muted-foreground-3/80 transition-transform duration-150",
                !collapsed && "rotate-90",
              )}
            />
          </span>
        </div>

        {/* Hover actions in flex flow so they never overlap long branch names */}
        <div className="flex w-0 shrink-0 items-center gap-0.5 overflow-hidden opacity-0 group-has-[:focus-visible]/branch-header:w-auto group-has-[:focus-visible]/branch-header:overflow-visible group-has-[:focus-visible]/branch-header:opacity-100 group-hover/branch-header:w-auto group-hover/branch-header:overflow-visible group-hover/branch-header:opacity-100">
          {onNewThreadOnBranch && (
            <Pressable
              type="button"
              aria-label={`New thread on ${name}`}
              title={`New thread on ${name}`}
              onClick={() => onNewThreadOnBranch(name)}
              className="inline-flex size-4 cursor-pointer items-center justify-center rounded-sm text-muted-foreground-2 transition-colors hover:bg-secondary hover:text-foreground"
            >
              <Plus className="size-3" />
            </Pressable>
          )}
          {onRemoveWorktree && !isDefaultBranch && (
            <Pressable
              type="button"
              aria-label={
                worktreePath
                  ? `Remove worktree ${name}`
                  : `Delete branch ${name}`
              }
              title={
                worktreePath
                  ? `Remove worktree ${name}`
                  : `Delete branch ${name}`
              }
              onClick={() =>
                onRemoveWorktree(
                  worktreePath ?? "",
                  name,
                  branch.threads.map((t) => t.id),
                  hasRunning,
                )
              }
              className="inline-flex size-4 cursor-pointer items-center justify-center rounded-sm text-muted-foreground-2 transition-colors hover:bg-destructive/10 hover:text-destructive"
            >
              <Trash2 className="size-3" />
            </Pressable>
          )}
          <span
            aria-hidden="true"
            className="inline-flex size-4 items-center justify-center text-muted-foreground-3"
          >
            <ChevronRight
              className={cn(
                "size-3 transition-transform duration-150",
                !collapsed && "rotate-90",
              )}
            />
          </span>
        </div>
      </div>
      {/* Opens and closes in height instead of popping (TON-161); closed = unmounted. */}
      <Collapse open={!collapsed} unmountWhenClosed>
        <div
          id={panelId}
          className="ml-[13px] flex flex-col gap-0.5 border-l border-border-1/75 pl-1.5"
        >
          {branch.threads.map((thread) => (
            <SidebarThreadRow
              key={thread.id}
              thread={thread}
              active={activePathname === `/threads/${thread.id}`}
              isCloud={cloudTargetIds.has(thread.targetId)}
              onSelect={onSelectThread}
              onPinToggle={onPinToggle}
              onDelete={onDelete}
            />
          ))}
        </div>
      </Collapse>
    </div>
  );
}

export interface SidebarProjectGroupSectionProps {
  group: SidebarProjectGroup;
  target?: ExecutionTarget;
  cloudTargetIds: ReadonlySet<string>;
  projectPinned: boolean;
  onToggleProjectPin?: () => void;
  activePathname: string;
  collapsed: boolean;
  onToggleCollapse: () => void;
  isBranchCollapsed: (branch: SidebarBranchGroup) => boolean;
  onToggleBranch: (branch: SidebarBranchGroup) => void;
  onMoveProject?: (direction: -1 | 1) => void;
  canMoveUp?: boolean;
  canMoveDown?: boolean;
  onNewThread: (project: Project | null, branch?: string) => void;
  onNewWorktree?: (project: Project) => void;
  onRemoveWorktree?: (
    project: Project,
    worktreePath: string,
    branchName: string,
    threadIds: string[],
    hasRunning: boolean,
  ) => void;
  onSelectThread?: () => void;
  onPinToggle: (thread: Thread) => void;
  onDelete: (thread: Thread) => void;
}

export function SidebarProjectGroupSection({
  group,
  target,
  cloudTargetIds,
  projectPinned,
  onToggleProjectPin,
  activePathname,
  collapsed,
  onToggleCollapse,
  isBranchCollapsed,
  onToggleBranch,
  onMoveProject,
  canMoveUp,
  canMoveDown,
  onNewThread,
  onNewWorktree,
  onRemoveWorktree,
  onSelectThread,
  onPinToggle,
  onDelete,
}: SidebarProjectGroupSectionProps): React.JSX.Element {
  const panelId = React.useId();
  const [menuOpen, setMenuOpen] = React.useState(false);
  const hasFeatureBranch = React.useMemo(
    () =>
      group.branches.some((b) => {
        const name = (b.branch ?? "").trim().toLowerCase();
        return (
          Boolean(name) &&
          name !== "main" &&
          name !== "master" &&
          name !== "head"
        );
      }),
    [group.branches],
  );
  const projectPRsQuery = useProjectPRs(group.project?.id, {
    enabled: Boolean(group.project?.id && !collapsed && hasFeatureBranch),
  });
  const projectPRs = projectPRsQuery.data?.pullRequests;

  let collapsedStatusGlyph: React.ReactNode = null;
  if (group.needsYouCount > 0) {
    collapsedStatusGlyph = (
      <span
        title={`${group.needsYouCount} awaiting your input`}
        className="size-1.5 shrink-0 rounded-full bg-foreground"
      />
    );
  } else if (group.workingCount > 0) {
    collapsedStatusGlyph = (
      <DotGridLoader
        size={8}
        label={`${group.workingCount} working`}
        className="text-foreground/70"
      />
    );
  } else if (group.errorCount > 0) {
    collapsedStatusGlyph = (
      <span
        title={`${group.errorCount} with errors`}
        className="size-1.5 shrink-0 rounded-full bg-destructive"
      />
    );
  }

  const headerButton = (
    <Pressable
      type="button"
      onClick={onToggleCollapse}
      aria-expanded={!collapsed}
      aria-controls={panelId}
      title={group.project ? undefined : group.label}
      className="flex h-full min-w-0 flex-1 cursor-pointer items-center gap-1.5 text-left text-caption font-medium text-muted-foreground-1 transition-colors outline-none group-hover/project-header:text-foreground focus-visible:text-foreground"
    >
      {group.isNoProject ? (
        <MessageSquare className="size-3.5 shrink-0 text-muted-foreground-2 transition-colors group-hover/project-header:text-foreground/80" />
      ) : (
        <FolderGit2 className="size-3.5 shrink-0 text-muted-foreground-2 transition-colors group-hover/project-header:text-foreground/80" />
      )}
      <span className="min-w-0 flex-1 truncate">{group.label}</span>
      {projectPinned && (
        <Pin className="size-2.5 shrink-0 text-muted-foreground-3" />
      )}
      <span
        data-menu-open={menuOpen ? "true" : undefined}
        className="flex shrink-0 items-center gap-1 pl-1 text-micro text-muted-foreground-3 tabular-nums group-has-[:focus-visible]/project-header:hidden group-hover/project-header:hidden data-[menu-open=true]:hidden"
      >
        {collapsed && collapsedStatusGlyph}
        {collapsed && <span>{group.threads.length}</span>}
        <span className="inline-flex size-4 items-center justify-center">
          <ChevronRight
            aria-hidden="true"
            className={cn(
              "size-3 text-muted-foreground-3/80 transition-transform duration-150",
              !collapsed && "rotate-90",
            )}
          />
        </span>
      </span>
    </Pressable>
  );

  return (
    <div
      data-slot="sidebar-project-group"
      data-project-key={group.key}
      className="flex flex-col gap-0.5"
    >
      <div className="group/project-header relative flex h-7 items-center gap-1 rounded-md pr-1 pl-2 transition-colors hover:bg-row-hover">
        {group.project ? (
          <ProjectHoverCard
            project={group.project}
            target={target}
            pinned={projectPinned}
            onTogglePin={() => onToggleProjectPin?.()}
            onNewThread={(proj) => onNewThread(proj)}
            onNavigate={onSelectThread}
          >
            {headerButton}
          </ProjectHoverCard>
        ) : (
          headerButton
        )}

        {/* Hover / keyboard-focus actions in flex flow so they never overlap the project name */}
        <div
          data-menu-open={menuOpen ? "true" : undefined}
          className="flex w-0 shrink-0 items-center gap-0.5 overflow-hidden opacity-0 group-has-[:focus-visible]/project-header:w-auto group-has-[:focus-visible]/project-header:overflow-visible group-has-[:focus-visible]/project-header:opacity-100 group-hover/project-header:w-auto group-hover/project-header:overflow-visible group-hover/project-header:opacity-100 data-[menu-open=true]:w-auto data-[menu-open=true]:overflow-visible data-[menu-open=true]:opacity-100"
        >
          {group.project && onMoveProject && (
            <DropdownMenu open={menuOpen} onOpenChange={setMenuOpen}>
              <DropdownMenuTrigger
                render={
                  <Pressable
                    type="button"
                    aria-label={`${group.label} actions`}
                    className="pointer-events-auto inline-flex size-5 cursor-pointer items-center justify-center rounded-sm text-muted-foreground-2 transition-colors hover:bg-secondary hover:text-foreground aria-expanded:bg-secondary"
                  />
                }
              >
                <MoreHorizontal className="size-3" />
              </DropdownMenuTrigger>
              <DropdownMenuContent align="end" className="w-44">
                <DropdownMenuItem
                  disabled={!canMoveUp}
                  onClick={() => onMoveProject(-1)}
                >
                  <ArrowUp className="size-3.5" />
                  <span>Move up</span>
                </DropdownMenuItem>
                <DropdownMenuItem
                  disabled={!canMoveDown}
                  onClick={() => onMoveProject(1)}
                >
                  <ArrowDown className="size-3.5" />
                  <span>Move down</span>
                </DropdownMenuItem>
                <DropdownMenuSeparator />
                {group.project?.targetId && onNewWorktree && (
                  <>
                    <DropdownMenuItem onClick={() => onNewWorktree(group.project!)}>
                      <FolderTree className="size-3.5" />
                      <span>New worktree…</span>
                    </DropdownMenuItem>
                    <DropdownMenuSeparator />
                  </>
                )}
                <DropdownMenuItem onClick={() => onToggleProjectPin?.()}>
                  <Pin className="size-3.5" />
                  <span>{projectPinned ? "Unpin project" : "Pin to top"}</span>
                </DropdownMenuItem>
              </DropdownMenuContent>
            </DropdownMenu>
          )}
          <Tooltip>
            <TooltipTrigger
              render={
                <Pressable
                  type="button"
                  onClick={() => onNewThread(group.project)}
                  aria-label={
                    group.project
                      ? `New thread in ${group.label}`
                      : "New thread without project"
                  }
                  className="pointer-events-auto inline-flex size-5 cursor-pointer items-center justify-center rounded-sm text-muted-foreground-2 transition-colors hover:bg-secondary hover:text-foreground"
                />
              }
            >
              <Plus className="size-3" />
            </TooltipTrigger>
            <TooltipContent side="bottom">
              {group.project ? `New thread in ${group.label}` : "New thread"}
            </TooltipContent>
          </Tooltip>
          <span
            aria-hidden="true"
            className="inline-flex size-4 items-center justify-center text-muted-foreground-3"
          >
            <ChevronRight
              className={cn(
                "size-3 transition-transform duration-150",
                !collapsed && "rotate-90",
              )}
            />
          </span>
        </div>
      </div>

      <Collapse open={!collapsed} unmountWhenClosed>
        <div id={panelId} className="flex flex-col gap-1.5 pb-1">
          {group.branches.map((branch) =>
            branch.branch === null ? (
              // Plain-folder / Conversations threads sit directly under the group.
              <div key={branch.key} className="flex flex-col gap-0.5 pl-1">
                {branch.threads.map((thread) => (
                  <SidebarThreadRow
                    key={thread.id}
                    thread={thread}
                    active={activePathname === `/threads/${thread.id}`}
                    isCloud={cloudTargetIds.has(thread.targetId)}
                    onSelect={onSelectThread}
                    onPinToggle={onPinToggle}
                    onDelete={onDelete}
                  />
                ))}
              </div>
            ) : (
              <SidebarBranchSection
                key={branch.key}
                branch={branch}
                collapsed={isBranchCollapsed(branch)}
                onToggleCollapse={() => onToggleBranch(branch)}
                activePathname={activePathname}
                cloudTargetIds={cloudTargetIds}
                onSelectThread={onSelectThread}
                onPinToggle={onPinToggle}
                onDelete={onDelete}
                onNewThreadOnBranch={
                  group.project
                    ? (b) => onNewThread(group.project, b)
                    : undefined
                }
                onRemoveWorktree={
                  group.project && onRemoveWorktree
                    ? (wtPath, bName, ids, running) =>
                        onRemoveWorktree(
                          group.project!,
                          wtPath,
                          bName,
                          ids,
                          running,
                        )
                    : undefined
                }
                projectCwd={group.project?.cwd}
                defaultBranch={group.project?.defaultBranch}
                branchPr={findPRForBranch(projectPRs, branch.branch ?? undefined)}
              />
            ),
          )}
        </div>
      </Collapse>
    </div>
  );
}
