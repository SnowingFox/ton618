import * as React from "react";
import {
  useShellStore,
  useWorkingThreadCount,
  type ApprovalBlock,
  type QuestionBlock,
  type Thread,
  type ThreadStreamState,
} from "@ton618/core";
import { usePresence, type SideSheetPresentation } from "@ton618/ui";
import { needsAttention } from "../captains/fleet-shared";
import { useNavigation } from "../navigation";
import {
  getWorkspacePanelStore,
  useThreadWorkspacePanelState,
  type PendingNeedsYou,
  type WorkspacePanelDefaults,
} from "../workspace-panel";
import { useWorkspacePanelOpenState } from "../workspace-panel/use-workspace-panel-open";
import { activityDockState, type ActivitySummary, type ActivityTab } from "./activity-tray";
import { isPlanStale, resolvePlanDockState } from "./dock-model";
import { useCaptainRequests } from "./captain-requests-pill";
import { useIntegrationNeedsYou } from "./integration-needs-you";
import { useQuestionComposerRouting } from "./question-tray";
import type { DiffChangeStats } from "./thread-metrics";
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
  const nav = useNavigation();
  const rightPanel = useShellStore((s) => s.rightPanel);
  const openRightPanel = useShellStore((s) => s.openRightPanel);
  const closeRightPanel = useShellStore((s) => s.closeRightPanel);

  const [pinnedToBottom, setPinnedToBottom] = React.useState(true);
  const scrollToBottomRef = React.useRef<
    ((behavior?: ScrollBehavior) => void) | null
  >(null);

  // Per-item minimized tracking so new plans/questions/approvals always pop open cleanly
  const [minimizedPlanId, setMinimizedPlanId] = React.useState<string | null>(
    null,
  );
  const [minimizedQuestionId, setMinimizedQuestionId] = React.useState<
    string | null
  >(null);
  const [minimizedApprovalId, setMinimizedApprovalId] = React.useState<
    string | null
  >(null);
  // A plan whose pill was dismissed stays out of the dock until a new plan arrives
  const [dismissedPlanId, setDismissedPlanId] = React.useState<string | null>(null);
  // The captain's open requests (TON-387): only a click on their pill opens the tray.
  const [requestsOpen, setRequestsOpen] = React.useState(false);

  // Reset per-thread transient UI state cleanly on thread switch so trays and
  // scroll-pin pills never carry stale state or flash between threads.
  React.useLayoutEffect(() => {
    setMinimizedPlanId(null);
    setMinimizedQuestionId(null);
    setMinimizedApprovalId(null);
    setDismissedPlanId(null);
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

  // Pending interactive trays from live stream
  const pendingApprovals = React.useMemo<ApprovalBlock[]>(() => {
    if (!stream) return [];
    return Object.values(stream.pendingApprovals).sort((a, b) => a.seq - b.seq);
  }, [stream]);

  const pendingQuestions = React.useMemo<QuestionBlock[]>(() => {
    if (!stream) return [];
    return Object.values(stream.pendingQuestions).sort((a, b) => a.seq - b.seq);
  }, [stream]);

  const activeApproval = pendingApprovals[0] ?? null;
  const activeQuestion = pendingQuestions[0] ?? null;
  // A proposed plan from an earlier turn was never reviewed: no tray or pill
  const activePlan =
    stream?.pendingPlan &&
    stream.pendingPlan.status === "proposed" &&
    !isPlanStale(stream.pendingPlan.turnId, stream.turnOrder)
      ? stream.pendingPlan
      : null;

  const approvalMinimized = Boolean(
    activeApproval && minimizedApprovalId === activeApproval.approvalId,
  );
  const questionMinimized = Boolean(
    activeQuestion && minimizedQuestionId === activeQuestion.questionId,
  );

  const captainRequests = useCaptainRequests(thread?.isCaptain ? threadId : undefined);

  // Priority stack above composer: ApprovalTray > QuestionTray > the captain's requests > PlanTray
  const planDock = resolvePlanDockState(
    activePlan?.planId,
    minimizedPlanId,
    dismissedPlanId,
    Boolean(
      (activeApproval && !approvalMinimized) || (activeQuestion && !questionMinimized) || requestsOpen,
    ),
  );
  const activeTrayKind: "approval" | "question" | "requests" | "plan" | null =
    activeApproval && !approvalMinimized
      ? "approval"
      : activeQuestion && !questionMinimized
        ? "question"
        : requestsOpen
          ? "requests"
          : planDock === "open"
            ? "plan"
            : null;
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

  // A crew thread opened from the captain chat (TON-349): a tab in the captain's right pane.
  const crewPanel =
    rightPanel?.kind === "crew" && rightPanel.threadId === threadId ? rightPanel : null;
  React.useEffect(() => {
    if (!crewPanel || !threadId) return;
    getWorkspacePanelStore().openCrewTab(threadId, crewPanel.crewId, panelDefaults);
    openWorkspacePanel();
    closeRightPanel();
  }, [crewPanel, threadId, panelDefaults, openWorkspacePanel, closeRightPanel]);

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

  const questionRouting = useQuestionComposerRouting(
    threadId,
    activeTrayKind === "question" ? activeQuestion : null,
    thread?.harness,
  );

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

  const hasMinimizedPill =
    (activeApproval && approvalMinimized) ||
    (activeQuestion && questionMinimized) ||
    planDock === "pill" ||
    (activeQuestion && activeTrayKind !== "question");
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
      nav.push(`/threads/${integrationNotice.threadId}`);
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
    hasMinimizedPill ||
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
    pinnedToBottom,
    setPinnedToBottom,
    scrollToBottomRef,
    minimizedPlanId,
    setMinimizedPlanId,
    minimizedQuestionId,
    setMinimizedQuestionId,
    minimizedApprovalId,
    setMinimizedApprovalId,
    setDismissedPlanId,
    effectiveWorkspacePanelOpen,
    openWorkspacePanel,
    closeWorkspacePanel,
    handleToggleWorkspacePanel,
    closeRightPanel,
    subagentPanel,
    pendingApprovals,
    activeApproval,
    activeQuestion,
    activePlan,
    approvalMinimized,
    questionMinimized,
    planDock,
    activeTrayKind,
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
