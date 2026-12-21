import * as React from "react";
import type { ChatBlock, Thread, TurnRecord } from "@ton618/core";
import {
  AgentTranscriptEnter,
  EndOfTurnSummary,
  WorkGroup,
  buildStepGroupSummary,
  cn,
  computeExplorationCounts,
  type ChangedFileSummary,
  type WorkGroupAggregateSummary,
} from "@ton618/ui";
import type { ChatRoom } from "../workstreams/chat-presentation";
import {
  WorkstreamAnswerText,
  type WorkstreamTurnMeta,
} from "../workstreams/workstream-message-row";
import { ActionCardRow } from "./action-card-row";
import { isSilentReplyText } from "./chat-silent-turn-model";
import { CollapsibleMessageText } from "./collapsible-message-text";
import { InboundMessageBubble, resolveInboundMessage } from "./inbound-message";
import {
  OutcomeCommandStatus,
  OutcomeCommandToken,
  isOutcomeCommand,
  outcomeCommandGoal,
} from "./outcome-command";
import type { SetupEnvironmentView } from "./setup-environment-model";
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
import { TranscriptStepList, toTranscriptStep } from "./transcript-steps";
import { AttachmentThumbnails, InlineHighlightedText } from "./turn-attachments";
import { TurnErrorBlock } from "./turn-error-notice";

export function buildAggregateSummary(
  blocks: readonly ChatBlock[],
  isActive: boolean = false,
): WorkGroupAggregateSummary | undefined {
  if (blocks.length === 0) return undefined;
  const settledBlocks = blocks.filter(
    (b) =>
      !(
        b.kind === "tool_call" &&
        (b.status === "running" || (b.status as string) === "pending")
      ),
  );
  if (settledBlocks.length === 0) return undefined;
  const steps = settledBlocks.map(toTranscriptStep);
  const counts = computeExplorationCounts(steps);
  const tools =
    counts.directories +
    counts.files +
    counts.searches +
    counts.web +
    counts.mcpTools +
    counts.commands +
    counts.edits;
  if (tools === 0) return undefined;
  // While active, omit `steps` so a single completed shell command renders as
  // "Ran 1 command" (rolling cleanly into "2 commands") instead of echoing a
  // long shell snippet above the live line.
  const summary = buildStepGroupSummary(
    counts,
    false,
    isActive ? undefined : steps,
  );
  if (summary.detailParts.length === 0) return undefined;
  return { action: summary.action, detailParts: summary.detailParts };
}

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
  chatFolded: boolean;
  chatMeta: WorkstreamTurnMeta;
  settledAbnormally: boolean;
  machineWaking: boolean;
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
  chatFolded,
  chatMeta,
  settledAbnormally,
  machineWaking,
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
  onOpenDiff,
  onUrlClick,
  onFileClick,
  onOpenDrivePath,
}: TurnSegmentStreamProps): React.JSX.Element {
  return (
    <>
      {segments.map((seg, segIdx) => {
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

        return (
          <React.Fragment key={seg.id}>
            {/* Chronological work & subagent waves in true creation order */}
            {seg.chunks.map((chunk, chunkIdx) => {
              if (chatFolded) return null;
              if (chunk.kind === "work" && room && !settledAbnormally) return null;
              if (chunk.kind === "subagents") {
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
                  // Chat presentation: "Show steps" opens straight onto the steps.
                  defaultOpen={chatFolded ? true : undefined}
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
                    meta={chatMeta}
                    isActiveTurn={isActiveTurn}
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
                    meta={chatMeta}
                    isActiveTurn={isActiveTurn}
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
                  meta={chatMeta}
                  isActiveTurn={isActiveTurn}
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

            {/* Chronological mid-turn steer bubble: renders exactly where the agent picked it up */}
            {seg.steerAfter &&
              (() => {
                const steerText = (
                  seg.steerAfter.steerText ||
                  seg.steerAfter.text ||
                  ""
                ).trim();
                const steerCommand = isOutcomeCommand(seg.steerAfter.intent);
                const steerAttachments = seg.steerAfter.attachments ?? [];
                if (!steerText && steerAttachments.length === 0) return null;
                const animateSteer =
                  isActiveTurn && !steerKeysAtMount.has(seg.steerAfter.id);
                const inboundSteer = resolveInboundMessage(
                  steerText,
                  seg.steerAfter.source,
                  steerAttachments.some((a) => a.kind === "file"),
                );
                if (inboundSteer) {
                  return (
                    <div className="flex flex-col items-end gap-1 py-1.5">
                      <InboundMessageBubble
                        message={inboundSteer}
                        className={cn("max-w-[85%]", animateSteer && "glass-rise-in")}
                        attachments={
                          steerAttachments.length > 0 ? (
                            <AttachmentThumbnails attachments={steerAttachments} />
                          ) : undefined
                        }
                      />
                    </div>
                  );
                }
                return (
                  <div className="flex flex-col items-end gap-1 py-1.5">
                    <div
                      data-slot="turn-steer-message"
                      className={cn(
                        animateSteer && "glass-rise-in",
                        "max-w-[85%] rounded-2xl bg-secondary/75 px-3.5 py-2.5 text-[13.5px] leading-[1.58] text-foreground",
                      )}
                    >
                      {steerAttachments.length > 0 && (
                        <AttachmentThumbnails
                          attachments={steerAttachments}
                          onOpenDrivePath={onOpenDrivePath}
                        />
                      )}
                      {steerText && (
                        <CollapsibleMessageText>
                          <p className="whitespace-pre-wrap break-words">
                            {steerCommand && <OutcomeCommandToken />}
                            <InlineHighlightedText
                              text={steerCommand ? outcomeCommandGoal(steerText) : steerText}
                              attachments={steerAttachments}
                            />
                          </p>
                        </CollapsibleMessageText>
                      )}
                    </div>
                    {steerCommand ? (
                      <OutcomeCommandStatus
                        captainId={threadId}
                        captainName={captainTitle}
                        turnId={turn.id}
                        steerId={seg.steerAfter.steerId}
                        ended={turn.status === "failed" || turn.status === "cancelled"}
                      />
                    ) : (
                      <span className="pr-1 text-[11px] text-muted-foreground-3">
                        Steered mid-turn
                      </span>
                    )}
                  </div>
                );
              })()}
          </React.Fragment>
        );
      })}

      {/* Legacy fallback when steer texts exist on turn record without steer blocks */}
      {!hasChronologicalSteers && turn.steers && turn.steers.length > 0 && (
        <div className="flex flex-col items-end gap-2 py-1">
          {turn.steers
            .filter((steerText) => steerText.trim().length > 0)
            .map((steerText, idx) => {
              const inboundSteer = resolveInboundMessage(steerText);
              if (inboundSteer) {
                return (
                  <div key={`steer-${idx}`} className="flex w-full justify-end">
                    <InboundMessageBubble message={inboundSteer} className="max-w-[85%]" />
                  </div>
                );
              }
              return (
                <div
                  key={`steer-${idx}`}
                  data-slot="turn-steer-message"
                  className="max-w-[85%] rounded-2xl bg-secondary/75 px-3.5 py-2.5 text-[13.5px] leading-[1.58] text-foreground"
                >
                  <CollapsibleMessageText>
                    <p className="whitespace-pre-wrap break-words">{steerText}</p>
                  </CollapsibleMessageText>
                </div>
              );
            })}
        </div>
      )}
    </>
  );
}
