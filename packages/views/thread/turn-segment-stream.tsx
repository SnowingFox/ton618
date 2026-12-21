import * as React from "react";
import type { ChatBlock, Thread, TurnRecord } from "@ton618/core";
import {
  AgentTranscriptEnter,
  EndOfTurnSummary,
  WorkGroup,
  type ChangedFileSummary,
} from "@ton618/ui";
import type { ChatRoom } from "../workstreams/chat-presentation";
import {
  WorkstreamAnswerText,
  WorkstreamCaptainFrame,
  deriveWorkstreamTurnMeta,
  type WorkstreamTurnMeta,
} from "../workstreams/workstream-message-row";
import {
  formatChatTime,
  formatChatTimeFull,
  hasActiveCrewInChat,
  type ChatPerson,
} from "../workstreams/workstream-model";
import { ActionCardRow } from "./action-card-row";
import { isSilentReplyText } from "./chat-silent-turn-model";
import type { SetupEnvironmentView } from "./setup-environment-model";
import {
  CAPTAIN_ROW,
  ChatRowGap,
  ChatTailPublisher,
  steerRowSender,
  type ChatRowSender,
} from "./chat-row-rhythm";
import { shouldShowChatWorking } from "./chat-working-model";
import { ChatWorkingPresence } from "./chat-working-presence";
import { ChatSteerSlot } from "./chat-steer-slot";
import { SubagentGroup } from "./subagent-group";
import {
  computeTurnLineStats,
  deriveLiveActivity,
  getSubagentWaveBoundaryMs,
  isTaskActive,
  lastMainAgentActivityMs,
  type TurnBlockPartition,
  type TurnSegment,
} from "./transcript-model";
import { TranscriptStepList } from "./transcript-steps";
import { TurnErrorBlock } from "./turn-error-notice";
import { TurnLegacySteers, TurnSteerBlockRow } from "./turn-steer-row";
import { buildAggregateSummary } from "./work-aggregate-summary";

export { buildAggregateSummary };

export interface TurnSegmentStreamProps {
  threadId: string;
  targetId?: string;
  isCloud: boolean;
  cwd?: string;
  turn: TurnRecord;
  blocks: readonly ChatBlock[];
  partition: TurnBlockPartition;
  segments: readonly TurnSegment[];
  isActiveTurn: boolean;
  tailWaiting: boolean;
  room: ChatRoom | null;
  chatSender?: ChatPerson | null;
  chatFolded: boolean;
  silentChatTurn?: boolean;
  chatMeta: WorkstreamTurnMeta;
  settledAbnormally: boolean;
  machineWaking: boolean;
  hasAnyErrorBlock: boolean;
  hasSetupPreStream: boolean;
  setupPreStream?: React.ReactNode;
  hasRetryingPreStream: boolean;
  retryingStatus?: React.ReactNode;
  cancelledNote?: string;
  hasTurnLevelFailure: boolean;
  failedFallback?: React.ReactNode;
  canRetry: boolean;
  turnFooter?: React.ReactNode;
  textSettledLong: boolean;
  startedAtMs?: number;
  durationMs?: number;
  realOutputTokens?: number;
  estimatedTokens: number;
  hasChronologicalSteers: boolean;
  firstWorkChunkId?: string;
  setupReadyRow: React.ReactNode;
  setupFailedLive: boolean;
  setupView?: SetupEnvironmentView | null;
  setupThread?: Pick<Thread, "id" | "projectId" | "title">;
  captainTitle?: string;
  steerKeysAtMount: ReadonlySet<string>;
  blockKeysAtMount: ReadonlySet<string>;
  /** Chat rhythm: the sender of the row right above this stream (its prompt or the turn above). */
  chatLeadRow?: ChatRowSender;
  onOpenDiff?: (filePath?: string) => void;
  onUrlClick: (url: string) => void;
  onFileClick: (path: string, opts?: { isDir?: boolean }) => void;
  onOpenDrivePath: (drivePath: string) => void;
}

export function TurnSegmentStream({
  threadId,
  targetId,
  isCloud,
  cwd,
  turn,
  blocks,
  partition,
  segments,
  isActiveTurn,
  tailWaiting,
  room,
  chatSender,
  chatFolded,
  silentChatTurn = false,
  chatMeta,
  settledAbnormally,
  machineWaking,
  hasAnyErrorBlock,
  hasSetupPreStream,
  setupPreStream,
  hasRetryingPreStream,
  retryingStatus,
  cancelledNote,
  hasTurnLevelFailure,
  failedFallback,
  canRetry,
  turnFooter,
  textSettledLong,
  startedAtMs,
  durationMs,
  realOutputTokens,
  estimatedTokens,
  hasChronologicalSteers,
  firstWorkChunkId,
  setupReadyRow,
  setupFailedLive,
  setupView,
  setupThread,
  captainTitle,
  steerKeysAtMount,
  blockKeysAtMount,
  chatLeadRow,
  onOpenDiff,
  onUrlClick,
  onFileClick,
  onOpenDrivePath,
}: TurnSegmentStreamProps): React.JSX.Element {
  // Chat rhythm (TON-335): the sender of the last row drawn so far, in render order.
  let lastRow = chatLeadRow;
  const nodes = (
    <>
      {segments.map((seg, segIdx) => {
        const isFirstSegment = segIdx === 0;
        const isLastSegment = segIdx === segments.length - 1;
        const segIsActive = isActiveTurn && isLastSegment && !tailWaiting;
        const segHasFinalAnswer = Boolean(
          seg.finalTextBlock && !isSilentReplyText(seg.finalTextBlock.content),
        );
        const segRunningSubagents = seg.subagentTasks.filter((t) =>
          isTaskActive(t.task),
        ).length;
        const pendingInteractiveBlocks = seg.blocks.filter(
          (b) =>
            (b.kind === "approval" && b.status === "pending") ||
            (b.kind === "question" && b.status === "pending") ||
            (b.kind === "plan" && b.status === "proposed"),
        );
        const lastChunk = seg.chunks[seg.chunks.length - 1];
        const lastChunkHasActiveSubagents =
          lastChunk?.kind === "subagents" &&
          lastChunk.tasks.some((t) => isTaskActive(t.task));
        const showTrailingActiveWorkGroup =
          !room &&
          segIsActive &&
          !seg.finalTextBlock &&
          seg.pureTextBlocks.length === 0 &&
          !machineWaking &&
          lastChunk?.kind !== "work" &&
          (!lastChunkHasActiveSubagents || pendingInteractiveBlocks.length > 0);
        // The live turn's last output is a finished message and it has been quiet since:
        // the turn is still working (between an answer and its next step), so a Working
        // line sits below the message instead of the transcript looking done (TON-138).
        const showWorkingAfterText =
          !room && segIsActive && isLastSegment && !machineWaking && textSettledLong;

        let workChunkCount = 0;
        let lastWorkChunkIdx = -1;
        seg.chunks.forEach((chunk, idx) => {
          if (chunk.kind === "work") {
            workChunkCount += 1;
            lastWorkChunkIdx = idx;
          }
        });
        const hasMultipleChunks = seg.chunks.length > 1;
        const useSingleChunkTurnTiming =
          !hasChronologicalSteers &&
          !hasMultipleChunks &&
          !showTrailingActiveWorkGroup;
        const segStartedAtMs = !hasChronologicalSteers
          ? startedAtMs
          : seg.startedAtMs;

        const segHasVisiblePureText = seg.pureTextBlocks.some(
          (b) => !(room && isSilentReplyText(b.content)),
        );
        const segHasVisibleLiftedText = seg.liftedTextBlocks.some(
          (b) => !(room && isSilentReplyText(b.content)),
        );
        const segHasVisibleFinalText = Boolean(
          seg.finalTextBlock && !(room && isSilentReplyText(seg.finalTextBlock.content)),
        );
        const segHasAnswer = Boolean(
          segHasFinalAnswer || segHasVisiblePureText || segHasVisibleLiftedText,
        );
        const showChatWorking = shouldShowChatWorking({
          inChat: Boolean(room),
          isLastSegment,
          tailWaiting,
          pendingInteractive: pendingInteractiveBlocks.length > 0,
          captainLive: chatMeta.showThinkingLine || chatMeta.showInlineThinking,
          segmentHasReply: segHasAnswer,
        });
        const segEndIso =
          seg.endedAtMs !== undefined ? new Date(seg.endedAtMs).toISOString() : undefined;
        const segMeta: WorkstreamTurnMeta =
          room && !isLastSegment
            ? {
                captainWorking: false,
                showThinkingLine: false,
                showInlineThinking: false,
                humanTime: chatMeta.humanTime,
                humanTimeFull: chatMeta.humanTimeFull,
                humanTimeIso: chatMeta.humanTimeIso,
                assistantTime:
                  (segEndIso ? formatChatTime(segEndIso) : "") || chatMeta.assistantTime,
                assistantTimeFull:
                  (segEndIso ? formatChatTimeFull(segEndIso) : "") || chatMeta.assistantTimeFull,
                assistantTimeIso: segEndIso ?? chatMeta.assistantTimeIso,
              }
            : room
              ? deriveWorkstreamTurnMeta({
                  room,
                  turn,
                  isActiveTurn: segIsActive,
                  chatHasAnswer: segHasAnswer,
                  machineWaking: isFirstSegment && machineWaking,
                  retrying: hasRetryingPreStream,
                  hasAnyErrorBlock: seg.errorBlocks.length > 0 || hasAnyErrorBlock,
                  hasActiveCrew: hasActiveCrewInChat(room, [seg]),
                })
              : chatMeta;

        const segHasVisibleChunks = seg.chunks.some((c) =>
          c.kind === "work" ? !room : !chatFolded,
        );
        const segHasCaptainContent = Boolean(
          (isFirstSegment && hasSetupPreStream) ||
            (isLastSegment && hasRetryingPreStream) ||
            segHasVisibleChunks ||
            segHasVisiblePureText ||
            segHasVisibleLiftedText ||
            segHasVisibleFinalText ||
            seg.actionCardBlocks.length > 0 ||
            seg.endDiffBlocks.length > 0 ||
            seg.errorBlocks.length > 0 ||
            (isLastSegment && hasTurnLevelFailure) ||
            (isLastSegment && Boolean(cancelledNote)) ||
            (isLastSegment && canRetry) ||
            showChatWorking,
        );

        const captainBody = (
          <>
            {/* Chronological work & subagent waves in true creation order */}
            {seg.chunks.map((chunk, chunkIdx) => {
              // Chat combines all work chunks in one live summary after the last message.
              if (chunk.kind === "work" && room) return null;
              if (chunk.kind === "subagents") {
                if (chatFolded) return null;
                return (
                  <SubagentGroup
                    key={chunk.id}
                    threadId={threadId}
                    tasks={chunk.tasks}
                    toolCallsByTaskId={partition.subagentToolCalls}
                    childrenByParent={partition.subagentChildren}
                    turnSettledAbnormally={settledAbnormally}
                    isCloud={isCloud}
                  />
                );
              }

              const isLastChunkInSeg = chunkIdx === seg.chunks.length - 1;
              const chunkIsActive =
                segIsActive && !seg.finalTextBlock && isLastChunkInSeg;
              const isLastWorkGroupInTurn =
                isLastSegment &&
                !showTrailingActiveWorkGroup &&
                chunkIdx === lastWorkChunkIdx;
              const chunkStartedAtMs = useSingleChunkTurnTiming
                ? startedAtMs
                : (chunk.startedAtMs ?? (chunkIdx === 0 ? segStartedAtMs : undefined));
              const chunkQuietSince =
                isActiveTurn && isLastSegment && tailWaiting && isLastChunkInSeg
                  ? lastMainAgentActivityMs(chunk.blocks)
                  : undefined;
              const chunkDurationMs = chunkIsActive
                ? undefined
                : useSingleChunkTurnTiming
                  ? (durationMs ??
                    chunk.durationMs ??
                    (chunkQuietSince !== undefined && startedAtMs !== undefined
                      ? Math.max(0, chunkQuietSince - startedAtMs)
                      : undefined))
                  : (chunk.durationMs ??
                    (chunkQuietSince !== undefined && chunkStartedAtMs !== undefined
                      ? Math.max(0, chunkQuietSince - chunkStartedAtMs)
                      : undefined));
              const chunkAggregateSummary = buildAggregateSummary(
                chunk.blocks,
                chunkIsActive,
              );
              const chunkLineStats =
                workChunkCount === 1 && seg.subagentTasks.length === 0
                  ? computeTurnLineStats(seg.blocks)
                  : computeTurnLineStats(chunk.blocks);
              const chunkLiveBlocks =
                pendingInteractiveBlocks.length > 0
                  ? [...chunk.blocks, ...pendingInteractiveBlocks]
                  : chunk.blocks;
              const chunkLiveActivity = chunkIsActive
                ? deriveLiveActivity(chunkLiveBlocks, {
                    runningSubagents: segRunningSubagents,
                    planMode: turn.planMode && seg.chunks.length === 1 && chunkIdx === 0,
                  })
                : undefined;
              const chunkHasFollowing =
                segHasFinalAnswer ||
                Boolean(seg.steerAfter) ||
                chunkIdx < seg.chunks.length - 1 ||
                showTrailingActiveWorkGroup;

              // The turn's first "Worked for" group opens with the setup it waited on
              const chunkSetupRow =
                setupReadyRow && segIdx === 0 && chunk.id === firstWorkChunkId
                  ? setupReadyRow
                  : null;

              return (
                <WorkGroup
                  key={chunk.id}
                  isActive={chunkIsActive}
                  startedAtMs={chunkStartedAtMs}
                  durationMs={chunkDurationMs}
                  outputTokens={isLastWorkGroupInTurn ? realOutputTokens : undefined}
                  estimatedTokens={isLastWorkGroupInTurn ? estimatedTokens : undefined}
                  hasFinalAnswer={chunkHasFollowing}
                  stepCount={chunk.blocks.length + (chunkSetupRow ? 1 : 0)}
                  aggregateSummary={chunkAggregateSummary}
                  lineStats={chunkLineStats}
                  currentActivity={chunkLiveActivity}
                  verbSeed={`${turn.id}:${chunk.id}`}
                >
                  {chunkSetupRow}
                  <TranscriptStepList
                    threadId={threadId}
                    cwd={cwd}
                    turnActive={segIsActive && !seg.finalTextBlock}
                    // Only the newest active work chunk keeps its tail group live
                    liveTail={chunkIsActive}
                    blocks={chunk.blocks}
                    onOpenDiff={onOpenDiff}
                    onUrlClick={onUrlClick}
                    onFileClick={onFileClick}
                  />
                </WorkGroup>
              );
            })}

            {/* Empty active WorkGroup when the turn just started or continues after a subagent wave */}
            {showTrailingActiveWorkGroup &&
              (() => {
                const trailingWorkId = `${seg.id}:work-${workChunkCount}`;
                const trailingStartedAtMs =
                  lastChunk?.kind === "subagents"
                    ? (getSubagentWaveBoundaryMs(lastChunk.tasks) ?? segStartedAtMs)
                    : segStartedAtMs;
                const trailingLiveActivity = deriveLiveActivity(
                  pendingInteractiveBlocks,
                  {
                    runningSubagents: segRunningSubagents,
                    planMode: turn.planMode && seg.chunks.length === 0,
                  },
                );
                // Setup just finished and the agent hasn't done anything yet: "Working" opens to it
                const trailingSetupRow =
                  setupReadyRow && segIdx === 0 && firstWorkChunkId === undefined
                    ? setupReadyRow
                    : null;
                return (
                  <WorkGroup
                    key={trailingWorkId}
                    isActive
                    startedAtMs={trailingStartedAtMs}
                    outputTokens={isLastSegment ? realOutputTokens : undefined}
                    estimatedTokens={isLastSegment ? estimatedTokens : undefined}
                    hasFinalAnswer={false}
                    stepCount={trailingSetupRow ? 1 : 0}
                    currentActivity={trailingLiveActivity}
                    verbSeed={`${turn.id}:${trailingWorkId}`}
                  >
                    {trailingSetupRow}
                  </WorkGroup>
                );
              })()}

            {/* Pure text response (segments without thinking/tools) */}
            {seg.pureTextBlocks.map((block) =>
              room && isSilentReplyText(block.content) ? null : (
                <AgentTranscriptEnter
                  key={block.id}
                  animate={segIsActive && !blockKeysAtMount.has(block.id)}
                >
                  <WorkstreamAnswerText
                    room={room}
                    meta={segMeta}
                    isActiveTurn={segIsActive}
                    content={block.content}
                    isStreaming={Boolean(block.streaming)}
                    threadId={threadId}
                    turnId={turn.id}
                    blocks={blocks}
                    captainName={captainTitle}
                    messageKey={
                      isLastSegment && !seg.finalTextBlock && seg.pureTextBlocks.length === 1
                        ? "assistant"
                        : `assistant:${block.id}`
                    }
                    onUrlClick={onUrlClick}
                    onFileClick={onFileClick}
                  />
                </AgentTranscriptEnter>
              ),
            )}

            {/* Earlier messages with images: shown in full, never inside the collapsed group */}
            {seg.liftedTextBlocks.map((block) =>
              room && isSilentReplyText(block.content) ? null : (
                <AgentTranscriptEnter key={block.id} animate={false}>
                  <WorkstreamAnswerText
                    room={room}
                    meta={segMeta}
                    isActiveTurn={segIsActive}
                    content={block.content}
                    isStreaming={false}
                    threadId={threadId}
                    turnId={turn.id}
                    blocks={blocks}
                    captainName={captainTitle}
                    messageKey={`assistant:${block.id}`}
                    onUrlClick={onUrlClick}
                    onFileClick={onFileClick}
                  />
                </AgentTranscriptEnter>
              ),
            )}

            {/* Assistant response at the end of this segment */}
            {seg.finalTextBlock && !(room && isSilentReplyText(seg.finalTextBlock.content)) && (
              <AgentTranscriptEnter
                key={seg.finalTextBlock.id}
                animate={segIsActive && !blockKeysAtMount.has(seg.finalTextBlock.id)}
              >
                <WorkstreamAnswerText
                  room={room}
                  meta={segMeta}
                  isActiveTurn={segIsActive}
                  content={seg.finalTextBlock.content}
                  isStreaming={Boolean(seg.finalTextBlock.streaming)}
                  threadId={threadId}
                  turnId={turn.id}
                  blocks={blocks}
                  captainName={captainTitle}
                  messageKey={isLastSegment ? "assistant" : `assistant:${seg.finalTextBlock.id}`}
                  onUrlClick={onUrlClick}
                  onFileClick={onFileClick}
                />
              </AgentTranscriptEnter>
            )}

            {room && isLastSegment && (
              <ChatWorkingPresence
                show={showChatWorking}
                summary={{ threadId, cwd, startedAtMs, segments, onOpenDiff, onUrlClick, onFileClick }}
              />
            )}

            {/* Still live after its last message: say so below it (TON-138) */}
            {showWorkingAfterText && (
              <div data-slot="turn-working-after-text" className="glass-rise-in">
                <WorkGroup
                  key={`${seg.id}:after-text`}
                  isActive
                  startedAtMs={lastMainAgentActivityMs(seg.blocks) ?? segStartedAtMs}
                  hasFinalAnswer={false}
                  stepCount={0}
                  currentActivity={deriveLiveActivity(pendingInteractiveBlocks, {
                    runningSubagents: segRunningSubagents,
                  })}
                  verbSeed={`${turn.id}:${seg.id}:after-text`}
                >
                  {null}
                </WorkGroup>
              </div>
            )}

            {/* Decision cards ton618 added to this turn (outcomes, automations) */}
            {seg.actionCardBlocks.map((block) => (
              <ActionCardRow key={block.id} block={block} threadId={threadId} />
            ))}

            {/* Diff snapshots in this segment */}
            {seg.endDiffBlocks.map((block) => {
              const summaryFiles: ChangedFileSummary[] = block.files.map((f) => ({
                path: f.path,
                additions: f.additions,
                deletions: f.deletions,
                status: f.status,
              }));
              return (
                <EndOfTurnSummary
                  key={block.id}
                  files={summaryFiles}
                  onReview={() => onOpenDiff?.()}
                  onSelectFile={(path) => onOpenDiff?.(path)}
                />
              );
            })}

            {/* Error blocks in this segment (permission, machine & gateway failures get friendly copy) */}
            {seg.errorBlocks.map((block) => (
              <TurnErrorBlock
                key={block.id}
                code={block.code}
                message={block.message}
                modelKey={turn.modelKey}
                targetId={targetId}
                cwd={cwd}
                isCloud={isCloud}
                setupFailedLive={setupFailedLive}
                setupView={setupView}
                setupThread={setupThread}
              />
            ))}
          </>
        );

        const steerRow = seg.steerAfter ? (
          <TurnSteerBlockRow
            steer={seg.steerAfter}
            threadId={threadId}
            turnId={turn.id}
            turnStatus={turn.status}
            captainTitle={captainTitle}
            isActiveTurn={isActiveTurn}
            steerKeysAtMount={steerKeysAtMount}
            room={room}
            chatSender={chatSender}
            onOpenDrivePath={onOpenDrivePath}
          />
        ) : null;

        if (room) {
          const captainShown = segHasCaptainContent && !silentChatTurn;
          const captainGapPrev = lastRow;
          if (captainShown) lastRow = CAPTAIN_ROW;
          const steerSender = seg.steerAfter ? steerRowSender(seg.steerAfter, room, chatSender) : undefined;
          const steerGapPrev = lastRow;
          if (steerSender) lastRow = steerSender;
          return (
            <React.Fragment key={seg.id}>
              {captainShown && <ChatRowGap prev={captainGapPrev} next={CAPTAIN_ROW} />}
              {segHasCaptainContent && (
                <WorkstreamCaptainFrame
                  room={room}
                  meta={segMeta}
                  silent={silentChatTurn}
                  cancelledNote={isLastSegment ? cancelledNote : undefined}
                >
                  {isFirstSegment && hasSetupPreStream && setupPreStream}
                  {isLastSegment && hasRetryingPreStream && retryingStatus}
                  {captainBody}
                  {isLastSegment && hasTurnLevelFailure && failedFallback}
                  {isLastSegment && canRetry && turnFooter}
                </WorkstreamCaptainFrame>
              )}
              <ChatSteerSlot
                steerId={seg.steerAfter?.id}
                gapPrev={steerGapPrev}
                sender={steerSender}
                entering={isActiveTurn && !steerKeysAtMount.has(seg.steerAfter?.id ?? "")}
              >
                {steerRow}
              </ChatSteerSlot>
            </React.Fragment>
          );
        }

        return (
          <React.Fragment key={seg.id}>
            {captainBody}
            {steerRow}
          </React.Fragment>
        );
      })}

      {/* Legacy fallback when steer texts exist on turn record without steer blocks */}
      {!hasChronologicalSteers && turn.steers && turn.steers.length > 0 && (
        <TurnLegacySteers
          steers={turn.steers}
          room={room}
          chatSender={chatSender}
        />
      )}
    </>
  );
  return (
    <>
      {nodes}
      <ChatTailPublisher turnId={turn.id} tail={room ? lastRow : undefined} />
    </>
  );
}
