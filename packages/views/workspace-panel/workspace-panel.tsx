import * as React from "react";
import {
  Bot,
  ChevronLeft,
  CircleDot,
  Cloud,
  CornerDownRight,
  FileDiff,
  FolderTree,
  GitFork,
  GitPullRequest,
  Globe,
  LayoutGrid,
  PanelRightClose,
  Play,
  Plug,
  Plus,
  Search,
  Settings2,
  Target,
  Workflow,
  X,
} from "lucide-react";
import {
  WORKSPACE_PANEL_WIDTH_DEFAULT,
  useBotIntegrations,
  useBotPRs,
  useFlow,
  useIssue,
  useIssues,
  useMachines,
  useProjectPRs,
  useShellStore,
  useTargetGit,
  useTargets,
  useThread,
  useThreadLiveStatus,
  useThreadPRs,
  useWakeMachine,
  type Flow,
  type PullRequestInfo,
  type QuestionBlock,
  type Thread,
  type ThreadStreamState,
} from "@ton618/core";
import {
  SlideIndicator,
  DotGridLoader,
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
  ErrorBoundary,
  SideSheet,
  Skeleton,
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
import { handleTabArrowKey } from "../common/tab-keys";
import { GitDiffDrawer } from "../thread/git-diff-drawer";
import { SubagentSideView } from "../thread/subagent-side-view";
import { requestFocusTurn } from "../thread/use-focus-turn";
import { useSpawnCrewForIssue } from "./crew-popovers";
import { FilesTab } from "./files-tab";
import { useWorkingSteps } from "./flow-live";
import { FlowsTab } from "./flows-tab";
import { OutcomesTab, useCaptainOutcomes } from "./outcomes-tab";
import { IssueDetailTab } from "./issue-detail/issue-detail-tab";
import { IssueTabLabelSkeleton } from "./issue-detail/issue-detail-skeleton";
import { integrationAttentionCount } from "./integrations-model";
import { IntegrationsTab } from "./integrations-tab";
import { IssueStatusIcon } from "./issue-primitives";
import { IssuesTab, issueListParamsFor, useBotIdentity } from "./issues-tab";
import { OverviewTab, type PendingNeedsYou } from "./overview-tab";
import { effectivePullRequestState } from "./pr-stacks-model";
import { PRStacksSection } from "./pr-stacks-section";
import { SetupTab } from "./setup-tab";
import { isLegacySideChatId, useSideChat } from "./side-chat-store";
import { SideChatTab } from "./side-chat-tab";
import { SideThreadView } from "./side-thread-view";
import {
  isBotOnlyWorkspacePanelTab,
  visiblePanelTabs,
  isFlowTabId,
  isIssueTabId,
  isSideTabId,
  parseFlowTabId,
  parseIssueTabId,
  parseSideTabId,
  useThreadWorkspacePanelState,
  type IssueTabRef,
  useWorkspacePanelStore,
  type WorkspacePanelTab,
  type WorkspacePanelTabId,
} from "./workspace-panel-store";

export interface WorkspacePanelProps {
  threadId: string;
  thread?: Thread;
  /** Target-validated working directory for workspace files & git status. */
  cwd?: string;
  /** Directory the file views browse (the project checkout on a shared cloud machine). Defaults to cwd. */
  filesCwd?: string;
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
  /** Open a new side thread of this thread (TON-163), optionally with its first message. */
  onNewSideThread?: (question?: string) => void;
  /** Bring the main thread's conversation into view (the side thread's parent link). */
  onFocusMainThread?: () => void;
  /** Optional override for the Changes tab content. */
  renderChanges?: () => React.ReactNode;
  /** Optional override for the Subagent tab content. */
  renderSubagent?: (taskId: string | null) => React.ReactNode;
  className?: string;
}

const PANEL_EXIT_MS = 150;

/**
 * Issue tab label: status icon + code, fixed-width skeleton until the issue loads. A tab
 * opened by code (deep link, older saved tabs) is re-keyed to the issue's id once it loads,
 * so it dedupes with tabs opened from lists (which use the id).
 */
function IssueTabLabel({
  issueIdOrCode,
  onResolved,
}: {
  issueIdOrCode: string;
  onResolved: (from: string, id: string) => void;
}): React.JSX.Element {
  const query = useIssue(issueIdOrCode);
  const issue = query.data?.issue;
  const resolvedId = issue?.id;
  React.useEffect(() => {
    if (resolvedId && resolvedId !== issueIdOrCode) onResolved(issueIdOrCode, resolvedId);
  }, [resolvedId, issueIdOrCode, onResolved]);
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

/** Flow tab label: live glyph + code, fixed-width skeleton until the flow loads. */
function FlowTabLabel({ flowIdOrCode }: { flowIdOrCode: string }): React.JSX.Element {
  const query = useFlow(flowIdOrCode);
  const flow = query.data?.flow;
  if (!flow) {
    if (query.error) return <span className="whitespace-nowrap text-muted-foreground-3">Flow</span>;
    return <IssueTabLabelSkeleton />;
  }
  return <FlowTabLabelLoaded flow={flow} />;
}

function FlowTabLabelLoaded({ flow }: { flow: Flow }): React.JSX.Element {
  // Same rule as the run list (TON-151): a step in progress whose crew thread works right now.
  const working = useWorkingSteps(flow).size > 0 && flow.state === "active";
  return (
    <span className="flex items-center gap-1.5" title={`${flow.code} ${flow.title}`}>
      {working ? (
        <DotGridLoader size={10} label="Working" className="shrink-0 text-foreground/75" />
      ) : (
        <Workflow className="size-3 shrink-0 text-muted-foreground-2" aria-hidden="true" />
      )}
      <span className="whitespace-nowrap font-mono tabular-nums">{flow.code}</span>
    </span>
  );
}

/**
 * A side thread tab (TON-163): its title ("Untitled thread" until auto-titled), with the pixel
 * loader while it works. Old local /btw side chats (ids `side_…`) keep their own label.
 */
function SideTabLabel({
  threadId,
  sideId,
}: {
  threadId: string;
  sideId: string;
}): React.JSX.Element {
  if (isLegacySideChatId(sideId)) {
    return <LegacySideChatTabLabel threadId={threadId} sideId={sideId} />;
  }
  return <SideThreadTabLabel sideThreadId={sideId} />;
}

function SideThreadTabLabel({ sideThreadId }: { sideThreadId: string }): React.JSX.Element {
  const query = useThread(sideThreadId);
  const side = query.data?.thread;
  const live = useThreadLiveStatus(sideThreadId, side?.status);
  const working = Boolean(query.data?.liveActive) || live === "running";
  const title = side && side.title && side.title !== "New Thread" ? side.title : "Untitled thread";
  return (
    <span className="flex max-w-[150px] items-center gap-1" title={title}>
      {working ? (
        <DotGridLoader size={9} label="Working" className="shrink-0 text-foreground/75" />
      ) : (
        <GitFork className="size-3 shrink-0 text-muted-foreground-2" aria-hidden="true" />
      )}
      {side || !query.isLoading ? (
        <span key={title} className="animate-crossfade-in truncate whitespace-nowrap">{title}</span>
      ) : (
        <Skeleton className="h-3 w-20 rounded-sm" />
      )}
    </span>
  );
}

function LegacySideChatTabLabel({
  threadId,
  sideId,
}: {
  threadId: string;
  sideId: string;
}): React.JSX.Element {
  const chat = useSideChat(threadId, sideId);
  const title = chat?.title || "Side chat";
  const pending = chat?.messages.some((m) => m.status === "pending") ?? false;
  return (
    <span className="flex max-w-[130px] items-center gap-1" title={title}>
      {pending ? (
        <DotGridLoader size={9} label="Thinking" className="shrink-0 text-foreground/75" />
      ) : (
        <CornerDownRight className="size-3 shrink-0 text-muted-foreground-2" aria-hidden="true" />
      )}
      <span className="truncate whitespace-nowrap">{title}</span>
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
  flows: { label: "Flows", Icon: Workflow },
  outcomes: { label: "Outcomes", Icon: Target },
  issues: { label: "Issues", Icon: CircleDot },
  integrations: { label: "Integrations", Icon: Plug },
  files: { label: "Files", Icon: FolderTree },
  setup: { label: "Setup", Icon: Settings2 },
  changes: { label: "Changes", Icon: FileDiff },
  prs: { label: "Pull requests", Icon: GitPullRequest },
  subagent: { label: "Subagent", Icon: Bot },
};

interface AddMenuViewItem {
  id: WorkspacePanelTab | "browser" | "new-side-thread";
  label: string;
  description: string;
  Icon: React.ComponentType<{ className?: string }>;
  badge?: number;
}

export function WorkspacePanel({
  threadId,
  thread,
  cwd,
  filesCwd,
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
  onNewSideThread,
  onFocusMainThread,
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
  const replaceIssueTab = useWorkspacePanelStore((s) => s.replaceIssueTab);
  const closeIssueTab = useWorkspacePanelStore((s) => s.closeIssueTab);
  const openSideTab = useWorkspacePanelStore((s) => s.openSideTab);
  const closeSideTab = useWorkspacePanelStore((s) => s.closeSideTab);
  const openSubagent = useWorkspacePanelStore((s) => s.openSubagent);
  const openFlowTab = useWorkspacePanelStore((s) => s.openFlowTab);
  const closeFlowTab = useWorkspacePanelStore((s) => s.closeFlowTab);

  const [menuOpen, setMenuOpen] = React.useState(false);
  /** Flow (and step) the Flows tab should open on, set from the Overview card. */
  const [flowFocus, setFlowFocus] = React.useState<{ code?: string; step?: string; n: number }>({ n: 0 });
  const [menuSearch, setMenuSearch] = React.useState("");
  /** Outcome open in the Outcomes tab's detail view (null = the list). */
  const [outcomeFocus, setOutcomeFocus] = React.useState<string | null>(null);

  const mounted = presence.value !== null;

  // Lightweight badge counts (only enabled while panel is mounted). Bots count only their own issues.
  const issueParams = React.useMemo(() => {
    const { limit: _limit, ...base } = issueListParamsFor(threadId, thread, isBot);
    return { ...base, status: "open" as const };
  }, [threadId, thread, isBot]);

  const bot = useBotIdentity(threadId, thread, isBot);
  const handleOpenIssue = React.useCallback(
    (issue: IssueTabRef) => openIssueTab(threadId, issue, defaults),
    [openIssueTab, threadId, defaults],
  );
  const handleIssueTabResolved = React.useCallback(
    (from: string, id: string) => replaceIssueTab(threadId, from, id, defaults),
    [replaceIssueTab, threadId, defaults],
  );
  const { spawn: spawnCrewForIssue, spawningIssueId } = useSpawnCrewForIssue({
    threadId,
    thread,
    isBot,
    onNavigateThread,
  });

  const integrationsQuery = useBotIntegrations(isBot ? threadId : undefined, {
    enabled: mounted && isBot,
  });
  const integrationAttention = integrationAttentionCount(
    integrationsQuery.data?.conversations ?? [],
  );

  const captainOutcomes = useCaptainOutcomes(threadId, mounted && isBot);
  const hasOpenOutcome = captainOutcomes.open.length > 0;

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
        id: "new-side-thread",
        label: "New side thread",
        description: "Ask or explore on the side, read-only (/side)",
        Icon: GitFork,
      },
      {
        id: "overview",
        label: "Overview",
        description: isBot ? "Issues, crew threads, and pull requests" : "Subagents, PRs, files, and changes",
        Icon: LayoutGrid,
      },
      ...(isBot
        ? [
            {
              id: "flows" as const,
              label: "Flows",
              description: "Every request as a run: steps, who is on each, what needs you",
              Icon: Workflow,
            },
            {
              id: "outcomes" as const,
              label: "Outcomes",
              description: "Measurable goals: metric, budget, the work behind them",
              Icon: Target,
            },
          ]
        : []),
      {
        id: "issues",
        label: "Issues",
        description: "Track tasks, sub-issues, and crew runs",
        Icon: CircleDot,
        badge: openIssueCount > 0 ? openIssueCount : undefined,
      },
      // Subagents rank above Integrations (resident) and the rest.
      {
        id: "subagent",
        label: "Subagents",
        description: "Inspect subagent timelines and output",
        Icon: Bot,
      },
      {
        id: "files",
        label: "Files",
        description: isBot ? "Captain home files and project files" : "Browse workspace files",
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
    items.push({
      id: "prs",
      label: "Pull requests",
      description: "Stacked and standalone pull requests",
      Icon: GitPullRequest,
      badge: openPRCount > 0 ? openPRCount : undefined,
    });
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

  // Bot-only tabs (Setup, Integrations) drop out when switching from a bot to a non-bot thread.
  const visibleTabs = visiblePanelTabs(panelState.openTabs, isBot, hasOpenOutcome);
  const activeTab: WorkspacePanelTabId =
    isBotOnlyWorkspacePanelTab(panelState.activeTab) && !isBot
      ? "overview"
      : panelState.activeTab;
  // Roving tabindex: the selected tab is the tablist's one Tab stop (the first tab if none is).
  const rovingTab = visibleTabs.includes(activeTab) ? activeTab : visibleTabs[0];
  const activeIssueId = isIssueTabId(activeTab) ? parseIssueTabId(activeTab) : null;
  const activeSideId = isSideTabId(activeTab) ? parseSideTabId(activeTab) : null;
  const activeFlowId = isFlowTabId(activeTab) ? parseFlowTabId(activeTab) : null;

  const handleJumpToRequest = (flow: Flow) => {
    const target = flow.request.threadId;
    if (!target) return;
    if (target !== threadId && onNavigateThread) {
      onNavigateThread(target);
    }
    if (flow.request.turnId) {
      requestFocusTurn({ threadId: target, turnId: flow.request.turnId, turnIndex: flow.request.turnIndex });
    }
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
      label={isBot ? "Captain workspace panel" : "Workspace panel"}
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
          role="tablist"
          aria-label="Workspace views"
          className="no-scrollbar relative flex min-w-0 flex-1 items-center gap-1 overflow-x-auto"
        >
          {/* One plate slides to the selected tab instead of each tab swapping its fill (TON-161). */}
          <SlideIndicator
            activeKey={activeTab}
            className="inset-y-0 my-auto h-7 rounded-md bg-secondary shadow-[inset_0_0_0_0.5px_var(--border-2)]"
          />
          {visibleTabs.map((tab) => {
            const issueRef = isIssueTabId(tab) ? parseIssueTabId(tab) : null;
            const sideRef = isSideTabId(tab) ? parseSideTabId(tab) : null;
            const flowRef = isFlowTabId(tab) ? parseFlowTabId(tab) : null;
            const meta =
              issueRef || sideRef || flowRef ? null : TAB_META[tab as WorkspacePanelTab];
            if (!issueRef && !sideRef && !flowRef && !meta) return null;
            const label = meta?.label ?? issueRef ?? flowRef ?? (sideRef ? "Side thread" : "Tab");
            const selected = activeTab === tab;
            const closeable =
              tab !== "overview" &&
              tab !== "issues" &&
              tab !== "integrations" &&
              tab !== "flows" &&
              !(tab === "outcomes" && hasOpenOutcome);
            const showIssueCount = tab === "issues" && openIssueCount > 0;
            const showIntegrationCount = tab === "integrations" && integrationAttention > 0;

            return (
              <div
                key={tab}
                role="presentation"
                data-tab={tab}
                data-indicator-key={tab}
                className={cn(
                  "group/wtab relative flex h-7 shrink-0 items-center gap-1 rounded-md text-[12px] font-medium transition-colors",
                  closeable ? "pl-2 pr-1" : "px-2",
                  selected
                    ? "text-foreground"
                    : "text-muted-foreground-2 hover:bg-secondary/50 hover:text-foreground",
                )}
              >
                <button
                  type="button"
                  role="tab"
                  aria-selected={selected}
                  tabIndex={tab === rovingTab ? 0 : -1}
                  onClick={() => setActiveTab(threadId, tab, defaults)}
                  onKeyDown={handleTabArrowKey}
                  className="flex cursor-pointer items-center gap-1.5 outline-none"
                >
                  {issueRef ? (
                    <IssueTabLabel issueIdOrCode={issueRef} onResolved={handleIssueTabResolved} />
                  ) : sideRef ? (
                    <SideTabLabel threadId={threadId} sideId={sideRef} />
                  ) : flowRef ? (
                    <FlowTabLabel flowIdOrCode={flowRef} />
                  ) : (
                    <span className="whitespace-nowrap">{label}</span>
                  )}
                  {showIssueCount && (
                    <span className="rounded-sm bg-card/80 px-1 py-px text-[10px] leading-none text-muted-foreground-2 tabular-nums">
                      {openIssueCount}
                    </span>
                  )}
                  {showIntegrationCount && (
                    <span className="rounded-sm bg-card/80 px-1 py-px text-[10px] leading-none text-muted-foreground-2 tabular-nums">
                      {integrationAttention}
                    </span>
                  )}
                </button>
                {closeable && (
                  <button
                    type="button"
                    aria-label={`Close ${label} tab`}
                    onClick={(e) => {
                      e.stopPropagation();
                      if (issueRef) closeIssueTab(threadId, issueRef, defaults);
                      else if (sideRef) closeSideTab(threadId, sideRef, defaults);
                      else if (flowRef) closeFlowTab(threadId, flowRef, defaults);
                      else closeTab(threadId, tab, defaults);
                    }}
                    className={cn(
                      "inline-flex size-4 shrink-0 cursor-pointer items-center justify-center rounded-sm text-muted-foreground-3 transition-opacity hover:bg-secondary-hover hover:text-foreground",
                      selected
                        ? "opacity-75 hover:opacity-100"
                        : "opacity-0 group-hover/wtab:opacity-100 focus-visible:opacity-100",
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
            <DropdownMenuContent side="bottom" align="start" className="w-64 p-1 flat-overlay">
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
                  const isCurrent =
                    item.id !== "browser" &&
                    item.id !== "new-side-thread" &&
                    activeTab === item.id;
                  return (
                    <DropdownMenuItem
                      key={item.id}
                      onClick={() => {
                        setMenuOpen(false);
                        setMenuSearch("");
                        if (item.id === "browser") {
                          onOpenBrowser?.();
                        } else if (item.id === "new-side-thread") {
                          onNewSideThread?.();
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
        <div key={activeTab} className="ton-tab-enter flex min-h-0 flex-1 flex-col overflow-hidden">
          {activeTab === "overview" && (
            <div className="min-h-0 flex-1 overflow-y-auto">
              <OverviewTab
                threadId={threadId}
                thread={thread}
                cwd={cwd}
                filesCwd={filesCwd ?? cwd}
                isBot={isBot}
                stream={stream}
                pendingNeedsYou={pendingNeedsYou}
                onOpenTab={(tab) => openTab(threadId, tab, defaults)}
                onOpenBotFile={(path) => openBotFile(threadId, path, defaults)}
                onOpenSubagent={(taskId) => openSubagent(threadId, taskId, defaults)}
                onOpenIssue={handleOpenIssue}
                onOpenIssueTab={handleOpenIssue}
                onOpenWorkspaceFile={onOpenWorkspaceFile}
                onOpenWorkspaceChanges={onOpenWorkspaceChanges}
                onOpenWorkspaceFiles={() => openTab(threadId, "files", defaults)}
                onNavigateThread={onNavigateThread}
                onOpenFlow={(code, step) => {
                  setFlowFocus((f) => ({ code, step, n: f.n + 1 }));
                  openTab(threadId, "flows", defaults);
                }}
                onOpenOutcome={(ref) => {
                  setOutcomeFocus(ref ?? null);
                  openTab(threadId, "outcomes", defaults);
                }}
                onJumpToRequest={handleJumpToRequest}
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

          {activeTab === "integrations" && isBot && (
            <div className="min-h-0 flex-1 overflow-y-auto">
              <IntegrationsTab
                botId={threadId}
                thread={thread}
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

          {activeTab === "outcomes" && isBot && (
            <div className="min-h-0 flex-1 overflow-y-auto">
              <OutcomesTab
                captainId={threadId}
                focus={outcomeFocus}
                onFocus={setOutcomeFocus}
                onNavigateThread={onNavigateThread}
                onOpenIssue={handleOpenIssue}
              />
            </div>
          )}

          {(activeTab === "flows" || activeFlowId) && isBot && (
            <FlowsTab
              key={activeFlowId ?? `flows-${flowFocus.n}`}
              captainId={threadId}
              captainName={bot?.name}
              initialFlow={activeFlowId ?? flowFocus.code}
              initialStep={activeFlowId ? undefined : flowFocus.step}
              onOpenThread={onNavigateThread}
              onOpenIssue={handleOpenIssue}
            />
          )}

          {activeSideId && isLegacySideChatId(activeSideId) && (
            <SideChatTab
              key={activeSideId}
              threadId={threadId}
              sideId={activeSideId}
              onClose={() => closeSideTab(threadId, activeSideId, defaults)}
            />
          )}

          {activeSideId && !isLegacySideChatId(activeSideId) && (
            <ErrorBoundary resetKeys={[activeSideId]} title="Couldn't show this side thread">
              <SideThreadView
                key={activeSideId}
                sideThreadId={activeSideId}
                parent={thread}
                onOpenParent={onFocusMainThread}
                onNewSideThread={onNewSideThread ? (q) => onNewSideThread(q) : undefined}
              />
            </ErrorBoundary>
          )}

          {activeTab === "files" && (
            <div className="flex min-h-0 flex-1 flex-col overflow-hidden">
              <FilesTab
                threadId={threadId}
                thread={thread}
                cwd={filesCwd ?? cwd}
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
                hideHeader
                showFilters
                defaultLimit={10}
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
                embedded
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
