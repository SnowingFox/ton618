import * as React from "react";
import { Archive, ArrowDown, FileText, HelpCircle, ShieldAlert, X } from "lucide-react";
import {
  EMPTY_ATTACHMENTS,
  EMPTY_STEER_QUEUE,
  isSteeredTurnResponse,
  newId,
  useApi,
  useCancelSteer,
  useCancelTurn,
  useCloudConfig,
  useCloudSandboxes,
  useCompactThread,
  useComposerStore,
  useLoadEarlierTurns,
  useProjects,
  useSendTurn,
  useSetThreadUnread,
  useSteerTurn,
  useTargetGit,
  useTargets,
  useThreadAccess,
  useThreadInteractionStore,
  useThreadPRs,
  useThreadSandbox,
  useThreadStream,
  useThreadStreamStore,
  useUpdateThread,
  useWorkspaceMembers,
  useWorkspaceWsStatus,
  type ApprovalBlock,
  type EffortLevel,
  type HarnessId,
  type Issue,
  type ModelCatalogEntry,
  type PermissionMode,
  type QuestionBlock,
  type TurnAttachment,
  type TurnIntent,
  type TurnRecord,
} from "@ton618/core";
import {
  MarkdownImageResolverProvider,
  cn,
  threadImageUrl,
  toast,
  usePresence,
} from "@ton618/ui";
import { isOfficialSelection } from "../billing/credits-model";
import { ComposerCreditsNotice } from "../billing/credits-notice";
import { FundingSheet, useFundingGate, type FundingNeed } from "../billing/funding-sheet";
import { formatTokens } from "../common/format";
import { ComposerCard } from "../composer/composer-card";
import {
  hasLeadingPlanToken,
  stripLeadingPlanToken,
  type ComposerSubmitMeta,
} from "../composer/composer-logic";
import { ThreadEntityResolverProvider } from "../entities";
import { DOCK_PILL_CLASS } from "../thread/activity-tray";
import { ApprovalTray } from "../thread/approval-tray";
import { isCheckoutPreparing } from "../thread/checkout-status-model";
import { SandboxIdleLine } from "../thread/cloud-transcript-lines";
import { isPlanStale, resolvePlanDockState } from "../thread/dock-model";
import { PlanTray } from "../thread/plan-tray";
import { QuestionTray, useQuestionComposerRouting } from "../thread/question-tray";
import { ReadOnlyComposer } from "../thread/read-only-composer";
import { setupEnvironmentView } from "../thread/setup-environment-model";
import {
  STEER_ROW_EXIT_MS,
  STEER_ROW_MIN_VISIBLE_MS,
  SteerQueue,
  acknowledgeSteers,
  collectDeliveredSteerIds,
  findUndeliveredSteers,
  mergeQueuedSteers,
  settleRestoredSteers,
  type QueuedSteer,
} from "../thread/steer-queue";
import { TargetFooterPopover } from "../thread/target-footer-popover";
import { computeThreadUsageTotals } from "../thread/thread-metrics";
import { ThreadReadOnlyContext } from "../thread/thread-read-only";
import { TranscriptList } from "../thread/transcript-list";
import { TranscriptSkeleton } from "../thread/transcript-skeleton";
import { collectThreadTasks } from "../thread/transcript-model";
import { useFocusTurn } from "../thread/use-focus-turn";
import { useStaleTurn } from "../thread/use-stale-turn";

export interface PaneThreadViewProps {
  paneThreadId: string;
  /** Open an issue chip clicked inside this pane thread's transcript. */
  onOpenIssue?: (issue: Issue) => void;
  /** Open another referenced thread clicked inside this pane thread's transcript. */
  onOpenThread?: (threadId: string, isCaptain?: boolean) => void;
  className?: string;
}

function errorCode(err: unknown): string | undefined {
  if (err && typeof err === "object" && "code" in err) {
    const code = (err as { code?: unknown }).code;
    return typeof code === "string" ? code : undefined;
  }
  return undefined;
}

/**
 * Full interactive thread rendered inside the right workspace pane (TON-219):
 * independent live stream (`secondary: true`), full composer with its own local harness/model/
 * effort/plan/permission state (never mutating the main left thread's composer), interactive
 * trays, steer queue, scroll-to-end pill, and runtime footer.
 */
export function PaneThreadView({
  paneThreadId,
  onOpenIssue,
  onOpenThread,
  className,
}: PaneThreadViewProps): React.JSX.Element {
  const api = useApi();
  const resolveMarkdownImage = React.useCallback(
    (src: string) => threadImageUrl(api.baseUrl, paneThreadId, src),
    [api.baseUrl, paneThreadId],
  );
  const workspaceWsStatus = useWorkspaceWsStatus();
  const [imageRetryKey, setImageRetryKey] = React.useState(0);
  const lastWsStatusRef = React.useRef(workspaceWsStatus);
  React.useEffect(() => {
    const prev = lastWsStatusRef.current;
    lastWsStatusRef.current = workspaceWsStatus;
    if (workspaceWsStatus === "connected" && prev !== "connected" && prev !== "idle") {
      setImageRetryKey((n) => n + 1);
    }
  }, [workspaceWsStatus]);

  return (
    <MarkdownImageResolverProvider resolve={resolveMarkdownImage} retryKey={imageRetryKey}>
      <PaneThreadViewInner
        paneThreadId={paneThreadId}
        onOpenIssue={onOpenIssue}
        onOpenThread={onOpenThread}
        className={className}
      />
    </MarkdownImageResolverProvider>
  );
}

function PaneThreadViewInner({
  paneThreadId,
  onOpenIssue,
  onOpenThread,
  className,
}: PaneThreadViewProps): React.JSX.Element {
  const {
    detail,
    stream,
    wsStatus,
    isLoading,
    isFetching: detailFetching,
    error,
  } = useThreadStream(paneThreadId, {
    secondary: true,
  });
  const { loadEarlier, loadingEarlier, hasMoreTurns, totalTurns } =
    useLoadEarlierTurns(paneThreadId);
  useFocusTurn(paneThreadId, loadEarlier);

  const thread = detail?.thread;
  const targetsQuery = useTargets();
  const projectsQuery = useProjects();
  const sendTurn = useSendTurn();
  const cancelTurn = useCancelTurn();
  const steerTurn = useSteerTurn();
  const cancelSteer = useCancelSteer();
  const compactThread = useCompactThread();
  const updateThread = useUpdateThread();
  const setThreadUnread = useSetThreadUnread();

  const fundingGate = useFundingGate();
  const [fundingOpen, setFundingOpen] = React.useState(false);
  const [fundingNeeds, setFundingNeeds] = React.useState<FundingNeed[]>([]);

  // Opening a thread in the right pane marks it read (matches ThreadPage).
  React.useEffect(() => {
    if (!thread?.unread || setThreadUnread.isPending) return;
    setThreadUnread.mutate({ id: thread.id, unread: false });
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [thread?.id, thread?.unread]);

  const access = useThreadAccess(thread);
  const readOnly = Boolean(thread) && !access.canEdit;
  const ownerMembers = useWorkspaceMembers(readOnly ? thread?.workspaceId : undefined, {
    staleTime: 60_000,
  });
  const ownerMember = ownerMembers.data?.find((m) => m.userId === thread?.createdByUserId);
  const ownerName = ownerMember
    ? ownerMember.name?.trim() || ownerMember.email?.split("@")[0]
    : undefined;

  const targets = targetsQuery.data ?? [];
  const target = React.useMemo(
    () => targets.find((t) => t.id === thread?.targetId),
    [targets, thread?.targetId],
  );
  const onCloud = thread?.runOn === "cloud";
  const threadSandboxQuery = useThreadSandbox(onCloud ? thread?.id : undefined);
  const lastSandboxQuery = useCloudSandboxes(
    { threadId: thread?.id, limit: 1 },
    { enabled: onCloud && Boolean(thread?.id) && threadSandboxQuery.data === null },
  );
  const idleSandbox = threadSandboxQuery.data ?? lastSandboxQuery.data?.sandboxes[0] ?? null;
  const cloudConfigQuery = useCloudConfig({ enabled: onCloud });

  const projects = projectsQuery.data ?? [];
  const project = React.useMemo(
    () => (thread?.projectId ? projects.find((p) => p.id === thread.projectId) : undefined),
    [projects, thread?.projectId],
  );
  const threadPRsQuery = useThreadPRs(paneThreadId, {
    enabled: Boolean(paneThreadId && thread?.targetId),
  });

  const projectCwdForTarget =
    project?.cwd && (!project.targetId || !thread?.targetId || project.targetId === thread.targetId)
      ? project.cwd
      : undefined;
  const effectiveCwd =
    thread?.worktreePath || thread?.cwd || projectCwdForTarget || target?.defaultCwd;
  const targetReachable = !target?.machineId || target.status === "online";
  const gitQuery = useTargetGit(thread?.targetId, effectiveCwd, {
    enabled: Boolean(thread?.targetId && effectiveCwd) && targetReachable,
  });

  // This pane thread's own composer settings: kept strictly in local state so editing
  // harness/model/effort/plan/permissions here never hijacks the main left thread's composer.
  const [harness, setHarness] = React.useState<HarnessId>(thread?.harness ?? "claude-code");
  const [modelKey, setModelKey] = React.useState(thread?.modelKey ?? "");
  const [routeId, setRouteId] = React.useState(thread?.routeId ?? "");
  const [effort, setEffort] = React.useState<EffortLevel>(thread?.effort ?? "high");
  const [fastMode, setFastMode] = React.useState(Boolean(thread?.fastMode));
  const [planMode, setPlanMode] = React.useState(Boolean(thread?.planMode));
  const [permissionMode, setPermissionMode] = React.useState<PermissionMode>(
    thread?.permissionMode ?? "default",
  );
  const seededRef = React.useRef<string | null>(null);
  const prevServerPlanRef = React.useRef<boolean | undefined>(undefined);

  const exitPanePlanMode = React.useCallback((targetId: string) => {
    setPlanMode(false);
    const composer = useComposerStore.getState();
    const currentDraft = composer.draftsByThread[targetId] ?? "";
    if (hasLeadingPlanToken(currentDraft)) {
      const stripped = stripLeadingPlanToken(currentDraft);
      if (stripped.trim()) composer.setDraft(targetId, stripped);
      else composer.clearDraft(targetId, { keepClipboardPastes: true });
    }
  }, []);

  React.useLayoutEffect(() => {
    if (!thread) return;
    if (seededRef.current !== thread.id) {
      seededRef.current = thread.id;
      prevServerPlanRef.current = thread.planMode;
      setHarness(thread.harness);
      setModelKey(thread.modelKey);
      setRouteId(thread.routeId);
      setEffort(thread.effort);
      setFastMode(Boolean(thread.fastMode));
      setPlanMode(Boolean(thread.planMode));
      setPermissionMode(thread.permissionMode ?? "default");
      return;
    }
    const prevPlan = prevServerPlanRef.current;
    prevServerPlanRef.current = thread.planMode;
    if (prevPlan !== thread.planMode && !thread.planMode) {
      exitPanePlanMode(thread.id);
    }
  }, [thread, exitPanePlanMode]);

  const attachments = useComposerStore(
    (s) => s.attachmentsByThread[paneThreadId] ?? EMPTY_ATTACHMENTS,
  );
  const addAttachment = useComposerStore((s) => s.addAttachment);
  const removeAttachment = useComposerStore((s) => s.removeAttachment);
  const clearAttachments = useComposerStore((s) => s.clearAttachments);
  const clearDraft = useComposerStore((s) => s.clearDraft);

  const [pinnedToBottom, setPinnedToBottom] = React.useState(true);
  const scrollToBottomRef = React.useRef<((behavior?: ScrollBehavior) => void) | null>(null);
  const [minimizedPlanId, setMinimizedPlanId] = React.useState<string | null>(null);
  const [minimizedQuestionId, setMinimizedQuestionId] = React.useState<string | null>(null);
  const [minimizedApprovalId, setMinimizedApprovalId] = React.useState<string | null>(null);
  const [dismissedPlanId, setDismissedPlanId] = React.useState<string | null>(null);

  React.useLayoutEffect(() => {
    setMinimizedPlanId(null);
    setMinimizedQuestionId(null);
    setMinimizedApprovalId(null);
    setDismissedPlanId(null);
    setPinnedToBottom(true);
  }, [paneThreadId]);

  const rawActiveTurnId = stream?.activeTurnId ?? null;
  const lastSeq = stream?.lastAppliedSeq ?? 0;
  const serverConfirmsLive =
    Boolean(detail?.liveActive) &&
    (!detail?.activeTurnId || detail.activeTurnId === rawActiveTurnId);
  const serverSaysIdle =
    !serverConfirmsLive && (thread?.status === "idle" || thread?.status === "error");
  const turnIsStale = useStaleTurn({
    activeTurnId: rawActiveTurnId,
    serverSaysIdle,
    lastSeq,
  });
  const activeTurnId = turnIsStale ? null : rawActiveTurnId;
  const effectiveStatus = turnIsStale
    ? (thread?.status ?? "idle")
    : serverConfirmsLive
      ? stream?.status && stream.status !== "idle"
        ? stream.status
        : "running"
      : (stream?.status ?? thread?.status ?? "idle");

  const threadTasks = React.useMemo(
    () => collectThreadTasks(stream, Date.now(), turnIsStale ? rawActiveTurnId : null),
    [stream, turnIsStale, rawActiveTurnId],
  );
  const isStreaming =
    Boolean(detail?.liveActive) ||
    (!turnIsStale &&
      (effectiveStatus === "running" || Boolean(rawActiveTurnId) || serverConfirmsLive));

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

  const questionRouting = useQuestionComposerRouting(
    paneThreadId,
    activeTrayKind === "question" ? activeQuestion : null,
    thread?.harness,
  );

  const steerQueue = useThreadInteractionStore(
    (s) => s.steerQueueByThread[paneThreadId] ?? EMPTY_STEER_QUEUE,
  );
  const updateQueued = React.useCallback(
    (id: string, patch: Partial<QueuedSteer>) => {
      useThreadInteractionStore.getState().updateSteer(paneThreadId, id, patch);
    },
    [paneThreadId],
  );
  const dismissQueued = React.useCallback(
    (id: string) => updateQueued(id, { acknowledgedAt: Date.now(), busy: false }),
    [updateQueued],
  );

  React.useEffect(() => {
    if (steerQueue.length === 0) return;
    const next = acknowledgeSteers(
      steerQueue,
      (turnId) => stream?.turnsById[turnId]?.steers,
      Date.now(),
      collectDeliveredSteerIds(stream),
    );
    if (next) {
      useThreadInteractionStore.getState().setSteerQueue(paneThreadId, next);
    }
  }, [paneThreadId, stream, steerQueue]);

  React.useEffect(() => {
    const leaving = steerQueue.filter((item) => item.acknowledgedAt !== undefined);
    if (leaving.length === 0) return;
    const timers = leaving.map((item) =>
      window.setTimeout(
        () => useThreadInteractionStore.getState().removeSteer(paneThreadId, item.id),
        Math.max(
          STEER_ROW_EXIT_MS + 20,
          STEER_ROW_MIN_VISIBLE_MS - (Date.now() - item.createdAt),
        ),
      ),
    );
    return () => timers.forEach((t) => window.clearTimeout(t));
  }, [paneThreadId, steerQueue]);

  const patchThread = (patch: Parameters<typeof updateThread.mutate>[0]["patch"]) => {
    if (!thread || readOnly) return;
    updateThread.mutate({ id: thread.id, patch }, { onError: (err) => toast.error(err.message) });
  };

  const handleSelectModel = (entry: ModelCatalogEntry) => {
    setModelKey(entry.key);
    setRouteId(entry.routeId);
    patchThread({ modelKey: entry.key, routeId: entry.routeId });
  };

  const handleHarnessChange = (next: HarnessId) => {
    setHarness(next);
    patchThread({ harness: next });
  };

  const handleEffortChange = (next: EffortLevel) => {
    setEffort(next);
    patchThread({ effort: next });
  };

  const handlePlanModeChange = (next: boolean) => {
    setPlanMode(next);
    patchThread({ planMode: next });
  };

  const handlePermissionModeChange = (next: PermissionMode) => {
    setPermissionMode(next);
    patchThread({ permissionMode: next });
  };

  const sendMessage = React.useCallback(
    (
      text: string,
      options: {
        fromComposer?: boolean;
        attachments?: TurnAttachment[];
        planMode?: boolean;
        intent?: TurnIntent;
        forceOptimistic?: boolean;
      } = {},
    ) => {
      if (!thread) return;
      const fromComposer = options.fromComposer ?? true;
      const composer = useComposerStore.getState();
      const baseAttachments = fromComposer
        ? (composer.attachmentsByThread[paneThreadId] ?? EMPTY_ATTACHMENTS).filter(
            (a) => a.kind !== "skill",
          )
        : [];
      const extraAttachments = options.attachments ?? [];
      const outgoing = fromComposer ? [...baseAttachments, ...extraAttachments] : extraAttachments;
      if (!text.trim() && outgoing.length === 0) return;

      const runsOnCloud = thread.runOn === "cloud" || Boolean(target?.machineId);
      const usesOfficialModel = isOfficialSelection(routeId, modelKey);
      if (runsOnCloud || usesOfficialModel) {
        const missing = fundingGate.checkFunding({ runsOnCloud, usesOfficialModel });
        if (missing.length > 0) {
          if (!fromComposer) {
            const restorable = outgoing.filter((a) => a.kind !== "skill");
            useComposerStore
              .getState()
              .restoreDraft(paneThreadId, text, restorable.length > 0 ? restorable : undefined);
          }
          setFundingNeeds(missing);
          setFundingOpen(true);
          return;
        }
      }

      const effectivePlanMode = options.planMode ?? false;
      if (fromComposer) {
        clearDraft(paneThreadId);
        clearAttachments(paneThreadId);
        if (planMode) setPlanMode(false);
      }

      const targetThreadId = paneThreadId;
      const restorable = outgoing.filter((a) => a.kind !== "skill");
      const tempId = `optimistic-${newId()}`;
      if (options.forceOptimistic || !isStreaming) {
        useThreadStreamStore.getState().addOptimisticTurn(targetThreadId, {
          id: tempId,
          threadId: targetThreadId,
          userMessage: text,
          attachments: outgoing.length > 0 ? [...outgoing] : undefined,
          harness,
          modelKey,
          routeId,
          effort,
          fastMode,
          planMode: effectivePlanMode,
          permissionMode,
          intent: options.intent,
          status: "running",
          startedAt: new Date().toISOString(),
        });
      }

      // Use mutateAsync so store reconciliation survives unmount when switching right-pane tabs.
      void sendTurn
        .mutateAsync({
          threadId: targetThreadId,
          input: {
            message: text,
            attachments: outgoing.length > 0 ? [...outgoing] : undefined,
            harness,
            modelKey,
            routeId,
            effort,
            fastMode,
            planMode: effectivePlanMode,
            permissionMode,
            intent: options.intent,
          },
        })
        .then(
          (res) => {
            if (isSteeredTurnResponse(res)) {
              useThreadStreamStore
                .getState()
                .removeOptimisticTurn(targetThreadId, tempId, res.turnId);
              const trimmed = text.trim();
              const messageText = trimmed ? text : "";
              if (outgoing.length > 0) {
                useThreadStreamStore
                  .getState()
                  .rememberSteerAttachments(
                    targetThreadId,
                    [res.steerId, `${res.turnId}:${trimmed}`],
                    [...outgoing],
                  );
              }
              const turnSteers =
                useThreadStreamStore.getState().threads[targetThreadId]?.turnsById[res.turnId]
                  ?.steers ?? [];
              useThreadInteractionStore.getState().enqueueSteer(targetThreadId, {
                id: newId(),
                text: messageText,
                attachments: outgoing.length > 0 ? [...outgoing] : undefined,
                turnId: res.turnId,
                baseline: turnSteers.filter((s) => s.trim() === trimmed).length,
                steerId: res.steerId,
                status: res.status === "delivered" ? "delivered" : "queued",
                createdAt: Date.now(),
              });
              return;
            }
            useThreadStreamStore.getState().replaceOptimisticTurn(targetThreadId, tempId, res);
          },
          (err: Error) => {
            useThreadStreamStore.getState().removeOptimisticTurn(targetThreadId, tempId);
            useComposerStore
              .getState()
              .restoreDraft(targetThreadId, text, restorable.length > 0 ? restorable : undefined);
            toast.error(
              errorCode(err) === "turn_owner_only"
                ? "Another member's turn is running in this thread. Send again when it ends."
                : err.message,
            );
          },
        );
    },
    [
      thread,
      target?.machineId,
      routeId,
      modelKey,
      fundingGate,
      paneThreadId,
      clearDraft,
      clearAttachments,
      planMode,
      isStreaming,
      harness,
      effort,
      fastMode,
      permissionMode,
      sendTurn,
    ],
  );

  const send = (text: string, meta?: ComposerSubmitMeta) => {
    if (questionRouting.answerAsOther && questionRouting.submitText(text)) {
      clearDraft(paneThreadId);
      return;
    }
    const skills: TurnAttachment[] = (meta?.skills ?? []).map((sk) => ({
      id: `skill:${sk.name}`,
      kind: "skill",
      name: sk.name,
      path: sk.path,
    }));
    sendMessage(text, {
      fromComposer: true,
      attachments: skills,
      planMode: meta?.planMode ?? false,
      intent: meta?.intent,
    });
  };

  const handleSteer = (
    text: string,
    meta?: ComposerSubmitMeta,
    options?: { fromComposer?: boolean; attachments?: TurnAttachment[] },
  ) => {
    if (!thread) return;
    const trimmed = text.trim();
    const messageText = trimmed ? text : "";
    const fromComposer = options?.fromComposer ?? true;
    const composer = useComposerStore.getState();
    const uploads = fromComposer
      ? (composer.attachmentsByThread[paneThreadId] ?? EMPTY_ATTACHMENTS).filter(
          (a) => a.kind !== "skill",
        )
      : (options?.attachments ?? []);
    const skills: TurnAttachment[] = (meta?.skills ?? []).map((sk) => ({
      id: `skill:${sk.name}`,
      kind: "skill",
      name: sk.name,
      path: sk.path,
    }));
    const combined = [...uploads, ...skills];
    const steerAttachments = combined.length > 0 ? combined : undefined;
    if (!trimmed && !steerAttachments) return;
    if (fromComposer && trimmed && questionRouting.answerAsOther && questionRouting.submitText(messageText)) {
      clearDraft(paneThreadId);
      return;
    }

    if (fromComposer) {
      clearDraft(paneThreadId);
      if (steerAttachments) clearAttachments(paneThreadId);
      if (planMode) setPlanMode(false);
    }

    const targetThreadId = paneThreadId;
    const turnId = activeTurnId;
    const baseline = turnId
      ? (stream?.turnsById[turnId]?.steers ?? []).filter((s) => s.trim() === trimmed).length
      : 0;
    const queueId = newId();
    if (steerAttachments && turnId) {
      useThreadStreamStore
        .getState()
        .rememberSteerAttachments(targetThreadId, [`${turnId}:${trimmed}`], steerAttachments);
    }
    useThreadInteractionStore.getState().enqueueSteer(targetThreadId, {
      id: queueId,
      text: messageText,
      attachments: steerAttachments,
      turnId,
      baseline,
      status: "sending",
      createdAt: Date.now(),
    });
    const restorable = uploads.filter((a) => a.kind !== "skill");
    // Use mutateAsync so steer reconciliation survives unmount when switching right-pane tabs.
    void steerTurn
      .mutateAsync({
        threadId: targetThreadId,
        text: messageText,
        attachments: steerAttachments,
        intent: meta?.intent,
      })
      .then(
        (receipt) => {
          if (steerAttachments && receipt?.steerId) {
            useThreadStreamStore
              .getState()
              .rememberSteerAttachments(
                targetThreadId,
                [receipt.steerId, `${receipt.turnId ?? turnId ?? ""}:${trimmed}`],
                steerAttachments,
              );
          }
          useThreadInteractionStore.getState().updateSteer(targetThreadId, queueId, {
            status: receipt?.status === "delivered" ? "delivered" : "queued",
            steerId: receipt?.steerId,
            turnId: receipt?.turnId ?? turnId,
          });
        },
        (err: Error) => {
          useThreadInteractionStore.getState().removeSteer(targetThreadId, queueId);
          if (errorCode(err) === "no_active_turn") {
            // Turn finished while steering: send directly with an optimistic turn without wiping live drafts.
            sendMessage(text, {
              fromComposer: false,
              attachments: steerAttachments,
              forceOptimistic: true,
              intent: meta?.intent,
            });
            return;
          }
          useComposerStore
            .getState()
            .restoreDraft(targetThreadId, text, restorable.length > 0 ? restorable : undefined);
          toast.error(err.message);
        },
      );
  };

  // Restored queued steers are never auto-sent on their own (TON-129): mark existing rows as
  // restored on mount/thread switch, then settle them once fresh server detail arrives.
  React.useLayoutEffect(() => {
    useThreadInteractionStore.getState().markSteersRestored(paneThreadId);
  }, [paneThreadId]);
  const steerStateReady = Boolean(detail && stream);
  const liveActiveTurnId =
    detail?.liveActive && detail.activeTurnId ? detail.activeTurnId : null;
  const serverDetailLoaded = Boolean(
    detail && stream && !stream.hydratedFromSnapshot && !detailFetching,
  );
  React.useEffect(() => {
    if (!serverDetailLoaded || !detail) return;
    const interactions = useThreadInteractionStore.getState();
    let queue = interactions.steerQueueByThread[paneThreadId] ?? [];
    if (!queue.some((q) => q.restored && q.acknowledgedAt === undefined)) return;
    const fresh = useThreadStreamStore.getState().threads[paneThreadId];
    const acked = acknowledgeSteers(
      queue,
      (turnId) => fresh?.turnsById[turnId]?.steers,
      Date.now(),
      collectDeliveredSteerIds(fresh),
    );
    if (acked) {
      interactions.setSteerQueue(paneThreadId, acked);
      queue = acked;
    }
    const known = new Set((detail.turns ?? []).map((t) => t.id));
    const streamTurns = fresh?.turnsById ?? {};
    const oldestIndex = detail.oldestTurnIndex ?? 1;
    const { drop, toComposer } = settleRestoredSteers(queue, {
      liveActiveTurnId,
      turnExists: (turnId) => {
        if (known.has(turnId) || turnId in streamTurns) return true;
        return Boolean(detail.hasMoreTurns) && oldestIndex > 1;
      },
    });
    if (drop.length === 0 && toComposer.length === 0) return;
    const settledIds = new Set([...drop, ...toComposer].map((q) => q.id));
    interactions.setSteerQueue(paneThreadId, (prev) =>
      prev.filter((q) => !settledIds.has(q.id)),
    );
    if (toComposer.length > 0) {
      const merged = mergeQueuedSteers(toComposer);
      useComposerStore.getState().restoreDraft(paneThreadId, merged.text, merged.attachments);
      toast.message("Unsent message moved back to the composer");
    }
  }, [paneThreadId, serverDetailLoaded, detail, liveActiveTurnId, steerQueue]);

  // When a turn ends without consuming queued steers, combine and send them (or restore to
  // composer if the turn was cancelled) so steers are never left stranded in the queue.
  React.useEffect(() => {
    if (!steerStateReady) return;
    const undelivered = findUndeliveredSteers(steerQueue, activeTurnId, liveActiveTurnId);
    if (undelivered.length === 0) return;
    const timer = window.setTimeout(() => {
      const currentQueue =
        useThreadInteractionStore.getState().steerQueueByThread[paneThreadId] ?? [];
      const still = findUndeliveredSteers(currentQueue, activeTurnId, liveActiveTurnId);
      if (still.length === 0) return;
      const stillIds = new Set(still.map((s) => s.id));
      useThreadInteractionStore.getState().setSteerQueue(paneThreadId, (queue) =>
        queue.filter((q) => !stillIds.has(q.id)),
      );
      const merged = mergeQueuedSteers(still);
      const lastTurnId = still[still.length - 1]?.turnId;
      const lastTurnStatus = lastTurnId
        ? useThreadStreamStore.getState().threads[paneThreadId]?.turnsById[lastTurnId]?.status
        : undefined;
      if (lastTurnStatus === "cancelled") {
        useComposerStore
          .getState()
          .restoreDraft(paneThreadId, merged.text, merged.attachments);
        toast.message("Turn stopped — queued messages moved back to composer");
      } else {
        sendMessage(merged.text, {
          fromComposer: false,
          attachments: merged.attachments,
          forceOptimistic: true,
        });
      }
    }, 1200);
    return () => window.clearTimeout(timer);
  }, [paneThreadId, steerStateReady, steerQueue, activeTurnId, liveActiveTurnId, sendMessage]);

  const withdrawSteer = React.useCallback(
    (item: QueuedSteer, onDone: (ok: boolean) => void) => {
      if (item.localOnly || !item.steerId) {
        onDone(true);
        return;
      }
      updateQueued(item.id, { busy: true });
      void cancelSteer
        .mutateAsync({ threadId: paneThreadId, steerId: item.steerId })
        .then(
          () => onDone(true),
          (err: Error) => {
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
        );
    },
    [paneThreadId, cancelSteer, updateQueued],
  );

  const handleEditQueued = (item: QueuedSteer) =>
    withdrawSteer(item, (ok) => {
      if (!ok) return;
      dismissQueued(item.id);
      useComposerStore.getState().restoreDraft(paneThreadId, item.text, item.attachments);
    });

  const handleRemoveQueued = (item: QueuedSteer) =>
    withdrawSteer(item, (ok) => {
      if (ok) dismissQueued(item.id);
    });

  const handleSendNowQueued = async (item: QueuedSteer) => {
    if (item.localOnly) {
      dismissQueued(item.id);
      sendMessage(item.text, {
        fromComposer: false,
        attachments: item.attachments,
        forceOptimistic: true,
      });
      return;
    }
    const queuedOnServer = steerQueue.filter(
      (q) => !q.localOnly && q.acknowledgedAt === undefined && q.status === "queued" && q.steerId,
    );
    if (queuedOnServer.length > 1) {
      for (const q of queuedOnServer) updateQueued(q.id, { busy: true });
      const results = await Promise.allSettled(
        queuedOnServer.map((q) =>
          cancelSteer.mutateAsync({ threadId: paneThreadId, steerId: q.steerId! }),
        ),
      );
      const fulfilled: QueuedSteer[] = [];
      const rejectedItems: Array<{ item: QueuedSteer; reason: unknown }> = [];
      results.forEach((r, idx) => {
        const q = queuedOnServer[idx]!;
        if (r.status === "fulfilled") fulfilled.push(q);
        else rejectedItems.push({ item: q, reason: r.reason });
      });
      if (rejectedItems.length > 0) {
        for (const { item: q } of rejectedItems) updateQueued(q.id, { busy: false });
        if (fulfilled.length > 0) {
          // Server already deleted the fulfilled steers: remove them from the queue and
          // restore them to the composer so they aren't stranded or silently dropped.
          const mergedFulfilled = mergeQueuedSteers(fulfilled);
          for (const q of fulfilled) dismissQueued(q.id);
          useComposerStore
            .getState()
            .restoreDraft(paneThreadId, mergedFulfilled.text, mergedFulfilled.attachments);
        }
        const alreadyDelivered = rejectedItems.some(
          ({ reason }) =>
            errorCode(reason) === "already_delivered" ||
            errorCode(reason) === "steer_delivered",
        );
        if (alreadyDelivered) {
          toast.message("Already delivered to the agent");
        } else {
          const msg =
            rejectedItems[0]?.reason instanceof Error
              ? rejectedItems[0].reason.message
              : "Couldn't re-merge queued messages";
          toast.error(msg);
        }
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

  const setupView = React.useMemo(
    () =>
      setupEnvironmentView(thread?.checkoutStatus, {
        isCloud: onCloud,
        branch: thread?.branch,
        setupScript: project?.setupScript,
      }),
    [thread?.checkoutStatus, onCloud, thread?.branch, project?.setupScript],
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

  const showJumpToLatest = !pinnedToBottom && (stream?.turnOrder.length ?? 0) > 0;
  const jumpPresence = usePresence(showJumpToLatest ? true : null);
  const hasMinimizedPill =
    !readOnly &&
    Boolean(
      (activeApproval && approvalMinimized) ||
        (activeQuestion && questionMinimized) ||
        planDock === "pill" ||
        (activeQuestion && activeTrayKind !== "question"),
    );
  const showPillStrip = Boolean(hasMinimizedPill || jumpPresence.value);

  const gitData = gitQuery.data;

  return (
    <ThreadReadOnlyContext.Provider value={readOnly}>
      <ThreadEntityResolverProvider
        projectId={thread?.projectId}
        captainId={thread?.isCaptain ? paneThreadId : thread?.captainId}
        threadId={paneThreadId}
        onSelectIssue={onOpenIssue}
        onNavigateThread={onOpenThread}
      >
        <div
          data-slot="pane-thread-view"
          data-pane-thread-id={paneThreadId}
          className={cn("@container/pane relative flex min-h-0 flex-1 flex-col overflow-hidden", className)}
        >
          {/* Soft top scroll fade below the pane tab bar */}
          <div
            aria-hidden="true"
            data-slot="transcript-top-fade"
            className="pointer-events-none absolute inset-x-0 top-0 z-10 h-6 bg-gradient-to-b from-panel from-15% via-panel/65 via-55% to-transparent"
          />

          {thread?.archived && (
            <div
              data-slot="pane-thread-archived-banner"
              className="flex shrink-0 items-center justify-between gap-2 border-b-[0.5px] border-border-1 bg-secondary/40 px-3 py-1.5 text-caption text-muted-foreground-2"
            >
              <span className="inline-flex items-center gap-1.5">
                <Archive className="size-3.5 shrink-0" aria-hidden="true" />
                <span>Archived thread</span>
              </span>
              {!readOnly && (
                <button
                  type="button"
                  onClick={() => patchThread({ archived: false })}
                  className="cursor-pointer rounded-sm px-1.5 py-0.5 text-caption font-medium text-foreground/85 transition-colors hover:bg-secondary hover:text-foreground"
                >
                  Unarchive
                </button>
              )}
            </div>
          )}

          {!stream && !error ? (
            <TranscriptSkeleton />
          ) : error && !stream ? (
            <div className="flex flex-1 flex-col items-center justify-center gap-1 px-6 text-center">
              <p className="text-label font-medium text-destructive">Couldn&apos;t load thread</p>
              <p className="text-caption text-muted-foreground-2">{error.message}</p>
            </div>
          ) : (
            <TranscriptList
              key={paneThreadId}
              threadId={paneThreadId}
              targetId={thread?.targetId}
              isCloud={onCloud}
              cwd={effectiveCwd || thread?.cwd}
              stream={stream}
              tasks={threadTasks}
              activeTurnId={activeTurnId}
              hasMoreTurns={hasMoreTurns}
              loadingEarlier={loadingEarlier}
              totalTurns={totalTurns}
              onLoadEarlier={loadEarlier}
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
                    retentionSeconds={cloudConfigQuery.data?.limits?.pausedRetentionSeconds}
                  />
                ) : undefined
              }
            />
          )}

          {/* Bottom dock: soft scroll fade, floating pills, trays, composer, and footer */}
          <div className="relative z-10 shrink-0 bg-panel px-3 pt-1 pb-2.5">
            <div
              aria-hidden="true"
              className="pointer-events-none absolute inset-x-0 bottom-full h-9 bg-gradient-to-t from-panel from-15% via-panel/60 via-55% to-transparent"
            />

            {showPillStrip && (
              <div
                data-slot="pane-bottom-dock-pills"
                className="pointer-events-none absolute inset-x-0 bottom-full z-20 px-3 pb-2"
              >
                <div className="flex flex-wrap items-center justify-center gap-1.5">
                  <div className="pointer-events-auto flex flex-wrap items-center gap-1.5">
                    {!readOnly && activeApproval && approvalMinimized && (
                      <button
                        type="button"
                        onClick={() => setMinimizedApprovalId(null)}
                        className={DOCK_PILL_CLASS}
                      >
                        <ShieldAlert className="size-3.5 text-muted-foreground-2" />
                        <span>
                          Approval
                          {pendingApprovals.length > 1 ? ` (${pendingApprovals.length})` : ""}
                        </span>
                      </button>
                    )}

                    {!readOnly &&
                      activeQuestion &&
                      (questionMinimized || activeTrayKind !== "question") && (
                      <button
                        type="button"
                        onClick={() => {
                          setMinimizedQuestionId(null);
                          if (activeApproval) setMinimizedApprovalId(activeApproval.approvalId);
                        }}
                        className={DOCK_PILL_CLASS}
                      >
                        <HelpCircle className="size-3.5 text-muted-foreground-2" />
                        <span>Question</span>
                      </button>
                    )}

                    {!readOnly && activePlan && planDock === "pill" && (
                      <span
                        data-slot="plan-pill"
                        className={cn(DOCK_PILL_CLASS, "group/plan-pill gap-1 pr-1")}
                      >
                        <button
                          type="button"
                          onClick={() => {
                            setMinimizedPlanId(null);
                            if (activeApproval) setMinimizedApprovalId(activeApproval.approvalId);
                            if (activeQuestion) setMinimizedQuestionId(activeQuestion.questionId);
                          }}
                          className="inline-flex cursor-pointer items-center gap-1.5 outline-none"
                        >
                          <FileText className="size-3.5 text-foreground/75" />
                          <span>Plan</span>
                        </button>
                        <button
                          type="button"
                          aria-label="Dismiss plan"
                          onClick={() => setDismissedPlanId(activePlan.planId)}
                          className="inline-flex size-5 cursor-pointer items-center justify-center rounded-sm text-muted-foreground-2 opacity-60 transition-[opacity,background-color] group-hover/plan-pill:opacity-100 hover:bg-secondary hover:text-foreground focus-visible:opacity-100"
                        >
                          <X className="size-3" />
                        </button>
                      </span>
                    )}

                    {jumpPresence.value && (
                      <button
                        type="button"
                        onClick={() => scrollToBottomRef.current?.("smooth")}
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
                </div>
              </div>
            )}

            <div className="flex flex-col gap-1.5">
              {activeTrayKind === "approval" && activeApproval && !readOnly && (
                <ApprovalTray
                  threadId={paneThreadId}
                  targetId={thread?.targetId}
                  cwd={effectiveCwd || thread?.cwd}
                  approvals={pendingApprovals}
                  minimized={approvalMinimized}
                  onMinimizedChange={(min) =>
                    setMinimizedApprovalId(min ? activeApproval.approvalId : null)
                  }
                />
              )}

              {activeTrayKind === "question" && activeQuestion && !readOnly && (
                <QuestionTray
                  threadId={paneThreadId}
                  block={activeQuestion}
                  harness={thread?.harness}
                  minimized={questionMinimized}
                  onMinimizedChange={(min) =>
                    setMinimizedQuestionId(min ? activeQuestion.questionId : null)
                  }
                />
              )}

              {activePlan && planDock !== "hidden" && !readOnly && (
                <PlanTray
                  threadId={paneThreadId}
                  plan={activePlan}
                  minimized={activeTrayKind !== "plan"}
                  onMinimizedChange={(min) => setMinimizedPlanId(min ? activePlan.planId : null)}
                  onPlanApproved={(mode) => {
                    setPermissionMode(mode);
                    exitPanePlanMode(paneThreadId);
                  }}
                />
              )}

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

              {!readOnly && (
                <ComposerCreditsNotice
                  usesOfficialModel={isOfficialSelection(routeId, modelKey)}
                  runsOnCloud={onCloud}
                />
              )}

              {readOnly ? (
                <ReadOnlyComposer ownerName={ownerName} isCaptain={thread?.isCaptain} />
              ) : (
                <ComposerCard
                  threadId={paneThreadId}
                  draftKey={paneThreadId}
                  sideThread={Boolean(thread?.parentThreadId)}
                  onSubmit={send}
                  onSteer={handleSteer}
                  onCancel={() =>
                    cancelTurn.mutate(paneThreadId, {
                      onError: (err) => toast.error(err.message),
                    })
                  }
                  onCompact={() =>
                    compactThread.mutate(paneThreadId, {
                      onSuccess: () => toast.success("Compacted thread context"),
                      onError: (err) => toast.error(err.message),
                    })
                  }
                  onClear={() => {
                    clearDraft(paneThreadId);
                    clearAttachments(paneThreadId);
                  }}
                  isStreaming={isStreaming}
                  isSubmitting={sendTurn.isPending}
                  placeholder={
                    questionRouting.answerAsOther
                      ? questionRouting.placeholder
                      : "Ask anything, @ to mention, / for commands"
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
                  onFastModeChange={(next) => {
                    setFastMode(next);
                    patchThread({ fastMode: next });
                  }}
                  planMode={planMode}
                  onPlanModeChange={handlePlanModeChange}
                  permissionMode={permissionMode}
                  onPermissionModeChange={handlePermissionModeChange}
                  attachments={attachments}
                  onAddAttachment={(att) => addAttachment(att, paneThreadId)}
                  onRemoveAttachment={(id) => removeAttachment(id, paneThreadId)}
                />
              )}

              {/* Below-composer runtime strip + token count / live status */}
              <div className="flex min-w-0 items-center justify-between gap-2 px-0.5 text-micro text-muted-foreground-2">
                <div className="flex min-w-0 flex-1 items-center overflow-hidden">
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
                      activeTurnId ? stream?.turnsById[activeTurnId]?.sandboxStatus : undefined
                    }
                  />
                </div>

                <div className="flex shrink-0 items-center gap-2">
                  {wsStatus === "reconnecting" && <span>Reconnecting…</span>}
                  {stream?.rateLimit?.message && (
                    <span className="truncate text-muted-foreground-1">
                      {stream.rateLimit.message}
                    </span>
                  )}
                  {usageTotals.totalTokens > 0 && (
                    <span
                      data-slot="pane-thread-tokens"
                      className="shrink-0 whitespace-nowrap text-muted-foreground-3 tabular-nums"
                    >
                      {formatTokens(usageTotals.totalTokens)} tokens
                    </span>
                  )}
                </div>
              </div>
            </div>
          </div>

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
