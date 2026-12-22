import * as React from "react";
import {
  isWorkstream,
  WORKSPACE_PANEL_WIDTH_DEFAULT,
  useBotIntegrations,
  useBotPRs,
  useIssueCounts,
  useMachines,
  useProjectPRs,
  useShellStore,
  useTargetGit,
  useTargets,
  useThreadAccess,
  useThreadFolder,
  useThreadPRs,
  useThreadPreviews,
  withStoredFolder,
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
import { CaptainSharedContextTabs } from "./captain-shared-context-tabs";
import { GitDiffDrawer } from "../thread/git-diff-drawer";
import { SubagentSideView } from "../thread/subagent-side-view";
import { collapseSubagentLineages } from "../thread/subagent-view-model";
import { collectThreadTasks } from "../thread/transcript-model";
import { requestFocusTurn } from "../thread/use-focus-turn";
import { useSpawnCrewForIssue } from "./crew-popovers";
import { PanelSandboxTabs } from "./panel-sandbox-tabs";
import { FilesTab } from "./files-tab";
import { FlowsTab } from "./flows-tab";
import { OutcomesTab } from "./outcomes-tab";
import { IssueDetailTab } from "./issue-detail/issue-detail-tab";
import { integrationAttentionCount } from "./integrations-model";
import { IntegrationsTab } from "./integrations-tab";
import { IssuesTab, useBotIdentity } from "./issues-tab";
import { openIssueCountQuery } from "./issues-tab-model";
import { OverviewTab, type PendingNeedsYou } from "./overview-tab";
import type { PanelAddMenuPage } from "./panel-add-menu-model";
import { effectivePullRequestState } from "./pr-stacks-model";
import { PanelPendingSkeleton } from "./panel-pending-skeleton";
import { PanelPRsTab } from "./panel-prs-tab";
import { PanelScrollArea } from "./panel-scroll-area";
import { workspacePanelTabBodyKey } from "./panel-tab-ids";
import { SetupTab } from "./setup-tab";
import { ShellTab } from "./shell-tab";
import { usePanelShell } from "./use-panel-shell";
import { isLegacySideChatId } from "./side-chat-store";
import { SideChatTab } from "./side-chat-tab";
import { SideThreadView } from "./side-thread-view";
import { WorkspacePanelTabBar } from "./workspace-panel-tabbar";
import { useThreadReadOnly } from "../thread/thread-read-only";
import {
  visiblePanelTabs,
  isDesktopTabId,
  isFlowTabId,
  isIssueTabId,
  isPreviewTabId,
  isShellTabId,
  isSideTabId,
  parseDesktopTabId,
  parseFlowTabId,
  parseIssueTabId,
  parsePreviewTabId,
  parseShellTabId,
  parseSideTabId,
  previewTabId,
  useThreadWorkspacePanelState,
  type IssueTabRef,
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
  /** A workstream, known from the route before `thread` loads (TON-345). Defaults to the thread's kind. */
  isWorkstream?: boolean;
  /**
   * The thread's kind is still being confirmed (stale data contradicts the route, TON-345): the
   * body holds a neutral placeholder and no panel data requests start until the detail lands.
   */
  pending?: boolean;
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
  isWorkstream: isWorkstreamProp, pending = false,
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

  const teamCaptain = isWorkstreamProp ?? isWorkstream(thread);
  const defaults = React.useMemo(
    () => ({ isBot, hasProject: Boolean(thread?.projectId), isWorkstream: teamCaptain }),
    [isBot, thread?.projectId, teamCaptain],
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
  const openDesktopTab = useWorkspacePanelStore((s) => s.openDesktopTab);
  const replaceDesktopTab = useWorkspacePanelStore((s) => s.replaceDesktopTab);
  const closeDesktopTab = useWorkspacePanelStore((s) => s.closeDesktopTab);

  /** Expand the panel to fullscreen when viewing a remote desktop from a docked layout. */
  const [desktopExpanded, setDesktopExpanded] = React.useState(false);
  /** Flow (and step) the Flows tab should open on, set from the Overview card. */
  const [flowFocus, setFlowFocus] = React.useState<{ code?: string; step?: string; n: number }>({ n: 0 });
  /** Outcome open in the Outcomes tab's detail view (null = the list). */
  const [outcomeFocus, setOutcomeFocus] = React.useState<string | null>(null);

  const mounted = presence.value !== null;
  // Panel data loads once mounted with a confirmed kind (TON-345: `pending` holds a placeholder).
  const live = mounted && !pending;

  // Badge: one count request (no rows) while the panel is mounted. Bots count only their own issues.
  const issueParams = React.useMemo(() => openIssueCountQuery(threadId, thread, isBot), [threadId, thread, isBot]);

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
    enabled: live && isBot,
  });
  const integrationAttention = integrationAttentionCount(
    integrationsQuery.data?.conversations ?? [],
  );

  const openIssueCount = useIssueCounts(issueParams, { enabled: live }).data?.total ?? 0;
  const threadPreviewsQuery = useThreadPreviews(threadId, { enabled: live });
  const activePreviews = threadPreviewsQuery.data?.previews ?? [];

  const botPRsQuery = useBotPRs(isBot ? threadId : undefined, {
    enabled: live && isBot,
  });
  const threadPRsQuery = useThreadPRs(!isBot ? threadId : undefined, {
    enabled: live && !isBot,
  });
  const projectPRsQuery = useProjectPRs(
    !isBot && thread?.projectId ? thread.projectId : undefined,
    { enabled: live && !isBot && Boolean(thread?.projectId) },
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

  const targetsQuery = useTargets({ enabled: mounted && Boolean(thread?.targetId) });
  const target = targetsQuery.data?.find((t) => t.id === thread?.targetId);
  // Changes, Files and Shell show the folder the server names for a project's thread, as the page does.
  const folder = useThreadFolder(thread, target, thread?.worktreePath || thread?.cwd, mounted);
  const filesFolder = withStoredFolder(folder, filesCwd ?? cwd ?? (thread?.worktreePath || thread?.cwd));
  const gitQuery = useTargetGit(thread?.targetId, folder.cwd, {
    enabled: mounted && Boolean(thread?.targetId && folder.cwd),
  });
  const changedCount = gitQuery.data?.files.length ?? 0;
  const hasCheckout = gitQuery.data?.isRepo === true;
  const access = useThreadAccess(thread);
  const threadReadOnly = useThreadReadOnly();
  const shellReadOnly = threadReadOnly || !access.canEdit;

  // Execution targets + Cloud/Device shell & Desktop capability gating (TON-224, TON-225, TON-246).
  const isCloudThread = Boolean(isCloud || thread?.runOn === "cloud");
  const machinesQuery = useMachines(undefined, { enabled: live });
  const {
    liveSandbox,
    sandboxLoaded,
    deviceOnline,
    deviceLoaded,
    shellAvailable,
    desktopAvailable,
    shellTooltips,
    activatedShellKeys,
    handleOpenShell,
    handleShellSandboxResolved,
    handleShellTooltipChange,
    handleRegisterShellTerminate,
    handleCloseShellTab,
  } = usePanelShell({
    mounted,
    threadId,
    thread,
    isCloudThread,
    canEdit: access.canEdit,
    shellReadOnly,
    activeTab: panelState.activeTab,
    defaults,
    targets: targetsQuery.data,
  });

  // Same count the Overview's Subagents section shows (lineages collapsed).
  const subagentCount = React.useMemo(
    () =>
      collapseSubagentLineages(collectThreadTasks(stream).filter((e) => e.task.kind === "subagent"))
        .length,
    [stream],
  );

  const boundMachine = React.useMemo(() => {
    if (!thread?.targetId) return undefined;
    const machines = machinesQuery.data ?? [];
    if (target?.machineId) {
      return machines.find((m) => m.id === target.machineId);
    }
    return machines.find((m) => m.targetId && m.targetId === thread.targetId);
  }, [thread?.targetId, target, machinesQuery.data]);

  if (!mounted) return null;

  // Bot-only tabs drop out on non-bot threads; workstreams drop Outcomes & Integrations.
  const visibleTabs = visiblePanelTabs(panelState.openTabs, isBot, teamCaptain);
  const activeTab: WorkspacePanelTabId = visibleTabs.includes(panelState.activeTab)
    ? panelState.activeTab
    : "overview";
  const activeIssueId = isIssueTabId(activeTab) ? parseIssueTabId(activeTab) : null;
  const activeSideId = isSideTabId(activeTab) ? parseSideTabId(activeTab) : null;
  const activeFlowId = isFlowTabId(activeTab) ? parseFlowTabId(activeTab) : null;
  const openShellTabs = visibleTabs.filter(isShellTabId);
  const activeDesktopId = isDesktopTabId(activeTab) ? parseDesktopTabId(activeTab) : null;
  const activePreviewId = isPreviewTabId(activeTab) ? parsePreviewTabId(activeTab) : null;
  const activeTabBodyKey = workspacePanelTabBodyKey(activeTab);
  const effectivePresentation: SideSheetPresentation =
    activeDesktopId && desktopExpanded && presentation === "docked"
      ? "fullscreen"
      : presentation;
  const openMenuPage = (id: PanelAddMenuPage) => {
    if (id === "browser") onOpenBrowser?.();
    else if (id === "preview") {
      const latest = activePreviews[0];
      if (latest) openTab(threadId, previewTabId(latest.id), defaults);
    } else if (id === "shell") handleOpenShell();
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
      handleCloseShellTab(tab);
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
        isWorkstream={teamCaptain}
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
        previewCount={activePreviews.length}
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
                mode={parsed.mode}
                sandboxId={parsed.mode === "cloud" && !parsed.pending ? parsed.sandboxId : null}
                sandbox={liveSandbox}
                sandboxLoaded={sandboxLoaded}
                nodeId={parsed.mode === "device" ? parsed.nodeId : undefined}
                deviceOnline={deviceOnline}
                deviceLoaded={deviceLoaded}
                defaultCwd={withStoredFolder(folder, folder.cwd || cwd).cwd}
                instance={parsed.instance}
                active={isCurrent}
                readOnly={shellReadOnly}
                onSandboxResolved={handleShellSandboxResolved}
                onTooltipChange={handleShellTooltipChange}
                onNewShell={parsed.mode === "cloud" && shellAvailable && !shellReadOnly ? handleOpenShell : undefined}
                onRegisterTerminate={handleRegisterShellTerminate}
              />
            </ErrorBoundary>
          </div>
        );
      })}

      {/* Tab Body: a neutral placeholder while the thread's kind is being confirmed (TON-345) */}
      {pending && <PanelPendingSkeleton captain={isBot} />}
      {!pending && !isShellTabId(activeTab) && (
      <ErrorBoundary
        resetKeys={[threadId, activeTabBodyKey]}
        title="Couldn't render panel view"
        description="Something went wrong displaying this tab."
      >
        <div key={activeTabBodyKey} className="ton-tab-enter flex min-h-0 flex-1 flex-col overflow-hidden">
          {activeTab === "overview" && (
            <PanelScrollArea>
              <OverviewTab
                threadId={threadId}
                thread={thread}
                isBot={isBot}
                isWorkstream={teamCaptain}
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
            </PanelScrollArea>
          )}

          {activeTab === "issues" && (
            <PanelScrollArea key={`issues:${threadId}`}>
              <IssuesTab
                threadId={threadId}
                thread={thread}
                isBot={isBot}
                onOpenIssue={handleOpenIssue}
                onNavigateThread={onNavigateThread}
              />
            </PanelScrollArea>
          )}

          {activeTab === "integrations" && isBot && !teamCaptain && (
            <PanelScrollArea>
              <IntegrationsTab
                botId={threadId}
                thread={thread}
                onOpenIssue={handleOpenIssue}
                onNavigateThread={onNavigateThread}
              />
            </PanelScrollArea>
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
              allowCreate={false}
            />
          )}

          {activeTab === "outcomes" && isBot && !teamCaptain && (
            <PanelScrollArea>
              <OutcomesTab
                captainId={threadId}
                focus={outcomeFocus}
                onFocus={setOutcomeFocus}
                onNavigateThread={onNavigateThread}
                onOpenIssue={handleOpenIssue}
              />
            </PanelScrollArea>
          )}

          <CaptainSharedContextTabs
            activeTab={activeTab}
            isBot={isBot}
            captainId={threadId}
            focusedDrivePath={panelState.focusedDrivePath}
            onDrivePathHandled={() => setFocusedDrivePath(threadId, null, defaults)}
            canEdit={access.canEdit}
          />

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
                folder={filesFolder}
                isBot={isBot}
                focusedBotFilePath={panelState.focusedBotFilePath}
                onFocusBotFile={(path) => setFocusedBotFile(threadId, path, defaults)}
                onOpenWorkspaceFile={onOpenWorkspaceFile}
              />
            </div>
          )}

          {activeTab === "setup" && isBot && (
            <PanelScrollArea>
              <SetupTab
                botId={threadId}
                thread={thread}
                onOpenEditDialog={onOpenEditBotDialog}
              />
            </PanelScrollArea>
          )}

          {activeTab === "prs" && (
            <PanelPRsTab
              pullRequests={allPRs}
              isLoading={isBot ? botPRsQuery.isLoading : threadPRsQuery.isLoading && (!thread?.projectId || projectPRsQuery.isLoading)}
              error={isBot ? botPRsQuery.error : threadPRsQuery.error ?? projectPRsQuery.error}
              onRetry={() => {
                if (isBot) void botPRsQuery.refetch();
                else {
                  void threadPRsQuery.refetch();
                  if (thread?.projectId) void projectPRsQuery.refetch();
                }
              }}
            />
          )}

          {activeTab === "changes" &&
            (renderChanges ? (
              renderChanges()
            ) : (
              <GitDiffDrawer
                targetId={thread?.targetId}
                folder={folder}
                expanded
                onClose={() => closeTab(threadId, "changes", defaults)}
              />
            ))}

          <PanelSandboxTabs
            threadId={threadId}
            activeDesktopId={activeDesktopId}
            activePreviewId={activePreviewId}
            liveSandbox={liveSandbox}
            sandboxLoaded={sandboxLoaded}
            canEdit={access.canEdit}
            desktopExpanded={desktopExpanded}
            presentation={presentation}
            onSandboxResolved={(from, id) => replaceDesktopTab(threadId, from, id, defaults)}
            onToggleDesktopExpand={() => setDesktopExpanded((v) => !v)}
            onClosePreview={(id) => closeTab(threadId, previewTabId(id), defaults)}
          />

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
