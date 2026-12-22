import * as React from "react";
import {
  composerFolder,
  useThreadFolder,
  withStoredFolder,
  useBotPRs,
  useCaptainCrew,
  useCaptainCrewUsage,
  useComposerStore,
  useProjects,
  useSetThreadUnread,
  useTargetGit,
  useTargets,
  useThreadAccess,
  useThreadPRs,
  useWorkspaceMembers,
  type PullRequestInfo,
  type ThreadDetail,
  type ThreadStreamState,
  type TurnRecord,
} from "@ton618/core";
import { getThreadStatusMeta } from "../common/format";
import {
  hasLeadingPlanToken,
  stripLeadingPlanToken,
} from "../composer/composer-logic";
import {
  extractPullRequestRefsFromBlocks,
  resolvePullRequestRefs,
} from "../git/pr-refs";
import { useWorkstreamChatRoom } from "../workstreams";
import { useActivitySummary } from "./activity-tray";
import { useKeepUnreadWhileOpen } from "./keep-unread";
import { setupEnvironmentView } from "./setup-environment-model";
import {
  combineCaptainUsage,
  computeGitChangeStats,
  computeThreadUsageTotals,
} from "./thread-metrics";
import {
  collectThreadTasks,
  getSubagentDisplayName,
  getTaskTokens,
} from "./transcript-model";
import { useThreadCloudSandbox } from "./use-auto-wake-cloud";
import { captainMode, useThreadLayoutShape, type ChatRouteKind } from "./thread-layout-shape";
import { useStaleTurn } from "./use-stale-turn";
import { resolveFilesCwd } from "./workspace-files-state";

export interface UseThreadDerivedParams {
  threadId: string | undefined;
  /** The chat route the page is mounted at (`/workstreams/:id`, `/captains/:id`, `/bots/:id`), else null. */
  chatRouteKind: ChatRouteKind | null;
  detail: ThreadDetail | undefined;
  stream: ThreadStreamState | undefined;
}

export function useThreadDerived({
  threadId,
  chatRouteKind,
  detail,
  stream,
}: UseThreadDerivedParams) {
  const targetsQuery = useTargets();
  const projectsQuery = useProjects();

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

  // Captain chat vs transcript, decided from the first frame (TON-345): a chat route draws the chat
  // before the detail answers; `/threads/:id` only when the fresh detail says "captain".
  const layoutShape = useThreadLayoutShape(threadId, thread, stream, chatRouteKind);
  // The panel's captain mode: the chat decision, and on a chat route also while a contradiction
  // is pending (the route redirects once the detail lands), so the panel never flips twice.
  const isBot = captainMode(layoutShape, chatRouteKind);
  // Captain-only requests (crew, PRs, panel data) start only for a captain this session confirmed:
  // a stale link or snapshot never fires them (TON-345 M1). The panel holds its skeleton meanwhile.
  const captainQueries = layoutShape.chat && layoutShape.confirmed;
  const panelHold = layoutShape.pending || (isBot && !layoutShape.confirmed);
  // Workstreams (TON-228) and personal captains: a chat with avatars on every message.
  const chatRoom = useWorkstreamChatRoom(layoutShape);
  const queuedMessages = detail?.queuedMessages;

  // TON-116: a thread the caller can view but not change is read-only (the server enforces it).
  const access = useThreadAccess(thread);
  const readOnly = Boolean(thread) && !access.canEdit;
  const ownerMembers = useWorkspaceMembers(
    readOnly ? thread?.workspaceId : undefined,
    { staleTime: 60_000 },
  );
  const ownerMember = ownerMembers.data?.find(
    (m) => m.userId === thread?.createdByUserId,
  );
  const ownerName = ownerMember
    ? ownerMember.name?.trim() || ownerMember.email?.split("@")[0]
    : undefined;

  const teamCaptain = layoutShape.workstream;
  const hasProject = Boolean((thread ?? layoutShape.known)?.projectId);
  const panelDefaults = React.useMemo(
    () => ({ isBot, hasProject, isWorkstream: teamCaptain }),
    [isBot, hasProject, teamCaptain],
  );

  const targets = targetsQuery.data ?? [];
  const target = React.useMemo(
    () => targets.find((t) => t.id === thread?.targetId),
    [targets, thread?.targetId],
  );
  const projects = projectsQuery.data ?? [];
  const project = React.useMemo(
    () =>
      thread?.projectId
        ? projects.find((p) => p.id === thread.projectId)
        : undefined,
    [projects, thread?.projectId],
  );

  const crewQuery = useCaptainCrew(captainQueries ? threadId : undefined, {
    enabled: Boolean(captainQueries && threadId),
    // Keeps the "N crew working" pill current while the Overview (which polls faster) is closed.
    refetchInterval: 10_000,
  });
  const crewUsageQuery = useCaptainCrewUsage(captainQueries ? threadId : undefined, {
    enabled: Boolean(captainQueries && threadId),
    refetchInterval: 10_000,
  });
  const botPRsQuery = useBotPRs(captainQueries ? threadId : undefined, {
    enabled: Boolean(captainQueries && threadId),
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

  // Every view of the thread's folder reads this one answer (TON-367).
  const folder = useThreadFolder(
    thread,
    target,
    thread?.worktreePath || thread?.cwd || projectCwdForTarget || target?.defaultCwd,
  );
  const effectiveCwd = folder.cwd;
  // The Files views browse the project's checkout: on a cloud machine shared across projects
  // that is `/workspace/<project>`, never a local path from another target or the bare root.
  const filesFolder = React.useMemo(
    () => withStoredFolder(folder, resolveFilesCwd({ thread, project, target })),
    [folder, thread, project, target],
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
  const activeTurnOwner = activeTurnId
    ? stream?.turnsById[activeTurnId]?.senderUserId
    : undefined;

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
  const activitySummary = useActivitySummary(threadTasks, thread);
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

  const { onCloud, idleSandbox, cloudConfig } = useThreadCloudSandbox({
    thread,
    target,
    canEdit: access.canEdit,
    isStreaming,
    sandboxStatus: activeTurnId ? stream?.turnsById[activeTurnId]?.sandboxStatus : undefined,
    usedCloud: detail?.turns?.some((t) => Boolean(t.sandboxRequestId)),
  });
  const statusMeta = getThreadStatusMeta(effectiveStatus);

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

  const ownUsageTotals = React.useMemo(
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

  return {
    thread,
    layoutShape,
    isBot,
    captainQueries,
    panelHold,
    chatRoom,
    queuedMessages,
    access,
    readOnly,
    ownerName,
    panelDefaults,
    targets,
    targetsLoading: targetsQuery.isLoading,
    target,
    project,
    crew: crewQuery.data,
    threadPRs,
    branchPr: threadPRsQuery.data?.branchPr,
    entityPRs,
    folder,
    filesFolder,
    effectiveCwd,
    filesCwd: filesFolder.cwd,
    composerCwd: composerFolder(folder),
    gitData,
    diffStats,
    exitThreadPlanMode,
    activeTurnId,
    activeTurnOwner,
    transcriptStream,
    threadTasks,
    activitySummary,
    isStreaming,
    onCloud,
    idleSandbox,
    cloudConfig,
    statusMeta,
    ownUsageTotals,
    displayUsageTotals,
    usageLoading,
    subagentUsage,
    setupView,
  };
}
