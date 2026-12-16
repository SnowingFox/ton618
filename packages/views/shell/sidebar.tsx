import * as React from "react";
import { CLOUD_AUTO_TARGET_ID } from "../common/cloud-target";
import {
  ArrowDown,
  ArrowDownCircle,
  ArrowUp,
  BarChart3,
  Building2,
  Check,
  ChevronRight,
  ChevronsUpDown,
  Cloud,
  CreditCard,
  FolderGit2,
  FolderTree,
  GitBranch,
  Lock,
  MessageSquare,
  Monitor,
  MoreHorizontal,
  Moon,
  PanelLeftClose,
  Pin,
  PinOff,
  Plus,
  Radar,
  RefreshCw,
  Search,
  Server,
  Settings,
  LogOut,
  ShieldCheck,
  Sun,
  Trash2,
  Users,
} from "lucide-react";
import {
  useCreateTargetWorktree,
  useCreateWorkspace,
  useBootstrap,
  useComposerStore,
  useDeleteThread,
  useFleetSummary,
  useNodes,
  usePlatform,
  usePrefetchThreadOnHover,
  useProjectPRs,
  useProjects,
  useProviders,
  useQuotas,
  useShellStore,
  useSwitchWorkspace,
  useTargets,
  useThemeStore,
  useThreads,
  useUpdatePreferences,
  useUpdateProject,
  useUpdaterStore,
  useUpdateThread,
  useWorkspaceWsStatus,
  useWhoAmI,
  useAuthMe,
  useLogout,
  isAdminPrincipal,
  type ExecutionTarget,
  type Project,
  type PullRequestInfo,
  type Thread,
  type ThemeMode,
} from "@ton618/core";
import {
  Collapse,
  FlipGroup,
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuLabel,
  DropdownMenuRadioGroup,
  DropdownMenuRadioItem,
  DropdownMenuSeparator,
  DropdownMenuShortcut,
  Button,
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
  DropdownMenuTrigger,
  Input,
  DotGridLoader,
  HarnessLogo,
  MagpieLogo,
  Skeleton,
  TextShimmer,
  Ton618Mark,
  Tooltip,
  TooltipContent,
  TooltipTrigger,
  cn,
  toast,
  GitHubLogo,
} from "@ton618/ui";
import { SidebarCaptainsSection } from "../captains/captain-sidebar-section";
import { formatRelativeTime, getThreadStatusMeta } from "../common/format";
import { SidebarJobsIndicator } from "../jobs/jobs-indicator";
import { AppLink, useNavigation } from "../navigation";
import { sanitizeBranchName } from "../git/branch-picker-model";
import { DeleteWorktreeDialog } from "../git/delete-worktree-dialog";
import { ProjectHoverCard } from "../projects/project-hover-card";
import { usePinnedProjects } from "../projects/project-ui";
import { PullRequestBadge } from "../git/pr-badge";
import { findPRForBranch } from "../git/pr-refs";
import { SectionErrorBoundary } from "./route-error-boundary";
import { SidebarFooterNav } from "./sidebar-footer-nav";
import { filterMyThreads } from "../threads/thread-ownership";
import { ThreadRowContextMenu } from "../thread/thread-row-context-menu";
import {
  computeProjectMove,
  groupSidebarThreads,
  isLinkedWorktree,
  isSidebarGroupCollapsed,
  type SidebarBranchGroup,
  type SidebarProjectGroup,
} from "./sidebar-grouping";

/** Captains and crew live status: every thread I can see. */
export const SIDEBAR_ALL_THREADS_PARAMS = { archived: false, limit: 60 } as const;
/** The project groups: only threads I created (TON-161); shared-to-me threads are on /threads. */
export const SIDEBAR_MY_THREADS_PARAMS = {
  archived: false,
  participant: "me",
  participantRole: "creator",
  limit: 60,
} as const;

interface SidebarNavItem {
  to: string;
  label: string;
  icon: React.ComponentType<{ className?: string }>;
  match: (pathname: string) => boolean;
}

// The pages used every day (TON-161). Threads, Issues and Projects are small icons in the
// bottom row (SidebarFooterNav); Captains have their own section under the nav.
const NAV_ITEMS: readonly SidebarNavItem[] = [
  {
    to: "/devices",
    label: "Devices",
    icon: Server,
    match: (p) => p.startsWith("/devices") || p.startsWith("/machines") || p.startsWith("/devboxes"),
  },
  {
    to: "/fleet",
    label: "Fleet",
    icon: Radar,
    match: (p) => p.startsWith("/fleet"),
  },
];

interface ThreadRowProps {
  thread: Thread;
  active: boolean;
  isCloud?: boolean;
  onSelect?: () => void;
  onPinToggle: (thread: Thread) => void;
  onDelete: (thread: Thread) => void;
}

function SidebarThreadRow({
  thread,
  active,
  isCloud = false,
  onSelect,
  onPinToggle,
  onDelete,
}: ThreadRowProps): React.JSX.Element {
  const prefetchThread = usePrefetchThreadOnHover();
  const nav = useNavigation();
  const statusMeta = getThreadStatusMeta(thread.status);
  const title = thread.title || "Untitled thread";

  // Right slot (fixed width): status + time at rest, actions on hover/focus.
  // Both live in the same box, so nothing ever overlaps the title.
  let statusGlyph: React.ReactNode = null;
  if (statusMeta.tone === "working") {
    statusGlyph = (
      <DotGridLoader size={9} label={statusMeta.label} className="text-foreground/70" />
    );
  } else if (statusMeta.tone === "needs-you") {
    statusGlyph = (
      <span title={statusMeta.label} className="size-1.5 shrink-0 rounded-full bg-foreground" />
    );
  } else if (statusMeta.tone === "error") {
    statusGlyph = (
      <span title={statusMeta.label} className="size-1.5 shrink-0 rounded-full bg-destructive" />
    );
  } else if (thread.unread && !active) {
    // Marked unread (TON-170): a quiet hollow dot, distinct from Needs you's filled one.
    statusGlyph = (
      <span title="Unread" className="size-1.5 shrink-0 rounded-full ring-1 ring-foreground/60 ring-inset" />
    );
  }

  return (
    <ThreadRowContextMenu
      thread={thread}
      onDelete={onDelete}
      onArchived={() => {
        if (active) nav.push("/new");
      }}
    >
    <div
      data-active={active ? "true" : undefined}
      data-flip-key={`thread:${thread.id}`}
      className={cn(
        "group/thread-row relative flex h-[30px] items-center gap-1 rounded-md pr-1 transition-colors data-[popup-open]:bg-row-hover",
        active
          ? "bg-row-active text-foreground"
          : "text-foreground/85 hover:bg-row-hover",
      )}
    >
      <AppLink
        to={`/threads/${thread.id}`}
        onClick={onSelect}
        onMouseEnter={() => {
          if (!active) prefetchThread.start(thread.id);
        }}
        onMouseLeave={() => prefetchThread.cancel(thread.id)}
        onFocus={() => {
          if (!active) prefetchThread.start(thread.id);
        }}
        onBlur={() => prefetchThread.cancel(thread.id)}
        title={title}
        className="flex h-full min-w-0 flex-1 items-center gap-2 pl-1.5 text-caption outline-none"
      >
        <span className="flex size-4 shrink-0 items-center justify-center">
          <HarnessLogo harness={thread.harness} size={13} />
        </span>
        {thread.visibility === "private" && (
          <Lock
            aria-label="Private thread"
            className="size-2.5 shrink-0 text-muted-foreground-2"
          />
        )}
        <span className="mask-fade-r min-w-0 flex-1 overflow-hidden whitespace-nowrap">
          {statusMeta.tone === "working" ? (
            <TextShimmer tone="primary" className="font-medium text-clip!">
              {title}
            </TextShimmer>
          ) : (
            <span
              className={cn(
                active || statusMeta.tone === "needs-you" || thread.unread
                  ? "font-medium text-foreground"
                  : "font-normal",
              )}
            >
              {title}
            </span>
          )}
        </span>
      </AppLink>

      <div className="flex h-full shrink-0 items-center justify-end">
        {/* At rest: optional cloud icon + status glyph + relative time (compact, no awkward gap) */}
        <span className="pointer-events-none flex items-center gap-1.5 pr-1 text-micro text-muted-foreground-3 tabular-nums group-hover/thread-row:hidden group-has-[:focus-visible]/thread-row:hidden">
          {isCloud && (
            <span
              data-slot="sidebar-thread-cloud"
              title="Cloud machine"
              aria-label="Cloud machine"
              className="flex shrink-0 items-center justify-center text-muted-foreground-2"
            >
              <Cloud className="size-3" />
            </span>
          )}
          {statusGlyph}
          <span>{formatRelativeTime(thread.lastActivityAt)}</span>
        </span>

        {/* Hover / keyboard focus only: occupies its own flex slot so it never overlaps the title */}
        <div className="flex w-0 items-center gap-0.5 overflow-hidden opacity-0 group-hover/thread-row:w-auto group-hover/thread-row:overflow-visible group-hover/thread-row:opacity-100 group-has-[:focus-visible]/thread-row:w-auto group-has-[:focus-visible]/thread-row:overflow-visible group-has-[:focus-visible]/thread-row:opacity-100">
          <button
            type="button"
            onClick={(e) => {
              e.preventDefault();
              e.stopPropagation();
              onPinToggle(thread);
            }}
            aria-label={thread.pinned ? "Unpin thread" : "Pin thread"}
            className="inline-flex size-6 cursor-pointer items-center justify-center rounded-sm text-muted-foreground-2 hover:bg-secondary-hover hover:text-foreground"
          >
            {thread.pinned ? (
              <PinOff className="size-3" />
            ) : (
              <Pin className="size-3" />
            )}
          </button>
          <button
            type="button"
            onClick={(e) => {
              e.preventDefault();
              e.stopPropagation();
              onDelete(thread);
            }}
            aria-label="Delete thread"
            className="inline-flex size-6 cursor-pointer items-center justify-center rounded-sm text-muted-foreground-2 hover:bg-destructive-soft hover:text-destructive"
          >
            <Trash2 className="size-3" />
          </button>
        </div>
      </div>
    </div>
    </ThreadRowContextMenu>
  );
}

const COLLAPSED_PROJECTS_STORAGE_KEY = "ton618.sidebar.projects.collapsed";

/**
 * Placeholder for one `SidebarThreadRow`, same box (`h-[30px]`, harness slot, title, time),
 * so nothing moves when the threads arrive.
 */
export function SidebarThreadRowSkeleton({
  titleWidth = "60%",
}: {
  titleWidth?: string;
}): React.JSX.Element {
  return (
    <div
      data-slot="sidebar-thread-row-skeleton"
      aria-hidden="true"
      className="flex h-[30px] items-center gap-1 rounded-md pr-1"
    >
      <span className="flex h-full min-w-0 flex-1 items-center gap-2 pl-1.5">
        <span className="flex size-4 shrink-0 items-center justify-center">
          <Skeleton className="size-3 rounded-[3px]" />
        </span>
        <span className="min-w-0 flex-1">
          <Skeleton className="h-3 rounded-[3px]" style={{ width: titleWidth }} />
        </span>
      </span>
      <span className="flex shrink-0 items-center pr-1">
        <Skeleton className="h-2.5 w-5 rounded-[3px]" />
      </span>
    </div>
  );
}

/** Placeholder groups: project label width, branch label width, one title width per row. */
const SIDEBAR_GROUP_SKELETONS = [
  { label: "42%", branch: "22%", rows: ["72%", "54%", "64%"] },
  { label: "30%", branch: "34%", rows: ["58%", "68%"] },
] as const;

/**
 * Placeholder for the project groups (`SidebarProjectGroupSection`): the `h-7` project
 * header, an `h-6` branch header and its indented thread rows, with the real gaps. Shown
 * only until the first thread list arrives.
 */
export function SidebarGroupsSkeleton(): React.JSX.Element {
  return (
    <div data-slot="sidebar-groups-loading" className="flex flex-col gap-3">
      <span className="sr-only">Loading threads</span>
      {SIDEBAR_GROUP_SKELETONS.map((group, gi) => (
        <div key={gi} aria-hidden="true" className="flex flex-col gap-0.5">
          <div className="flex h-7 items-center gap-1.5 pr-1 pl-2">
            <Skeleton className="size-3.5 shrink-0 rounded-[3px]" />
            <span className="min-w-0 flex-1">
              <Skeleton className="h-3 rounded-[3px]" style={{ width: group.label }} />
            </span>
          </div>
          <div className="flex flex-col gap-1.5 pb-1">
            <div className="flex flex-col gap-0.5">
              <div className="flex h-6 items-center gap-1.5 pr-1 pl-2">
                <Skeleton className="size-3 shrink-0 rounded-[3px]" />
                <span className="min-w-0 flex-1">
                  <Skeleton className="h-2.5 rounded-[3px]" style={{ width: group.branch }} />
                </span>
              </div>
              <div className="ml-[13px] flex flex-col gap-0.5 border-l border-border-1/75 pl-1.5">
                {group.rows.map((width, ri) => (
                  <SidebarThreadRowSkeleton key={ri} titleWidth={width} />
                ))}
              </div>
            </div>
          </div>
        </div>
      ))}
    </div>
  );
}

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
function useCollapsedProjectGroups() {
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
    <div data-slot="sidebar-branch-group" data-branch={name} className="flex flex-col gap-0.5">
      <div className="group/branch-header relative flex h-6 min-w-0 items-center gap-1 rounded-md pr-1 pl-2 transition-colors hover:bg-row-hover">
        <button
          type="button"
          onClick={onToggleCollapse}
          aria-expanded={!collapsed}
          aria-controls={panelId}
          title={
            branch.inWorktree
              ? `${name} (isolated worktree)`
              : name
          }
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
        </button>

        <div className="flex h-4 shrink-0 items-center justify-end gap-1 group-has-[:focus-visible]/branch-header:hidden group-hover/branch-header:hidden">
          {branchPr && (
            <PullRequestBadge
              pr={branchPr}
              compact
              className="text-[10.5px]"
            />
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
            <button
              type="button"
              aria-label={`New thread on ${name}`}
              title={`New thread on ${name}`}
              onClick={() => onNewThreadOnBranch(name)}
              className="inline-flex size-4 cursor-pointer items-center justify-center rounded-sm text-muted-foreground-2 transition-colors hover:bg-secondary hover:text-foreground"
            >
              <Plus className="size-3" />
            </button>
          )}
          {onRemoveWorktree && !isDefaultBranch && (
            <button
              type="button"
              aria-label={worktreePath ? `Remove worktree ${name}` : `Delete branch ${name}`}
              title={worktreePath ? `Remove worktree ${name}` : `Delete branch ${name}`}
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
            </button>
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

interface SidebarProjectGroupSectionProps {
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

function SidebarProjectGroupSection({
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
        return Boolean(name) && name !== "main" && name !== "master" && name !== "head";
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
    <button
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
    </button>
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
                  <button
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
                <button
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
                        onRemoveWorktree(group.project!, wtPath, bName, ids, running)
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

function initialsOf(name: string | undefined): string {
  const parts = (name ?? "").trim().split(/\s+/).filter(Boolean);
  if (parts.length === 0) return "?";
  if (parts.length === 1) return parts[0]!.slice(0, 2).toUpperCase();
  return (parts[0]![0]! + parts[parts.length - 1]![0]!).toUpperCase();
}

/** Account footer: avatar + name + node status, with a small menu. */
function SidebarAccountFooter({
  onCloseMobile,
}: {
  onCloseMobile?: () => void;
}): React.JSX.Element {
  const nav = useNavigation();
  const bootstrapQuery = useBootstrap();
  const nodesQuery = useNodes();
  const providersQuery = useProviders();
  const quotasQuery = useQuotas();
  const wsStatus = useWorkspaceWsStatus();
  const whoamiQuery = useWhoAmI();
  const isAdmin = isAdminPrincipal(whoamiQuery.data);
  // W14: the GitHub account behind the session (avatar, login) and sign out.
  const meQuery = useAuthMe();
  const logout = useLogout();
  const me = meQuery.data;
  const themeMode = useThemeStore((s) => s.mode);
  const setThemeMode = useThemeStore((s) => s.setMode);
  const updatePrefs = useUpdatePreferences();
  const updateStatus = useUpdaterStore((s) => s.status);
  const checkForUpdates = useUpdaterStore((s) => s.checkForUpdates);
  const installUpdate = useUpdaterStore((s) => s.installUpdate);
  const hasReadyUpdate =
    updateStatus.state === "downloaded" ||
    (updateStatus.state === "available" && Boolean(updateStatus.manualOnly));

  const bootUser = bootstrapQuery.data?.user;
  const user = me?.githubLogin
    ? { ...bootUser, name: me.name || me.githubLogin, avatarUrl: me.avatarUrl || bootUser?.avatarUrl, email: me.email || bootUser?.email }
    : bootUser;
  const nodes = nodesQuery.data ?? [];
  const onlineNodeCount = nodes.filter((n) => n.status === "online").length;
  const hasMagpie = React.useMemo(() => {
    const providers = providersQuery.data ?? [];
    const quotas = quotasQuery.data ?? [];
    return (
      providers.some((p) => p.routeKind === "magpie" || p.kind === "magpie") ||
      quotas.some((q) => q.source === "magpie" || q.provider === "magpie")
    );
  }, [providersQuery.data, quotasQuery.data]);

  const online = onlineNodeCount > 0 || wsStatus === "connected";
  const connecting = wsStatus === "connecting" || wsStatus === "reconnecting";
  const statusText = online
    ? onlineNodeCount > 1
      ? `${onlineNodeCount} nodes`
      : "Online"
    : connecting
      ? "Connecting…"
      : "Offline";
  const statusTitle =
    onlineNodeCount > 0
      ? `${onlineNodeCount} ${onlineNodeCount === 1 ? "node" : "nodes"} online`
      : wsStatus === "connected"
        ? "Local node online"
        : statusText;

  const go = (to: string) => {
    nav.push(to);
    onCloseMobile?.();
  };

  const applyThemeMode = (mode: ThemeMode) => {
    setThemeMode(mode);
    updatePrefs.mutate({ themeMode: mode });
  };

  return (
    <div className="@container flex items-center gap-1 border-t-[0.5px] border-border-1 p-2">
      <DropdownMenu>
        <DropdownMenuTrigger
          render={
            <button
              type="button"
              aria-label="Account menu"
              className="flex min-w-0 flex-1 cursor-pointer items-center gap-2 rounded-md px-1.5 py-1 text-left transition-colors hover:bg-row-hover aria-expanded:bg-row-active"
            />
          }
        >
          <span className="relative shrink-0">
            {user?.avatarUrl ? (
              <img
                src={user.avatarUrl}
                alt=""
                className="size-7 rounded-full object-cover"
              />
            ) : (
              // Flat fallback (owner follow-up 2): the ton618 mark in a hairline circle, not a
              // filled black disc; the name beside it says who it is.
              <span
                title={user?.name ? initialsOf(user.name) : undefined}
                className="grid size-7 place-items-center rounded-full border-[0.5px] border-border-2 text-foreground/80"
              >
                <Ton618Mark size={16} />
              </span>
            )}
            <span
              className={cn(
                "absolute -right-px -bottom-px size-2 rounded-full ring-2 ring-chrome",
                online
                  ? "bg-success"
                  : connecting
                    ? "animate-pulse bg-muted-foreground-2"
                    : "bg-muted-foreground-3",
              )}
            />
          </span>
          <span className="flex min-w-0 flex-1 flex-col">
            <span className="truncate text-caption font-medium text-foreground">
              {user?.name ?? "Local user"}
            </span>
            <span
              title={statusTitle}
              className="flex min-w-0 items-center gap-1 text-micro text-muted-foreground-2"
            >
              <span className="truncate">{statusText}</span>
              {hasMagpie && (
                <span
                  title="Magpie local gateway connected"
                  className="inline-flex shrink-0 items-center gap-0.5 text-muted-foreground-2 @max-[19rem]:hidden"
                >
                  · <MagpieLogo size={9} /> Magpie
                </span>
              )}
            </span>
          </span>
          {/* A narrow footer (default sidebar width) gives the room to the bottom-row icons. */}
          <ChevronsUpDown className="size-3 shrink-0 text-muted-foreground-3 @max-[19rem]:hidden" />
        </DropdownMenuTrigger>
        <DropdownMenuContent side="top" align="start" className="w-56">
          <DropdownMenuLabel className="truncate">
            {user?.email ?? user?.name ?? "Account"}
          </DropdownMenuLabel>
          <DropdownMenuItem onClick={() => go("/settings/general")}>
            <Settings className="size-3.5" />
            Settings
            <DropdownMenuShortcut>⌘,</DropdownMenuShortcut>
          </DropdownMenuItem>
          <DropdownMenuItem onClick={() => go("/settings/workspace")}>
            <Users className="size-3.5" />
            Workspace &amp; Members
          </DropdownMenuItem>
          <DropdownMenuItem onClick={() => go("/settings/billing")}>
            <CreditCard className="size-3.5" />
            Billing
          </DropdownMenuItem>
          <DropdownMenuItem onClick={() => go("/settings/usage")}>
            <BarChart3 className="size-3.5" />
            Usage &amp; Quotas
          </DropdownMenuItem>
          <DropdownMenuItem onClick={() => go("/devices")}>
            <Server className="size-3.5" />
            Devices
          </DropdownMenuItem>
          <DropdownMenuItem onClick={() => go("/settings/integrations/github")}>
            <GitHubLogo className="size-3.5" />
            {me?.githubLogin ? `GitHub · @${me.githubLogin}` : "Connect GitHub"}
          </DropdownMenuItem>
          {isAdmin && (
            <DropdownMenuItem onClick={() => go("/admin/overview")}>
              <ShieldCheck className="size-3.5" />
              Admin
            </DropdownMenuItem>
          )}
          {updateStatus.state === "downloaded" ? (
            <DropdownMenuItem
              onClick={() => {
                onCloseMobile?.();
                void installUpdate();
              }}
            >
              <RefreshCw className="size-3.5 text-success" />
              <span>Restart to update (v{updateStatus.version})</span>
            </DropdownMenuItem>
          ) : (
            <DropdownMenuItem
              onClick={() => {
                onCloseMobile?.();
                void checkForUpdates();
              }}
            >
              <ArrowDownCircle
                className={cn(
                  "size-3.5",
                  hasReadyUpdate && "text-success",
                )}
              />
              <span>
                {updateStatus.state === "available"
                  ? `Update available (v${updateStatus.version})`
                  : "Check for updates"}
              </span>
            </DropdownMenuItem>
          )}
          <DropdownMenuSeparator />
          <DropdownMenuLabel>Theme</DropdownMenuLabel>
          <DropdownMenuRadioGroup
            value={themeMode}
            onValueChange={(v) => applyThemeMode(v as ThemeMode)}
          >
            <DropdownMenuRadioItem value="light">
              <Sun className="size-3.5" />
              Light
            </DropdownMenuRadioItem>
            <DropdownMenuRadioItem value="dark">
              <Moon className="size-3.5" />
              Dark
            </DropdownMenuRadioItem>
            <DropdownMenuRadioItem value="system">
              <Monitor className="size-3.5" />
              System
            </DropdownMenuRadioItem>
          </DropdownMenuRadioGroup>
          {me?.signedIn && (
            <>
              <DropdownMenuSeparator />
              <DropdownMenuItem
                onClick={() =>
                  logout.mutate(undefined, {
                    onSettled: () => {
                      onCloseMobile?.();
                      window.location.assign("/signin");
                    },
                  })
                }
              >
                <LogOut className="size-3.5" />
                Sign out
              </DropdownMenuItem>
            </>
          )}
        </DropdownMenuContent>
      </DropdownMenu>

      <SidebarFooterNav onNavigate={onCloseMobile} />

      <Tooltip>
        <TooltipTrigger
          render={
            <AppLink
              to="/settings/general"
              onClick={onCloseMobile}
              aria-label="Settings"
              className={cn(
                "relative inline-flex size-7 shrink-0 items-center justify-center rounded-md transition-colors",
                nav.pathname.startsWith("/settings")
                  ? "bg-row-active text-foreground"
                  : "text-muted-foreground-1 hover:bg-row-hover hover:text-foreground",
              )}
            />
          }
        >
          <Settings className="size-3.5" />
          {hasReadyUpdate && (
            <span
              aria-label="Update available"
              className="absolute top-1 right-1 size-1.5 rounded-full bg-success"
            />
          )}
        </TooltipTrigger>
        <TooltipContent side="top">Settings (⌘,)</TooltipContent>
      </Tooltip>
    </div>
  );
}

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
  } =
    useCollapsedProjectGroups();
  const { pinnedSet: pinnedProjects, togglePin: toggleProjectPin } =
    usePinnedProjects();
  const activeThreadId = nav.pathname.startsWith("/threads/")
    ? nav.pathname.slice("/threads/".length).split("/")[0] ?? null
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
  const threads = React.useMemo(() => threadsQuery.data ?? [], [threadsQuery.data]);
  // The server already scopes the list to me; the guard drops a teammate's thread that a
  // realtime `thread.created` patch drops into every list cache before the refetch lands.
  const myThreads = React.useMemo(
    () => filterMyThreads(myThreadsQuery.data ?? [], whoamiQuery.data, { creatorOnly: true }),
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
        ...groups.flatMap((g) => [g.key, ...g.branches.flatMap((b) => [b.key, ...b.threads.map((t) => t.id)])]),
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
  const [newWorktreeProject, setNewWorktreeProject] = React.useState<Project | null>(null);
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
                <button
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
                <button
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
          <span className="ml-auto text-micro text-muted-foreground-3 pointer-coarse:hidden">⌘N</span>
        </AppLink>
      </div>

      {/* Navigation Links */}
      <nav aria-label="Primary" className="flex flex-col gap-0.5 px-2 pb-2.5">
        {NAV_ITEMS.map((item) => {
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

      {/* Scrollable Captains + Threads */}
      <div className="scroll-fade-y flex min-h-0 flex-1 flex-col gap-3 overflow-x-hidden overflow-y-auto border-t-[0.5px] border-border-1 px-2 pt-2.5 pb-2">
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
                toggleProjectCollapsed(group.key, isGroupCollapsed(group.key, group))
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
      </div>

      {/* Background jobs, directly above the account footer. Credits never alert here: they
          only matter where billed work is chosen (composer) and on Usage (TON-92). */}
      <SectionErrorBoundary>
        <SidebarJobsIndicator className="pt-2" />
      </SectionErrorBoundary>

      {/* Account footer */}
      <SidebarAccountFooter onCloseMobile={onCloseMobile} />

      {/* Quick new worktree dialog */}
      <Dialog
        open={newWorktreeProject !== null}
        onOpenChange={(next) => {
          if (!next) setNewWorktreeProject(null);
        }}
      >
        <DialogContent className="sm:max-w-[380px]">
          <DialogHeader>
            <DialogTitle className="flex items-center gap-2 text-[14px]">
              <FolderTree className="size-4 text-muted-foreground-1" />
              <span>New worktree</span>
            </DialogTitle>
            <DialogDescription className="text-[12.5px]">
              Create a new branch &amp; isolated worktree in{" "}
              <span className="font-medium text-foreground">
                {newWorktreeProject?.name}
              </span>
              .
            </DialogDescription>
          </DialogHeader>
          <form
            onSubmit={(e) => {
              e.preventDefault();
              handleCreateSidebarWorktree();
            }}
            className="flex flex-col gap-3"
          >
            <Input
              autoFocus
              value={newWorktreeBranch}
              onChange={(e) => setNewWorktreeBranch(e.target.value)}
              placeholder="feat/my-branch"
              className="font-mono text-[12.5px]"
            />
            <DialogFooter className="gap-2">
              <Button
                type="button"
                variant="ghost"
                size="sm"
                onClick={() => setNewWorktreeProject(null)}
                disabled={createWorktree.isPending}
              >
                Cancel
              </Button>
              <Button
                type="submit"
                size="sm"
                disabled={
                  createWorktree.isPending || !sanitizeBranchName(newWorktreeBranch)
                }
              >
                {createWorktree.isPending ? "Creating…" : "Create worktree"}
              </Button>
            </DialogFooter>
          </form>
        </DialogContent>
      </Dialog>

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

/**
 * Brand header with a sleek workspace switcher when the user belongs to multiple workspaces
 * or is signed in; falls back to the classic `Ton618Mark + ton618` link in single-workspace local mode.
 */
function SidebarWorkspaceBrand({
  onCloseMobile,
}: {
  onCloseMobile?: () => void;
}): React.JSX.Element {
  const nav = useNavigation();
  const bootstrapQuery = useBootstrap();
  const meQuery = useAuthMe();
  const switchWorkspace = useSwitchWorkspace();
  const createWorkspace = useCreateWorkspace();
  const [createOpen, setCreateOpen] = React.useState(false);
  const [newWsName, setNewWsName] = React.useState("");
  const [newWsKind, setNewWsKind] = React.useState<"team" | "personal">("team");

  const workspaces = meQuery.data?.workspaces ?? [];
  const activeWs =
    workspaces.find((w) => w.id === meQuery.data?.activeWorkspaceId) ??
    bootstrapQuery.data?.workspace;
  const showSwitcher = Boolean(meQuery.data?.signedIn || workspaces.length > 1);

  if (!showSwitcher) {
    return (
      <AppLink
        to="/new"
        onClick={onCloseMobile}
        className="desktop-no-drag flex min-w-0 items-center gap-2 text-label font-semibold tracking-[-0.02em] text-foreground outline-none hover:opacity-90"
      >
        <Ton618Mark size={18} />
        <span className="truncate">ton618</span>
      </AppLink>
    );
  }

  const handleCreate = (e: React.FormEvent) => {
    e.preventDefault();
    const name = newWsName.trim();
    if (!name) return;
    createWorkspace.mutate(
      { name, kind: newWsKind },
      {
        onSuccess: (created) => {
          setCreateOpen(false);
          setNewWsName("");
          switchWorkspace.mutate(created.id, {
            onSuccess: () => {
              toast.success(`Switched to ${created.name}`);
              nav.push("/new");
              onCloseMobile?.();
            },
          });
        },
        onError: (err) => toast.error(err.message),
      },
    );
  };

  return (
    <>
      <DropdownMenu>
        <DropdownMenuTrigger
          render={
            <button
              type="button"
              aria-label="Switch workspace"
              className="desktop-no-drag flex min-w-0 cursor-pointer items-center gap-2 rounded-md px-1 py-1 text-left text-label font-semibold tracking-[-0.02em] text-foreground transition-colors outline-none hover:bg-secondary aria-expanded:bg-secondary"
            />
          }
        >
          <Ton618Mark size={18} className="shrink-0" />
          <span className="truncate">{activeWs?.name || "ton618"}</span>
          <ChevronsUpDown className="size-3 shrink-0 text-muted-foreground-3" />
        </DropdownMenuTrigger>
        <DropdownMenuContent side="bottom" align="start" className="w-60">
          <DropdownMenuLabel>Workspaces</DropdownMenuLabel>
          {workspaces.map((ws) => {
            const isActive = ws.id === activeWs?.id;
            return (
              <DropdownMenuItem
                key={ws.id}
                onClick={() => {
                  if (isActive) return;
                  switchWorkspace.mutate(ws.id, {
                    onSuccess: () => {
                      toast.success(`Switched to ${ws.name}`);
                      nav.push("/new");
                      onCloseMobile?.();
                    },
                    onError: (err) => toast.error(err.message),
                  });
                }}
              >
                <Building2 className="size-3.5 text-muted-foreground-2" />
                <span className="min-w-0 flex-1 truncate">{ws.name}</span>
                {ws.kind === "team" && (
                  <span className="text-[10px] text-muted-foreground-2">Team</span>
                )}
                {isActive && <Check className="size-3.5 text-foreground" />}
              </DropdownMenuItem>
            );
          })}
          <DropdownMenuSeparator />
          <DropdownMenuItem onClick={() => setCreateOpen(true)}>
            <Plus className="size-3.5" />
            Create workspace…
          </DropdownMenuItem>
          <DropdownMenuItem
            onClick={() => {
              nav.push("/settings/workspace");
              onCloseMobile?.();
            }}
          >
            <Users className="size-3.5" />
            Workspace &amp; Members
          </DropdownMenuItem>
        </DropdownMenuContent>
      </DropdownMenu>

      <Dialog open={createOpen} onOpenChange={setCreateOpen}>
        <DialogContent className="sm:max-w-[380px]">
          <DialogHeader>
            <DialogTitle className="text-[14px]">Create workspace</DialogTitle>
            <DialogDescription className="text-[12.5px]">
              Separate repositories, cloud machines, billing, and team members.
            </DialogDescription>
          </DialogHeader>
          <form onSubmit={handleCreate} className="flex flex-col gap-3">
            <Input
              value={newWsName}
              onChange={(e) => setNewWsName(e.target.value)}
              placeholder="Acme Engineering"
              autoFocus
            />
            <div className="grid grid-cols-2 gap-2">
              {(["team", "personal"] as const).map((k) => (
                <button
                  key={k}
                  type="button"
                  onClick={() => setNewWsKind(k)}
                  className={cn(
                    "cursor-pointer rounded-md border-[0.5px] px-3 py-2 text-left text-caption transition-colors",
                    newWsKind === k
                      ? "border-foreground bg-secondary text-foreground"
                      : "border-border-2 bg-card text-muted-foreground-1 hover:text-foreground",
                  )}
                >
                  <div className="font-medium capitalize">{k}</div>
                  <div className="text-micro text-muted-foreground-2">
                    {k === "team" ? "Shared threads & invites" : "Just for you"}
                  </div>
                </button>
              ))}
            </div>
            <DialogFooter className="gap-2">
              <Button
                type="button"
                variant="ghost"
                size="sm"
                onClick={() => setCreateOpen(false)}
              >
                Cancel
              </Button>
              <Button
                type="submit"
                size="sm"
                disabled={createWorkspace.isPending || !newWsName.trim()}
              >
                {createWorkspace.isPending ? "Creating…" : "Create"}
              </Button>
            </DialogFooter>
          </form>
        </DialogContent>
      </Dialog>
    </>
  );
}
