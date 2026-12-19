import * as React from "react";
import {
  Bot,
  CalendarClock,
  ChevronLeft,
  CircleDot,
  Cloud,
  CornerDownRight,
  FileDiff,
  FolderTree,
  GitFork,
  GitPullRequest,
  Globe,
  HardDrive,
  LayoutGrid,
  Maximize2,
  Minimize2,
  Monitor,
  PanelRightClose,
  Play,
  Plug,
  Plus,
  Settings2,
  SquareTerminal,
  Target,
  Workflow,
  X,
} from "lucide-react";
import {
  isWorkstream,
  WORKSPACE_PANEL_WIDTH_DEFAULT,
  isCloudSandboxTerminal,
  useBotIntegrations,
  useBotPRs,
  useCloudConfig,
  useCloudSandbox,
  useFlow,
  useIssue,
  useIssues,
  useMachines,
  useProjectPRs,
  useShellStore,
  useTargetGit,
  useTargets,
  useThread,
  useThreadAccess,
  useThreadLiveStatus,
  useThreadPRs,
  useThreadSandbox,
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
  DropdownMenuHint,
  DropdownMenuItem,
  DropdownMenuSeparator,
  DropdownMenuShortcut,
  DropdownMenuTrigger,
  MENU_ROW_CLASS,
  ErrorBoundary,
  SideSheet,
  Skeleton,
  Tooltip,
  TooltipContent,
  TooltipTrigger,
  cn,
  prefersReducedMotion,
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
import { CaptainAutomationsPane } from "../automations/captain-automations-pane";
import { CaptainDriveTab } from "../drive";
import { GitDiffDrawer } from "../thread/git-diff-drawer";
import { SubagentSideView } from "../thread/subagent-side-view";
import { collapseSubagentLineages } from "../thread/subagent-view-model";
import { collectThreadTasks } from "../thread/transcript-model";
import { requestFocusTurn } from "../thread/use-focus-turn";
import { useSpawnCrewForIssue } from "./crew-popovers";
import { DesktopTab } from "./desktop-tab";
import { isDesktopMenuAvailable } from "./desktop-tab-model";
import { FilesTab } from "./files-tab";
import { useWorkingSteps } from "./flow-live";
import { FlowsTab } from "./flows-tab";
import { OutcomesTab } from "./outcomes-tab";
import { IssueDetailTab } from "./issue-detail/issue-detail-tab";
import { IssueTabLabelSkeleton } from "./issue-detail/issue-detail-skeleton";
import { integrationAttentionCount } from "./integrations-model";
import { IntegrationsTab } from "./integrations-tab";
import { IssueStatusIcon } from "./issue-primitives";
import { IssuesTab, issueListParamsFor, useBotIdentity } from "./issues-tab";
import { OverviewTab, type PendingNeedsYou } from "./overview-tab";
import { panelAddMenuEntries } from "./panel-add-menu-model";
import { compactLastResidentTab } from "./tab-strip-fit";
import { effectivePullRequestState } from "./pr-stacks-model";
import { PRStacksSection } from "./pr-stacks-section";
import { SetupTab } from "./setup-tab";
import { canOpenCloudShell, deriveShellTabLabel } from "./shell-model";
import { ShellTab } from "./shell-tab";
import { isLegacySideChatId, useSideChat } from "./side-chat-store";
import { SideChatTab } from "./side-chat-tab";
import { SideThreadView } from "./side-thread-view";
import { useThreadReadOnly } from "../thread/thread-read-only";
import {
  isBotOnlyWorkspacePanelTab,
  visiblePanelTabs,
  isDesktopTabId,
  isFlowTabId,
  isIssueTabId,
  isShellTabId,
  isSideTabId,
  parseDesktopTabId,
  parseFlowTabId,
  parseIssueTabId,
  parseShellTabId,
  parseSideTabId,
  useThreadWorkspacePanelState,
  type IssueTabRef,
  type ShellTabId,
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
  drive: { label: "Drive", Icon: HardDrive },
  integrations: { label: "Integrations", Icon: Plug },
  automations: { label: "Automations", Icon: CalendarClock },
  files: { label: "Files", Icon: FolderTree },
  setup: { label: "Setup", Icon: Settings2 },
  changes: { label: "Changes", Icon: FileDiff },
  prs: { label: "Pull requests", Icon: GitPullRequest },
  subagent: { label: "Subagent", Icon: Bot },
};

const BROWSER_MENU_META = { label: "Browser", Icon: Globe };
const SHELL_MENU_META = { label: "Shell", Icon: SquareTerminal };
const DESKTOP_MENU_META = { label: "Desktop", Icon: Monitor };

/** Remote desktop tab label (TON-225): monitor glyph + "Desktop". */
function DesktopTabLabel(): React.JSX.Element {
  return (
    <span className="flex items-center gap-1.5">
      <Monitor className="size-3 shrink-0 text-muted-foreground-2" aria-hidden="true" />
      <span className="whitespace-nowrap">Desktop</span>
    </span>
  );
}

/** Tabs never closed from the strip: the resident ones (plus Issues, resident when shown). */
const NON_CLOSABLE_TABS: readonly string[] = ["overview", "flows", "outcomes", "issues", "drive", "integrations"];

/** Space kept beside a tab scrolled into view, so it clears the strip's edge fade. */
const TAB_SCROLL_MARGIN = 24;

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
  const openDriveFile = useWorkspacePanelStore((s) => s.openDriveFile);
  const setFocusedDrivePath = useWorkspacePanelStore((s) => s.setFocusedDrivePath);
  const openIssueTab = useWorkspacePanelStore((s) => s.openIssueTab);
  const replaceIssueTab = useWorkspacePanelStore((s) => s.replaceIssueTab);
  const closeIssueTab = useWorkspacePanelStore((s) => s.closeIssueTab);
  const openSideTab = useWorkspacePanelStore((s) => s.openSideTab);
  const closeSideTab = useWorkspacePanelStore((s) => s.closeSideTab);
  const openSubagent = useWorkspacePanelStore((s) => s.openSubagent);
  const openFlowTab = useWorkspacePanelStore((s) => s.openFlowTab);
  const closeFlowTab = useWorkspacePanelStore((s) => s.closeFlowTab);
  const openShellTab = useWorkspacePanelStore((s) => s.openShellTab);
  const replaceShellTab = useWorkspacePanelStore((s) => s.replaceShellTab);
  const closeShellTab = useWorkspacePanelStore((s) => s.closeShellTab);
  const openDesktopTab = useWorkspacePanelStore((s) => s.openDesktopTab);
  const replaceDesktopTab = useWorkspacePanelStore((s) => s.replaceDesktopTab);
  const closeDesktopTab = useWorkspacePanelStore((s) => s.closeDesktopTab);

  const [menuOpen, setMenuOpen] = React.useState(false);
  /** Expand the panel to fullscreen when viewing a remote desktop from a docked layout. */
  const [desktopExpanded, setDesktopExpanded] = React.useState(false);
  /** Live cwd tooltips reported by Shell tabs ("Shell · /workspace"), keyed by `${threadId}:${tabId}`. */
  const [shellTooltips, setShellTooltips] = React.useState<Record<string, string>>({});
  /** Shell tabs activated at least once (`${threadId}:${tabId}`): inactive persisted tabs never wake sleeping sandboxes in the background. */
  const [activatedShellKeys, setActivatedShellKeys] = React.useState<Record<string, true>>({});
  /** Explicit terminate hooks invoked only when the user closes a Shell tab with X, keyed by `${threadId}:${tabId}`. */
  const shellTerminateRef = React.useRef<Map<string, () => void>>(new Map());
  /** Flow (and step) the Flows tab should open on, set from the Overview card. */
  const [flowFocus, setFlowFocus] = React.useState<{ code?: string; step?: string; n: number }>({ n: 0 });
  const stripRef = React.useRef<HTMLDivElement>(null);
  const stripWrapRef = React.useRef<HTMLDivElement>(null);
  /** Integrations shows its icon instead of its label when that is what makes the strip fit. */
  const [compactIntegrations, setCompactIntegrations] = React.useState(false);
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
  const hasCheckout = gitQuery.data?.isRepo === true;
  const access = useThreadAccess(thread);
  const threadReadOnly = useThreadReadOnly();
  const shellReadOnly = threadReadOnly || !access.canEdit;

  // Cloud sandbox + provider capabilities for Shell (TON-224) and Desktop (TON-225) tab gating.
  const isCloudThread = Boolean(isCloud || thread?.runOn === "cloud");
  const cloudConfigQuery = useCloudConfig({ enabled: mounted && isCloudThread });
  const threadSandboxQuery = useThreadSandbox(isCloudThread ? threadId : undefined, {
    enabled: mounted && isCloudThread,
  });
  const liveSandbox = threadSandboxQuery.data ?? null;
  const sandboxDetailQuery = useCloudSandbox(liveSandbox?.id, {
    enabled: mounted && isCloudThread && Boolean(liveSandbox?.id),
  });
  const shellAvailable = canOpenCloudShell({
    isCloud: isCloudThread,
    cloudConfig: cloudConfigQuery.data,
    sandboxProvider: sandboxDetailQuery.data?.provider,
    liveSandbox,
  });
  const desktopAvailable = isDesktopMenuAvailable({
    isCloud: isCloudThread,
    cloudConfig: cloudConfigQuery.data,
    sandboxProvider: sandboxDetailQuery.data?.provider,
    liveSandbox,
    canEdit: access.canEdit,
  });

  const handleOpenShell = React.useCallback(() => {
    const live = threadSandboxQuery.data;
    const liveId = live && !isCloudSandboxTerminal(live.state) ? live.id : null;
    openShellTab(threadId, liveId, defaults);
  }, [threadSandboxQuery.data, openShellTab, threadId, defaults]);

  const handleShellSandboxResolved = React.useCallback(
    (fromTab: ShellTabId, sandboxId: string) => {
      replaceShellTab(threadId, fromTab, sandboxId, defaults);
    },
    [replaceShellTab, threadId, defaults],
  );

  const handleShellTooltipChange = React.useCallback(
    (tabId: ShellTabId, tooltip: string) => {
      const k = `${threadId}:${tabId}`;
      setShellTooltips((prev) => (prev[k] === tooltip ? prev : { ...prev, [k]: tooltip }));
    },
    [threadId],
  );

  const handleRegisterShellTerminate = React.useCallback(
    (tabId: ShellTabId, fn: (() => void) | null) => {
      const k = `${threadId}:${tabId}`;
      if (fn) shellTerminateRef.current.set(k, fn);
      else shellTerminateRef.current.delete(k);
    },
    [threadId],
  );

  // Mark a shell tab as activated only once the user selects it (prevents hidden persisted tabs
  // from waking sleeping sandboxes on reload).
  React.useEffect(() => {
    if (!mounted || !isShellTabId(panelState.activeTab)) return;
    const k = `${threadId}:${panelState.activeTab}`;
    setActivatedShellKeys((prev) => (prev[k] ? prev : { ...prev, [k]: true }));
  }, [mounted, threadId, panelState.activeTab]);

  // Same count the Overview's Subagents section shows (lineages collapsed).
  const subagentCount = React.useMemo(
    () =>
      collapseSubagentLineages(collectThreadTasks(stream).filter((e) => e.task.kind === "subagent"))
        .length,
    [stream],
  );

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

  // Keep the selected tab in view when the strip overflows (narrow panels, many issue tabs).
  const selectedTab = panelState.activeTab;
  React.useLayoutEffect(() => {
    const strip = stripRef.current;
    if (!mounted || !strip || strip.scrollWidth <= strip.clientWidth) return;
    const el = strip.querySelector<HTMLElement>(`[data-indicator-key="${CSS.escape(selectedTab)}"]`);
    if (!el) return;
    const left = el.offsetLeft - TAB_SCROLL_MARGIN;
    const right = el.offsetLeft + el.offsetWidth + TAB_SCROLL_MARGIN - strip.clientWidth;
    const target = left < strip.scrollLeft ? left : right > strip.scrollLeft ? right : null;
    if (target === null) return;
    strip.scrollTo({ left: Math.max(0, target), behavior: prefersReducedMotion() ? "auto" : "smooth" });
  }, [mounted, selectedTab]);

  // At the default panel width the resident tabs and "+" must fit without clipping (TON-176):
  // if the strip would still overflow after the tighter padding, Integrations (the last resident
  // tab) shows its icon. The decision uses the tab's full-label width in both forms, so it never
  // flips back and forth; when even the icon doesn't fit, the strip scrolls with its edge fade.
  const stripShape = `${panelState.openTabs.join("|")}:${openIssueCount}:${integrationAttention}`;
  React.useLayoutEffect(() => {
    const wrap = stripWrapRef.current;
    const strip = stripRef.current;
    if (!mounted || !isBot || !wrap || !strip) return;
    const measure = () => {
      const tab = strip.querySelector<HTMLElement>('[data-tab="integrations"]');
      const label = tab?.querySelector<HTMLElement>('[data-slot="wtab-label"]');
      if (!tab || !label) return;
      const icon = parseFloat(getComputedStyle(wrap).getPropertyValue("--icon-sm")) || 15;
      const labelWidth = label.scrollWidth;
      const tabRight = tab.offsetLeft + tab.offsetWidth;
      const fullRight = tab.dataset.compact === "true" ? tabRight - icon + labelWidth : tabRight;
      const plus = wrap.querySelector<HTMLElement>('[data-slot="workspace-panel-add"]');
      const available = wrap.clientWidth - (plus?.offsetWidth ?? 28) - 4;
      const next = compactLastResidentTab({ fullRight, labelExtra: labelWidth - icon, available });
      setCompactIntegrations((prev) => (prev === next ? prev : next));
    };
    measure();
    if (typeof ResizeObserver === "undefined") return;
    const ro = new ResizeObserver(measure);
    ro.observe(wrap);
    strip.querySelectorAll("[data-tab]").forEach((n) => ro.observe(n));
    return () => ro.disconnect();
  }, [mounted, isBot, stripShape]);

  if (!mounted) return null;

  // Bot-only tabs (Setup, Integrations) drop out when switching from a bot to a non-bot thread.
  const teamCaptain = isWorkstream(thread);
  const visibleTabs = visiblePanelTabs(panelState.openTabs, isBot, teamCaptain);
  const activeTab: WorkspacePanelTabId =
    (isBotOnlyWorkspacePanelTab(panelState.activeTab) && !isBot) ||
    (teamCaptain && panelState.activeTab === "outcomes")
      ? "overview"
      : panelState.activeTab;
  // Roving tabindex: the selected tab is the tablist's one Tab stop (the first tab if none is).
  const rovingTab = visibleTabs.includes(activeTab) ? activeTab : visibleTabs[0];
  const activeIssueId = isIssueTabId(activeTab) ? parseIssueTabId(activeTab) : null;
  const activeSideId = isSideTabId(activeTab) ? parseSideTabId(activeTab) : null;
  const activeFlowId = isFlowTabId(activeTab) ? parseFlowTabId(activeTab) : null;
  const openShellTabs = visibleTabs.filter(isShellTabId);
  const activeDesktopId = isDesktopTabId(activeTab) ? parseDesktopTabId(activeTab) : null;
  const effectivePresentation: SideSheetPresentation =
    activeDesktopId && desktopExpanded && presentation === "docked"
      ? "fullscreen"
      : presentation;
  const menuEntries = panelAddMenuEntries({
    isBot,
    visibleTabs,
    subagentCount,
    openPRCount,
    changedCount,
    hasCheckout,
    browserAvailable: browserAvailable && Boolean(onOpenBrowser),
    shellAvailable,
    desktopAvailable,
  });
  const openMenuPage = (id: (typeof menuEntries)[number]["id"]) => {
    setMenuOpen(false);
    if (id === "browser") onOpenBrowser?.();
    else if (id === "shell") handleOpenShell();
    else if (id === "desktop") openDesktopTab(threadId, liveSandbox?.id ?? null, defaults);
    else openTab(threadId, id, defaults);
  };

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

  const isFullscreen = effectivePresentation === "fullscreen";
  const leaving = presence.leaving;

  return (
    <SideSheet
      onClose={() => {
        if (desktopExpanded && activeDesktopId && presentation === "docked") {
          setDesktopExpanded(false);
          return;
        }
        onClose();
      }}
      presentation={effectivePresentation}
      width={workspacePanelWidth}
      defaultWidth={WORKSPACE_PANEL_WIDTH_DEFAULT}
      onWidthChange={setWorkspacePanelWidth}
      closeOnEscape={!activeDesktopId}
      exiting={leaving}
      label={isBot ? "Captain workspace panel" : "Workspace panel"}
      data-slot="workspace-panel"
      className={cn(!leaving && "glass-workspace-panel-enter", className)}
    >
      {/* Hairline h-11 tab bar aligned cleanly with TopBar */}
      <div
        data-slot="workspace-panel-tabbar"
        className="@container/wtabs flex h-11 shrink-0 items-center gap-1 border-b-[0.5px] border-border-1 px-2"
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

        <div ref={stripWrapRef} className="flex min-w-0 flex-1 items-center gap-1">
        <div
          ref={stripRef}
          role="tablist"
          aria-label="Workspace views"
          data-slot="workspace-panel-strip"
          className="no-scrollbar scroll-fade-x relative flex min-w-0 items-center gap-1 overflow-x-auto [--scroll-fade-ramp:24px] @max-[440px]/wtabs:gap-0"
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
            const shellRef = isShellTabId(tab) ? parseShellTabId(tab) : null;
            const desktopRef = isDesktopTabId(tab) ? parseDesktopTabId(tab) : null;
            const meta =
              issueRef || sideRef || flowRef || shellRef || desktopRef
                ? null
                : TAB_META[tab as WorkspacePanelTab];
            if (!issueRef && !sideRef && !flowRef && !shellRef && !desktopRef && !meta) return null;
            const shellKey = `${threadId}:${tab}`;
            const shellLabel = shellRef ? deriveShellTabLabel(shellRef.instance) : null;
            const shellTooltip = shellRef ? (shellTooltips[shellKey] ?? shellLabel ?? "Shell") : null;
            const label =
              meta?.label ??
              issueRef ??
              flowRef ??
              shellLabel ??
              (desktopRef ? "Desktop" : sideRef ? "Side thread" : "Tab");
            const selected = activeTab === tab;
            const closeable = !NON_CLOSABLE_TABS.includes(tab);
            const showIssueCount = tab === "issues" && openIssueCount > 0;
            const showIntegrationCount = tab === "integrations" && integrationAttention > 0;
            const compact = tab === "integrations" && isBot && compactIntegrations;

            return (
              <div
                key={tab}
                role="presentation"
                data-tab={tab}
                data-indicator-key={tab}
                data-compact={compact ? "true" : undefined}
                title={compact ? label : undefined}
                className={cn(
                  "group/wtab relative flex h-7 shrink-0 items-center gap-1 rounded-md text-[12px] font-medium transition-colors",
                  // Under 440px of tab bar (the 400px default panel) the padding tightens so the
                  // five resident tabs and "+" fit; narrower still, the strip scrolls (TON-176).
                  closeable ? "pl-2 pr-1 @max-[440px]/wtabs:pl-1.5" : "px-2 @max-[440px]/wtabs:px-1.5",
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
                  ) : shellRef ? (
                    <span className="flex max-w-[140px] items-center gap-1.5" title={shellTooltip ?? "Shell"}>
                      <SquareTerminal className="size-3.5 shrink-0 text-muted-foreground-2" aria-hidden="true" />
                      <span className="truncate whitespace-nowrap">{shellLabel}</span>
                    </span>
                  ) : desktopRef ? (
                    <DesktopTabLabel />
                  ) : (
                    <>
                      {compact && meta && <meta.Icon className="size-(--icon-sm) shrink-0" aria-hidden />}
                      <span data-slot="wtab-label" className={compact ? "sr-only" : "whitespace-nowrap"}>
                        {label}
                      </span>
                    </>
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
                      else if (shellRef && isShellTabId(tab)) {
                        const k = `${threadId}:${tab}`;
                        shellTerminateRef.current.get(k)?.();
                        shellTerminateRef.current.delete(k);
                        setShellTooltips((prev) => {
                          if (!(k in prev)) return prev;
                          const { [k]: _removed, ...rest } = prev;
                          return rest;
                        });
                        setActivatedShellKeys((prev) => {
                          if (!(k in prev)) return prev;
                          const { [k]: _removed, ...rest } = prev;
                          return rest;
                        });
                        closeShellTab(threadId, tab, defaults);
                      } else if (desktopRef) {
                        setDesktopExpanded(false);
                        closeDesktopTab(threadId, desktopRef, defaults);
                      } else closeTab(threadId, tab, defaults);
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

        </div>

          {/* `+`: a short list of pages (TON-176), single-line rows, plus the cloud machine status. */}
          <DropdownMenu open={menuOpen} onOpenChange={setMenuOpen}>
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
            <DropdownMenuContent side="bottom" align="start" className="w-56" data-slot="workspace-panel-add-menu">
              {onNewSideThread && (
                <>
                  <DropdownMenuItem
                    onClick={() => {
                      setMenuOpen(false);
                      onNewSideThread();
                    }}
                  >
                    <GitFork aria-hidden />
                    <span className="min-w-0 flex-1 truncate">New side thread</span>
                    <DropdownMenuShortcut className="font-mono text-[11px]">/side</DropdownMenuShortcut>
                  </DropdownMenuItem>
                  {menuEntries.length > 0 && <DropdownMenuSeparator />}
                </>
              )}
              {menuEntries.map((entry) => {
                const meta =
                  entry.id === "browser"
                    ? BROWSER_MENU_META
                    : entry.id === "shell"
                      ? SHELL_MENU_META
                      : entry.id === "desktop"
                        ? DESKTOP_MENU_META
                        : TAB_META[entry.id];
                const Icon = meta.Icon;
                return (
                  <DropdownMenuItem key={entry.id} data-page={entry.id} onClick={() => openMenuPage(entry.id)}>
                    <Icon aria-hidden />
                    <span className="min-w-0 flex-1 truncate">{entry.id === "subagent" ? "Subagents" : meta.label}</span>
                    {entry.count !== undefined && <DropdownMenuShortcut>{entry.count}</DropdownMenuShortcut>}
                  </DropdownMenuItem>
                );
              })}

              {boundMachine && boundMachineMeta && boundMachineStatus && (
                <>
                  <DropdownMenuSeparator />
                  <div
                    className={MENU_ROW_CLASS}
                    onClick={(e) => e.stopPropagation()}
                  >
                    <Cloud aria-hidden />
                    <span className="min-w-0 flex-1 truncate">{boundMachine.name}</span>
                    {(isMachineAsleep(boundMachineStatus) || boundMachineStatus === "error") ? (
                      <button
                        type="button"
                        disabled={wakeMachine.isPending}
                        onClick={() => {
                          wakeMachine.mutate(boundMachine.id, {
                            onSuccess: () => toast.success(`Waking ${boundMachine.name}`),
                            onError: (err) => toast.error(err.message),
                          });
                        }}
                        className="ml-auto inline-flex h-6 shrink-0 cursor-pointer items-center gap-1 rounded-[4px] px-1.5 text-caption text-muted-foreground-1 transition-colors hover:bg-secondary hover:text-foreground disabled:opacity-50"
                      >
                        <Play className="size-2.5 fill-current" />
                        Wake
                      </button>
                    ) : (
                      <DropdownMenuHint className="flex items-center gap-1.5">
                        {boundMachineStatus === "waking" || boundMachineStatus === "starting" ? (
                          <DotGridLoader size={8} label={boundMachineMeta.label} />
                        ) : (
                          <span className={cn("size-1.5 shrink-0 rounded-full", boundMachineMeta.dotClass)} />
                        )}
                        {boundMachineMeta.label}
                      </DropdownMenuHint>
                    )}
                  </div>
                </>
              )}
            </DropdownMenuContent>
          </DropdownMenu>
        </div>

        {/* Expand/restore button for Desktop tab when docked */}
        {activeDesktopId && presentation === "docked" && (
          <Tooltip>
            <TooltipTrigger
              render={
                <button
                  type="button"
                  onClick={() => setDesktopExpanded((v) => !v)}
                  aria-label={desktopExpanded ? "Restore panel width" : "Expand desktop"}
                  data-slot="workspace-panel-expand"
                  className="inline-flex size-7 shrink-0 cursor-pointer items-center justify-center rounded-md text-muted-foreground-2 outline-none transition-colors hover:bg-secondary hover:text-foreground"
                />
              }
            >
              {desktopExpanded ? <Minimize2 className="size-3.5" /> : <Maximize2 className="size-3.5" />}
            </TooltipTrigger>
            <TooltipContent side="bottom">{desktopExpanded ? "Exit full screen" : "Full screen"}</TooltipContent>
          </Tooltip>
        )}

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

      {/* Live Shell tabs stay mounted once activated so scrollback and PTY sessions survive tab switches,
          without waking sleeping sandboxes in the background for inactive persisted tabs. */}
      {openShellTabs.map((tab) => {
        const parsed = parseShellTabId(tab);
        if (!parsed) return null;
        const isCurrent = activeTab === tab;
        const shellKey = `${threadId}:${tab}`;
        if (!isCurrent && !activatedShellKeys[shellKey]) return null;
        return (
          <div
            key={shellKey}
            className={cn(
              "min-h-0 flex-1 flex-col overflow-hidden",
              isCurrent ? "ton-tab-enter flex" : "hidden",
            )}
          >
            <ErrorBoundary
              resetKeys={[threadId, tab]}
              title="Couldn't render shell"
              description="Something went wrong displaying this terminal."
            >
              <ShellTab
                tabId={tab}
                threadId={threadId}
                sandboxId={parsed.pending ? null : parsed.sandboxId}
                sandbox={liveSandbox}
                sandboxLoaded={!threadSandboxQuery.isLoading}
                instance={parsed.instance}
                active={isCurrent}
                readOnly={shellReadOnly}
                onSandboxResolved={handleShellSandboxResolved}
                onTooltipChange={handleShellTooltipChange}
                onNewShell={shellAvailable && !shellReadOnly ? handleOpenShell : undefined}
                onRegisterTerminate={handleRegisterShellTerminate}
              />
            </ErrorBoundary>
          </div>
        );
      })}

      {/* Tab Body */}
      {!isShellTabId(activeTab) && (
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
                onOpenDrive={(path) => {
                  if (path) openDriveFile(threadId, path, defaults);
                  else openTab(threadId, "drive", defaults);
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

          {activeTab === "outcomes" && isBot && !teamCaptain && (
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

          {activeTab === "drive" && isBot && (
            <CaptainDriveTab
              captainId={threadId}
              initialPath={panelState.focusedDrivePath}
              onInitialPathHandled={() => setFocusedDrivePath(threadId, null, defaults)}
              canEdit={access.canEdit}
            />
          )}

          {activeTab === "automations" && isBot && (
            <div className="min-h-0 flex-1 overflow-y-auto px-3 py-3">
              <CaptainAutomationsPane captainId={threadId} canEdit={access.canEdit} />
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

          {activeDesktopId && (
            <ErrorBoundary resetKeys={[threadId]} title="Couldn't show desktop">
              <DesktopTab
                key={`${threadId}:desktop`}
                threadId={threadId}
                sandboxId={activeDesktopId}
                sandbox={liveSandbox}
                sandboxLoaded={!threadSandboxQuery.isLoading}
                canEdit={access.canEdit}
                onSandboxResolved={(id) => replaceDesktopTab(threadId, activeDesktopId, id, defaults)}
                expanded={desktopExpanded}
                onToggleExpand={
                  presentation === "docked" ? () => setDesktopExpanded((v) => !v) : undefined
                }
              />
            </ErrorBoundary>
          )}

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
      )}
    </SideSheet>
  );
}
