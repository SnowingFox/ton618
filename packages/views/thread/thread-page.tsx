import * as React from "react";
import { useParams, useSearchParams } from "react-router-dom";
import {
  ArrowDown,
  Check,
  FileDiff,
  FileText,
  FolderTree,
  Globe,
  HelpCircle,
  Lock,
  Pencil,
  Plus,
  ShieldAlert,
  X,
} from "lucide-react";
import {
  EMPTY_ATTACHMENTS,
  EMPTY_STEER_QUEUE,
  isQueuedSendResponse,
  isSteeredTurnResponse,
  isWorkstream,
  useRememberQueuedMessage,
  newId,
  useApi,
  useBotPRs,
  useCaptainCrew,
  useCaptainCrewUsage,
  useWorkspaceWsStatus,
  useCancelSteer,
  useCancelTurn,
  useCompactThread,
  useComposerStore,
  useCreateSideThread,
  useDeleteThread,
  useLoadEarlierTurns,
  useProjects,
  useSendTurn,
  useShellStore,
  useSteerTurn,
  useTargetGit,
  useTargets,
  useThread,
  useThreadSandbox,
  useCloudConfig,
  useCloudSandboxes,
  useThreadInteractionStore,
  useThreadPRs,
  useThreadStream,
  useThreadStreamStore,
  useThreadAccess,
  useUpdateThread,
  useSetThreadUnread,
  useWorkspaceMembers,
  useWorkingThreadCount,
  type ApprovalBlock,
  type Issue,
  type ModelCatalogEntry,
  type PermissionMode,
  type PullRequestInfo,
  type QuestionBlock,
  type TurnAttachment,
  type TurnIntent,
  type TurnRecord,
} from "@ton618/core";
import {
  DotGridLoader,
  ErrorBoundary,
  LarkLogo,
  MarkdownImageResolverProvider,
  Skeleton,
  cn,
  threadImageUrl,
  usePresence,
  toast,
} from "@ton618/ui";
import { useFocusTurn } from "./use-focus-turn";
import { CaptainAvatar } from "../captains/captain-avatar";
import { openEditCaptainDialog } from "../captains/captain-dialog-store";
import { needsAttention } from "../captains/fleet-shared";
import { getThreadStatusMeta } from "../common/format";
import { handleTabActivationKey } from "../common/tab-keys";
import { ComposerCard } from "../composer/composer-card";
import {
  hasLeadingPlanToken,
  stripLeadingPlanToken,
  type ComposerSubmitMeta,
} from "../composer/composer-logic";
import { ThreadEntityResolverProvider } from "../entities";
import {
  extractPullRequestRefsFromBlocks,
  resolvePullRequestRefs,
} from "../git/pr-refs";
import { useNavigation } from "../navigation";
import { TopBar } from "../shell/topbar";
import {
  WorkspacePanel,
  getWorkspacePanelStore,
  useThreadWorkspacePanelState,
  sideChatUploadAttachments,
  type PendingNeedsYou,
} from "../workspace-panel";
import { useWorkspacePanelOpenState } from "../workspace-panel/use-workspace-panel-open";
import { useDraftParam } from "./use-draft-param";
import {
  ActivityPanel,
  ActivityPills,
  DOCK_PILL_CLASS,
  summarizeActivity,
  type ActivityTab,
} from "./activity-tray";
import { ApprovalTray } from "./approval-tray";
import {
  BrowserWorkspaceView,
  browserTabLabel,
  threadBrowserTabs,
  useBrowserWorkspace,
} from "./browser-workspace";
import { ComposerChangesPill } from "./changes-pill";
import { IntegrationNeedsYouPill, useIntegrationNeedsYou } from "./integration-needs-you";
import { CrewWorkingPill } from "./crew-working-pill";
import {
  WorkspaceFileTabView,
  WorkspaceFilesBrowser,
  fileIconForName,
} from "./file-workspace";
import { resolveFilesCwd } from "./workspace-files-state";
import { GitDiffDrawer } from "./git-diff-drawer";
import { isPlanStale, resolvePlanDockState } from "./dock-model";
import { PlanTray } from "./plan-tray";
import { QuestionTray, useQuestionComposerRouting } from "./question-tray";
import {
  STEER_ROW_EXIT_MS,
  STEER_ROW_MIN_VISIBLE_MS,
  SteerQueue,
  acknowledgeSteers,
  findUndeliveredSteers,
  collectDeliveredSteerIds,
  mergeQueuedSteers,
  settleRestoredSteers,
  shouldAutoFlushLocalSteers,
  type QueuedSteer,
} from "./steer-queue";
import { TargetFooterPopover } from "./target-footer-popover";
import { SandboxIdleLine } from "./cloud-transcript-lines";
import { useKeepUnreadWhileOpen } from "./keep-unread";
import { ThreadTopBarActions } from "./thread-actions-menu";
import { ThreadUsagePopover } from "./thread-usage-popover";
import { isOfficialSelection } from "../billing/credits-model";
import { ComposerCreditsNotice } from "../billing/credits-notice";
import { FundingSheet, useFundingGate, type FundingNeed } from "../billing/funding-sheet";
import {
  combineCaptainUsage,
  computeGitChangeStats,
  computeThreadUsageTotals,
} from "./thread-metrics";
import { TranscriptList } from "./transcript-list";
import { isCheckoutPreparing } from "./checkout-status-model";
import { setupEnvironmentView } from "./setup-environment-model";
import { TranscriptSkeleton } from "./transcript-skeleton";
import {
  collectThreadTasks,
  getSubagentDisplayName,
  getTaskTokens,
} from "./transcript-model";
import { useStaleTurn } from "./use-stale-turn";
import { useThreadLayout } from "./use-thread-layout";
import {
  DEFAULT_THREAD_WORKSPACE,
  useThreadWorkspaceStore,
} from "./workspace-tabs";
import { ReadOnlyComposer } from "./read-only-composer";
import { ThreadReadOnlyContext } from "./thread-read-only";
import { ChatRoomContext, QueuedMessages } from "../workstreams/chat-presentation";
import { useWorkstreamChatRoom } from "../workstreams/use-chat-room";

function errorCode(err: unknown): string | undefined {
  if (err && typeof err === "object" && "code" in err) {
    const code = (err as { code?: unknown }).code;
    return typeof code === "string" ? code : undefined;
  }
  return undefined;
}

export interface ThreadPageProps {
  /** True when mounted at `/bots/:threadId` so bot panel defaults apply immediately while loading. */
  isBotRoute?: boolean;
}

export function ThreadPage({
  isBotRoute = false,
}: ThreadPageProps = {}): React.JSX.Element {
  const { threadId } = useParams<{ threadId: string }>();
  const api = useApi();
  const threadQuery = useThread(threadId);
  const captainId = React.useMemo(() => {
    const t = threadQuery.data?.thread;
    if (t?.isCaptain) return t.id;
    if (t?.integrationBotId) return t.integrationBotId;
    if (t?.captainId) return t.captainId;
    return isBotRoute ? threadId : undefined;
  }, [threadQuery.data?.thread, isBotRoute, threadId]);
  // Local image paths (`![shot](/tmp/shot.png)`) load through the thread image endpoint;
  // Captain Drive URLs (`![shot](/api/drive/...)` or `drive://...`) resolve straight to Drive.
  const resolveMarkdownImage = React.useCallback(
    (src: string) => (threadId ? threadImageUrl(api.baseUrl, threadId, src, captainId) : null),
    [api.baseUrl, threadId, captainId],
  );
  // Images that failed while the server was down reload once the workspace socket reconnects
  const wsStatus = useWorkspaceWsStatus();
  const [imageRetryKey, setImageRetryKey] = React.useState(0);
  const lastWsStatusRef = React.useRef(wsStatus);
  React.useEffect(() => {
    const prev = lastWsStatusRef.current;
    lastWsStatusRef.current = wsStatus;
    if (wsStatus === "connected" && prev !== "connected" && prev !== "idle") {
      setImageRetryKey((n) => n + 1);
    }
  }, [wsStatus]);
  return (
    <MarkdownImageResolverProvider resolve={resolveMarkdownImage} retryKey={imageRetryKey}>
      <ThreadPageContent isBotRoute={isBotRoute} />
    </MarkdownImageResolverProvider>
  );
}

function ThreadPageContent({
  isBotRoute,
}: {
  isBotRoute: boolean;
}): React.JSX.Element {
  const { threadId } = useParams<{ threadId: string }>();
  const nav = useNavigation();
  const {
    detail,
    stream,
    wsStatus,
    isLoading,
    isFetching: detailFetching,
    error,
  } = useThreadStream(threadId);
  const {
    loadEarlier,
    loadingEarlier,
    hasMoreTurns,
    totalTurns,
  } = useLoadEarlierTurns(threadId);
  useFocusTurn(threadId, loadEarlier);
  const targetsQuery = useTargets();
  const projectsQuery = useProjects();

  const api = useApi();
  const updateThread = useUpdateThread();
  const deleteThread = useDeleteThread();
  const sendTurn = useSendTurn();
  const rememberQueued = useRememberQueuedMessage();
  const cancelTurn = useCancelTurn();
  const steerTurn = useSteerTurn();
  const cancelSteer = useCancelSteer();
  const compactThread = useCompactThread();
  const createSideThread = useCreateSideThread();
  const fundingGate = useFundingGate();
  const [fundingOpen, setFundingOpen] = React.useState(false);
  const [fundingNeeds, setFundingNeeds] = React.useState<FundingNeed[]>([]);

  const rightPanel = useShellStore((s) => s.rightPanel);
  const openRightPanel = useShellStore((s) => s.openRightPanel);
  const closeRightPanel = useShellStore((s) => s.closeRightPanel);

  // Side views dock beside the transcript, slide over it, or go full screen on phones
  const threadLayout = useThreadLayout();

  // The draft itself is read by ComposerCard (draftKey) so typing never
  // re-renders the page; only the setters are needed here.
  const setDraft = useComposerStore((s) => s.setDraft);
  const clearDraft = useComposerStore((s) => s.clearDraft);
  const harness = useComposerStore((s) => s.harness);
  const setHarness = useComposerStore((s) => s.setHarness);
  const modelKey = useComposerStore((s) => s.modelKey);
  const routeId = useComposerStore((s) => s.routeId);
  const setModel = useComposerStore((s) => s.setModel);
  const effort = useComposerStore((s) => s.effort);
  const setEffort = useComposerStore((s) => s.setEffort);
  const fastMode = useComposerStore((s) => s.fastMode);
  const setFastMode = useComposerStore((s) => s.setFastMode);
  const planMode = useComposerStore((s) => s.planMode);
  const setPlanMode = useComposerStore((s) => s.setPlanMode);
  const permissionMode = useComposerStore((s) => s.permissionMode);
  const setPermissionMode = useComposerStore((s) => s.setPermissionMode);
  const attachments = useComposerStore((s) =>
    threadId
      ? (s.attachmentsByThread[threadId] ?? EMPTY_ATTACHMENTS)
      : EMPTY_ATTACHMENTS,
  );
  const addAttachment = useComposerStore((s) => s.addAttachment);
  const removeAttachment = useComposerStore((s) => s.removeAttachment);
  const clearAttachments = useComposerStore((s) => s.clearAttachments);

  const [editingTitle, setEditingTitle] = React.useState(false);
  const [titleInput, setTitleInput] = React.useState("");
  const [focusedDiffFile, setFocusedDiffFile] = React.useState<string | null>(
    null,
  );
  const [filesInitialDir, setFilesInitialDir] = React.useState<string | null>(
    null,
  );
  const [filesInitialDirNonce, setFilesInitialDirNonce] = React.useState(0);
  const [pinnedToBottom, setPinnedToBottom] = React.useState(true);

  const workspace = useThreadWorkspaceStore((s) =>
    threadId ? (s.byThread[threadId] ?? DEFAULT_THREAD_WORKSPACE) : DEFAULT_THREAD_WORKSPACE,
  );
  const setActiveWorkspaceTab = useThreadWorkspaceStore((s) => s.setActiveTab);
  const openFilesTab = useThreadWorkspaceStore((s) => s.openFilesTab);
  const toggleFilesTab = useThreadWorkspaceStore((s) => s.toggleFilesTab);
  const openChangesTab = useThreadWorkspaceStore((s) => s.openChangesTab);
  const toggleChangesTab = useThreadWorkspaceStore((s) => s.toggleChangesTab);
  const openFileTab = useThreadWorkspaceStore((s) => s.openFileTab);
  const closeWorkspaceTab = useThreadWorkspaceStore((s) => s.closeTab);
  const reconcileBrowserTabs = useThreadWorkspaceStore(
    (s) => s.reconcileBrowserTabs,
  );
  const browserWorkspace = useBrowserWorkspace();
  const browserTabs = React.useMemo(
    () => threadBrowserTabs(browserWorkspace.tabs, threadId),
    [browserWorkspace.tabs, threadId],
  );
  // A tab closed elsewhere (agent `ton browser close`, another window): move off it.
  React.useEffect(() => {
    if (!threadId || !browserWorkspace.loaded) return;
    reconcileBrowserTabs(
      threadId,
      browserTabs.map((t) => t.tabId),
    );
  }, [threadId, browserWorkspace.loaded, browserTabs, reconcileBrowserTabs]);
  const handleOpenBrowserTab = React.useCallback(() => {
    if (!threadId) return;
    void browserWorkspace.open(threadId).then(
      (tab) => {
        if (tab) setActiveWorkspaceTab(threadId, { kind: "browser", tabId: tab.tabId });
      },
      (err: unknown) =>
        toast.error(err instanceof Error ? err.message : String(err)),
    );
  }, [browserWorkspace, setActiveWorkspaceTab, threadId]);
  const handleCloseBrowserTab = React.useCallback(
    (tabId: string) => {
      if (!threadId) return;
      closeWorkspaceTab(threadId, { kind: "browser", tabId });
      void browserWorkspace
        .close(tabId)
        .catch((err: unknown) =>
          toast.error(err instanceof Error ? err.message : String(err)),
        );
    },
    [browserWorkspace, closeWorkspaceTab, threadId],
  );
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

  // Reset per-thread transient UI state cleanly on thread switch so trays and
  // scroll-pin pills never carry stale state or flash between threads.
  React.useLayoutEffect(() => {
    setMinimizedPlanId(null);
    setMinimizedQuestionId(null);
    setMinimizedApprovalId(null);
    setDismissedPlanId(null);
    setPinnedToBottom(true);
  }, [threadId]);

  const thread = detail?.thread;
  // Opening a thread reads it (TON-170): while it is open, any unread mark that shows up (cached
  // or freshly fetched, e.g. set from another device) is cleared, unless the person pressed
  // "Mark as unread" here during this visit; that mark stays until the next open.
  const setThreadUnread = useSetThreadUnread();
  const keepUnread = useKeepUnreadWhileOpen(thread?.id);
  React.useEffect(() => {
    if (!thread?.unread || keepUnread.current || setThreadUnread.isPending) return;
    setThreadUnread.mutate({ id: thread.id, unread: false });
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [thread?.id, thread?.unread]);
  const isBot = Boolean(isBotRoute || thread?.isCaptain);
  // Workstreams (TON-228): a team captain's chat with avatars on every message; a personal
  // captain can opt into the same chat look in its settings.
  const chatRoom = useWorkstreamChatRoom(thread);
  const queuedMessages = detail?.queuedMessages;
  // TON-116: a thread the caller can view but not change is read-only (the server enforces it).
  const access = useThreadAccess(thread);
  const readOnly = Boolean(thread) && !access.canEdit;
  const ownerMembers = useWorkspaceMembers(readOnly ? thread?.workspaceId : undefined, { staleTime: 60_000 });
  const ownerMember = ownerMembers.data?.find((m) => m.userId === thread?.createdByUserId);
  const ownerName = ownerMember ? ownerMember.name?.trim() || ownerMember.email?.split("@")[0] : undefined;
  const panelDefaults = React.useMemo(
    () => ({ isBot, hasProject: Boolean(thread?.projectId) }),
    [isBot, thread?.projectId],
  );

  // Bots remember the panel per bot; ordinary threads share one flag (⌘⇧B mirrors both).
  const workspacePanelOpen = useWorkspacePanelOpenState({
    isBot,
    threadId,
    layoutMode: threadLayout.mode,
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

  const targets = targetsQuery.data ?? [];
  const target = React.useMemo(
    () => targets.find((t) => t.id === thread?.targetId),
    [targets, thread?.targetId],
  );
  // A thread in the cloud runs in a sandbox (TON-204); its virtual target is never listed.
  // Side threads share their parent's sandbox (TON-217).
  const onCloud = thread?.runOn === "cloud";
  const sandboxOwnerId = thread?.parentThreadId || thread?.id;
  const threadSandboxQuery = useThreadSandbox(onCloud ? sandboxOwnerId : undefined);
  // No live sandbox: the newest record says whether it ended (and why) for the quiet idle line.
  const lastSandboxQuery = useCloudSandboxes(
    { threadId: sandboxOwnerId, limit: 1 },
    { enabled: onCloud && Boolean(sandboxOwnerId) && threadSandboxQuery.data === null },
  );
  const idleSandbox = threadSandboxQuery.data ?? lastSandboxQuery.data?.sandboxes[0] ?? null;
  const cloudConfigQuery = useCloudConfig({ enabled: onCloud });
  const projects = projectsQuery.data ?? [];
  const project = React.useMemo(
    () =>
      thread?.projectId
        ? projects.find((p) => p.id === thread.projectId)
        : undefined,
    [projects, thread?.projectId],
  );
  const crewQuery = useCaptainCrew(isBot ? threadId : undefined, {
    enabled: Boolean(isBot && threadId),
    // Keeps the "N crew working" pill current while the Overview (which polls faster) is closed.
    refetchInterval: 10_000,
  });
  const crewUsageQuery = useCaptainCrewUsage(isBot ? threadId : undefined, {
    enabled: Boolean(isBot && threadId),
    refetchInterval: 10_000,
  });
  const botPRsQuery = useBotPRs(isBot ? threadId : undefined, {
    enabled: Boolean(isBot && threadId),
  });
  const threadPRsQuery = useThreadPRs(threadId, {
    enabled: Boolean(threadId && thread?.targetId),
  });
  const threadPRsRef = React.useRef<PullRequestInfo[]>([]);
  const threadPRs = React.useMemo<PullRequestInfo[]>(() => {
    const repoPRs = threadPRsQuery.data?.pullRequests;
    const branchPr = threadPRsQuery.data?.branchPr;
    const seen = new Set<string>();
    const out: PullRequestInfo[] = [];
    if (branchPr) {
      seen.add(branchPr.url.toLowerCase());
      out.push(branchPr);
    }
    if (stream) {
      const blocks = stream.blockOrder
        .map((id) => stream.blocksById[id])
        .filter((b): b is NonNullable<typeof b> => Boolean(b));
      const refs = extractPullRequestRefsFromBlocks(blocks);
      for (const pr of resolvePullRequestRefs(refs, repoPRs)) {
        const key = pr.url.toLowerCase();
        if (seen.has(key)) continue;
        seen.add(key);
        out.push(pr);
      }
    }
    // Same PRs as last time: keep the array, so the entity resolver below doesn't rebuild its
    // maps and re-render every message on each stream event (TON-44).
    const prev = threadPRsRef.current;
    if (prev.length === out.length && prev.every((pr, i) => pr === out[i])) return prev;
    threadPRsRef.current = out;
    return out;
  }, [threadPRsQuery.data, stream]);

  const entityPRs = React.useMemo<PullRequestInfo[]>(() => {
    const seen = new Set<string>();
    const out: PullRequestInfo[] = [];
    const add = (list?: readonly PullRequestInfo[]) => {
      for (const pr of list ?? []) {
        const key = pr.url.toLowerCase();
        if (seen.has(key)) continue;
        seen.add(key);
        out.push(pr);
      }
    };
    add(threadPRs);
    add(threadPRsQuery.data?.pullRequests);
    add(botPRsQuery.data?.pullRequests);
    return out;
  }, [threadPRs, threadPRsQuery.data?.pullRequests, botPRsQuery.data?.pullRequests]);

  // Only inherit project.cwd when the thread runs on the same target as the project;
  // a thread on a cloud machine / remote target must use its own target defaultCwd
  // (e.g. `/workspace`) instead of a local macOS path like `/Users/...`.
  const projectCwdForTarget =
    project?.cwd && (!project.targetId || !thread?.targetId || project.targetId === thread.targetId)
      ? project.cwd
      : undefined;
  const effectiveCwd =
    thread?.worktreePath || thread?.cwd || projectCwdForTarget || target?.defaultCwd;
  // The Files views browse the project's checkout: on a cloud machine shared across projects
  // that is `/workspace/<project>`, never a local path from another target or the bare root.
  const filesCwd = React.useMemo(
    () => resolveFilesCwd({ thread, project, target }),
    [thread, project, target],
  );

  // A sleeping cloud machine has no node to answer git until a turn wakes it.
  const targetReachable = !target?.machineId || target.status === "online";
  const gitQuery = useTargetGit(thread?.targetId, effectiveCwd, {
    enabled: Boolean(thread?.targetId && effectiveCwd) && targetReachable,
  });

  const exitThreadPlanMode = React.useCallback((targetThreadId: string) => {
    const composer = useComposerStore.getState();
    composer.setPlanMode(false);
    const currentDraft = composer.draftsByThread[targetThreadId] ?? "";
    if (hasLeadingPlanToken(currentDraft)) {
      const stripped = stripLeadingPlanToken(currentDraft);
      if (stripped.trim()) composer.setDraft(targetThreadId, stripped);
      else composer.clearDraft(targetThreadId);
    }
  }, []);

  // Sync composer state whenever switching to a different thread (useLayoutEffect
  // so ComposerCard sees the initial planMode on the same commit as threadId and
  // never misinterprets thread switching as an external `/plan` trigger). Also
  // follow server-driven exits from Plan Mode (e.g. approving a plan).
  const lastSyncedThreadRef = React.useRef<string | null>(null);
  const prevServerPlanModeRef = React.useRef<boolean | undefined>(undefined);
  React.useLayoutEffect(() => {
    if (!thread) return;
    if (lastSyncedThreadRef.current !== thread.id) {
      lastSyncedThreadRef.current = thread.id;
      prevServerPlanModeRef.current = thread.planMode;
      const composer = useComposerStore.getState();
      composer.applyFromThread(thread);
      // Clean up a stale bare `/plan ` left in localStorage after a plan was already approved.
      if (!thread.planMode) {
        const currentDraft = composer.draftsByThread[thread.id] ?? "";
        if (
          hasLeadingPlanToken(currentDraft) &&
          stripLeadingPlanToken(currentDraft).trim() === ""
        ) {
          composer.clearDraft(thread.id);
        }
      }
      return;
    }
    const prevPlan = prevServerPlanModeRef.current;
    prevServerPlanModeRef.current = thread.planMode;
    if (prevPlan !== thread.planMode && !thread.planMode) {
      exitThreadPlanMode(thread.id);
    }
  }, [thread, exitThreadPlanMode]);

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

  // Priority stack above composer: ApprovalTray > QuestionTray > PlanTray
  const planDock = resolvePlanDockState(
    activePlan?.planId,
    minimizedPlanId,
    dismissedPlanId,
    Boolean(
      (activeApproval && !approvalMinimized) || (activeQuestion && !questionMinimized),
    ),
  );
  const activeTrayKind: "approval" | "question" | "plan" | null =
    activeApproval && !approvalMinimized
      ? "approval"
      : activeQuestion && !questionMinimized
        ? "question"
        : planDock === "open"
          ? "plan"
          : null;

  // A turn that still looks running while the server explicitly says no live turn
  // exists AND the WS stream has gone quiet for 20s is stale: settle its UI.
  // Never mark stale while `detail.liveActive` is true or events are arriving.
  const rawActiveTurnId = stream?.activeTurnId ?? null;
  const lastSeq = stream?.lastAppliedSeq ?? 0;
  const serverConfirmsLive =
    Boolean(detail?.liveActive) &&
    (!detail?.activeTurnId || detail.activeTurnId === rawActiveTurnId);
  const serverSaysIdle =
    !serverConfirmsLive &&
    (thread?.status === "idle" || thread?.status === "error");
  // Never sets state per event: see useStaleTurn (TON-95).
  const turnIsStale = useStaleTurn({
    activeTurnId: rawActiveTurnId,
    serverSaysIdle,
    lastSeq,
  });
  const activeTurnId = turnIsStale ? null : rawActiveTurnId;
  // Who the live turn acts for (workstreams, TON-228): another member's turn takes no steer.
  const activeTurnOwner = activeTurnId ? stream?.turnsById[activeTurnId]?.senderUserId : undefined;

  const effectiveStatus = turnIsStale
    ? (thread?.status ?? "idle")
    : serverConfirmsLive
      ? stream?.status && stream.status !== "idle"
        ? stream.status
        : "running"
      : (stream?.status ?? thread?.status ?? "idle");
  // First paint of a settled thread: hand the transcript the hydrated stream as a
  // deferred (transition) value, so the route change, header and composer commit at
  // once and mounting a large transcript yields to input. A live thread skips this
  // (steady stream updates would keep restarting the deferred render), and once the
  // transcript has shown, updates pass straight through.
  const deferredStream = React.useDeferredValue(stream);
  const shownTranscriptRef = React.useRef<string | null>(null);
  const firstPaint = shownTranscriptRef.current !== threadId;
  const transcriptStream =
    !firstPaint || stream?.activeTurnId
      ? stream
      : deferredStream?.threadId === threadId
        ? deferredStream
        : undefined;
  React.useEffect(() => {
    if (transcriptStream && threadId) shownTranscriptRef.current = threadId;
  }, [transcriptStream, threadId]);

  // Background work (subagents / shells / monitors) for the tray + side view
  const threadTasks = React.useMemo(
    () => collectThreadTasks(stream, Date.now(), turnIsStale ? rawActiveTurnId : null),
    [stream, turnIsStale, rawActiveTurnId],
  );
  const activitySummary = React.useMemo(
    () => summarizeActivity(threadTasks),
    [threadTasks],
  );
  const hasActiveTasks =
    !turnIsStale &&
    (activitySummary.runningCount > 0 || activitySummary.waitingCount > 0);

  // The server owning a live turn (or running background subagents) wins over status:
  // a Claude turn waiting on background subagents after an intermediate `result` still
  // defaults to steering instead of trying to start a conflicting turn.
  const isStreaming =
    Boolean(detail?.liveActive) ||
    hasActiveTasks ||
    (!turnIsStale &&
      (effectiveStatus === "running" || Boolean(rawActiveTurnId) || serverConfirmsLive));
  const statusMeta = getThreadStatusMeta(effectiveStatus);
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

  // Cross-navigation queued steers
  const steerQueue = useThreadInteractionStore((s) =>
    threadId ? (s.steerQueueByThread[threadId] ?? EMPTY_STEER_QUEUE) : EMPTY_STEER_QUEUE,
  );
  const activityVisible =
    activityTab !== null &&
    (activitySummary.subagents.length > 0 || activitySummary.shells.length > 0);

  const questionRouting = useQuestionComposerRouting(
    threadId,
    activeTrayKind === "question" ? activeQuestion : null,
    thread?.harness,
  );

  const startTitleEdit = () => {
    if (!thread || readOnly) return;
    setTitleInput(thread.title);
    setEditingTitle(true);
  };

  const commitTitleEdit = () => {
    if (!thread) {
      setEditingTitle(false);
      return;
    }
    const next = titleInput.trim();
    setEditingTitle(false);
    if (!next || next === thread.title) return;
    updateThread.mutate(
      { id: thread.id, patch: { title: next } },
      { onError: (err) => toast.error(err.message) },
    );
  };

  const handleSelectModel = (entry: ModelCatalogEntry) => {
    setModel(entry.key, entry.routeId);
    if (thread) {
      updateThread.mutate({
        id: thread.id,
        patch: { modelKey: entry.key, routeId: entry.routeId },
      });
    }
  };

  const handleHarnessChange = (nextHarness: typeof harness) => {
    setHarness(nextHarness);
    if (thread) {
      updateThread.mutate({
        id: thread.id,
        patch: { harness: nextHarness },
      });
    }
  };

  const handleEffortChange = (nextEffort: typeof effort) => {
    setEffort(nextEffort);
    if (thread) {
      updateThread.mutate({
        id: thread.id,
        patch: { effort: nextEffort },
      });
    }
  };

  const handlePlanModeChange = (nextPlanMode: boolean) => {
    setPlanMode(nextPlanMode);
    if (thread) {
      updateThread.mutate({
        id: thread.id,
        patch: { planMode: nextPlanMode },
      });
    }
  };

  const handlePermissionModeChange = (nextMode: PermissionMode) => {
    setPermissionMode(nextMode);
    if (thread) {
      updateThread.mutate({
        id: thread.id,
        patch: { permissionMode: nextMode },
      });
    }
  };

  /** Put text (and images) back into the composer without losing a current draft. */
  const restoreToComposer = React.useCallback(
    (text: string, restoredAttachments?: TurnAttachment[]) => {
      if (!threadId) return;
      useComposerStore.getState().restoreDraft(threadId, text, restoredAttachments);
    },
    [threadId],
  );

  const enqueueLocalPending = React.useCallback(
    (targetThreadId: string, text: string, attachments?: TurnAttachment[]) => {
      const trimmed = text.trim();
      if (!trimmed && (!attachments || attachments.length === 0)) return;
      useThreadInteractionStore.getState().enqueueSteer(targetThreadId, {
        id: newId(),
        text: trimmed,
        attachments: attachments && attachments.length > 0 ? [...attachments] : undefined,
        turnId: activeTurnId,
        baseline: 0,
        status: "queued",
        localOnly: true,
        createdAt: Date.now(),
      });
    },
    [activeTurnId],
  );

  const sendMessage = React.useCallback(
    (
      text: string,
      options: {
        fromComposer: boolean;
        /** For messages that left the composer earlier (queued steers / skills). */
        attachments?: TurnAttachment[];
        planMode?: boolean;
        /** Sent as a command (TON-176: `/outcomes new`). */
        intent?: TurnIntent;
        /** Skip optimistic turn bubble (e.g. flushing an already-visible queued row). */
        skipOptimistic?: boolean;
      } = {
        fromComposer: true,
      },
    ) => {
      if (!threadId) return;
      const targetThreadId = threadId;
      const composer = useComposerStore.getState();

      // Pre-send funding check for Cloud / official model turns.
      const currentTarget = (targetsQuery.data ?? []).find((t) => t.id === detail?.thread.targetId);
      const runsOnCloud = detail?.thread.runOn === "cloud" || Boolean(currentTarget?.machineId);
      const usesOfficialModel = isOfficialSelection(composer.routeId, composer.modelKey);
      if (runsOnCloud || usesOfficialModel) {
        const missing = fundingGate.checkFunding({ runsOnCloud, usesOfficialModel });
        if (missing.length > 0) {
          setFundingNeeds(missing);
          setFundingOpen(true);
          return;
        }
      }
      const baseAttachments = options.fromComposer
        ? (composer.attachmentsByThread[targetThreadId] ?? EMPTY_ATTACHMENTS).filter(
            (a) => a.kind !== "skill",
          )
        : [];
      const extraAttachments = options.attachments ?? [];
      const outgoingAttachments = options.fromComposer
        ? [...baseAttachments, ...extraAttachments]
        : extraAttachments;
      const effectivePlanMode = options.planMode ?? false;

      // Clear composer and paint the user bubble IMMEDIATELY (zero wait on POST /turns).
      if (options.fromComposer) {
        clearDraft(targetThreadId);
        clearAttachments(targetThreadId);
        if (composer.planMode) composer.setPlanMode(false);
      }

      const tempTurnId = options.skipOptimistic ? null : `optimistic-${newId()}`;
      if (tempTurnId) {
        useThreadStreamStore.getState().addOptimisticTurn(targetThreadId, {
          id: tempTurnId,
          threadId: targetThreadId,
          userMessage: text,
          attachments:
            outgoingAttachments.length > 0 ? [...outgoingAttachments] : undefined,
          harness: composer.harness,
          modelKey: composer.modelKey,
          routeId: composer.routeId,
          effort: composer.effort,
          fastMode: composer.fastMode,
          planMode: effectivePlanMode,
          permissionMode: composer.permissionMode,
          intent: options.intent,
          // Workstreams draw the sender's avatar on the optimistic bubble too (TON-228).
          senderUserId: chatRoom?.viewerId,
          status: "running",
          startedAt: new Date().toISOString(),
        });
      }

      sendTurn.mutate(
        {
          threadId: targetThreadId,
          input: {
            message: text,
            attachments:
              outgoingAttachments.length > 0 ? [...outgoingAttachments] : undefined,
            harness: composer.harness,
            modelKey: composer.modelKey,
            routeId: composer.routeId,
            effort: composer.effort,
            fastMode: composer.fastMode,
            planMode: effectivePlanMode,
            permissionMode: composer.permissionMode,
            intent: options.intent,
          },
        },
        {
          onSuccess: (res) => {
            if (isSteeredTurnResponse(res)) {
              if (tempTurnId) {
                useThreadStreamStore
                  .getState()
                  .removeOptimisticTurn(targetThreadId, tempTurnId, res.turnId);
              }
              // The server routed the message into the live turn: show it pending → delivered.
              const trimmed = text.trim();
              if (outgoingAttachments.length > 0) {
                useThreadStreamStore
                  .getState()
                  .rememberSteerAttachments(
                    targetThreadId,
                    [res.steerId, `${res.turnId}:${trimmed}`],
                    [...outgoingAttachments],
                  );
              }
              const turnSteers =
                useThreadStreamStore.getState().threads[targetThreadId]?.turnsById[res.turnId]
                  ?.steers ?? [];
              useThreadInteractionStore.getState().enqueueSteer(targetThreadId, {
                id: newId(),
                text: trimmed,
                attachments:
                  outgoingAttachments.length > 0 ? [...outgoingAttachments] : undefined,
                turnId: res.turnId,
                baseline: turnSteers.filter((s) => s.trim() === trimmed).length,
                steerId: res.steerId,
                status: res.status === "delivered" ? "delivered" : "queued",
                createdAt: Date.now(),
              });
            } else if (isQueuedSendResponse(res)) {
              // A workstream member's message while someone else's turn runs (TON-228): it
              // waits on the server, shown to everyone under the transcript, and runs next.
              if (tempTurnId) {
                useThreadStreamStore.getState().removeOptimisticTurn(targetThreadId, tempTurnId);
              }
              rememberQueued(res.queued);
            } else if (tempTurnId) {
              useThreadStreamStore
                .getState()
                .replaceOptimisticTurn(targetThreadId, tempTurnId, res);
            }
          },
          onError: (err) => {
            if (tempTurnId) {
              useThreadStreamStore
                .getState()
                .removeOptimisticTurn(targetThreadId, tempTurnId);
            }
            // Another member's turn is running (it acts with their models and keys, so it
            // takes no input from us): hold the message and send it once the thread is idle.
            if (errorCode(err) === "turn_owner_only") {
              enqueueLocalPending(
                targetThreadId,
                text,
                outgoingAttachments.length > 0 ? outgoingAttachments : undefined,
              );
              return;
            }
            // A live turn already owns the thread (e.g. older server without SendOrSteer,
            // or a turn finishing up): seamlessly steer into it, or queue locally to
            // auto-merge & send as soon as the slot frees — never toast 409!
            if (errorCode(err) === "turn_already_active") {
              const trimmed = text.trim();
              const queueId = newId();
              const turnId = activeTurnId;
              const baseline = turnId
                ? (
                    useThreadStreamStore.getState().threads[targetThreadId]?.turnsById[turnId]
                      ?.steers ?? []
                  ).filter((s) => s.trim() === trimmed).length
                : 0;
              const att =
                outgoingAttachments.length > 0 ? [...outgoingAttachments] : undefined;
              if (att && turnId) {
                useThreadStreamStore
                  .getState()
                  .rememberSteerAttachments(targetThreadId, [`${turnId}:${trimmed}`], att);
              }
              useThreadInteractionStore.getState().enqueueSteer(targetThreadId, {
                id: queueId,
                text: trimmed,
                attachments: att,
                turnId,
                baseline,
                status: "sending",
                createdAt: Date.now(),
              });
              steerTurn.mutate(
                { threadId: targetThreadId, text: trimmed, attachments: att },
                {
                  onSuccess: (receipt) => {
                    if (att && receipt?.steerId) {
                      useThreadStreamStore
                        .getState()
                        .rememberSteerAttachments(
                          targetThreadId,
                          [receipt.steerId, `${receipt.turnId ?? turnId ?? ""}:${trimmed}`],
                          att,
                        );
                    }
                    useThreadInteractionStore.getState().updateSteer(targetThreadId, queueId, {
                      status: receipt?.status === "delivered" ? "delivered" : "queued",
                      steerId: receipt?.steerId,
                      turnId: receipt?.turnId ?? turnId,
                    });
                  },
                  onError: (steerErr) => {
                    // Turn is closing/draining its stdin: keep it queued locally so it
                    // auto-merges with any other queued messages and sends once idle.
                    if (
                      errorCode(steerErr) === "no_active_turn" ||
                      errorCode(steerErr) === "turn_owner_only" ||
                      /stdin closed|broken pipe|turn input channel closed|already cancelled/i.test(
                        steerErr.message,
                      )
                    ) {
                      useThreadInteractionStore.getState().updateSteer(targetThreadId, queueId, {
                        status: "queued",
                        localOnly: true,
                      });
                      return;
                    }
                    useThreadInteractionStore.getState().removeSteer(targetThreadId, queueId);
                    restoreToComposer(text, att);
                    toast.error(steerErr.message);
                  },
                },
              );
              return;
            }
            restoreToComposer(
              text,
              outgoingAttachments.length > 0 ? outgoingAttachments : undefined,
            );
            toast.error(err.message);
          },
        },
      );
    },
    [
      threadId,
      activeTurnId,
      sendTurn,
      steerTurn,
      clearDraft,
      clearAttachments,
      restoreToComposer,
      enqueueLocalPending,
      rememberQueued,
      chatRoom?.viewerId,
    ],
  );

  const handleSend = (text: string, meta?: ComposerSubmitMeta) => {
    if (questionRouting.answerAsOther && questionRouting.submitText(text)) {
      if (threadId) clearDraft(threadId);
      return;
    }
    const skillAttachments: TurnAttachment[] = (meta?.skills ?? []).map((sk) => ({
      id: `skill:${sk.name}`,
      kind: "skill",
      name: sk.name,
      path: sk.path,
    }));
    sendMessage(text, {
      fromComposer: true,
      planMode: meta?.planMode ?? false,
      intent: meta?.intent,
      attachments: skillAttachments,
    });
  };

  const updateQueued = React.useCallback(
    (id: string, patch: Partial<QueuedSteer>) => {
      if (!threadId) return;
      useThreadInteractionStore.getState().updateSteer(threadId, id, patch);
    },
    [threadId],
  );
  /** Start a row's exit animation; the cleanup effect below removes it. */
  const dismissQueued = React.useCallback(
    (id: string) => updateQueued(id, { acknowledgedAt: Date.now(), busy: false }),
    [updateQueued],
  );

  const handleSteer = (
    text: string,
    meta?: ComposerSubmitMeta,
    options?: { fromComposer?: boolean; attachments?: TurnAttachment[] },
  ) => {
    if (!threadId) return;
    const targetThreadId = threadId;
    const trimmed = text.trim();
    const fromComposer = options?.fromComposer ?? true;
    const composer = useComposerStore.getState();
    const baseAttachments = fromComposer
      ? (composer.attachmentsByThread[threadId] ?? EMPTY_ATTACHMENTS).filter(
          (a) => a.kind !== "skill",
        )
      : (options?.attachments ?? []);
    const skillAttachments: TurnAttachment[] = (meta?.skills ?? []).map((sk) => ({
      id: `skill:${sk.name}`,
      kind: "skill",
      name: sk.name,
      path: sk.path,
    }));
    const combinedAttachments = [...baseAttachments, ...skillAttachments];
    const steerAttachments =
      combinedAttachments.length > 0 ? combinedAttachments : undefined;
    if (!trimmed && !steerAttachments) return;
    if (
      fromComposer &&
      trimmed &&
      questionRouting.answerAsOther &&
      questionRouting.submitText(trimmed)
    ) {
      clearDraft(targetThreadId);
      return;
    }
    if (fromComposer) {
      clearDraft(targetThreadId);
      if (steerAttachments) clearAttachments(targetThreadId);
      if (composer.planMode) composer.setPlanMode(false);
    }

    // A workstream (TON-228): another member's turn takes no steer from you, so the message goes
    // through the send route, which steers your own live turn or queues it on the server where
    // every member sees it.
    if (chatRoom && activeTurnOwner && chatRoom.viewerId && activeTurnOwner !== chatRoom.viewerId) {
      sendMessage(trimmed, { fromComposer: false, attachments: steerAttachments, intent: meta?.intent, skipOptimistic: true });
      return;
    }

    // If messages are already held locally waiting for a draining turn to settle,
    // append here so all pending messages merge into ONE combined turn.
    const existingLocal = (
      useThreadInteractionStore.getState().steerQueueByThread[targetThreadId] ?? []
    ).some((q) => q.localOnly && q.acknowledgedAt === undefined);
    if (existingLocal) {
      enqueueLocalPending(targetThreadId, trimmed, steerAttachments);
      return;
    }

    const turnId = activeTurnId;
    const baseline = turnId
      ? (stream?.turnsById[turnId]?.steers ?? []).filter(
          (s) => s.trim() === trimmed,
        ).length
      : 0;
    const id = newId();
    if (steerAttachments && turnId) {
      useThreadStreamStore
        .getState()
        .rememberSteerAttachments(
          targetThreadId,
          [`${turnId}:${trimmed}`],
          steerAttachments,
        );
    }
    useThreadInteractionStore.getState().enqueueSteer(targetThreadId, {
      id,
      text: trimmed,
      attachments: steerAttachments,
      turnId,
      baseline,
      status: "sending",
      createdAt: Date.now(),
    });
    steerTurn.mutate(
      { threadId: targetThreadId, text: trimmed, attachments: steerAttachments, intent: meta?.intent },
      {
        onSuccess: (receipt) => {
          if (steerAttachments && receipt?.steerId) {
            useThreadStreamStore
              .getState()
              .rememberSteerAttachments(
                targetThreadId,
                [receipt.steerId, `${receipt.turnId ?? turnId ?? ""}:${trimmed}`],
                steerAttachments,
              );
          }
          useThreadInteractionStore.getState().updateSteer(targetThreadId, id, {
            status: receipt?.status === "delivered" ? "delivered" : "queued",
            steerId: receipt?.steerId,
            turnId: receipt?.turnId ?? turnId,
          });
        },
        onError: (err) => {
          if (errorCode(err) === "turn_owner_only") {
            // Another member's turn: hold the row locally; it sends once the thread is idle.
            useThreadInteractionStore.getState().updateSteer(targetThreadId, id, {
              status: "queued",
              localOnly: true,
              steerId: undefined,
            });
            return;
          }
          if (
            errorCode(err) === "no_active_turn" ||
            /stdin closed|broken pipe|turn input channel closed|already cancelled/i.test(
              err.message,
            )
          ) {
            // Turn finished or closed stdin meanwhile: keep the exact same row in place as
            // localOnly (zero collapse/remount flicker) and attempt one in-place flush.
            useThreadInteractionStore.getState().updateSteer(targetThreadId, id, {
              status: "queued",
              localOnly: true,
              steerId: undefined,
            });
            flushLocalQueued(targetThreadId);
            return;
          }
          useThreadInteractionStore.getState().removeSteer(targetThreadId, id);
          restoreToComposer(trimmed, steerAttachments);
          toast.error(err.message);
        },
      },
    );
  };

  // Flush all locally-queued messages as ONE combined message once the thread settles.
  // Rows stay mounted in place (`busy: true`) while the request is in flight so the
  // Next step bar never collapses/remounts and no optimistic turn flashes or jumps.
  const localFlushInFlightRef = React.useRef(false);
  const [localFlushBackoffMs, setLocalFlushBackoffMs] = React.useState(0);
  const flushLocalQueued = React.useCallback(
    (targetThreadId: string, opts?: { manual?: boolean }) => {
      if (localFlushInFlightRef.current) return;
      const queue =
        useThreadInteractionStore.getState().steerQueueByThread[targetThreadId] ?? [];
      // Rows queued before this page showed the thread are only sent on an explicit
      // "Send now"; otherwise they are settled against the server first (TON-129).
      const pending = queue.filter(
        (q) =>
          q.localOnly &&
          q.acknowledgedAt === undefined &&
          !q.busy &&
          (opts?.manual || !q.restored),
      );
      if (pending.length === 0) return;
      localFlushInFlightRef.current = true;
      const merged = mergeQueuedSteers(pending);
      const pendingIds = new Set(pending.map((p) => p.id));
      useThreadInteractionStore.getState().setSteerQueue(targetThreadId, (prev) =>
        prev.map((q) => (pendingIds.has(q.id) ? { ...q, busy: true } : q)),
      );

      const composer = useComposerStore.getState();
      sendTurn.mutate(
        {
          threadId: targetThreadId,
          input: {
            message: merged.text,
            attachments:
              merged.attachments && merged.attachments.length > 0
                ? merged.attachments
                : undefined,
            harness: composer.harness,
            modelKey: composer.modelKey,
            routeId: composer.routeId,
            effort: composer.effort,
            fastMode: composer.fastMode,
            planMode: false,
            permissionMode: composer.permissionMode,
          },
        },
        {
          onSuccess: (res) => {
            localFlushInFlightRef.current = false;
            setLocalFlushBackoffMs(0);
            if (isSteeredTurnResponse(res)) {
              // Server routed the message into the live turn: promote the primary row
              // in place (same React key → zero collapse/remount flicker).
              const primaryId = pending[0]!.id;
              const extraIds = new Set(pending.slice(1).map((p) => p.id));
              const trimmed = merged.text.trim();
              if (merged.attachments && merged.attachments.length > 0) {
                useThreadStreamStore
                  .getState()
                  .rememberSteerAttachments(
                    targetThreadId,
                    [res.steerId, `${res.turnId}:${trimmed}`],
                    [...merged.attachments],
                  );
              }
              const turnSteers =
                useThreadStreamStore.getState().threads[targetThreadId]?.turnsById[res.turnId]
                  ?.steers ?? [];
              useThreadInteractionStore.getState().setSteerQueue(targetThreadId, (prev) =>
                prev
                  .filter((q) => !extraIds.has(q.id))
                  .map((q) =>
                    q.id === primaryId
                      ? {
                          ...q,
                          text: trimmed,
                          attachments: merged.attachments,
                          turnId: res.turnId,
                          baseline: turnSteers.filter((s) => s.trim() === trimmed).length,
                          steerId: res.steerId,
                          status: res.status === "delivered" ? "delivered" : "queued",
                          localOnly: undefined,
                          busy: false,
                        }
                      : q,
                  ),
              );
              return;
            }
            // Started a new turn: clear the flushed local rows now that the turn exists.
            useThreadInteractionStore.getState().setSteerQueue(targetThreadId, (prev) =>
              prev.filter((q) => !pendingIds.has(q.id)),
            );
          },
          onError: (err) => {
            localFlushInFlightRef.current = false;
            if (errorCode(err) === "turn_already_active" || errorCode(err) === "turn_owner_only") {
              // Live turn is still tearing down or closed its stdin: keep the exact same
              // rows quietly in place and wait until idle (or bounded backoff if idle).
              useThreadInteractionStore.getState().setSteerQueue(targetThreadId, (prev) =>
                prev.map((q) =>
                  pendingIds.has(q.id) ? { ...q, busy: false, localOnly: true } : q,
                ),
              );
              setLocalFlushBackoffMs((prev) =>
                prev === 0 ? 1200 : Math.min(prev * 2, 8000),
              );
              if (opts?.manual) {
                toast.message("Waiting for the running turn to settle before sending");
              }
              return;
            }
            useThreadInteractionStore.getState().setSteerQueue(targetThreadId, (prev) =>
              prev.filter((q) => !pendingIds.has(q.id)),
            );
            restoreToComposer(merged.text, merged.attachments);
            toast.error(err.message);
          },
        },
      );
    },
    [sendTurn, restoreToComposer],
  );

  // Reset retry backoff whenever streaming state or thread changes.
  React.useEffect(() => {
    setLocalFlushBackoffMs(0);
  }, [threadId, isStreaming]);

  // Queued steers persist across reloads; until this thread's detail and stream have
  // loaded, "no active turn" only means "not loaded yet", so hold the queue.
  const steerStateReady = Boolean(detail && stream);
  const liveActiveTurnId =
    detail?.liveActive && detail.activeTurnId ? detail.activeTurnId : null;

  React.useEffect(() => {
    if (!threadId) return;
    if (!shouldAutoFlushLocalSteers(steerQueue, { ready: steerStateReady, isStreaming })) {
      return;
    }
    const delayMs = localFlushBackoffMs > 0 ? localFlushBackoffMs : 150;
    const timer = window.setTimeout(() => flushLocalQueued(threadId), delayMs);
    return () => window.clearTimeout(timer);
  }, [threadId, steerStateReady, steerQueue, isStreaming, localFlushBackoffMs, flushLocalQueued]);

  // Delivered once the stream shows the steer on its turn (turn_steered, including mergedSteerIds)
  React.useEffect(() => {
    if (!threadId || steerQueue.length === 0) return;
    const next = acknowledgeSteers(
      steerQueue,
      (turnId) => stream?.turnsById[turnId]?.steers,
      Date.now(),
      collectDeliveredSteerIds(stream),
    );
    if (next) {
      useThreadInteractionStore.getState().setSteerQueue(threadId, next);
    }
  }, [threadId, stream, steerQueue]);

  // Queued messages restored from storage are never sent on their own (TON-129): another tab
  // or browser may have rewound the conversation or consumed them meanwhile. Once the server
  // detail is in (not a disk snapshot), drop the ones whose turn is gone and put the rest
  // back in the composer, unless the server says their turn is still live.
  React.useLayoutEffect(() => {
    if (threadId) useThreadInteractionStore.getState().markSteersRestored(threadId);
  }, [threadId]);
  const serverDetailLoaded = Boolean(
    detail && stream && !stream.hydratedFromSnapshot && !detailFetching,
  );
  React.useEffect(() => {
    if (!threadId || !serverDetailLoaded || !detail) return;
    const interactions = useThreadInteractionStore.getState();
    let queue = interactions.steerQueueByThread[threadId] ?? [];
    if (!queue.some((q) => q.restored && q.acknowledgedAt === undefined)) return;
    // Settle what the stream already shows as delivered first (effect order independent).
    const fresh = useThreadStreamStore.getState().threads[threadId];
    const acked = acknowledgeSteers(
      queue,
      (turnId) => fresh?.turnsById[turnId]?.steers,
      Date.now(),
      collectDeliveredSteerIds(fresh),
    );
    if (acked) {
      interactions.setSteerQueue(threadId, acked);
      queue = acked;
    }
    const known = new Set((detail.turns ?? []).map((t) => t.id));
    const streamTurns = fresh?.turnsById ?? {};
    const oldestIndex = detail.oldestTurnIndex ?? 1;
    const { drop, toComposer } = settleRestoredSteers(queue, {
      liveActiveTurnId,
      turnExists: (turnId) => {
        if (known.has(turnId) || turnId in streamTurns) return true;
        // The detail only holds the newest turns: a turn older than its window may still
        // exist, so only a thread with no older history proves the turn is gone.
        return Boolean(detail.hasMoreTurns) && oldestIndex > 1;
      },
    });
    if (drop.length === 0 && toComposer.length === 0) return;
    const settledIds = new Set([...drop, ...toComposer].map((q) => q.id));
    useThreadInteractionStore
      .getState()
      .setSteerQueue(threadId, (prev) => prev.filter((q) => !settledIds.has(q.id)));
    if (toComposer.length > 0) {
      const merged = mergeQueuedSteers(toComposer);
      restoreToComposer(merged.text, merged.attachments);
      toast.message("Unsent message moved back to the composer");
    }
  }, [threadId, serverDetailLoaded, detail, liveActiveTurnId, steerQueue, restoreToComposer]);

  // When a turn ends without consuming queued steers, combine them and send together
  // (or restore to composer if the turn was explicitly cancelled).
  React.useEffect(() => {
    if (!threadId || !steerStateReady) return;
    const undelivered = findUndeliveredSteers(steerQueue, activeTurnId, liveActiveTurnId);
    if (undelivered.length === 0) return;
    const timer = window.setTimeout(() => {
      const currentQueue =
        useThreadInteractionStore.getState().steerQueueByThread[threadId] ?? [];
      const still = findUndeliveredSteers(currentQueue, activeTurnId, liveActiveTurnId);
      if (still.length === 0) return;
      const stillIds = new Set(still.map((s) => s.id));
      useThreadInteractionStore.getState().setSteerQueue(threadId, (queue) =>
        queue.filter((q) => !stillIds.has(q.id)),
      );
      const merged = mergeQueuedSteers(still);
      const lastTurnId = still[still.length - 1]?.turnId;
      const lastTurnStatus = lastTurnId
        ? useThreadStreamStore.getState().threads[threadId]?.turnsById[lastTurnId]?.status
        : undefined;
      if (lastTurnStatus === "cancelled") {
        restoreToComposer(merged.text, merged.attachments);
        toast.message("Turn stopped — queued messages moved back to composer");
      } else {
        sendMessage(merged.text, {
          fromComposer: false,
          attachments: merged.attachments,
          skipOptimistic: true,
        });
      }
    }, 1200);
    return () => window.clearTimeout(timer);
  }, [
    threadId,
    steerStateReady,
    steerQueue,
    activeTurnId,
    liveActiveTurnId,
    restoreToComposer,
    sendMessage,
  ]);

  // Leaving rows: keep them visible briefly, then let them collapse out
  React.useEffect(() => {
    if (!threadId) return;
    const leaving = steerQueue.filter((item) => item.acknowledgedAt !== undefined);
    if (leaving.length === 0) return;
    const timers = leaving.map((item) =>
      window.setTimeout(
        () => useThreadInteractionStore.getState().removeSteer(threadId, item.id),
        Math.max(
          STEER_ROW_EXIT_MS + 20,
          STEER_ROW_MIN_VISIBLE_MS - (Date.now() - item.createdAt),
        ),
      ),
    );
    return () => timers.forEach((t) => window.clearTimeout(t));
  }, [threadId, steerQueue]);

  /** Withdraw a queued steer (locally or on the server); resolves false if already consumed. */
  const withdrawSteer = React.useCallback(
    (item: QueuedSteer, onDone: (ok: boolean) => void) => {
      if (!threadId) {
        onDone(false);
        return;
      }
      if (item.localOnly || !item.steerId) {
        onDone(true);
        return;
      }
      updateQueued(item.id, { busy: true });
      cancelSteer.mutate(
        { threadId, steerId: item.steerId },
        {
          onSuccess: () => onDone(true),
          onError: (err) => {
            updateQueued(item.id, { busy: false });
            toast.error(
              errorCode(err) === "steer_not_found" ||
                errorCode(err) === "steer_delivered" ||
                errorCode(err) === "already_delivered"
                ? "Already delivered to the agent"
                : err.message,
            );
            onDone(false);
          },
        },
      );
    },
    [threadId, cancelSteer, updateQueued],
  );

  const handleEditQueued = (item: QueuedSteer) =>
    withdrawSteer(item, (ok) => {
      if (!ok) return;
      dismissQueued(item.id);
      restoreToComposer(item.text, item.attachments);
    });

  const handleRemoveQueued = (item: QueuedSteer) =>
    withdrawSteer(item, (ok) => {
      if (ok) dismissQueued(item.id);
    });

  // Never cancel/kill the running turn or its subagents when clicking ↑:
  // merge & flush locally-queued rows, or cleanly cancel-then-remerge multiple server-queued steers.
  const handleSendNowQueued = async (item: QueuedSteer) => {
    if (!threadId) return;
    if (item.localOnly) {
      flushLocalQueued(threadId, { manual: true });
      return;
    }
    const queuedOnServer = steerQueue.filter(
      (q) => !q.localOnly && q.acknowledgedAt === undefined && q.status === "queued" && q.steerId,
    );
    if (queuedOnServer.length > 1) {
      for (const q of queuedOnServer) updateQueued(q.id, { busy: true });
      const results = await Promise.allSettled(
        queuedOnServer.map((q) =>
          cancelSteer.mutateAsync({ threadId, steerId: q.steerId! }),
        ),
      );
      const alreadyDelivered = results.some(
        (r) =>
          r.status === "rejected" &&
          (errorCode(r.reason) === "already_delivered" ||
            errorCode(r.reason) === "steer_delivered"),
      );
      if (alreadyDelivered) {
        for (const q of queuedOnServer) updateQueued(q.id, { busy: false });
        toast.message("Already delivered to the agent");
        return;
      }
      const merged = mergeQueuedSteers(queuedOnServer);
      for (const q of queuedOnServer) dismissQueued(q.id);
      handleSteer(merged.text, undefined, {
        fromComposer: false,
        attachments: merged.attachments,
      });
      return;
    }
    toast.message("Queued — the agent reads it at its next step");
  };

  const handleCancel = () => {
    if (!threadId) return;
    cancelTurn.mutate(threadId, {
      onError: (err) => toast.error(err.message),
    });
  };

  const handleCompact = () => {
    if (!threadId) return;
    compactThread.mutate(threadId, {
      onSuccess: () => toast.success("Compacted thread context"),
      onError: (err) => toast.error(err.message),
    });
  };

  // `/side <question>` (or its `/btw` alias), the panel's "New side thread": open a side thread
  // (TON-163) in a panel tab, with the question as its first message. A side thread's own
  // composer also lands here, so `/side` inside one opens a sibling.
  const creatingSideRef = React.useRef(false);
  const handleSide = React.useCallback(
    (question?: string, fromMainComposer = true) => {
      if (!threadId || creatingSideRef.current) return;
      const trimmed = (question ?? "").trim();
      // Images pasted into the main composer go with the side question, not the next turn.
      const sideAttachments = fromMainComposer && trimmed ? sideChatUploadAttachments(attachments) : [];
      creatingSideRef.current = true;
      if (fromMainComposer && trimmed) {
        clearDraft(threadId);
        for (const att of sideAttachments) removeAttachment(att.id, threadId);
      }
      openWorkspacePanel();
      createSideThread.mutate(
        {
          threadId,
          input: {
            message: trimmed || undefined,
            attachments: sideAttachments.length > 0 ? sideAttachments : undefined,
          },
        },
        {
          onSuccess: (side) => {
            creatingSideRef.current = false;
            if (trimmed || sideAttachments.length > 0) {
              // The question shows at once while the detail loads (optimistic, CLAUDE.md).
              useThreadStreamStore.getState().addOptimisticTurn(side.id, {
                id: `optimistic-${newId()}`,
                threadId: side.id,
                userMessage: trimmed,
                attachments: sideAttachments.length > 0 ? sideAttachments : undefined,
                harness: side.harness,
                modelKey: side.modelKey,
                routeId: side.routeId,
                effort: side.effort,
                planMode: false,
                status: "running",
                startedAt: new Date().toISOString(),
              });
            }
            getWorkspacePanelStore().openSideTab(threadId, side.id, panelDefaults);
          },
          onError: (err) => {
            creatingSideRef.current = false;
            if (fromMainComposer && trimmed) {
              restoreToComposer(`/side ${trimmed}`, sideAttachments.length > 0 ? sideAttachments : undefined);
            }
            toast.error(`Couldn't open a side thread: ${err.message}`);
          },
        },
      );
    },
    [threadId, panelDefaults, openWorkspacePanel, clearDraft, attachments, removeAttachment, createSideThread, restoreToComposer],
  );

  const handleOpenDiff = React.useCallback(
    (filePath?: string) => {
      if (!threadId) return;
      if (filePath) setFocusedDiffFile(filePath);
      if (useShellStore.getState().rightPanel?.kind === "subagent") {
        closeRightPanel();
      }
      openChangesTab(threadId);
    },
    [threadId, closeRightPanel, openChangesTab],
  );

  const handleToggleDiff = () => {
    if (!threadId) return;
    if (subagentPanel) {
      closeRightPanel();
      openChangesTab(threadId);
      return;
    }
    toggleChangesTab(threadId);
  };

  const handleToggleFileTree = () => {
    if (!threadId) return;
    if (subagentPanel) {
      closeRightPanel();
    }
    toggleFilesTab(threadId);
  };

  const handleSelectIssue = React.useCallback(
    (issue: Issue) => {
      if (!threadId) return;
      getWorkspacePanelStore().openIssueTab(threadId, issue.id, panelDefaults);
      openWorkspacePanel();
    },
    [threadId, panelDefaults, openWorkspacePanel],
  );

  // Deep link: /bots/:id?issue=TON-3 (the issue tab's "Copy link") opens that issue tab once.
  // The code is resolved to the issue id first so the tab dedupes with list clicks (which
  // open `issue:<id>`); if the lookup fails the tab opens by the raw code. The param is
  // cleared only after the lookup settles: clearing re-runs this effect, whose cleanup
  // aborts an in-flight lookup (also on thread switch, so no tab opens on the wrong bot).
  const [searchParams, setSearchParams] = useSearchParams();
  const issueParam = searchParams.get("issue");

  // `?draft=<text>` (e.g. an outcome's "Edit in chat") seeds this thread's composer once.
  useDraftParam(threadId, searchParams, setSearchParams);
  React.useEffect(() => {
    if (!threadId || !issueParam) return;
    const ref = issueParam.trim();
    const clearParam = () =>
      setSearchParams(
        (prev) => {
          const next = new URLSearchParams(prev);
          next.delete("issue");
          return next;
        },
        { replace: true },
      );
    if (!ref) {
      clearParam();
      return;
    }
    const controller = new AbortController();
    api
      .getIssue(ref, controller.signal)
      .then(
        (detail) => ({ id: detail.issue.id, code: detail.issue.code }),
        () => ref,
      )
      .then((resolved) => {
        if (controller.signal.aborted) return;
        getWorkspacePanelStore().openIssueTab(threadId, resolved, panelDefaults);
        openWorkspacePanel();
        clearParam();
      });
    return () => controller.abort();
  }, [api, threadId, issueParam, panelDefaults, openWorkspacePanel, setSearchParams]);

  const handleOpenFile = React.useCallback(
    (rawPath: string, opts?: { isDir?: boolean }) => {
      if (!threadId) return;
      let clean = rawPath
        .trim()
        .replace(/^file:\/\//i, "")
        .replace(/\\/g, "/");
      const botHome = thread?.botHome?.replace(/\/+$/, "");
      if (isBot && !opts?.isDir) {
        let botRel: string | null = null;
        if (botHome && clean.startsWith(`${botHome}/`)) {
          botRel = clean.slice(botHome.length + 1);
        } else {
          const stripped = clean.replace(/^\.\/+/, "");
          if (
            /^(?:SOUL\.md|CREW\.md|NOTES\.md|MEMORY\.md|AGENTS\.md|CLAUDE\.md|(?:memory|reports|renders)\/.+)$/i.test(
              stripped,
            )
          ) {
            botRel = stripped;
          }
        }
        if (botRel) {
          getWorkspacePanelStore().openBotFile(threadId, botRel, panelDefaults);
          openWorkspacePanel();
          return;
        }
      }
      const filesRoot = filesCwd?.replace(/\/+$/, "");
      const cwdRoot = effectiveCwd?.replace(/\/+$/, "");
      if (filesRoot && clean.startsWith(`${filesRoot}/`)) {
        clean = clean.slice(filesRoot.length + 1);
      } else if (cwdRoot && clean.startsWith(`${cwdRoot}/`)) {
        clean = clean.slice(cwdRoot.length + 1);
      }
      clean = clean.replace(/^\.\/+/, "");
      if (!clean) return;
      if (opts?.isDir || clean.endsWith("/")) {
        const dirPath = clean.replace(/\/+$/, "");
        setFilesInitialDir(dirPath);
        setFilesInitialDirNonce((n) => n + 1);
        openFilesTab(threadId);
        return;
      }
      openFileTab(threadId, clean);
    },
    [
      threadId,
      thread?.botHome,
      isBot,
      effectiveCwd,
      filesCwd,
      panelDefaults,
      openWorkspacePanel,
      openFilesTab,
      openFileTab,
    ],
  );

  const workspacePanelAttention = React.useMemo(() => {
    if (activeApproval || activeQuestion || activePlan) return true;
    if (isBot) {
      return (crewQuery.data ?? []).some((t) => needsAttention(t.status));
    }
    return false;
  }, [activeApproval, activeQuestion, activePlan, isBot, crewQuery.data]);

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

  const handleReferenceInChat = React.useCallback(
    (reference: string) => {
      if (!threadId) return;
      const currentDraft = useComposerStore.getState().draftsByThread[threadId] ?? "";
      const nextDraft = currentDraft.trim()
        ? `${currentDraft.trimEnd()} ${reference} `
        : `${reference} `;
      setDraft(threadId, nextDraft);
      setActiveWorkspaceTab(threadId, { kind: "thread" });
      toast.success(`Added ${reference} to composer`);
    },
    [threadId, setDraft, setActiveWorkspaceTab],
  );

  const gitData = gitQuery.data;
  const diffStats = React.useMemo(
    () => computeGitChangeStats(gitData),
    [gitData],
  );

  const threadTurns = React.useMemo<TurnRecord[]>(() => {
    if (stream && stream.turnOrder.length > 0) {
      return stream.turnOrder
        .map((id) => stream.turnsById[id])
        .filter((t): t is TurnRecord => Boolean(t));
    }
    return detail?.turns ?? [];
  }, [stream, detail?.turns]);

  const usageTotals = React.useMemo(
    () =>
      computeThreadUsageTotals(
        threadTurns,
        stream?.lastUsage ?? thread?.lastUsage,
        thread?.totalCostUsd,
        thread?.modelKey,
        thread?.routeId,
        detail?.usageTotals,
      ),
    [
      threadTurns,
      stream?.lastUsage,
      thread?.lastUsage,
      thread?.totalCostUsd,
      thread?.modelKey,
      thread?.routeId,
      detail?.usageTotals,
    ],
  );

  // A captain's usage is its whole team: its own thread plus every crew thread (archived
  // included). The popover's Crew rows add up to this total.
  const ownUsageTotals = usageTotals;
  const displayUsageTotals = React.useMemo(() => {
    if (!thread?.isCaptain) return ownUsageTotals;
    const crew = (crewUsageQuery.data ?? []).filter((c) => c.id !== thread.id);
    return combineCaptainUsage(ownUsageTotals, crew);
  }, [thread?.isCaptain, thread?.id, ownUsageTotals, crewUsageQuery.data]);
  const usageLoading = Boolean(thread?.isCaptain && crewUsageQuery.isLoading);

  const subagentUsage = React.useMemo(
    () =>
      threadTasks
        .filter((e) => e.task.kind === "subagent")
        .map((e, idx) => ({
          id: e.task.taskId,
          title: getSubagentDisplayName(e.task, idx),
          totalTokens: getTaskTokens(e.task) ?? 0,
          costUsd: e.task.usage?.costUsd,
          model: e.task.model,
          status: e.task.status,
        }))
        .filter((item) => item.totalTokens > 0 || (item.costUsd ?? 0) > 0),
    [threadTasks],
  );

  const handlePinToggle = () => {
    if (!thread) return;
    updateThread.mutate(
      { id: thread.id, patch: { pinned: !thread.pinned } },
      {
        onSuccess: () =>
          toast.success(thread.pinned ? "Unpinned thread" : "Pinned thread"),
        onError: (err) => toast.error(err.message),
      },
    );
  };

  const handlePromoteToCaptain = () => {
    if (!thread) return;
    updateThread.mutate(
      { id: thread.id, patch: { isCaptain: true } },
      {
        onSuccess: () => {
          toast.success("Promoted thread to Bot");
          nav.push(`/bots/${thread.id}`);
        },
        onError: (err) => toast.error(err.message),
      },
    );
  };

  const handleArchiveToggle = () => {
    if (!thread) return;
    const nextArchived = !thread.archived;
    updateThread.mutate(
      { id: thread.id, patch: { archived: nextArchived } },
      {
        onSuccess: () => {
          toast.success(nextArchived ? "Thread archived" : "Thread unarchived");
          if (nextArchived) nav.push("/new");
        },
        onError: (err) => toast.error(err.message),
      },
    );
  };

  const handleDeleteThread = () => {
    if (!thread) return;
    deleteThread.mutate(thread.id, {
      onSuccess: () => {
        toast.success("Thread deleted");
        nav.push("/new");
      },
      onError: (err) => toast.error(err.message),
    });
  };

  const activeWorkspaceTab = workspace.activeTab;
  const hasSecondaryTabs =
    workspace.filesTabOpen ||
    workspace.changesTabOpen ||
    workspace.openFilePaths.length > 0 ||
    browserTabs.length > 0;
  const canOpenBrowser = Boolean(
    threadId && (browserWorkspace.live || browserWorkspace.hostConnected),
  );
  const showingBrowserTab =
    activeWorkspaceTab.kind === "browser" &&
    browserTabs.some(
      (t) =>
        activeWorkspaceTab.kind === "browser" &&
        t.tabId === activeWorkspaceTab.tabId,
    );
  const showingFilesTab = activeWorkspaceTab.kind === "files";
  const showingFileTab = activeWorkspaceTab.kind === "file";
  const showingChangesTab = activeWorkspaceTab.kind === "changes";
  const isThreadTabActive = activeWorkspaceTab.kind === "thread";

  const hasMinimizedPill =
    (activeApproval && approvalMinimized) ||
    (activeQuestion && questionMinimized) ||
    planDock === "pill" ||
    (activeQuestion && activeTrayKind !== "question");
  const showJumpToLatest =
    !pinnedToBottom && (stream?.turnOrder.length ?? 0) > 0;
  const hasActivityPill =
    !activityVisible &&
    (activitySummary.runningCount > 0 || activitySummary.waitingCount > 0);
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
  const panelTab = useThreadWorkspacePanelState(isBot ? threadId : undefined, panelDefaults).activeTab;
  const overviewInView = effectiveWorkspacePanelOpen && panelTab === "overview";
  const workingCrew = useWorkingThreadCount(isBot ? crewQuery.data : undefined);
  const crewPillPresence = usePresence(
    isBot && !overviewInView && workingCrew > 0 && !switchingThread ? workingCrew : null,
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
      crewPillPresence.value,
  );
  const showPillStrip = Boolean(diffStats.hasChanges || showOtherPills);

  const setupView = React.useMemo(
    () =>
      setupEnvironmentView(thread?.checkoutStatus, {
        isCloud: onCloud,
        isSideThread: Boolean(thread?.parentThreadId),
        branch: thread?.branch,
        setupScript: project?.setupScript,
      }),
    [thread?.checkoutStatus, onCloud, thread?.parentThreadId, thread?.branch, project?.setupScript],
  );

  const threadTopBarActions = (
    <ThreadTopBarActions
      thread={thread}
      project={project}
      pullRequests={threadPRs}
      usage={displayUsageTotals}
      ownUsage={ownUsageTotals}
      usageLoading={usageLoading}
      subagentUsage={subagentUsage}
      diffStats={diffStats}
      isStreaming={isStreaming}
      fileTreeOpen={showingFilesTab || showingFileTab}
      hasWorkspaceFiles={Boolean(thread?.targetId && effectiveCwd)}
      onToggleFileTree={handleToggleFileTree}
      workspacePanelOpen={effectiveWorkspacePanelOpen}
      workspacePanelAttention={workspacePanelAttention}
      onToggleWorkspacePanel={handleToggleWorkspacePanel}
      onRename={startTitleEdit}
      onPinToggle={handlePinToggle}
      onPromoteToCaptain={handlePromoteToCaptain}
      onCompact={handleCompact}
      onOpenChanges={() => handleOpenDiff()}
      onArchiveToggle={handleArchiveToggle}
      onDelete={handleDeleteThread}
    />
  );

  return (
    <ThreadReadOnlyContext.Provider value={readOnly}>
    <ThreadEntityResolverProvider
      projectId={thread?.projectId}
      captainId={isBot ? threadId : thread?.captainId}
      threadId={threadId}
      repoPRs={entityPRs}
      onSelectIssue={handleSelectIssue}
    >
    <div
      ref={threadLayout.containerRef}
      data-slot="thread-page"
      data-side-presentation={threadLayout.mode}
      className="relative flex min-h-0 flex-1 overflow-hidden"
    >
      <div className="relative flex min-w-0 flex-1 flex-col overflow-hidden">
      {/* Built-in Thread Workspace Tab Bar (shared across Web & Desktop): Thread | Files | <file> | Changes */}
      <TopBar
        bordered={!isThreadTabActive}
        actions={threadTopBarActions}
      >
        {editingTitle ? (
            <form
              onSubmit={(e) => {
                e.preventDefault();
                commitTitleEdit();
              }}
              className="flex items-center gap-1"
            >
              <input
                type="text"
                value={titleInput}
                onChange={(e) => setTitleInput(e.target.value)}
                onBlur={commitTitleEdit}
                onKeyDown={(e) => {
                  if (e.key === "Escape") setEditingTitle(false);
                }}
                autoFocus
                className="h-7 w-64 rounded-md border border-ring bg-field-bg px-2 text-label font-medium text-foreground outline-none"
              />
              <button
                type="submit"
                aria-label="Save title"
                className="inline-flex size-6 cursor-pointer items-center justify-center rounded-sm text-success hover:bg-secondary"
              >
                <Check className="size-3.5" />
              </button>
              <button
                type="button"
                onClick={() => setEditingTitle(false)}
                aria-label="Cancel rename"
                className="inline-flex size-6 cursor-pointer items-center justify-center rounded-sm text-muted-foreground-2 hover:bg-secondary"
              >
                <X className="size-3.5" />
              </button>
            </form>
          ) : (
            <div
              role="tablist"
              aria-label="Thread workspace tabs"
              data-slot="thread-workspace-tabs"
              className="no-scrollbar flex min-w-0 items-center gap-1 overflow-x-auto py-0.5"
            >
              {/* Permanent Thread tab */}
              <button
                type="button"
                role="tab"
                aria-selected={isThreadTabActive}
                onClick={() => {
                  if (!isThreadTabActive && threadId) {
                    setActiveWorkspaceTab(threadId, { kind: "thread" });
                  } else {
                    startTitleEdit();
                  }
                }}
                title={
                  isThreadTabActive
                    ? "Click to rename thread"
                    : "Switch back to thread conversation"
                }
                className={cn(
                  "group/title flex h-7 shrink-0 cursor-pointer items-center gap-1.5 rounded-md px-2 text-left transition-colors outline-none",
                  hasSecondaryTabs
                    ? isThreadTabActive
                      ? "border-[0.5px] border-border-2 bg-card text-caption text-foreground"
                      : "border-[0.5px] border-transparent text-caption text-muted-foreground-2 hover:bg-secondary/70 hover:text-foreground"
                    : "-ml-1.5 text-label hover:bg-secondary",
                )}
              >
                {isBot ? (
                  // Bot: 18px avatar with the status dot as a bottom-right badge. The
                  // slot is fixed so loading → loaded never shifts the title.
                  <span
                    data-slot="bot-header-avatar"
                    className="relative grid size-[18px] shrink-0 place-items-center"
                  >
                    {thread || !isLoading ? (
                      <CaptainAvatar
                        avatar={thread?.captainAvatar}
                        name={thread?.title || "Bot"}
                        seed={thread?.id ?? threadId}
                        size={18}
                      />
                    ) : (
                      <Skeleton className="size-[18px] rounded-[4px]" />
                    )}
                    {statusMeta.tone === "working" ? (
                      // Working: the pixel loader in a small plate, like the sidebar's bot row
                      <span
                        data-slot="thread-header-working"
                        className="absolute -right-1 -bottom-1 grid size-3 place-items-center rounded-[3px] bg-panel text-foreground/80"
                      >
                        <DotGridLoader size={8} label="Working" />
                      </span>
                    ) : (
                      <span
                        aria-hidden="true"
                        className={cn(
                          "absolute -right-[3px] -bottom-[3px] size-[7px] rounded-full ring-[1.5px] ring-panel",
                          statusMeta.dotClass,
                        )}
                      />
                    )}
                  </span>
                ) : (
                  // Fixed slot: the dot at rest, the pixel loader while working (TON-138)
                  <span className="grid size-2.5 shrink-0 place-items-center">
                    {statusMeta.tone === "working" ? (
                      <span data-slot="thread-header-working" className="grid place-items-center text-foreground/75">
                        <DotGridLoader size={10} label="Working" />
                      </span>
                    ) : (
                      <span className={cn("size-2 rounded-full", statusMeta.dotClass)} />
                    )}
                  </span>
                )}
                {thread?.visibility === "private" && (
                  <Lock
                    aria-label="Private thread (only you and its editors can see it)"
                    className="size-3 shrink-0 text-muted-foreground-2"
                  />
                )}
                {readOnly && (
                  <span
                    data-slot="thread-view-only-chip"
                    title="You can view this thread but not change it"
                    className="inline-flex shrink-0 items-center rounded-sm bg-secondary/80 px-1 py-px text-[10.5px] font-medium text-muted-foreground-1"
                  >
                    View only
                  </span>
                )}
                {thread?.integrationBotId && (
                  <span
                    data-slot="integration-thread-chip"
                    title="A Lark conversation, answered by its captain off the main chat"
                    className="inline-flex shrink-0 items-center gap-1 rounded-sm bg-secondary/80 px-1 py-px text-[10.5px] font-medium text-muted-foreground-1"
                  >
                    <LarkLogo size={10} />
                    Lark
                  </span>
                )}
                <span
                  key={thread?.title ?? "loading"}
                  className={cn(
                    "animate-crossfade-in truncate font-medium",
                    hasSecondaryTabs
                      ? "max-w-[180px] sm:max-w-[220px]"
                      : "max-w-[240px] sm:max-w-[360px]",
                    isThreadTabActive
                      ? "text-foreground"
                      : "text-muted-foreground-1",
                  )}
                >
                  {thread?.title || (isLoading ? "Loading…" : "Thread")}
                </span>
                {/* Always rendered (fades only) so switching tabs never changes this tab's width. */}
                <Pencil
                  aria-hidden="true"
                  className={cn(
                    "size-3 shrink-0 text-muted-foreground-3 opacity-0 transition-opacity",
                    isThreadTabActive && "group-hover/title:opacity-100",
                  )}
                />
              </button>

              {/* Files browser tab */}
              {workspace.filesTabOpen && threadId && (
                <div
                  role="tab"
                  tabIndex={0}
                  aria-selected={showingFilesTab}
                  data-slot="workspace-tab-files"
                  onClick={() =>
                    setActiveWorkspaceTab(threadId, { kind: "files" })
                  }
                  onAuxClick={(e) => {
                    if (e.button === 1) {
                      e.preventDefault();
                      closeWorkspaceTab(threadId, { kind: "files" });
                    }
                  }}
                  onKeyDown={(e) =>
                    handleTabActivationKey(e, () =>
                      setActiveWorkspaceTab(threadId, { kind: "files" }),
                    )
                  }
                  className={cn(
                    "group/tab inline-flex h-7 shrink-0 cursor-pointer items-center gap-1.5 rounded-md border-[0.5px] px-2 text-caption transition-colors outline-none",
                    showingFilesTab
                      ? "border-border-2 bg-card text-foreground"
                      : "border-transparent text-muted-foreground-2 hover:bg-secondary/70 hover:text-foreground",
                  )}
                >
                  <FolderTree className="size-3.5 shrink-0 opacity-80" />
                  <span>Files</span>
                  <button
                    type="button"
                    aria-label="Close Files tab"
                    onClick={(e) => {
                      e.stopPropagation();
                      closeWorkspaceTab(threadId, { kind: "files" });
                    }}
                    className={cn(
                      "-mr-0.5 inline-flex size-4 cursor-pointer items-center justify-center rounded-sm text-muted-foreground-3 transition-opacity hover:bg-secondary hover:text-foreground",
                      showingFilesTab
                        ? "opacity-75 hover:opacity-100"
                        : "opacity-0 group-hover/tab:opacity-75 hover:opacity-100! focus-visible:opacity-100",
                    )}
                  >
                    <X className="size-3" />
                  </button>
                </div>
              )}

              {/* Open File tabs (`docker-compose.yml ×`, etc.) */}
              {threadId &&
                workspace.openFilePaths.map((filePath) => {
                  const isActive =
                    activeWorkspaceTab.kind === "file" &&
                    activeWorkspaceTab.path === filePath;
                  const fileName = filePath.split("/").pop() ?? filePath;
                  return (
                    <div
                      key={filePath}
                      role="tab"
                      tabIndex={0}
                      aria-selected={isActive}
                      title={filePath}
                      data-slot="workspace-tab-file"
                      onClick={() =>
                        setActiveWorkspaceTab(threadId, {
                          kind: "file",
                          path: filePath,
                        })
                      }
                      onAuxClick={(e) => {
                        if (e.button === 1) {
                          e.preventDefault();
                          closeWorkspaceTab(threadId, {
                            kind: "file",
                            path: filePath,
                          });
                        }
                      }}
                      onKeyDown={(e) =>
                        handleTabActivationKey(e, () =>
                          setActiveWorkspaceTab(threadId, {
                            kind: "file",
                            path: filePath,
                          }),
                        )
                      }
                      className={cn(
                        "group/tab inline-flex h-7 w-[168px] shrink-0 cursor-pointer items-center gap-1.5 rounded-md border-[0.5px] pr-1 pl-2 text-caption transition-colors outline-none",
                        isActive
                          ? "border-border-2 bg-card text-foreground"
                          : "border-transparent text-muted-foreground-2 hover:bg-secondary/70 hover:text-foreground",
                      )}
                    >
                      {fileIconForName(fileName, "size-3.5")}
                      <span className="min-w-0 flex-1 truncate">{fileName}</span>
                      <button
                        type="button"
                        aria-label={`Close ${fileName}`}
                        onClick={(e) => {
                          e.stopPropagation();
                          closeWorkspaceTab(threadId, {
                            kind: "file",
                            path: filePath,
                          });
                        }}
                        className={cn(
                          "-mr-0.5 inline-flex size-4 shrink-0 cursor-pointer items-center justify-center rounded-sm text-muted-foreground-3 transition-opacity hover:bg-secondary hover:text-foreground",
                          isActive
                            ? "opacity-75 hover:opacity-100"
                            : "opacity-0 group-hover/tab:opacity-75 hover:opacity-100! focus-visible:opacity-100",
                        )}
                      >
                        <X className="size-3" />
                      </button>
                    </div>
                  );
                })}

              {/* Changes review tab */}
              {workspace.changesTabOpen && threadId && (
                <div
                  role="tab"
                  tabIndex={0}
                  aria-selected={showingChangesTab}
                  data-slot="workspace-tab-changes"
                  onClick={() => {
                    setActiveWorkspaceTab(threadId, { kind: "changes" });
                  }}
                  onAuxClick={(e) => {
                    if (e.button === 1) {
                      e.preventDefault();
                      closeWorkspaceTab(threadId, { kind: "changes" });
                    }
                  }}
                  onKeyDown={(e) =>
                    handleTabActivationKey(e, () =>
                      setActiveWorkspaceTab(threadId, { kind: "changes" }),
                    )
                  }
                  className={cn(
                    "group/tab inline-flex h-7 shrink-0 cursor-pointer items-center gap-1.5 rounded-md border-[0.5px] px-2 text-caption transition-colors outline-none",
                    showingChangesTab
                      ? "border-border-2 bg-card text-foreground"
                      : "border-transparent text-muted-foreground-2 hover:bg-secondary/70 hover:text-foreground",
                  )}
                >
                  <FileDiff className="size-3.5 shrink-0 opacity-80" />
                  <span>Changes</span>
                  {diffStats.fileCount > 0 && (
                    <span className="font-mono text-[11px] text-muted-foreground-3 tabular-nums">
                      {diffStats.fileCount}
                    </span>
                  )}
                  <button
                    type="button"
                    aria-label="Close Changes tab"
                    onClick={(e) => {
                      e.stopPropagation();
                      closeWorkspaceTab(threadId, { kind: "changes" });
                    }}
                    className={cn(
                      "-mr-0.5 inline-flex size-4 cursor-pointer items-center justify-center rounded-sm text-muted-foreground-3 transition-opacity hover:bg-secondary hover:text-foreground",
                      showingChangesTab
                        ? "opacity-75 hover:opacity-100"
                        : "opacity-0 group-hover/tab:opacity-75 hover:opacity-100! focus-visible:opacity-100",
                    )}
                  >
                    <X className="size-3" />
                  </button>
                </div>
              )}

              {/* Browser tabs of this thread (user tabs and ones agents opened with `ton browser`) */}
              {threadId &&
                browserTabs.map((browserTab) => {
                  const isActive =
                    activeWorkspaceTab.kind === "browser" &&
                    activeWorkspaceTab.tabId === browserTab.tabId;
                  const label = browserTabLabel(browserTab);
                  return (
                    <div
                      key={browserTab.tabId}
                      role="tab"
                      tabIndex={0}
                      aria-selected={isActive}
                      title={`${label}\n${browserTab.url}`}
                      data-slot="workspace-tab-browser"
                      onClick={() =>
                        setActiveWorkspaceTab(threadId, {
                          kind: "browser",
                          tabId: browserTab.tabId,
                        })
                      }
                      onAuxClick={(e) => {
                        if (e.button === 1) {
                          e.preventDefault();
                          handleCloseBrowserTab(browserTab.tabId);
                        }
                      }}
                      onKeyDown={(e) =>
                        handleTabActivationKey(e, () =>
                          setActiveWorkspaceTab(threadId, {
                            kind: "browser",
                            tabId: browserTab.tabId,
                          }),
                        )
                      }
                      className={cn(
                        "group/tab inline-flex h-7 w-[168px] shrink-0 cursor-pointer items-center gap-1.5 rounded-md border-[0.5px] pr-1 pl-2 text-caption transition-colors outline-none",
                        isActive
                          ? "border-border-2 bg-card text-foreground"
                          : "border-transparent text-muted-foreground-2 hover:bg-secondary/70 hover:text-foreground",
                      )}
                    >
                      <Globe
                        className={cn(
                          "size-3.5 shrink-0 opacity-80",
                          browserTab.loading && "animate-pulse",
                        )}
                      />
                      <span className="min-w-0 flex-1 truncate">{label}</span>
                      <button
                        type="button"
                        aria-label={`Close browser tab ${label}`}
                        onClick={(e) => {
                          e.stopPropagation();
                          handleCloseBrowserTab(browserTab.tabId);
                        }}
                        className={cn(
                          "-mr-0.5 inline-flex size-4 shrink-0 cursor-pointer items-center justify-center rounded-sm text-muted-foreground-3 transition-opacity hover:bg-secondary hover:text-foreground",
                          isActive
                            ? "opacity-75 hover:opacity-100"
                            : "opacity-0 group-hover/tab:opacity-75 hover:opacity-100! focus-visible:opacity-100",
                        )}
                      >
                        <X className="size-3" />
                      </button>
                    </div>
                  );
                })}

              {/* `+ Browser`: open a browser tab for this thread */}
              {canOpenBrowser && (
                <button
                  type="button"
                  aria-label="New browser tab"
                  title="New browser tab"
                  data-slot="workspace-new-browser-tab"
                  onClick={handleOpenBrowserTab}
                  className="inline-flex h-6 shrink-0 cursor-pointer items-center gap-1 rounded-md px-1.5 text-caption text-muted-foreground-3 transition-colors hover:bg-secondary hover:text-foreground"
                >
                  <Plus className="size-3" />
                  <Globe className="size-3.5" />
                  {!hasSecondaryTabs && <span>Browser</span>}
                </button>
              )}

              {/* Quick `+` tab button to browse & open another file */}
              {hasSecondaryTabs && threadId && thread?.targetId && effectiveCwd && (
                <button
                  type="button"
                  aria-label="Open another file"
                  title="Browse files"
                  onClick={() => openFilesTab(threadId, { focusFilter: true })}
                  className="inline-flex size-6 shrink-0 cursor-pointer items-center justify-center rounded-md text-muted-foreground-3 transition-colors hover:bg-secondary hover:text-foreground"
                >
                  <Plus className="size-3.5" />
                </button>
              )}
            </div>
          )}
      </TopBar>

      {/* Main Content: Files tab | Opened File tab | Changes tab | Thread conversation */}
      <div className="relative flex min-h-0 flex-1 overflow-hidden">
        {showingBrowserTab && threadId && activeWorkspaceTab.kind === "browser" ? (
          <BrowserWorkspaceView
            key={activeWorkspaceTab.tabId}
            threadId={threadId}
            tabId={activeWorkspaceTab.tabId}
            workspace={browserWorkspace}
          />
        ) : showingChangesTab && threadId ? (
          <GitDiffDrawer
            targetId={thread?.targetId}
            cwd={effectiveCwd}
            focusedFile={focusedDiffFile}
            onSelectFile={setFocusedDiffFile}
            onClose={() => closeWorkspaceTab(threadId, { kind: "changes" })}
            expanded
            onToggleExpanded={() => {
              getWorkspacePanelStore().openTab(
                threadId,
                "changes",
                panelDefaults,
              );
              openWorkspacePanel();
              setActiveWorkspaceTab(threadId, { kind: "thread" });
            }}
            presentation={threadLayout.mode}
          />
        ) : showingFilesTab && threadId ? (
          <WorkspaceFilesBrowser
            targetId={thread?.targetId}
            cwd={filesCwd}
            focusFilterNonce={workspace.focusFilesFilterNonce}
            initialDir={filesInitialDir}
            initialDirNonce={filesInitialDirNonce}
            onOpenFileTab={(path) => openFileTab(threadId, path)}
            onReferenceInChat={handleReferenceInChat}
          />
        ) : showingFileTab && threadId ? (
          <WorkspaceFileTabView
            targetId={thread?.targetId}
            cwd={filesCwd}
            filePath={activeWorkspaceTab.path}
            onOpenFileTab={(path) => openFileTab(threadId, path)}
            onReferenceInChat={handleReferenceInChat}
          />
        ) : (
          <>
            {/* Transcript + Floating Gradient & Pills + Anchored Composer */}
            <div
              className={cn(
                "relative flex min-w-0 flex-1 flex-col overflow-hidden",
                threadLayout.mode === "docked" && "min-w-[420px]",
              )}
            >
              {/* Soft top scroll fade directly below the borderless TopBar */}
              <div
                aria-hidden="true"
                data-slot="transcript-top-fade"
                className="pointer-events-none absolute inset-x-0 top-0 z-10 h-8 bg-gradient-to-b from-panel from-15% via-panel/65 via-55% to-transparent"
              />
              {!transcriptStream && !error ? (
                // No stream state yet (cold load, or cached detail before its hydrate effect)
                <TranscriptSkeleton />
              ) : error && !transcriptStream ? (
                <div className="flex flex-1 flex-col items-center justify-center gap-2 px-6 text-center">
                  <p className="text-label font-medium text-destructive">
                    Failed to load thread
                  </p>
                  <p className="text-caption text-muted-foreground-2">
                    {error.message}
                  </p>
                </div>
              ) : (
                <ChatRoomContext.Provider value={chatRoom}>
                <TranscriptList
                  key={threadId ?? "empty"}
                  threadId={threadId ?? ""}
                  targetId={thread?.targetId}
                  isCloud={onCloud}
                  cwd={effectiveCwd || thread?.cwd}
                  stream={transcriptStream}
                  tasks={threadTasks}
                  activeTurnId={activeTurnId}
                  hasMoreTurns={hasMoreTurns}
                  loadingEarlier={loadingEarlier}
                  totalTurns={totalTurns}
                  onLoadEarlier={loadEarlier}
                  onOpenDiff={handleOpenDiff}
                  onOpenFile={handleOpenFile}
                  onPinnedChange={setPinnedToBottom}
                  scrollToBottomRef={scrollToBottomRef}
                  waitingForRepo={
                    isCheckoutPreparing(thread)
                      ? thread?.checkoutStatus?.repo || project?.name || "the repository"
                      : undefined
                  }
                  setupView={setupView}
                  setupThread={thread}
                  waitingThread={thread}
                  cloudIdleLine={
                    onCloud ? (
                      <SandboxIdleLine
                        sandbox={idleSandbox}
                        retentionSeconds={cloudConfigQuery.data?.limits.pausedRetentionSeconds}
                      />
                    ) : undefined
                  }
                />
                </ChatRoomContext.Provider>
              )}

              {/* Bottom Dock Stack: gradient + floating pills overlay the transcript right above the composer */}
              <div
                className={cn(
                  "relative z-20 shrink-0 bg-panel sm:px-5 sm:pb-2.5",
                  threadLayout.isPhone
                    ? "px-3 pb-[max(0.375rem,var(--safe-bottom))]"
                    : "px-3 pb-2.5",
                )}
              >
                {/* Soft scroll fade directly above the dock — zero extra dead space */}
                <div
                  aria-hidden="true"
                  className="pointer-events-none absolute inset-x-0 bottom-full h-11 bg-gradient-to-t from-panel from-15% via-panel/60 via-55% to-transparent"
                />

                {/* Floating pill strip overlaid over the bottom of the transcript */}
                {showPillStrip && (
                  <div
                    data-slot="bottom-dock-pills"
                    className="pointer-events-none absolute inset-x-0 bottom-full z-20 px-3 pb-2 sm:px-5"
                  >
                    <div
                      className={cn(
                        "mx-auto flex w-full max-w-[740px] flex-wrap items-center gap-1.5 px-0.5",
                        diffStats.hasChanges
                          ? "justify-between"
                          : "justify-center",
                      )}
                    >
                      {diffStats.hasChanges && (
                        <div className="pointer-events-auto">
                          <ComposerChangesPill
                            key={threadId ?? "none"}
                            stats={diffStats}
                            active={showingChangesTab}
                            onClick={handleToggleDiff}
                          />
                        </div>
                      )}

                      {showOtherPills && (
                        <div className="pointer-events-auto flex flex-wrap items-center gap-1.5">
                          <ErrorBoundary
                            resetKeys={[threadId]}
                            fallback={null}
                          >
                            <ActivityPills
                              key={threadId ?? "none"}
                              summary={activitySummary}
                              tab={activityVisible ? activityTab : null}
                              onTabChange={handleActivityTabChange}
                            />
                          </ErrorBoundary>

                          {crewPillPresence.value !== null && (
                            <CrewWorkingPill
                              count={crewPillPresence.value}
                              leaving={crewPillPresence.leaving}
                              onOpen={openCrewOverview}
                            />
                          )}

                          {integrationNotice && (
                            <IntegrationNeedsYouPill
                              notice={integrationNotice}
                              onOpen={openIntegrationNotice}
                            />
                          )}

                          {activeApproval && approvalMinimized && (
                            <button
                              type="button"
                              onClick={() => setMinimizedApprovalId(null)}
                              className={DOCK_PILL_CLASS}
                            >
                              <ShieldAlert className="size-3.5 text-muted-foreground-2" />
                              <span>
                                Approval
                                {pendingApprovals.length > 1
                                  ? ` (${pendingApprovals.length})`
                                  : ""}
                              </span>
                            </button>
                          )}

                          {activeQuestion &&
                            (questionMinimized ||
                              activeTrayKind !== "question") && (
                              <button
                                type="button"
                                onClick={() => {
                                  setMinimizedQuestionId(null);
                                  if (activeApproval) {
                                    setMinimizedApprovalId(
                                      activeApproval.approvalId,
                                    );
                                  }
                                }}
                                className={DOCK_PILL_CLASS}
                              >
                                <HelpCircle className="size-3.5 text-muted-foreground-2" />
                                <span>Question</span>
                              </button>
                            )}

                          {activePlan && planDock === "pill" && (
                            <span
                              data-slot="plan-pill"
                              className={cn(DOCK_PILL_CLASS, "group/plan-pill gap-1 pr-1")}
                            >
                              <button
                                type="button"
                                onClick={() => {
                                  setMinimizedPlanId(null);
                                  if (activeApproval) {
                                    setMinimizedApprovalId(
                                      activeApproval.approvalId,
                                    );
                                  }
                                  if (activeQuestion) {
                                    setMinimizedQuestionId(
                                      activeQuestion.questionId,
                                    );
                                  }
                                }}
                                className="inline-flex cursor-pointer items-center gap-1.5 outline-none"
                              >
                                <FileText className="size-3.5 text-foreground/75" />
                                <span>Plan</span>
                              </button>
                              <button
                                type="button"
                                aria-label="Dismiss plan"
                                title="Dismiss until the next plan"
                                onClick={() => setDismissedPlanId(activePlan.planId)}
                                className="inline-flex size-5 cursor-pointer items-center justify-center rounded-sm text-muted-foreground-2 opacity-60 outline-none transition-[opacity,background-color] group-hover/plan-pill:opacity-100 hover:bg-secondary hover:text-foreground focus-visible:opacity-100"
                              >
                                <X className="size-3" />
                              </button>
                            </span>
                          )}

                          {jumpPresence.value && (
                            <button
                              type="button"
                              onClick={() =>
                                scrollToBottomRef.current?.("smooth")
                              }
                              aria-label="Scroll to end"
                              aria-hidden={jumpPresence.leaving || undefined}
                              tabIndex={jumpPresence.leaving ? -1 : undefined}
                              data-slot="jump-to-latest"
                              className={cn(
                                DOCK_PILL_CLASS,
                                jumpPresence.leaving ? "glass-sink-out" : "glass-rise-in",
                              )}
                            >
                              <ArrowDown className="size-3.5 shrink-0" />
                              <span>Scroll to end</span>
                            </button>
                          )}
                        </div>
                      )}
                    </div>
                  </div>
                )}

                <div
                  className={cn(
                    "mx-auto flex w-full max-w-[740px] flex-col",
                    threadLayout.isPhone ? "gap-1.5" : "gap-2",
                  )}
                >
                  {/* 0. Unified activity drawer (Running subagents & shells, Waiting) */}
                  {activityVisible && activityTab && threadId && (
                    <ErrorBoundary
                      resetKeys={[threadId, activityTab]}
                      title="Couldn't show thread activity"
                    >
                      <ActivityPanel
                        threadId={threadId}
                        summary={activitySummary}
                        tab={activityTab}
                        onTabChange={handleActivityTabChange}
                        fullscreen={threadLayout.isPhone}
                      />
                    </ErrorBoundary>
                  )}

                  {/* 2. Active Floating Dock Tray (Approval > Question > Plan) */}
                  {activeTrayKind === "approval" && activeApproval && !readOnly && (
                    <ApprovalTray
                      threadId={threadId ?? ""}
                      targetId={thread?.targetId}
                      cwd={effectiveCwd || thread?.cwd}
                      approvals={pendingApprovals}
                      minimized={approvalMinimized}
                      onMinimizedChange={(min) =>
                        setMinimizedApprovalId(
                          min ? activeApproval.approvalId : null,
                        )
                      }
                    />
                  )}

                  {activeTrayKind === "question" && activeQuestion && !readOnly && (
                    <QuestionTray
                      threadId={threadId ?? ""}
                      block={activeQuestion}
                      harness={thread?.harness}
                      minimized={questionMinimized}
                      onMinimizedChange={(min) =>
                        setMinimizedQuestionId(
                          min ? activeQuestion.questionId : null,
                        )
                      }
                    />
                  )}

                  {activePlan && planDock !== "hidden" && !readOnly && (
                    <PlanTray
                      threadId={threadId ?? ""}
                      plan={activePlan}
                      minimized={activeTrayKind !== "plan"}
                      onMinimizedChange={(min) =>
                        setMinimizedPlanId(min ? activePlan.planId : null)
                      }
                      onPlanApproved={(mode) => {
                        setPermissionMode(mode);
                        if (threadId) exitThreadPlanMode(threadId);
                      }}
                    />
                  )}

                  {/* 2b. Workstreams: members' messages waiting for the running turn (TON-228) */}
                  {chatRoom && threadId && queuedMessages && queuedMessages.length > 0 && (
                    <QueuedMessages
                      threadId={threadId}
                      queue={queuedMessages}
                      members={chatRoom.members}
                      canModerate={chatRoom.canModerate}
                    />
                  )}

                  {/* 3. Messages sent while running (waiting for next turn boundary) */}
                  {!readOnly && (
                  <SteerQueue
                    items={steerQueue}
                    onEdit={handleEditQueued}
                    onSendNow={handleSendNowQueued}
                    onRemove={handleRemoveQueued}
                    waitingFor={
                      isCheckoutPreparing(thread)
                        ? thread?.checkoutStatus?.repo || project?.name
                        : undefined
                    }
                  />
                  )}

                  {/* 4. Credits, only when this thread's model or machine is billed and the
                      workspace can't pay for it (TON-92) */}
                  {!readOnly && (
                  <ComposerCreditsNotice
                    usesOfficialModel={isOfficialSelection(routeId, modelKey)}
                    runsOnCloud={onCloud}
                  />
                  )}

                  {/* 5. Composer Card (a quiet "View only" line for read-only viewers, TON-116) */}
                  {readOnly ? (
                    <ReadOnlyComposer ownerName={ownerName} isCaptain={thread?.isCaptain} />
                  ) : (
                  <ComposerCard
                    threadId={threadId}
                    sideThread={Boolean(thread?.parentThreadId)}
                    docked={threadLayout.isPhone}
                    draftKey={threadId ?? null}
                    onSubmit={handleSend}
                    onSteer={handleSteer}
                    onSide={(q) => handleSide(q, true)}
                    onOpenOutcomes={
                      isBot && threadId
                        ? () => {
                            getWorkspacePanelStore().openTab(threadId, "outcomes", panelDefaults);
                            openWorkspacePanel();
                          }
                        : undefined
                    }
                    onCancel={handleCancel}
                    onCompact={handleCompact}
                    onClear={() => {
                      if (threadId) {
                        clearDraft(threadId);
                        clearAttachments(threadId);
                      }
                    }}
                    isStreaming={isStreaming}
                    isSubmitting={sendTurn.isPending}
                    placeholder={
                      questionRouting.answerAsOther
                        ? questionRouting.placeholder
                        : "Reply, / for commands & skills, or @file…"
                    }
                    target={target}
                    cwd={effectiveCwd}
                    harness={harness}
                    onHarnessChange={handleHarnessChange}
                    modelKey={modelKey}
                    routeId={routeId}
                    onSelectModel={handleSelectModel}
                    effort={effort}
                    onEffortChange={handleEffortChange}
                    fastMode={fastMode}
                    onFastModeChange={setFastMode}
                    planMode={planMode}
                    onPlanModeChange={handlePlanModeChange}
                    permissionMode={permissionMode}
                    onPermissionModeChange={handlePermissionModeChange}
                    attachments={attachments}
                    onAddAttachment={(att) => {
                      if (threadId) addAttachment(att, threadId);
                    }}
                    onRemoveAttachment={(id) => {
                      if (threadId) removeAttachment(id, threadId);
                    }}
                  />
                  )}

                  {/* 5. Below-composer environment & branch strip (with popover) + live hints */}
                  <div className="flex items-center justify-between gap-2 px-1 text-micro text-muted-foreground-2 sm:px-0.5">
                    <TargetFooterPopover
                      target={target}
                      thread={thread}
                      project={project}
                      branch={gitData?.branch || thread?.branch}
                      branchPr={threadPRsQuery.data?.branchPr}
                      loading={
                        (isLoading && !thread) ||
                        (Boolean(thread?.targetId) && targetsQuery.isLoading)
                      }
                      isStreaming={isStreaming}
                      sandboxStatus={
                        activeTurnId
                          ? stream?.turnsById[activeTurnId]?.sandboxStatus
                          : undefined
                      }
                    />

                    {(wsStatus === "reconnecting" ||
                      stream?.rateLimit?.message ||
                      isWorkstream(thread)) && (
                      <div className="flex min-w-0 items-center gap-2">
                        {wsStatus === "reconnecting" && (
                          <span className="truncate">Reconnecting…</span>
                        )}
                        {stream?.rateLimit?.message && (
                          <span className="truncate text-muted-foreground-1">
                            {stream.rateLimit.message}
                          </span>
                        )}
                        {isWorkstream(thread) && (
                          <ThreadUsagePopover
                            thread={thread}
                            usage={displayUsageTotals}
                            ownUsage={ownUsageTotals}
                            usageLoading={usageLoading}
                            subagents={subagentUsage}
                            placement="footer"
                          />
                        )}
                      </div>
                    )}
                  </div>
                </div>
              </div>
            </div>
          </>
        )}
      </div>
      </div>

      {/* Unified Animated Right Workspace Panel (Overview | Issues | Files | Setup | +) */}
      {threadId && (
        <WorkspacePanel
          threadId={threadId}
          thread={thread}
          cwd={effectiveCwd}
          filesCwd={filesCwd}
          isBot={isBot}
          open={effectiveWorkspacePanelOpen}
          onClose={closeWorkspacePanel}
          presentation={threadLayout.mode}
          stream={stream}
          activeQuestion={activeQuestion}
          pendingNeedsYou={pendingNeedsYou}
          browserAvailable={canOpenBrowser}
          onOpenBrowser={handleOpenBrowserTab}
          onOpenWorkspaceFile={(p) => openFileTab(threadId, p)}
          onOpenWorkspaceChanges={() => handleOpenDiff()}
          isCloud={onCloud}
          onNavigateThread={(id) => nav.push(`/threads/${id}`)}
          onOpenEditBotDialog={
            isBot ? () => openEditCaptainDialog(threadId) : undefined
          }
          onNewSideThread={
            readOnly || thread?.parentThreadId ? undefined : (q) => handleSide(q, false)
          }
          onFocusMainThread={() => {
            if (threadLayout.mode !== "docked") closeWorkspacePanel();
            scrollToBottomRef.current?.("smooth");
          }}
        />
      )}

      <FundingSheet
        open={fundingOpen}
        onOpenChange={setFundingOpen}
        needs={fundingNeeds}
        onFunded={() => setFundingOpen(false)}
      />
    </div>
    </ThreadEntityResolverProvider>
    </ThreadReadOnlyContext.Provider>
  );
}
