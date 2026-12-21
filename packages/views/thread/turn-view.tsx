import * as React from "react";
import {
  localSendIdFor,
  useApi,
  useComposerStore,
  useEditTurn,
  usePlatform,
  useShellStore,
  useThread,
  type ChatBlock,
  type Thread,
  type TurnRecord,
} from "@ton618/core";
import {
  cn,
  isServerAssetSrc,
  parseDriveFileHref,
  toast,
  useKeysAtMount,
} from "@ton618/ui";
import { formatRelativeTimeAgo } from "../common/format";
import { getWorkspacePanelStore } from "../workspace-panel/workspace-panel-store";
import { useChatRoom } from "../workstreams/chat-presentation";
import {
  WorkstreamCaptainFrame,
  deriveWorkstreamTurnMeta,
} from "../workstreams/workstream-message-row";
import {
  hasActiveCrewInChat,
  messageOrigin,
  resolveChatPerson,
  stripConnectorMetadata,
  turnSenderId,
} from "../workstreams/workstream-model";
import {
  isSilentCompletedChatTurn,
  isSilentReplyText,
} from "./chat-silent-turn-model";
import { CrewSteerLabelsContext } from "./crew-steer-labels";
import { CrewUpdateTurn, useCrewSteerLabelMap, useCrewUpdateDecision } from "./crew-update-turn";
import { resolveInboundMessage } from "./inbound-message";
import { SERVER_RESTARTED_CODE, SERVER_RESTARTED_LABEL } from "./llm-error-notice";
import { TurnRetryLine } from "./machine-turn-status";
import { isOutcomeCommand, outcomeCommandGoal } from "./outcome-command";
import { SetupEnvironmentLine } from "./setup-environment-block";
import type { SetupEnvironmentView } from "./setup-environment-model";
import { useThreadReadOnly } from "./thread-read-only";
import {
  estimateTokensFromBlocks,
  isMainAgentStreaming,
  lastMainAgentActivityMs,
  parseTimeMs,
  partitionTurnBlocks,
  shouldShowWaitingHint,
  splitTurnIntoSegments,
  type WaitingHint,
} from "./transcript-model";
import {
  AttachmentThumbnailImage,
  AttachmentThumbnails,
  InlineHighlightedText,
  PLAN_PREFIX_RE,
} from "./turn-attachments";
import { TurnErrorLine, TurnFailedFallback } from "./turn-error-notice";
import { ChatRowGap, chatPromptRow, useChatTail } from "./chat-row-rhythm";
import { ChatSendEnter } from "./chat-send-enter";
import { TurnSegmentStream } from "./turn-segment-stream";
import { buildAggregateSummary } from "./work-aggregate-summary";
import { TurnFooter, TurnPreStreamStatus } from "./turn-status-lines";
import { TurnUserPrompt, rewoundToast } from "./turn-user-prompt";

export {
  AttachmentThumbnailImage,
  AttachmentThumbnails,
  InlineHighlightedText,
  TurnErrorLine,
  buildAggregateSummary,
  rewoundToast,
};

/**
 * Fallback gap after the main agent's last output before an active turn without
 * a server `turn_waiting` signal reads as "waiting". Must exceed long LLM
 * thinking/reasoning pauses between tool calls so `WorkGroup` never flips
 * Working ↔ Worked and makes subagent cards twitch. Real idle waits after an
 * intermediate `result` set `turn.waitingOnTasks` and switch immediately.
 */
const MAIN_AGENT_QUIET_MS = 90_000;

/**
 * Is the main agent itself working (streaming, running a tool, or between two
 * of those moments)? Settles to false a few seconds after its last output so
 * the header can switch to "Waiting for N subagents" without flickering.
 *
 * `sinceMs` is when the segment began (turn start or the last steer): a segment
 * where the main agent hasn't produced anything yet counts from then, so a fresh
 * turn reads "Working" rather than "Waiting for" an earlier turn's subagents.
 */
function useMainAgentBusy(
  blocks: readonly ChatBlock[],
  active: boolean,
  sinceMs?: number,
): boolean {
  const streaming = active && isMainAgentStreaming(blocks);
  const lastMs = active ? (lastMainAgentActivityMs(blocks) ?? sinceMs) : undefined;
  const [, forceTick] = React.useState(0);
  const quietForMs = lastMs !== undefined ? Date.now() - lastMs : Infinity;
  const recentlyActive = quietForMs < MAIN_AGENT_QUIET_MS;
  // Keyed on `lastMs`, not the render-time gap: that changed on every render and re-armed
  // the timer each time (TON-45).
  React.useEffect(() => {
    if (!active || streaming || !recentlyActive || lastMs === undefined) return;
    const timer = window.setTimeout(
      () => forceTick((n) => n + 1),
      Math.max(50, MAIN_AGENT_QUIET_MS - (Date.now() - lastMs)),
    );
    return () => window.clearTimeout(timer);
  }, [active, streaming, recentlyActive, lastMs]);
  return streaming || (active && recentlyActive);
}

/**
 * How long a live turn must stay quiet after a finished message before a Working line shows
 * under it. Most turns end within ~3s of their last text (p90 2.8s); this keeps that normal
 * ending from flashing a line, while a turn that keeps going says so.
 */
const TEXT_SETTLED_WORKING_MS = 4_000;

/**
 * True once `when` has held and `sinceMs` is at least `quietMs` old. Never sets state per
 * render: one timer re-arms when its inputs change (TON-95).
 */
function useQuietFor(
  when: boolean,
  sinceMs: number | undefined,
  quietMs: number,
): boolean {
  const [, forceTick] = React.useState(0);
  const quietForMs = when && sinceMs !== undefined ? Date.now() - sinceMs : 0;
  const reached = when && sinceMs !== undefined && quietForMs >= quietMs;
  React.useEffect(() => {
    if (!when || sinceMs === undefined || reached) return;
    const timer = window.setTimeout(
      () => forceTick((n) => n + 1),
      Math.max(50, quietMs - (Date.now() - sinceMs)),
    );
    return () => window.clearTimeout(timer);
  }, [when, sinceMs, reached, quietMs]);
  return reached;
}

export interface TurnViewProps {
  threadId: string;
  targetId?: string;
  isCloud?: boolean;
  cwd?: string;
  turn: TurnRecord;
  blocks: readonly ChatBlock[];
  isActiveTurn?: boolean;
  /** Some turn in the thread is running (rewind is unavailable). */
  threadBusy?: boolean;
  onOpenDiff?: (filePath?: string) => void;
  onOpenFile?: (path: string, opts?: { isDir?: boolean }) => void;
  /** Background work still running (only for the newest turn). */
  waitingHint?: WaitingHint | null;
  /** A later turn exists (proposed plans here were never reviewed). */
  isLatestTurn?: boolean;
  /** The thread's repository is still being cloned / prepared ("acme/web"): the active turn
   * waits for it, so it says so instead of "Working". */
  waitingForRepo?: string;
  /**
   * The thread's environment setup when it belongs to this turn (TON-88): while running it is
   * the turn's status line, on failure its error line, and once ready a row folded into the
   * turn's first "Worked for" group.
   */
  setupView?: SetupEnvironmentView | null;
  /** Thread for the setup line's inline fix. */
  setupThread?: Pick<Thread, "id" | "projectId" | "title">;
  /** The rendered turn right above (chat rhythm: who spoke last, TON-335). */
  prevTurnId?: string;
}

export const TurnView = React.memo(function TurnView({
  threadId,
  targetId,
  isCloud = false,
  cwd,
  turn,
  blocks,
  isActiveTurn = false,
  threadBusy = false,
  onOpenDiff,
  onOpenFile,
  waitingHint,
  isLatestTurn = true,
  waitingForRepo,
  setupView,
  setupThread,
  prevTurnId,
}: TurnViewProps): React.JSX.Element {
  const platform = usePlatform();
  const editTurn = useEditTurn();
  const readOnly = useThreadReadOnly();

  /** Sent as `/outcomes new` (TON-176): shown as the command token, not as "New outcome:". */
  const outcomeCommand = isOutcomeCommand(turn.intent);
  const userMessageText = React.useMemo(
    () =>
      outcomeCommand
        ? outcomeCommandGoal(turn.userMessage)
        : turn.planMode
          ? turn.userMessage.replace(PLAN_PREFIX_RE, "")
          : turn.source?.kind === "connector"
            ? stripConnectorMetadata(turn.userMessage)
            : turn.userMessage,
    [outcomeCommand, turn.planMode, turn.userMessage, turn.source?.kind],
  );
  // The captain's name for the command's status line (the page already holds this thread).
  const captainTitle = useThread(threadId, { enabled: false }).data?.thread.title;

  /**
   * Chat presentation (TON-228): a workstream (or a captain set to chat) draws every human
   * message with its sender and folds the captain's steps away once it has answered.
   */
  const room = useChatRoom();
  const chatOrigin = room ? messageOrigin(turn.source) : undefined;
  // A person writing from a chat app (Lark) is still a person in the room: drawn as their
  // message with a small "from Lark" mark, not as an integration card.
  const chatPersonFromConnector = Boolean(room && chatOrigin?.via && turn.senderUserId);
  /** Non-null when an agent or integration (not the owner) sent this turn's message. */
  const hasFileAttachments = Boolean(turn.attachments?.some((a) => a.kind === "file"));
  const inboundMessage = React.useMemo(
    () =>
      chatPersonFromConnector
        ? null
        : resolveInboundMessage(turn.userMessage, turn.source, hasFileAttachments),
    [turn.userMessage, turn.source, chatPersonFromConnector, hasFileAttachments],
  );
  const chatSender = React.useMemo(
    () =>
      room
        ? resolveChatPerson(
            turnSenderId(turn, room.viewerId) ?? room.defaultSenderUserId,
            room.members,
            room.viewerId,
          )
        : null,
    [room, turn],
  );
  // Message rhythm (TON-335): who spoke right above this turn, and who its prompt is from.
  const prevTail = useChatTail(room ? prevTurnId : undefined);
  const promptRow = room ? chatPromptRow(turn, Boolean(inboundMessage), chatSender) : undefined;

  // Retry a failed turn (F14): the same message and attachments, sent again in its place with
  // the composer's current model (so a model or connection fixed meanwhile is used). The
  // server keeps the stored attachments when none are sent.
  // A server update (restart, crash, drain cap) ended the turn, not the user (TON-145): a quiet
  // note with Retry instead of a bare "Cancelled". The next message resumes the same session.
  const interruptedByServer =
    turn.status === "cancelled" && turn.errorCode === SERVER_RESTARTED_CODE;
  const canRetry =
    (turn.status === "failed" || interruptedByServer) &&
    isLatestTurn &&
    !isActiveTurn &&
    !threadBusy &&
    !inboundMessage &&
    turn.errorCode !== "checkout_failed" &&
    (Boolean(turn.userMessage.trim()) || (turn.attachments?.length ?? 0) > 0);
  const retryTurn = () => {
    if (editTurn.isPending) return;
    const { harness, modelKey, routeId, effort, fastMode, permissionMode } =
      useComposerStore.getState();
    editTurn.mutate(
      {
        threadId,
        turnId: turn.id,
        input: {
          message: turn.userMessage,
          harness: harness || turn.harness,
          modelKey: modelKey || turn.modelKey,
          routeId: routeId || turn.routeId,
          effort: effort || turn.effort,
          fastMode,
          planMode: turn.planMode ?? false,
          permissionMode,
          intent: turn.intent,
        },
      },
      { onError: (err) => toast.error(`Couldn't retry: ${err.message}`) },
    );
  };

  const api = useApi();
  const handleOpenDrivePath = React.useCallback(
    (drivePath: string) => {
      getWorkspacePanelStore().openDriveFile(threadId, drivePath, { isBot: true });
      useShellStore.getState().setBotWorkspacePanelOpen(threadId, true);
    },
    [threadId],
  );
  const handleUrlClick = React.useCallback(
    (url: string) => {
      const driveRef = parseDriveFileHref(url);
      // Open unversioned same-captain Drive links inside the Drive panel; preserve pinned
      // historical revisions (`?v=N`), download links, and other captains' links by opening
      // the exact URL directly so `?v=N` is never dropped.
      if (
        driveRef &&
        driveRef.captainId === threadId &&
        driveRef.version === undefined &&
        !driveRef.download
      ) {
        getWorkspacePanelStore().openDriveFile(threadId, driveRef.path, { isBot: true });
        useShellStore.getState().setBotWorkspacePanelOpen(threadId, true);
        return;
      }
      const resolved = isServerAssetSrc(url)
        ? `${api.baseUrl.replace(/\/+$/, "")}${url}`
        : url;
      void platform.openExternal(resolved);
    },
    [api.baseUrl, platform, threadId],
  );

  const handleFileClick = React.useCallback(
    (path: string, opts?: { isDir?: boolean }) => {
      if (parseDriveFileHref(path) !== null || isServerAssetSrc(path)) {
        handleUrlClick(path);
        return;
      }
      if (onOpenFile) {
        onOpenFile(path, opts);
      } else {
        onOpenDiff?.(path);
      }
    },
    [handleUrlClick, onOpenFile, onOpenDiff],
  );

  // 1. De-duplicate background work (task blocks win over their tool calls) and
  //    pull subagents out into their own Created / Waiting section.
  // Tasks whose terminal event never arrived settle once the turn has ended
  // (a turn the page no longer treats as active but still says "running"
  // was left idle by the server, so it counts as ended)
  const taskTurnStatus =
    !isActiveTurn && (turn.status === "running" || turn.status === "queued")
      ? "completed"
      : turn.status;
  const startedAtMs = React.useMemo(
    () => parseTimeMs(turn.startedAt),
    [turn.startedAt],
  );
  const completedAtMs = React.useMemo(
    () => parseTimeMs(turn.completedAt),
    [turn.completedAt],
  );
  const partition = React.useMemo(
    () =>
      partitionTurnBlocks(blocks, {
        turnActive: isActiveTurn,
        turnStatus: taskTurnStatus,
        turnEndedAtMs: completedAtMs,
      }),
    [blocks, isActiveTurn, taskTurnStatus, completedAtMs],
  );

  const durationMs = React.useMemo(() => {
    if (typeof turn.durationMs === "number") return turn.durationMs;
    return startedAtMs !== undefined &&
      completedAtMs !== undefined &&
      completedAtMs >= startedAtMs
      ? completedAtMs - startedAtMs
      : undefined;
  }, [turn.durationMs, startedAtMs, completedAtMs]);

  // 2. Split chronologically at mid-turn steer blocks so prior work settles
  //    above the steer bubble and post-steer work renders live below it.
  const segments = React.useMemo(
    () => splitTurnIntoSegments(partition, startedAtMs, completedAtMs, !isLatestTurn),
    [partition, startedAtMs, completedAtMs, isLatestTurn],
  );
  const steerKeysAtMount = useKeysAtMount(
    segments.flatMap((seg) => (seg.steerAfter ? [seg.steerAfter.id] : [])),
  );
  const blockKeysAtMount = useKeysAtMount(blocks.map((b) => b.id));
  const hasChronologicalSteers = segments.length > 1;
  const crewUpdate = useCrewUpdateDecision({ room, inbound: inboundMessage, turn, segments, chronological: hasChronologicalSteers, hasSetupView: Boolean(setupView) });
  const crewSteerLabelMap = useCrewSteerLabelMap(room, segments, blocks);
  // The first work group of the first segment (setup's settled row folds into it)
  const firstWorkChunkId = segments[0]?.chunks.find((c) => c.kind === "work")?.id;
  const hasAnyErrorBlock = React.useMemo(
    () => segments.some((seg) => seg.errorBlocks.length > 0),
    [segments],
  );

  const lastSegment = segments[segments.length - 1];
  const lastSegmentBlocks = lastSegment?.blocks ?? blocks;
  const mainAgentBusy = useMainAgentBusy(
    lastSegmentBlocks,
    isActiveTurn,
    lastSegment?.startedAtMs ?? startedAtMs,
  );
  // The live turn's newest output is a finished message (no tool, nothing streaming).
  const lastSegmentEndsInText = Boolean(
    lastSegment &&
      (lastSegment.finalTextBlock || lastSegment.pureTextBlocks.length > 0) &&
      !isMainAgentStreaming(lastSegment.blocks),
  );
  const textSettledLong = useQuietFor(
    isActiveTurn && lastSegmentEndsInText,
    lastMainAgentActivityMs(lastSegmentBlocks),
    TEXT_SETTLED_WORKING_MS,
  );
  // Idle on background work: the main agent's group settles and a quiet
  // "Waiting for N subagents" line sits at the bottom of the turn.
  const tailWaiting =
    !room &&
    shouldShowWaitingHint(waitingHint, {
      mainAgentBusy,
      waitingOnTasks: turn.waitingOnTasks,
    });

  const realOutputTokens = turn.usage?.outputTokens || turn.usage?.totalTokens;
  const estimatedTokens = React.useMemo(
    () =>
      isActiveTurn && !realOutputTokens ? estimateTokensFromBlocks(blocks) : 0,
    [isActiveTurn, realOutputTokens, blocks],
  );

  const fullAssistantText = React.useMemo(() => {
    const parts: string[] = [];
    for (const seg of segments) {
      if (seg.finalTextBlock && !isSilentReplyText(seg.finalTextBlock.content)) {
        parts.push(seg.finalTextBlock.content);
      } else if (seg.pureTextBlocks.length > 0) {
        const visible = seg.pureTextBlocks
          .filter((b) => !isSilentReplyText(b.content))
          .map((b) => b.content);
        if (visible.length > 0) parts.push(visible.join("\n\n"));
      }
    }
    return parts.join("\n\n");
  }, [segments]);

  // The turn's cloud machine is still waking: a status line replaces the empty work group.
  const machineStatus =
    turn.machineStatus &&
    (isActiveTurn || turn.status === "running" || turn.status === "queued")
      ? turn.machineStatus
      : undefined;
  // The turn's cloud sandbox is starting or resuming (TON-204), until ready.
  const sandboxStatus =
    turn.sandboxStatus &&
    turn.sandboxStatus.stage !== "ready" &&
    turn.sandboxStatus.stage !== "failed" &&
    (isActiveTurn || turn.status === "running" || turn.status === "queued") &&
    // The persisted setup steps say the same once they arrive.
    setupView?.phase !== "running"
      ? turn.sandboxStatus
      : undefined;
  // The environment is still being set up for this turn: its one status line (TON-88).
  const setupRunning = setupView?.phase === "running" && !machineStatus;
  // A live turn whose setup just failed says so where its status line was (the turn
  // record catches up with checkout_failed a moment later).
  const setupFailedLive =
    setupView?.phase === "error" &&
    !setupView.continued &&
    (isActiveTurn || turn.status === "running" || turn.status === "queued");
  // The checkout failed but the turn ran anyway (a captain in its home, TON-140): one quiet
  // note on this turn, alongside its work, never in place of it.
  const setupFailedNote =
    setupView?.phase === "error" && setupView.continued ? (
      <SetupEnvironmentLine view={setupView} thread={setupThread} />
    ) : null;
  const repoWaiting =
    !setupRunning &&
    !setupFailedLive &&
    waitingForRepo !== undefined &&
    isActiveTurn &&
    !machineStatus &&
    blocks.length === 0;
  const machineWaking =
    Boolean(machineStatus && machineStatus.stage !== "failed") ||
    Boolean(sandboxStatus) ||
    repoWaiting ||
    setupRunning ||
    setupFailedLive;
  // Once ready, setup folds into the turn's first "Worked for" group as a settled row
  // (a turn without tool work shows nothing: a setup that went fine has nothing to say).
  const setupReadyRow =
    setupView?.phase === "ready" ? (
      <SetupEnvironmentLine view={setupView} thread={setupThread} />
    ) : null;
  // A cloud setup that has something to say (no code in the sandbox, a snapshot build started)
  // shows even when the turn did no tool work (TON-209: the owner's turn hid that /workspace was
  // empty). Otherwise it folds into the first "Worked for" group as before.
  const setupSaysSomething =
    setupView?.phase === "ready" &&
    Boolean(
      setupView.noCodeReason ||
        setupView.snapshotBuild ||
        setupView.steps.some(
          (s) =>
            s.id === "folder_sync" ||
            s.id === "local_changes" ||
            s.id === "cloud_changes_applied",
        ),
    );
  const setupStandaloneRow =
    setupReadyRow && setupSaysSomething && firstWorkChunkId === undefined && !isActiveTurn
      ? setupReadyRow
      : null;
  // The harness is backing off after a retryable model error (429/5xx): say so instead of a bare "Working".
  const retrying =
    turn.retrying && (isActiveTurn || turn.status === "running")
      ? turn.retrying
      : undefined;

  const isSettled =
    !isActiveTurn &&
    (turn.status === "completed" || turn.status === "cancelled");
  const settledAbnormally =
    !isActiveTurn && (turn.status === "cancelled" || turn.status === "failed");
  // Chat presentation: once the captain has answered, its steps fold behind "Show steps" and
  // the answer reads as a chat bubble (TON-228). A failed or cancelled turn stays unfolded.
  const chatHasAnswer = segments.some(
    (seg) =>
      Boolean(seg.finalTextBlock && !isSilentReplyText(seg.finalTextBlock.content)) ||
      seg.pureTextBlocks.some((b) => !isSilentReplyText(b.content)),
  );
  const hasSetupPreStream = Boolean(
    machineStatus ||
      sandboxStatus ||
      ((setupRunning || setupFailedLive) && setupView) ||
      (!machineStatus && (setupFailedNote || setupStandaloneRow)) ||
      repoWaiting,
  );
  const hasRetryingPreStream = Boolean(!machineWaking && retrying);
  const silentChatTurn = isSilentCompletedChatTurn({
    room,
    turnStatus: turn.status,
    isActiveTurn,
    segments,
    steers: !hasChronologicalSteers ? turn.steers : undefined,
    hasPreStreamStatus: hasSetupPreStream || hasRetryingPreStream,
    canRetry,
  });
  const chatFolded = Boolean(
    room && isSettled && turn.status === "completed" && chatHasAnswer,
  );
  const chatMeta = deriveWorkstreamTurnMeta({
    room,
    turn,
    isActiveTurn,
    chatHasAnswer,
    machineWaking,
    retrying: Boolean(retrying),
    hasAnyErrorBlock,
    hasActiveCrew: hasActiveCrewInChat(room, segments),
  });
  const timestampLabel = formatRelativeTimeAgo(
    turn.completedAt ?? turn.startedAt,
  );
  const cancelledNote =
    isSettled && turn.status === "cancelled" && !canRetry
      ? interruptedByServer
        ? SERVER_RESTARTED_LABEL
        : "Cancelled"
      : undefined;
  const hasTurnLevelFailure = turn.status === "failed" && !hasAnyErrorBlock;

  const setupPreStreamNode = (
    <TurnPreStreamStatus
      machineStatus={machineStatus}
      sandboxStatus={sandboxStatus}
      setupView={setupView}
      setupThread={setupThread}
      setupRunning={setupRunning}
      setupFailedLive={setupFailedLive}
      setupFailedNote={setupFailedNote}
      setupStandaloneRow={setupStandaloneRow}
      repoWaiting={repoWaiting}
      waitingForRepo={waitingForRepo}
      machineWaking={machineWaking}
      retrying={room ? undefined : retrying}
    />
  );
  const retryingStatusNode =
    room && hasRetryingPreStream && retrying ? <TurnRetryLine retrying={retrying} /> : null;
  const failedFallbackNode = hasTurnLevelFailure ? (
    <TurnFailedFallback
      turn={turn}
      targetId={targetId}
      cwd={cwd}
      isCloud={isCloud}
      setupFailedLive={setupFailedLive}
      setupView={setupView}
      setupThread={setupThread}
    />
  ) : null;
  const turnFooterNode = (
    <TurnFooter
      room={room}
      turnStatus={turn.status}
      isSettled={isSettled}
      canRetry={canRetry}
      retryingPending={editTurn.isPending}
      onRetry={retryTurn}
      interruptedByServer={interruptedByServer}
      fullAssistantText={fullAssistantText}
      timestampLabel={timestampLabel}
      tailWaiting={tailWaiting}
      waitingHint={waitingHint}
    />
  );

  const segmentStream = (
    <TurnSegmentStream
      threadId={threadId}
      targetId={targetId}
      isCloud={isCloud}
      cwd={cwd}
      turn={turn}
      blocks={blocks}
      partition={partition}
      segments={segments}
      isActiveTurn={isActiveTurn}
      tailWaiting={tailWaiting}
      room={room}
      chatSender={chatSender}
      chatFolded={chatFolded}
      silentChatTurn={silentChatTurn}
      chatMeta={chatMeta}
      settledAbnormally={settledAbnormally}
      machineWaking={machineWaking}
      hasAnyErrorBlock={hasAnyErrorBlock}
      hasSetupPreStream={hasSetupPreStream}
      setupPreStream={setupPreStreamNode}
      hasRetryingPreStream={hasRetryingPreStream}
      retryingStatus={retryingStatusNode}
      cancelledNote={cancelledNote}
      hasTurnLevelFailure={hasTurnLevelFailure}
      failedFallback={failedFallbackNode}
      canRetry={canRetry}
      turnFooter={turnFooterNode}
      textSettledLong={textSettledLong}
      startedAtMs={startedAtMs}
      durationMs={durationMs}
      realOutputTokens={realOutputTokens}
      estimatedTokens={estimatedTokens}
      hasChronologicalSteers={hasChronologicalSteers}
      firstWorkChunkId={firstWorkChunkId}
      setupReadyRow={setupReadyRow}
      setupFailedLive={setupFailedLive}
      setupView={setupView}
      setupThread={setupThread}
      captainTitle={captainTitle}
      steerKeysAtMount={steerKeysAtMount}
      blockKeysAtMount={blockKeysAtMount}
      chatLeadRow={promptRow ?? prevTail}
      onOpenDiff={onOpenDiff}
      onUrlClick={handleUrlClick}
      onFileClick={handleFileClick}
      onOpenDrivePath={handleOpenDrivePath}
    />
  );

  const userPrompt = (
    <TurnUserPrompt
      threadId={threadId}
      turn={turn}
      blocks={blocks}
      userMessageText={userMessageText}
      outcomeCommand={outcomeCommand}
      captainTitle={captainTitle}
      readOnly={readOnly}
      threadBusy={threadBusy}
      timestampLabel={timestampLabel}
      inboundMessage={inboundMessage}
      chatSender={chatSender}
      chatOrigin={chatOrigin}
      chatMeta={chatMeta}
      onOpenDrivePath={handleOpenDrivePath}
    />
  );
  // Only a send made in this tab enters, keyed by its optimistic id (never by text, TON-335).
  const sendEnterKey = localSendIdFor(turn.id);

  // Crew traffic in the captain chat is one update line, not a whole turn (TON-349).
  if (crewUpdate.draw && room) {
    return (
      <CrewUpdateTurn room={room} turn={turn} blocks={blocks} segments={segments} decision={crewUpdate}
        isActiveTurn={isActiveTurn} durationMs={durationMs} onUrlClick={handleUrlClick} onFileClick={handleFileClick} />
    );
  }

  return (
    <article
      data-slot="turn-view"
      data-turn-id={turn.id}
      id={`turn-${turn.id}`}
      className={cn("flex flex-col", room ? "gap-1 pt-1" : "gap-2.5 py-3")}
    >
      {room && promptRow && <ChatRowGap prev={prevTail} next={promptRow} />}
      <ChatSendEnter enterKey={sendEnterKey}>{userPrompt}</ChatSendEnter>

      {/* Assistant turn stream (chronologically segmented around mid-turn steers) */}
      {room ? (
        <CrewSteerLabelsContext.Provider value={crewSteerLabelMap}>{segmentStream}</CrewSteerLabelsContext.Provider>
      ) : (
        <WorkstreamCaptainFrame room={null} meta={chatMeta}>
          {setupPreStreamNode}
          {segmentStream}
          {failedFallbackNode}
          {turnFooterNode}
        </WorkstreamCaptainFrame>
      )}
    </article>
  );
});
