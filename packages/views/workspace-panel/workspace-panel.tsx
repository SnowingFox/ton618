import * as React from "react";
import {
  Bot,
  ChevronLeft,
  CircleDot,
  Cloud,
  FileDiff,
  FolderTree,
  GitPullRequest,
  Globe,
  LayoutGrid,
  PanelRightClose,
  Play,
  Plus,
  Search,
  Settings2,
  X,
} from "lucide-react";
import {
  WORKSPACE_PANEL_WIDTH_DEFAULT,
  useBotPRs,
  useIssue,
  useIssues,
  useMachines,
  useProjectPRs,
  useShellStore,
  useTargetGit,
  useTargets,
  useThreadPRs,
  useWakeMachine,
  type Issue,
  type PullRequestInfo,
  type QuestionBlock,
  type Thread,
  type ThreadStreamState,
} from "@ton618/core";
import {
  DotGridLoader,
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
  ErrorBoundary,
  SideSheet,
  Tooltip,
  TooltipContent,
  TooltipTrigger,
  cn,
  toast,
  usePresence,
  type SideSheetPresentation,
} from "@ton618/ui";
import {
  isMachineAsleep,
  machineStatusMeta,
  resolveDisplayStatus,
} from "../machines/machine-model";
import { GitDiffDrawer } from "../thread/git-diff-drawer";
import { SubagentSideView } from "../thread/subagent-side-view";
import { useSpawnCrewForIssue } from "./crew-popovers";
import { FilesTab } from "./files-tab";
import { IssueDetailTab } from "./issue-detail/issue-detail-tab";
import { IssueTabLabelSkeleton } from "./issue-detail/issue-detail-skeleton";
import { IssueStatusIcon } from "./issue-primitives";
import { IssuesTab, issueListParamsFor, useBotIdentity } from "./issues-tab";
import { OverviewTab, type PendingNeedsYou } from "./overview-tab";
import { effectivePullRequestState } from "./pr-stacks-model";
import { PRStacksSection } from "./pr-stacks-section";
import { SetupTab } from "./setup-tab";
import {
  isIssueTabId,
  parseIssueTabId,
  useThreadWorkspacePanelState,
  useWorkspacePanelStore,
  type WorkspacePanelTab,
  type WorkspacePanelTabId,
} from "./workspace-panel-store";
import {
  isWorkspaceTabClosable,
  workspaceTabNavTarget,
} from "./workspace-tab-nav";

export interface WorkspacePanelProps {
  threadId: string;
  thread?: Thread;
  isBot: boolean;
  open: boolean;
  onClose: () => void;
  presentation?: SideSheetPresentation;
  stream?: ThreadStreamState;
  activeQuestion?: QuestionBlock | null;
  pendingNeedsYou?: PendingNeedsYou | null;
  browserAvailable?: boolean;
  onOpenBrowser?: () => void;
  onOpenWorkspaceFile?: (path: string) => void;
  onOpenWorkspaceChanges?: () => void;
  /** The thread runs on a cloud machine (shows the cloud badge on subagent views). */
  isCloud?: boolean;
  onNavigateThread?: (threadId: string) => void;
  onOpenEditBotDialog?: () => void;
  /** Optional override for the Changes tab content. */
  renderChanges?: () => React.ReactNode;
  /** Optional override for the Subagent tab content. */
  renderSubagent?: (taskId: string | null) => React.ReactNode;
  className?: string;
}

const PANEL_EXIT_MS = 150;

/** Issue tab label: status icon + code, fixed-width skeleton until the issue loads. */
function IssueTabLabel({ issueIdOrCode }: { issueIdOrCode: string }): React.JSX.Element {
  const query = useIssue(issueIdOrCode);
  const issue = query.data?.issue;
  if (!issue) {
    if (query.error) {
      return <span className="whitespace-nowrap text-muted-foreground-3">Issue</span>;
    }
    return <IssueTabLabelSkeleton />;
  }
  return (
    <span className="flex items-center gap-1.5" title={`${issue.code} ${issue.title}`}>
      <IssueStatusIcon status={issue.needsYou && issue.status !== "done" && issue.status !== "cancelled" ? "needs_you" : issue.status} size={12} />
      <span className="whitespace-nowrap font-mono tabular-nums">{issue.code}</span>
    </span>
  );
}

const TAB_META: Record<
  WorkspacePanelTab,
  {
    label: string;
    Icon: React.ComponentType<{ className?: string }>;
  }
> = {
  overview: { label: "Overview", Icon: LayoutGrid },
  issues: { label: "Issues", Icon: CircleDot },
  files: { label: "Files", Icon: FolderTree },
  setup: { label: "Setup", Icon: Settings2 },
  changes: { label: "Changes", Icon: FileDiff },
  prs: { label: "Pull requests", Icon: GitPullRequest },
  subagent: { label: "Subagent", Icon: Bot },
};

interface AddMenuViewItem {
  id: WorkspacePanelTab | "browser";
  label: string;
  description: string;
  Icon: React.ComponentType<{ className?: string }>;
  badge?: number;
}

export function WorkspacePanel({
  threadId,
  thread,
  isBot,
  open,
  onClose,
  presentation = "docked",
  stream,
  activeQuestion,
  pendingNeedsYou,
  browserAvailable = false,
  onOpenBrowser,
  onOpenWorkspaceFile,
  onOpenWorkspaceChanges,
  isCloud = false,
  onNavigateThread,
  onOpenEditBotDialog,
  renderChanges,
  renderSubagent,
  className,
}: WorkspacePanelProps): React.JSX.Element | null {
  const presence = usePresence(open ? true : null, PANEL_EXIT_MS);
  const workspacePanelWidth = useShellStore((s) => s.workspacePanelWidth);
  const setWorkspacePanelWidth = useShellStore((s) => s.setWorkspacePanelWidth);

  const defaults = React.useMemo(
    () => ({ isBot, hasProject: Boolean(thread?.projectId) }),
    [isBot, thread?.projectId],
  );
  const panelState = useThreadWorkspacePanelState(threadId, defaults);
  const setActiveTab = useWorkspacePanelStore((s) => s.setActiveTab);
  const openTab = useWorkspacePanelStore((s) => s.openTab);
  const closeTab = useWorkspacePanelStore((s) => s.closeTab);
  const openBotFile = useWorkspacePanelStore((s) => s.openBotFile);
  const setFocusedBotFile = useWorkspacePanelStore((s) => s.setFocusedBotFile);
  const openIssueTab = useWorkspacePanelStore((s) => s.openIssueTab);
  const closeIssueTab = useWorkspacePanelStore((s) => s.closeIssueTab);
  const openSubagent = useWorkspacePanelStore((s) => s.openSubagent);

  const [menuOpen, setMenuOpen] = React.useState(false);
  const [menuSearch, setMenuSearch] = React.useState("");
  const tabBarRef = React.useRef<HTMLDivElement>(null);

  const mounted = presence.value !== null;

  // Lightweight badge counts (only enabled while panel is mounted). Bots count only their own issues.
  const issueParams = React.useMemo(() => {
    const { limit: _limit, ...base } = issueListParamsFor(threadId, thread, isBot);
    return { ...base, status: "open" as const };
  }, [threadId, thread, isBot]);

  const bot = useBotIdentity(threadId, thread, isBot);
  const handleOpenIssue = React.useCallback(
    (issue: Issue) => openIssueTab(threadId, issue.id, defaults),
    [openIssueTab, threadId, defaults],
  );
  const { spawn: spawnCrewForIssue, spawningIssueId } = useSpawnCrewForIssue({
    threadId,
    thread,
    isBot,
    onNavigateThread,
  });

  const openIssuesQuery = useIssues(issueParams, { enabled: mounted });
  const openIssueCount = openIssuesQuery.data?.length ?? 0;

  const botPRsQuery = useBotPRs(isBot ? threadId : undefined, {
    enabled: mounted && isBot,
  });
  const threadPRsQuery = useThreadPRs(!isBot ? threadId : undefined, {
    enabled: mounted && !isBot,
  });
  const projectPRsQuery = useProjectPRs(
    !isBot && thread?.projectId ? thread.projectId : undefined,
    { enabled: mounted && !isBot && Boolean(thread?.projectId) },
  );

  const allPRs = React.useMemo<PullRequestInfo[]>(() => {
    if (isBot) return botPRsQuery.data?.pullRequests ?? [];
    const list: PullRequestInfo[] = [];
    if (threadPRsQuery.data?.branchPr) list.push(threadPRsQuery.data.branchPr);
    if (threadPRsQuery.data?.pullRequests) list.push(...threadPRsQuery.data.pullRequests);
    if (projectPRsQuery.data?.pullRequests) list.push(...projectPRsQuery.data.pullRequests);
    return list;
  }, [isBot, botPRsQuery.data, threadPRsQuery.data, projectPRsQuery.data]);

  const openPRCount = React.useMemo(
    () =>
      allPRs.filter((pr) => {
        const st = effectivePullRequestState(pr);
        return st === "open" || st === "draft";
      }).length,
    [allPRs],
  );

  const effectiveCwd = thread?.worktreePath || thread?.cwd;
  const gitQuery = useTargetGit(thread?.targetId, effectiveCwd, {
    enabled: mounted && Boolean(thread?.targetId && effectiveCwd),
  });
  const changedCount = gitQuery.data?.files.length ?? 0;

  // Cloud machine resolution for `+` menu status & Wake action
  const targetsQuery = useTargets({ enabled: mounted && Boolean(thread?.targetId) });
  const machinesQuery = useMachines(undefined, { enabled: mounted });
  const wakeMachine = useWakeMachine();

  const boundMachine = React.useMemo(() => {
    if (!thread?.targetId) return undefined;
    const targets = targetsQuery.data ?? [];
    const machines = machinesQuery.data ?? [];
    const target = targets.find((t) => t.id === thread.targetId);
    if (target?.machineId) {
      return machines.find((m) => m.id === target.machineId);
    }
    return machines.find((m) => m.targetId && m.targetId === thread.targetId);
  }, [thread?.targetId, targetsQuery.data, machinesQuery.data]);

  const boundMachineStatus = boundMachine
    ? resolveDisplayStatus(boundMachine)
    : undefined;
  const boundMachineMeta = boundMachine ? machineStatusMeta(boundMachine) : undefined;

  const menuItems = React.useMemo<AddMenuViewItem[]>(() => {
    const items: AddMenuViewItem[] = [
      {
        id: "overview",
        label: "Overview",
        description: isBot ? "Crew, PRs, and bot artifacts" : "Subagents, PRs, and changes",
        Icon: LayoutGrid,
      },
      {
        id: "issues",
        label: "Issues",
        description: "Track tasks, sub-issues, and crew runs",
        Icon: CircleDot,
        badge: openIssueCount > 0 ? openIssueCount : undefined,
      },
      {
        id: "files",
        label: "Files",
        description: isBot ? "Bot home files and project files" : "Browse workspace files",
        Icon: FolderTree,
      },
    ];
    if (isBot) {
      items.push({
        id: "setup",
        label: "Setup",
        description: "Runtime, crew defaults, SOUL.md & CREW.md",
        Icon: Settings2,
      });
    }
    items.push({
      id: "changes",
      label: "Changes",
      description: "Git status and unified diff",
      Icon: FileDiff,
      badge: changedCount > 0 ? changedCount : undefined,
    });
    if (browserAvailable && onOpenBrowser) {
      items.push({
        id: "browser",
        label: "Browser",
        description: "Open live browser workspace tab",
        Icon: Globe,
      });
    }
    items.push(
      {
        id: "prs",
        label: "Pull requests",
        description: "Stacked and standalone pull requests",
        Icon: GitPullRequest,
        badge: openPRCount > 0 ? openPRCount : undefined,
      },
      {
        id: "subagent",
        label: "Subagents",
        description: "Inspect subagent timelines and output",
        Icon: Bot,
      },
    );
    return items;
  }, [isBot, openIssueCount, changedCount, browserAvailable, onOpenBrowser, openPRCount]);

  const filteredMenuItems = React.useMemo(() => {
    const q = menuSearch.trim().toLowerCase();
    if (!q) return menuItems;
    return menuItems.filter(
      (item) =>
        item.label.toLowerCase().includes(q) ||
        item.description.toLowerCase().includes(q),
    );
  }, [menuItems, menuSearch]);

  if (!mounted) return null;

  // Filter out `setup` tab gracefully if switching from a bot to a non-bot thread.
  const visibleTabs = panelState.openTabs.filter((tab) =>
    tab === "setup" ? isBot : true,
  );
  const activeTab: WorkspacePanelTabId =
    panelState.activeTab === "setup" && !isBot
      ? "overview"
      : panelState.activeTab;
  const activeIssueId = isIssueTabId(activeTab) ? parseIssueTabId(activeTab) : null;

  const closeTabById = React.useCallback(
    (tab: WorkspacePanelTabId) => {
      const issueRef = isIssueTabId(tab) ? parseIssueTabId(tab) : null;
      if (issueRef) closeIssueTab(threadId, issueRef, defaults);
      else closeTab(threadId, tab, defaults);
    },
    [closeIssueTab, closeTab, threadId, defaults],
  );

  const focusTab = (tab: string) => {
    window.requestAnimationFrame(() => {
      const buttons = tabBarRef.current?.querySelectorAll<HTMLElement>('[role="tab"]');
      buttons?.forEach((button) => {
        if (button.dataset.tab === tab) button.focus({ preventScroll: true });
      });
    });
  };

  const focusActiveTab = () => {
    window.requestAnimationFrame(() => {
      tabBarRef.current
        ?.querySelector<HTMLElement>('[role="tab"][aria-selected="true"]')
        ?.focus({ preventScroll: true });
    });
  };

  // Roving tabindex: move (and activate) with arrows/Home/End, close with
  // Delete — the WAI-ARIA tabs pattern. Focus follows the newly active tab.
  const handleTabListKeyDown = (event: React.KeyboardEvent<HTMLDivElement>) => {
    const target = event.target as HTMLElement | null;
    if (!target?.closest('[role="tab"]')) return;
    if (event.metaKey || event.ctrlKey || event.altKey) return;

    if (event.key === "Delete") {
      if (!isWorkspaceTabClosable(activeTab)) return;
      event.preventDefault();
      closeTabById(activeTab);
      focusActiveTab();
      return;
    }

    const next = workspaceTabNavTarget(visibleTabs, activeTab, event.key);
    if (!next) return;
    event.preventDefault();
    setActiveTab(threadId, next as WorkspacePanelTabId, defaults);
    focusTab(next);
  };

  const isFullscreen = presentation === "fullscreen";
  const leaving = presence.leaving;

  return (
    <SideSheet
      onClose={onClose}
      presentation={presentation}
      width={workspacePanelWidth}
      defaultWidth={WORKSPACE_PANEL_WIDTH_DEFAULT}
      onWidthChange={setWorkspacePanelWidth}
      exiting={leaving}
      label={isBot ? "Bot workspace panel" : "Workspace panel"}
      data-slot="workspace-panel"
      className={cn(!leaving && "glass-workspace-panel-enter", className)}
    >
      {/* Hairline h-11 tab bar aligned cleanly with TopBar */}
      <div
        data-slot="workspace-panel-tabbar"
        className="flex h-11 shrink-0 items-center gap-1 border-b-[0.5px] border-border-1 px-2"
      >
        {isFullscreen && (
          <button
            type="button"
            onClick={onClose}
            aria-label="Back to thread"
            className="inline-flex size-7 shrink-0 cursor-pointer items-center justify-center rounded-md text-muted-foreground-1 outline-none transition-colors hover:bg-secondary hover:text-foreground"
          >
            <ChevronLeft className="size-4" />
          </button>
        )}

        <div
          ref={tabBarRef}
          role="tablist"
          aria-label="Workspace views"
          onKeyDown={handleTabListKeyDown}
          className="no-scrollbar flex min-w-0 flex-1 items-center gap-1 overflow-x-auto"
        >
          {visibleTabs.map((tab) => {
            const issueRef = isIssueTabId(tab) ? parseIssueTabId(tab) : null;
            const meta = issueRef ? null : TAB_META[tab as WorkspacePanelTab];
            if (!issueRef && !meta) return null;
            const label = meta?.label ?? issueRef ?? "Issue";
            const selected = activeTab === tab;
            const closable = isWorkspaceTabClosable(tab);
            const showIssueCount = tab === "issues" && openIssueCount > 0;

            return (
              <div
                key={tab}
                className={cn(
                  "group/wtab relative flex h-7 shrink-0 items-center gap-1 rounded-md text-[12px] font-medium transition-colors",
                  closable ? "pl-2 pr-1" : "px-2",
                  selected
                    ? "bg-secondary text-foreground shadow-[inset_0_0_0_0.5px_var(--border-2)]"
                    : "text-muted-foreground-2 hover:bg-secondary/50 hover:text-foreground",
                )}
              >
                <button
                  type="button"
                  role="tab"
                  aria-selected={selected}
                  tabIndex={selected ? 0 : -1}
                  data-tab={tab}
                  onClick={() => setActiveTab(threadId, tab, defaults)}
                  className="flex cursor-pointer items-center gap-1.5 rounded-sm outline-none focus-visible:ring-1 focus-visible:ring-ring/40"
                >
                  {issueRef ? (
                    <IssueTabLabel issueIdOrCode={issueRef} />
                  ) : (
                    <span className="whitespace-nowrap">{label}</span>
                  )}
                  {showIssueCount && (
                    <span className="rounded-sm bg-card/80 px-1 py-px text-[10px] leading-none text-muted-foreground-2 tabular-nums">
                      {openIssueCount}
                    </span>
                  )}
                </button>
                {closable && (
                  <button
                    type="button"
                    aria-label={`Close ${label} tab`}
                    onClick={(e) => {
                      e.stopPropagation();
                      closeTabById(tab);
                    }}
                    className={cn(
                      "inline-flex size-4 shrink-0 cursor-pointer items-center justify-center rounded-sm text-muted-foreground-3 transition-opacity hover:bg-secondary-hover hover:text-foreground focus-visible:opacity-100",
                      selected
                        ? "opacity-75 hover:opacity-100"
                        : "opacity-0 group-hover/wtab:opacity-100",
                    )}
                  >
                    <X className="size-2.5" />
                  </button>
                )}
              </div>
            );
          })}

          {/* `+` Menu listing every workspace view + Cloud Machine status */}
          <DropdownMenu
            open={menuOpen}
            onOpenChange={(next) => {
              setMenuOpen(next);
              if (!next) setMenuSearch("");
            }}
          >
            <DropdownMenuTrigger
              render={
                <button
                  type="button"
                  aria-label="Open panel view"
                  title="Open view"
                  data-slot="workspace-panel-add"
                  className="inline-flex size-7 shrink-0 cursor-pointer items-center justify-center rounded-md text-muted-foreground-2 outline-none transition-colors hover:bg-secondary/60 hover:text-foreground"
                />
              }
            >
              <Plus className="size-3.5" />
            </DropdownMenuTrigger>
            <DropdownMenuContent side="bottom" align="start" className="w-64 p-1">
              <div
                className="flex items-center gap-1.5 border-b-[0.5px] border-border-1 px-2 pb-1.5 mb-1"
                onClick={(e) => e.stopPropagation()}
              >
                <Search className="size-3.5 shrink-0 text-muted-foreground-3" />
                <input
                  autoFocus
                  value={menuSearch}
                  onChange={(e) => setMenuSearch(e.target.value)}
                  onKeyDown={(e) => {
                    if (e.key !== "Escape") e.stopPropagation();
                  }}
                  placeholder="Jump to view…"
                  aria-label="Search workspace views"
                  className="h-7 min-w-0 flex-1 bg-transparent text-caption text-foreground outline-none placeholder:text-muted-foreground-3"
                />
              </div>

              {filteredMenuItems.length === 0 ? (
                <div className="px-2 py-3 text-center text-micro text-muted-foreground-3">
                  No matching views
                </div>
              ) : (
                filteredMenuItems.map((item) => {
                  const Icon = item.Icon;
                  const isCurrent = item.id !== "browser" && activeTab === item.id;
                  return (
                    <DropdownMenuItem
                      key={item.id}
                      onClick={() => {
                        setMenuOpen(false);
                        setMenuSearch("");
                        if (item.id === "browser") {
                          onOpenBrowser?.();
                        } else {
                          openTab(threadId, item.id, defaults);
                        }
                      }}
                      className="flex items-start gap-2 py-1.5"
                    >
                      <Icon className="mt-0.5 size-3.5 shrink-0 text-muted-foreground-1" />
                      <span className="flex min-w-0 flex-1 flex-col">
                        <span className="flex items-center gap-1.5 text-caption font-medium text-foreground">
                          <span className="truncate">{item.label}</span>
                          {isCurrent && (
                            <span className="size-1.5 rounded-full bg-foreground" />
                          )}
                        </span>
                        <span className="truncate text-[11px] text-muted-foreground-3">
                          {item.description}
                        </span>
                      </span>
                      {item.badge !== undefined && (
                        <span className="mt-0.5 shrink-0 rounded-sm bg-secondary px-1.5 py-0.5 text-[10px] leading-none text-muted-foreground-2 tabular-nums">
                          {item.badge}
                        </span>
                      )}
                    </DropdownMenuItem>
                  );
                })
              )}

              {boundMachine && boundMachineMeta && boundMachineStatus && (
                <>
                  <DropdownMenuSeparator />
                  <div
                    className="flex items-center gap-2 px-2 py-1.5"
                    onClick={(e) => e.stopPropagation()}
                  >
                    <Cloud className="size-3.5 shrink-0 text-muted-foreground-2" />
                    <div className="flex min-w-0 flex-1 flex-col">
                      <span className="truncate text-micro font-medium text-foreground">
                        {boundMachine.name}
                      </span>
                      <span className="flex items-center gap-1 text-[10.5px] text-muted-foreground-2">
                        {boundMachineStatus === "waking" ||
                        boundMachineStatus === "starting" ? (
                          <DotGridLoader size={8} label={boundMachineMeta.label} />
                        ) : (
                          <span
                            className={cn(
                              "size-1.5 shrink-0 rounded-full",
                              boundMachineMeta.dotClass,
                            )}
                          />
                        )}
                        <span>{boundMachineMeta.label}</span>
                      </span>
                    </div>
                    {(isMachineAsleep(boundMachineStatus) ||
                      boundMachineStatus === "error") && (
                      <button
                        type="button"
                        disabled={wakeMachine.isPending}
                        onClick={() => {
                          wakeMachine.mutate(boundMachine.id, {
                            onSuccess: () =>
                              toast.success(`Waking ${boundMachine.name}`),
                            onError: (err) => toast.error(err.message),
                          });
                        }}
                        className="inline-flex h-6 shrink-0 cursor-pointer items-center gap-1 rounded-md border-[0.5px] border-border-2 bg-button px-2 text-[11px] font-medium text-foreground shadow-plate hover:bg-button-hover disabled:opacity-50"
                      >
                        <Play className="size-2.5 fill-current" />
                        <span>Wake</span>
                      </button>
                    )}
                  </div>
                </>
              )}
            </DropdownMenuContent>
          </DropdownMenu>
        </div>

        {/* Collapse button */}
        <Tooltip>
          <TooltipTrigger
            render={
              <button
                type="button"
                onClick={onClose}
                aria-label="Hide workspace panel"
                data-slot="workspace-panel-collapse"
                className="inline-flex size-7 shrink-0 cursor-pointer items-center justify-center rounded-md text-muted-foreground-2 outline-none transition-colors hover:bg-secondary hover:text-foreground"
              />
            }
          >
            <PanelRightClose className="size-4" />
          </TooltipTrigger>
          <TooltipContent side="bottom">Hide panel</TooltipContent>
        </Tooltip>
      </div>

      {/* Tab Body */}
      <ErrorBoundary
        resetKeys={[threadId, activeTab]}
        title="Couldn't render panel view"
        description="Something went wrong displaying this tab."
      >
        <div className="flex min-h-0 flex-1 flex-col overflow-hidden">
          {activeTab === "overview" && (
            <div className="min-h-0 flex-1 overflow-y-auto">
              <OverviewTab
                threadId={threadId}
                thread={thread}
                isBot={isBot}
                stream={stream}
                pendingNeedsYou={pendingNeedsYou}
                onOpenTab={(tab) => openTab(threadId, tab, defaults)}
                onOpenBotFile={(path) => openBotFile(threadId, path, defaults)}
                onOpenSubagent={(taskId) => openSubagent(threadId, taskId, defaults)}
                onOpenIssue={handleOpenIssue}
                onOpenWorkspaceChanges={onOpenWorkspaceChanges}
                onOpenWorkspaceFiles={() => openTab(threadId, "files", defaults)}
                onNavigateThread={onNavigateThread}
              />
            </div>
          )}

          {activeTab === "issues" && (
            <div className="min-h-0 flex-1 overflow-y-auto">
              <IssuesTab
                threadId={threadId}
                thread={thread}
                isBot={isBot}
                onOpenIssue={handleOpenIssue}
                onNavigateThread={onNavigateThread}
              />
            </div>
          )}

          {activeIssueId && (
            <IssueDetailTab
              key={activeIssueId}
              issueIdOrCode={activeIssueId}
              bot={bot}
              onOpenIssue={handleOpenIssue}
              onClose={() => closeIssueTab(threadId, activeIssueId, defaults)}
              onSpawnCrew={spawnCrewForIssue}
              spawningIssueId={spawningIssueId}
            />
          )}

          {activeTab === "files" && (
            <div className="min-h-0 flex-1 overflow-y-auto">
              <FilesTab
                threadId={threadId}
                thread={thread}
                isBot={isBot}
                focusedBotFilePath={panelState.focusedBotFilePath}
                onFocusBotFile={(path) => setFocusedBotFile(threadId, path, defaults)}
                onOpenWorkspaceFile={onOpenWorkspaceFile}
              />
            </div>
          )}

          {activeTab === "setup" && isBot && (
            <div className="min-h-0 flex-1 overflow-y-auto">
              <SetupTab
                botId={threadId}
                thread={thread}
                onOpenEditDialog={onOpenEditBotDialog}
              />
            </div>
          )}

          {activeTab === "prs" && (
            <div className="min-h-0 flex-1 overflow-y-auto px-3 py-3">
              <PRStacksSection
                pullRequests={allPRs}
                isLoading={
                  isBot
                    ? botPRsQuery.isLoading
                    : threadPRsQuery.isLoading &&
                      (!thread?.projectId || projectPRsQuery.isLoading)
                }
                error={
                  isBot
                    ? botPRsQuery.error
                    : threadPRsQuery.error ?? projectPRsQuery.error
                }
                onRetry={() => {
                  if (isBot) void botPRsQuery.refetch();
                  else {
                    void threadPRsQuery.refetch();
                    if (thread?.projectId) void projectPRsQuery.refetch();
                  }
                }}
                collapsible={false}
                defaultLimit={50}
              />
            </div>
          )}

          {activeTab === "changes" &&
            (renderChanges ? (
              renderChanges()
            ) : (
              <GitDiffDrawer
                targetId={thread?.targetId}
                cwd={effectiveCwd}
                expanded
                onClose={() => closeTab(threadId, "changes", defaults)}
              />
            ))}

          {activeTab === "subagent" &&
            (renderSubagent ? (
              renderSubagent(panelState.activeSubagentTaskId ?? null)
            ) : (
              <SubagentSideView
                threadId={threadId}
                taskId={panelState.activeSubagentTaskId ?? ""}
                harness={thread?.harness}
                isCloud={isCloud}
                activeQuestion={activeQuestion}
                stream={stream}
                onSelectTask={(taskId) => openSubagent(threadId, taskId, defaults)}
                onClose={() => closeTab(threadId, "subagent", defaults)}
                onOpenDiff={(filePath) => {
                  if (filePath && onOpenWorkspaceChanges) {
                    onOpenWorkspaceChanges();
                  } else {
                    openTab(threadId, "changes", defaults);
                  }
                }}
                presentation="docked"
              />
            ))}
        </div>
      </ErrorBoundary>
    </SideSheet>
  );
}
