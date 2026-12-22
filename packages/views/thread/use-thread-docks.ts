import * as React from "react";
import {
  useShellStore,
  useWorkingThreadCount,
  type Thread,
  type ThreadStreamState,
} from "@ton618/core";
import { usePresence, type SideSheetPresentation } from "@ton618/ui";
import { needsAttention } from "../captains/fleet-shared";
import { useOpenThread } from "../entities/open-thread-beside";
import {
  getWorkspacePanelStore,
  useThreadWorkspacePanelState,
  type PendingNeedsYou,
  type WorkspacePanelDefaults,
} from "../workspace-panel";
import { useWorkspacePanelOpenState } from "../workspace-panel/use-workspace-panel-open";
import { activityDockState, type ActivitySummary, type ActivityTab } from "./activity-tray";
import { useCaptainRequests } from "./captain-requests-pill";
import { useIntegrationNeedsYou } from "./integration-needs-you";
import type { DiffChangeStats } from "./thread-metrics";
import { useRequestTrays } from "./use-request-trays";
import type { ThreadWorkspaceTab } from "./workspace-tabs";

export interface UseThreadDocksParams {
  threadId: string | undefined;
  thread: Thread | undefined;
  stream: ThreadStreamState | undefined;
  isBot: boolean;
  panelDefaults: WorkspacePanelDefaults;
  layoutMode: SideSheetPresentation;
  activitySummary: ActivitySummary;
  crew: readonly Thread[] | undefined;
  diffStats: DiffChangeStats;
  setActiveWorkspaceTab: (threadId: string, tab: ThreadWorkspaceTab) => void;
}

export function useThreadDocks({
  threadId,
  thread,
  stream,
  isBot,
  panelDefaults,
  layoutMode,
  activitySummary,
  crew,
  diffStats,
  setActiveWorkspaceTab,
}: UseThreadDocksParams) {
  const openThread = useOpenThread();
  const rightPanel = useShellStore((s) => s.rightPanel);
  const openRightPanel = useShellStore((s) => s.openRightPanel);
  const closeRightPanel = useShellStore((s) => s.closeRightPanel);

  const [pinnedToBottom, setPinnedToBottom] = React.useState(true);
  const scrollToBottomRef = React.useRef<
    ((behavior?: ScrollBehavior) => void) | null
  >(null);

  // The captain's open requests (TON-387): only a click on their pill opens the tray.
  const [requestsOpen, setRequestsOpen] = React.useState(false);

  // Reset per-thread transient UI state cleanly on thread switch so scroll-pin pills never carry
  // stale state or flash between threads.
  React.useLayoutEffect(() => {
    setRequestsOpen(false);
    setPinnedToBottom(true);
  }, [threadId]);

  // Bots remember the panel per bot; ordinary threads share one flag (⌘⇧B mirrors both).
  const workspacePanelOpen = useWorkspacePanelOpenState({
    isBot,
    threadId,
    layoutMode,
  });
  const effectiveWorkspacePanelOpen = workspacePanelOpen.open;
  const setWorkspacePanelOpenState = workspacePanelOpen.setOpen;
  const openWorkspacePanel = React.useCallback(
    () => setWorkspacePanelOpenState(true),
    [setWorkspacePanelOpenState],
  );
  const closeWorkspacePanel = React.useCallback(
    () => setWorkspacePanelOpenState(false),
    [setWorkspacePanelOpenState],
  );
  const handleToggleWorkspacePanel = workspacePanelOpen.toggle;

  const captainRequests = useCaptainRequests(thread?.isCaptain ? threadId : undefined);

  // What the live turn waits for: ApprovalTray > QuestionTray > the captain's requests > PlanTray
  const { questionRouting, ...trays } = useRequestTrays({ threadId, stream, harness: thread?.harness, requestsOpen });
  const {
    activeApproval, activeQuestion, activePlan, activeTrayKind,
    setMinimizedApprovalId, setMinimizedQuestionId, setMinimizedPlanId, setDismissedPlanId,
  } = trays;
  const openCaptainRequests = () => {
    if (activeApproval) setMinimizedApprovalId(activeApproval.approvalId);
    if (activeQuestion) setMinimizedQuestionId(activeQuestion.questionId);
    setRequestsOpen(true);
  };

  const subagentPanel =
    rightPanel?.kind === "subagent" && rightPanel.threadId === threadId
      ? rightPanel
      : null;
  React.useEffect(() => {
    if (!subagentPanel || !threadId) return;
    getWorkspacePanelStore().openSubagent(
      threadId,
      subagentPanel.taskId,
      panelDefaults,
    );
    openWorkspacePanel();
    closeRightPanel();
  }, [
    subagentPanel,
    threadId,
    panelDefaults,
    openWorkspacePanel,
    closeRightPanel,
  ]);

  // Another thread opened from a link on this page (TON-219): a tab in the right pane.
  const threadPanel =
    rightPanel?.kind === "thread" && rightPanel.threadId === threadId ? rightPanel : null;
  React.useEffect(() => {
    if (!threadPanel || !threadId) return;
    getWorkspacePanelStore().openThreadTab(threadId, threadPanel.openThreadId, panelDefaults);
    openWorkspacePanel();
    closeRightPanel();
  }, [threadPanel, threadId, panelDefaults, openWorkspacePanel, closeRightPanel]);

  const activityTab: ActivityTab | null =
    rightPanel?.kind === "tasks" && rightPanel.threadId === threadId
      ? rightPanel.tab
      : null;
  const handleActivityTabChange = React.useCallback(
    (tab: ActivityTab | null) => {
      if (!threadId) return;
      if (tab) openRightPanel({ kind: "tasks", threadId, tab });
      else closeRightPanel();
    },
    [threadId, openRightPanel, closeRightPanel],
  );

  // Close a panel left open for another thread
  React.useEffect(() => {
    const panel = useShellStore.getState().rightPanel;
    if (panel && panel.threadId !== threadId) {
      useShellStore.getState().closeRightPanel();
    }
  }, [threadId]);

  const { visible: activityVisible, pill: hasActivityPill } = activityDockState(activitySummary, activityTab);
  React.useEffect(() => {
    // A stopped or expired last wake-up must not reopen the drawer on the next one.
    if (activityTab && !activityVisible) handleActivityTabChange(null);
  }, [activityTab, activityVisible, handleActivityTabChange]);

  const workspacePanelAttention = React.useMemo(() => {
    if (activeApproval || activeQuestion || activePlan) return true;
    if (isBot) {
      return (crew ?? []).some((t) => needsAttention(t.status));
    }
    return false;
  }, [activeApproval, activeQuestion, activePlan, isBot, crew]);

  const pendingNeedsYou = React.useMemo<PendingNeedsYou | null>(() => {
    if (!threadId) return null;
    if (activeApproval) {
      return {
        kind: "approval",
        label: activeApproval.toolName
          ? `Approval required: ${activeApproval.toolName}`
          : "Approval required",
        onJump: () => {
          setMinimizedApprovalId(null);
          setActiveWorkspaceTab(threadId, { kind: "thread" });
        },
      };
    }
    if (activeQuestion) {
      return {
        kind: "question",
        label:
          activeQuestion.questions[0]?.prompt || "Question waiting for you",
        onJump: () => {
          setMinimizedQuestionId(null);
          setActiveWorkspaceTab(threadId, { kind: "thread" });
        },
      };
    }
    if (activePlan) {
      return {
        kind: "plan",
        label: activePlan.title
          ? `Plan ready: ${activePlan.title}`
          : "Plan ready for review",
        onJump: () => {
          setMinimizedPlanId(null);
          setDismissedPlanId(null);
          setActiveWorkspaceTab(threadId, { kind: "thread" });
        },
      };
    }
    return null;
  }, [
    threadId,
    activeApproval,
    activeQuestion,
    activePlan,
    setActiveWorkspaceTab,
  ]);

  const showJumpToLatest =
    !pinnedToBottom && (stream?.turnOrder.length ?? 0) > 0;

  // Keep the strip (and the pills) mounted through their exit transition within
  // the same thread, but cut exit animations immediately on thread switch so
  // old-thread pills never animate over the newly opened thread.
  const prevThreadForPresenceRef = React.useRef(threadId);
  const switchingThread = prevThreadForPresenceRef.current !== threadId;
  prevThreadForPresenceRef.current = threadId;
  const presenceExitMs = switchingThread ? 0 : undefined;
  const jumpPresence = usePresence(
    showJumpToLatest && !switchingThread ? true : null,
    presenceExitMs,
  );
  const activityPillPresence = usePresence(
    hasActivityPill ? true : null,
    presenceExitMs,
  );

  // Integration chats (Lark) run off the main chat; it only gets this one-line notice.
  const integrationNotice = useIntegrationNeedsYou(
    threadId,
    Boolean(thread?.isCaptain && threadId),
  );
  const openIntegrationNotice = () => {
    if (!threadId || !integrationNotice) return;
    if (integrationNotice.threadId) {
      openThread({ id: integrationNotice.threadId });
      return;
    }
    getWorkspacePanelStore().openTab(threadId, "integrations", panelDefaults);
    openWorkspacePanel();
  };

  // Captain chat with the Overview out of view (panel closed or on another tab): one pill says
  // how many crew are working and opens the Overview.
  const panelTab = useThreadWorkspacePanelState(
    isBot ? threadId : undefined,
    panelDefaults,
  ).activeTab;
  const overviewInView = effectiveWorkspacePanelOpen && panelTab === "overview";
  const workingCrew = useWorkingThreadCount(isBot ? crew : undefined);
  const crewPillPresence = usePresence(
    isBot && !overviewInView && workingCrew > 0 && !switchingThread
      ? workingCrew
      : null,
    presenceExitMs,
  );
  const openCrewOverview = () => {
    if (!threadId) return;
    getWorkspacePanelStore().openTab(threadId, "overview", panelDefaults);
    openWorkspacePanel();
  };

  const showOtherPills = Boolean(
    trays.hasPill ||
      jumpPresence.value ||
      activityPillPresence.value ||
      integrationNotice ||
      (captainRequests?.length && activeTrayKind !== "requests") ||
      crewPillPresence.value,
  );
  const showPillStrip = Boolean(
    (!thread?.isCaptain && diffStats.hasChanges) || showOtherPills,
  );

  return {
    trays,
    pinnedToBottom,
    setPinnedToBottom,
    scrollToBottomRef,
    effectiveWorkspacePanelOpen,
    openWorkspacePanel,
    closeWorkspacePanel,
    handleToggleWorkspacePanel,
    closeRightPanel,
    subagentPanel,
    activeQuestion,
    activityTab,
    activityVisible,
    handleActivityTabChange,
    questionRouting,
    workspacePanelAttention,
    pendingNeedsYou,
    jumpPresence,
    crewPillPresence,
    openCrewOverview,
    integrationNotice,
    captainRequests,
    requestsOpen,
    openCaptainRequests,
    closeCaptainRequests: () => setRequestsOpen(false),
    openIntegrationNotice,
    showOtherPills,
    showPillStrip,
  };
}
