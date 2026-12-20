import type { ChatBlock } from "../protocol/blocks";
import type { ThreadHistoryPage, TurnRecord } from "../protocol/targets";
import type { ThreadStreamState } from "./thread-stream-state";

export function prependHistoryToState(
  prev: ThreadStreamState,
  page: ThreadHistoryPage,
): ThreadStreamState {
  const newTurnOrder: string[] = [];
  const nextTurnsById: Record<string, TurnRecord> = { ...prev.turnsById };
  for (const turn of page.turns ?? []) {
    if (turn.id in nextTurnsById) continue;
    nextTurnsById[turn.id] = turn;
    newTurnOrder.push(turn.id);
  }
  const mergedTurnOrder =
    newTurnOrder.length > 0 ? [...newTurnOrder, ...prev.turnOrder] : prev.turnOrder;

  const indexedBlocks = (page.blocks ?? []).map((block, index) => ({
    block,
    index,
  }));
  indexedBlocks.sort((a, b) => a.block.seq - b.block.seq || a.index - b.index);

  const newBlockOrder: string[] = [];
  const nextBlocksById: Record<string, ChatBlock> = { ...prev.blocksById };
  const nextToolCalls = { ...prev.toolCallBlockIdByCallId };
  const nextPlans = { ...prev.planBlockIdByPlanId };
  const nextApprovals = { ...prev.approvalBlockIdByApprovalId };
  const nextQuestions = { ...prev.questionBlockIdByQuestionId };
  const nextTasks = { ...prev.taskBlockIdByTaskId };

  for (const { block: rawBlock } of indexedBlocks) {
    if (rawBlock.id in nextBlocksById) continue;
    const turn = nextTurnsById[rawBlock.turnId];
    const turnEnded =
      rawBlock.turnId !== prev.activeTurnId &&
      turn !== undefined &&
      turn.status !== "running" &&
      turn.status !== "queued";
    let block: ChatBlock = rawBlock;
    if (turnEnded) {
      if (
        (rawBlock.kind === "text" || rawBlock.kind === "thinking") &&
        rawBlock.streaming
      ) {
        block = { ...rawBlock, streaming: false };
      } else if (rawBlock.kind === "tool_call" && rawBlock.status === "running") {
        block = {
          ...rawBlock,
          status:
            turn?.status === "cancelled"
              ? "cancelled"
              : turn?.status === "failed"
                ? "error"
                : "completed",
        };
      }
    }
    nextBlocksById[block.id] = block;
    newBlockOrder.push(block.id);

    switch (block.kind) {
      case "tool_call":
        if (!(block.callId in nextToolCalls)) {
          nextToolCalls[block.callId] = block.id;
        }
        break;
      case "plan":
        if (!(block.planId in nextPlans)) {
          nextPlans[block.planId] = block.id;
        }
        break;
      case "approval":
        if (!(block.approvalId in nextApprovals)) {
          nextApprovals[block.approvalId] = block.id;
        }
        break;
      case "question":
        if (!(block.questionId in nextQuestions)) {
          nextQuestions[block.questionId] = block.id;
        }
        break;
      case "task":
        if (!(block.task.taskId in nextTasks)) {
          nextTasks[block.task.taskId] = block.id;
        }
        break;
      case "text":
      case "thinking":
      case "diff":
      case "steer":
      case "error":
        break;
    }
  }

  const mergedBlockOrder =
    newBlockOrder.length > 0
      ? [...newBlockOrder, ...prev.blockOrder]
      : prev.blockOrder;

  const pageOldest =
    page.oldestTurnIndex > 0
      ? page.oldestTurnIndex
      : page.turns[0]?.turnIndex !== undefined && page.turns[0].turnIndex > 0
        ? page.turns[0].turnIndex
        : null;
  const nextOldest =
    pageOldest !== null && prev.oldestTurnIndex !== null
      ? Math.min(pageOldest, prev.oldestTurnIndex)
      : (pageOldest ?? prev.oldestTurnIndex);
  const nextTotalTurns = Math.max(
    prev.totalTurns,
    page.totalTurns ?? 0,
    mergedTurnOrder.length,
  );

  return {
    ...prev,
    turnsById: nextTurnsById,
    turnOrder: mergedTurnOrder,
    blocksById: nextBlocksById,
    blockOrder: mergedBlockOrder,
    toolCallBlockIdByCallId: nextToolCalls,
    planBlockIdByPlanId: nextPlans,
    approvalBlockIdByApprovalId: nextApprovals,
    questionBlockIdByQuestionId: nextQuestions,
    taskBlockIdByTaskId: nextTasks,
    hasMoreTurns: Boolean(page.hasMoreTurns),
    oldestTurnIndex: nextOldest,
    totalTurns: nextTotalTurns,
  };
}

/**
 * The stream without `removed` turns and everything that belongs to them (blocks, pending
 * plans, approvals, questions, lookups). Used for `thread_rewound` and right after a local
 * rewind; the event cursor and socket status are left alone.
 */
export function withoutTurns(prev: ThreadStreamState, removed: ReadonlySet<string>): ThreadStreamState {
  const blocksById: Record<string, ChatBlock> = {};
  const blockOrder: string[] = [];
  for (const blockId of prev.blockOrder) {
    const blk = prev.blocksById[blockId];
    if (!blk || removed.has(blk.turnId)) continue;
    blocksById[blockId] = blk;
    blockOrder.push(blockId);
  }
  const turnsById: Record<string, TurnRecord> = {};
  const turnOrder: string[] = [];
  for (const turnId of prev.turnOrder) {
    if (removed.has(turnId)) continue;
    const turn = prev.turnsById[turnId];
    if (!turn) continue;
    turnsById[turnId] = turn;
    turnOrder.push(turnId);
  }
  const keep = (map: Record<string, string>) =>
    Object.fromEntries(
      Object.entries(map).filter(([, blockId]) => blockId in blocksById),
    );
  return {
    ...prev,
    blocksById,
    blockOrder,
    turnsById,
    turnOrder,
    activeTurnId:
      prev.activeTurnId && removed.has(prev.activeTurnId)
        ? null
        : prev.activeTurnId,
    pendingPlan:
      prev.pendingPlan && removed.has(prev.pendingPlan.turnId)
        ? null
        : prev.pendingPlan,
    pendingApprovals: Object.fromEntries(
      Object.entries(prev.pendingApprovals).filter(
        ([, blk]) => !removed.has(blk.turnId),
      ),
    ),
    pendingQuestions: Object.fromEntries(
      Object.entries(prev.pendingQuestions).filter(
        ([, blk]) => !removed.has(blk.turnId),
      ),
    ),
    activeTextBlockIdByTurn: keep(prev.activeTextBlockIdByTurn),
    activeThinkingBlockIdByTurn: keep(prev.activeThinkingBlockIdByTurn),
    toolCallBlockIdByCallId: keep(prev.toolCallBlockIdByCallId),
    planBlockIdByPlanId: keep(prev.planBlockIdByPlanId),
    approvalBlockIdByApprovalId: keep(prev.approvalBlockIdByApprovalId),
    questionBlockIdByQuestionId: keep(prev.questionBlockIdByQuestionId),
    taskBlockIdByTaskId: keep(prev.taskBlockIdByTaskId),
  };
}
