import * as React from "react";
import {
  isWorkstream,
  WORKSPACE_PANEL_WIDTH_DEFAULT,
  isCloudSandboxTerminal,
  useBotIntegrations,
  useBotPRs,
  useCloudConfig,
  useCloudSandbox,
  useIssues,
  useMachines,
  useProjectPRs,
  useShellStore,
  useTargetGit,
  useTargets,
  useThreadAccess,
  useThreadPRs,
  useThreadSandbox,
  type Flow,
  type PullRequestInfo,
  type QuestionBlock,
  type Thread,
  type ThreadStreamState,
} from "@ton618/core";
import {
  ErrorBoundary,
  SideSheet,
  cn,
  usePresence,
  type SideSheetPresentation,
} from "@ton618/ui";
import { CaptainAutomationsPane } from "../automations/captain-automations-pane";
import { CaptainDriveTab } from "../drive";
import { CaptainMemoryTab } from "../memory";
import { GitDiffDrawer } from "../thread/git-diff-drawer";
import { SubagentSideView } from "../thread/subagent-side-view";
import { collapseSubagentLineages } from "../thread/subagent-view-model";
import { collectThreadTasks } from "../thread/transcript-model";
import { requestFocusTurn } from "../thread/use-focus-turn";
import { useSpawnCrewForIssue } from "./crew-popovers";
import { DesktopTab } from "./desktop-tab";
import { isDesktopMenuAvailable } from "./desktop-tab-model";
import { FilesTab } from "./files-tab";
import { FlowsTab } from "./flows-tab";
import { OutcomesTab } from "./outcomes-tab";
import { IssueDetailTab } from "./issue-detail/issue-detail-tab";
import { integrationAttentionCount } from "./integrations-model";
import { IntegrationsTab } from "./integrations-tab";
import { IssuesTab, issueListParamsFor, useBotIdentity } from "./issues-tab";
import { OverviewTab, type PendingNeedsYou } from "./overview-tab";
import type { PanelAddMenuPage } from "./panel-add-menu-model";
import { effectivePullRequestState } from "./pr-stacks-model";
import { PRStacksSection } from "./pr-stacks-section";
import { SetupTab } from "./setup-tab";
import { canOpenCloudShell } from "./shell-model";
import { ShellTab } from "./shell-tab";
import { isLegacySideChatId } from "./side-chat-store";
import { SideChatTab } from "./side-chat-tab";
import { SideThreadView } from "./side-thread-view";
import { WorkspacePanelTabBar } from "./workspace-panel-tabbar";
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

  if (!mounted) return null;

  // Bot-only tabs (Setup, Integrations) drop out when switching from a bot to a non-bot thread.
  const teamCaptain = isWorkstream(thread);
  const visibleTabs = visiblePanelTabs(panelState.openTabs, isBot, teamCaptain);
  const activeTab: WorkspacePanelTabId =
    (isBotOnlyWorkspacePanelTab(panelState.activeTab) && !isBot) ||
    (teamCaptain && panelState.activeTab === "outcomes")
      ? "overview"
      : panelState.activeTab;
  const activeIssueId = isIssueTabId(activeTab) ? parseIssueTabId(activeTab) : null;
  const activeSideId = isSideTabId(activeTab) ? parseSideTabId(activeTab) : null;
  const activeFlowId = isFlowTabId(activeTab) ? parseFlowTabId(activeTab) : null;
  const openShellTabs = visibleTabs.filter(isShellTabId);
  const activeDesktopId = isDesktopTabId(activeTab) ? parseDesktopTabId(activeTab) : null;
  const effectivePresentation: SideSheetPresentation =
    activeDesktopId && desktopExpanded && presentation === "docked"
      ? "fullscreen"
      : presentation;
  const openMenuPage = (id: PanelAddMenuPage) => {
    if (id === "browser") onOpenBrowser?.();
    else if (id === "shell") handleOpenShell();
    else if (id === "desktop") openDesktopTab(threadId, liveSandbox?.id ?? null, defaults);
    else openTab(threadId, id, defaults);
  };
  const handleCloseTab = (tab: WorkspacePanelTabId) => {
    const issueRef = isIssueTabId(tab) ? parseIssueTabId(tab) : null;
    const sideRef = isSideTabId(tab) ? parseSideTabId(tab) : null;
    const flowRef = isFlowTabId(tab) ? parseFlowTabId(tab) : null;
    const shellRef = isShellTabId(tab) ? parseShellTabId(tab) : null;
    const desktopRef = isDesktopTabId(tab) ? parseDesktopTabId(tab) : null;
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
    } else {
      closeTab(threadId, tab, defaults);
    }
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
      <WorkspacePanelTabBar
        threadId={threadId}
        isBot={isBot}
        isFullscreen={isFullscreen}
        presentation={presentation}
        visibleTabs={visibleTabs}
        activeTab={activeTab}
        activeDesktopId={activeDesktopId}
        desktopExpanded={desktopExpanded}
        onToggleDesktopExpanded={() => setDesktopExpanded((v) => !v)}
        openIssueCount={openIssueCount}
        integrationAttention={integrationAttention}
        subagentCount={subagentCount}
        openPRCount={openPRCount}
        changedCount={changedCount}
        hasCheckout={hasCheckout}
        browserAvailable={browserAvailable && Boolean(onOpenBrowser)}
        shellAvailable={shellAvailable}
        desktopAvailable={desktopAvailable}
        shellTooltips={shellTooltips}
        boundMachine={boundMachine}
        onSelectTab={(tab) => setActiveTab(threadId, tab, defaults)}
        onCloseTab={handleCloseTab}
        onIssueTabResolved={handleIssueTabResolved}
        onOpenMenuPage={openMenuPage}
        onNewSideThread={onNewSideThread ? () => onNewSideThread() : undefined}
        onClose={onClose}
      />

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

          {activeTab === "memory" && isBot && (
            <CaptainMemoryTab
              captainId={threadId}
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
