import * as React from "react";
import {
  localSendIdFor,
  useApi,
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
import { CrewSteerLabels, CrewUpdateTurn, useChatTurn, useCrewTurnView } from "./crew-update-turn";
import { EarlierUpdates } from "./earlier-updates";
import { resolveInboundMessage } from "./inbound-message";
import { SERVER_RESTARTED_CODE, SERVER_RESTARTED_LABEL } from "./llm-error-notice";
import { TurnRetryLine } from "./machine-turn-status";
import { TEXT_SETTLED_WORKING_MS, useMainAgentBusy, useQuietFor } from "./main-agent-activity";
import { isOutcomeCommand, outcomeCommandGoal } from "./outcome-command";
import { SetupEnvironmentLine } from "./setup-environment-block";
import type { SetupEnvironmentView } from "./setup-environment-model";
import { useThreadReadOnly } from "./thread-read-only";
import { useThreadRunSettings } from "./thread-run-settings";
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
import { chatPromptSender, chatTurnPlaces, threadTurnPlaces } from "./chat-row-groups";
import { ChatRowGap, ChatRowsPublisher, useChatTail, useKeptAbove } from "./chat-row-rhythm";
import { segmentContent } from "./chat-segment-content";
import { ShownTextsContext } from "./chat-trace-steps";
import { ChatSendEnter } from "./chat-send-enter";
import { TurnArticle } from "./turn-article";
import { TurnSegmentStream } from "./turn-segment-stream";
import { buildAggregateSummary } from "./work-aggregate-summary";
import { runtimeCliReason, turnSetupNote } from "./turn-setup-note";
import { ReconnectingLine, TurnFooter, TurnPreStreamStatus } from "./turn-status-lines";
import { TurnUserPrompt, rewoundToast } from "./turn-user-prompt";

export {
  AttachmentThumbnailImage,
  AttachmentThumbnails,
  InlineHighlightedText,
  TurnErrorLine,
  buildAggregateSummary,
  rewoundToast,
};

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
  setupThread?: Pick<Thread, "id" | "projectId" | "targetId" | "title">;
  /** The rendered turns right above and below (message groups: who spoke there, TON-335, TON-382). */
  prevTurnId?: string;
  nextTurnId?: string;
}

export const TurnView = React.memo(function TurnView({
  threadId,
  targetId,
  isCloud = false,
  cwd,
  turn: storedTurn,
  blocks: storedBlocks,
  isActiveTurn: running = false,
  threadBusy = false,
  onOpenDiff,
  onOpenFile,
  waitingHint,
  isLatestTurn = true,
  waitingForRepo,
  setupView,
  setupThread,
  prevTurnId,
  nextTurnId,
}: TurnViewProps): React.JSX.Element {
  const room = useChatRoom();
  const { turn, blocks, isActiveTurn } = useChatTurn(room, storedTurn, storedBlocks, running);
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
  // Message groups (TON-335, TON-382): the row right above this turn.
  const prevTail = useChatTail(room ? prevTurnId : undefined);
  const keptAbove = useKeptAbove(room ? prevTurnId : undefined);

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
  const runSettings = useThreadRunSettings();
  const retryTurn = () => {
    if (editTurn.isPending) return;
    const { harness, modelKey, routeId, effort, fastMode, permissionMode } = runSettings.read();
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
  const allSegments = React.useMemo(
    () => splitTurnIntoSegments(partition, startedAtMs, completedAtMs, !isLatestTurn),
    [partition, startedAtMs, completedAtMs, isLatestTurn],
  );
  const hasChronologicalSteers = allSegments.length > 1;
  // The captain chat leaves crew messages out; everything else in the turn is drawn (TON-357).
  const crew = useCrewTurnView({ room, inbound: inboundMessage, turn, segments: allSegments, blocks, chronological: hasChronologicalSteers, hasSetupView: Boolean(setupView) || runtimeCliReason(blocks) !== null, isActiveTurn });
  const segments = crew.segments;
  const steerKeysAtMount = useKeysAtMount(
    segments.flatMap((seg) => (seg.steerAfter ? [seg.steerAfter.id] : [])),
  );
  const blockKeysAtMount = useKeysAtMount(blocks.map((b) => b.id));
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
  const setupFailedNote = turnSetupNote(setupView, setupThread, blocks);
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

  // The device's connection is lost: the agent keeps running there and the turn goes on (TON-374).
  const reconnecting = Boolean(turn.reconnecting && (isActiveTurn || turn.status === "running"));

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
  const chatReconnecting = Boolean(room && reconnecting);
  const hasRetryingPreStream = Boolean(!machineWaking && (retrying || chatReconnecting));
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
    retrying: Boolean(retrying) || chatReconnecting,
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

  const contents = segments.map((seg, i) =>
    segmentContent(seg, i, segments.length, { room, chatFolded, tailWaiting, chatMeta, hasSetupPreStream, hasRetryingPreStream, hasTurnLevelFailure, cancelledNote, canRetry }),
  );
  const places = room
    ? chatTurnPlaces({
        room,
        turn,
        prompt: crew.hidePrompt ? undefined : chatPromptSender(turn, Boolean(inboundMessage), chatSender),
        person: chatSender,
        segments,
        captainShown: contents.map((c) => c.drawn && !silentChatTurn),
        legacySteers: hasChronologicalSteers ? undefined : turn.steers,
        kept: crew.mode === "full" ? crew.kept : undefined, keptAbove,
        prev: prevTail,
        nextTurnId,
      })
    : null;
  const threadPlaces = room ? null : threadTurnPlaces({ turn, inbound: inboundMessage, segments, drawn: contents.map((c) => c.drawn) });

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
    room && hasRetryingPreStream ? (
      retrying && !reconnecting ? <TurnRetryLine retrying={retrying} /> : <ReconnectingLine />
    ) : null;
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
      reconnecting={reconnecting}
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
      contents={contents}
      places={places}
      threadPlaces={threadPlaces?.segments}
      onOpenDiff={onOpenDiff}
      onUrlClick={handleUrlClick}
      onFileClick={handleFileClick}
      onOpenDrivePath={handleOpenDrivePath}
    />
  );

  // Nothing but crew messages here: no row, gap or avatar, just the turn's anchor.
  if (crew.hidePrompt && silentChatTurn && !segments.some((seg) => seg.steerAfter)) {
    return (
      <TurnArticle turnId={turn.id} quiet>
        <ChatRowsPublisher turnId={turn.id} above={prevTurnId} below={nextTurnId} keptFirst={crew.kept?.flat()} keptLast={crew.kept?.flat()} />
      </TurnArticle>
    );
  }
  const userPrompt = crew.hidePrompt ? null : (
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
      place={(places ?? threadPlaces)?.prompt}
      onOpenDrivePath={handleOpenDrivePath}
    />
  );
  const fullTurn = (
    <TurnArticle turnId={turn.id} quiet={false} className={cn("flex flex-col", room ? "gap-1 pt-1" : "gap-2.5 py-3")}>
      {room && <EarlierUpdates updates={places?.prompt?.updates} onUrlClick={handleUrlClick} onFileClick={handleFileClick} />}
      {places?.prompt?.gap && <ChatRowGap />}
      {/* Only a send made in this tab enters, keyed by its optimistic id (never by text, TON-335). */}
      {userPrompt && <ChatSendEnter enterKey={localSendIdFor(turn.id)}>{userPrompt}</ChatSendEnter>}

      {/* Assistant turn stream (chronologically segmented around mid-turn steers) */}
      {room ? (
        <ShownTextsContext.Provider value={crew.mode === "full" ? (crew.shown ?? null) : null}>
          <CrewSteerLabels labels={crew.steerLabels}>{segmentStream}</CrewSteerLabels>
        </ShownTextsContext.Provider>
      ) : (
        <WorkstreamCaptainFrame room={null} meta={chatMeta}>
          {setupPreStreamNode}
          {segmentStream}
          {failedFallbackNode}
          {turnFooterNode}
        </WorkstreamCaptainFrame>
      )}
      {/* A turn without a row of its own stands for its neighbours */}
      {places && <ChatRowsPublisher turnId={turn.id} head={places.head} tail={places.tail} above={places.tail ? undefined : prevTurnId} below={places.head ? undefined : nextTurnId} keptFirst={places.head ? places.keptFirst : places.keptLast} keptLast={places.keptLast} />}
    </TurnArticle>
  );
  // A crew message that needs a look (a failure, a question, a file) is one update line; an error
  // while drawing it shows the full turn (review v5 M15).
  if (crew.mode === "row" && room) return <ShownTextsContext.Provider value={crew.shown ?? null}><CrewUpdateTurn fullTurn={fullTurn} room={room} turn={turn} blocks={blocks} decision={crew.decision} shown={crew.shown} prev={prevTail} kept={crew.kept?.flat()} keptAbove={keptAbove} nextTurnId={nextTurnId} isActiveTurn={false} durationMs={durationMs} onUrlClick={handleUrlClick} onFileClick={handleFileClick} /></ShownTextsContext.Provider>;
  return fullTurn;
});
