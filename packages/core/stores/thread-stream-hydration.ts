import type { WSConnectionStatus } from "../api/ws-client";
import { claimLocalSendByMatch } from "./local-send-registry";
import type {
  ApprovalBlock,
  ChatBlock,
  PlanBlock,
  QuestionBlock,
  SteerBlock,
} from "../protocol/blocks";
import type {
  ThreadDetail,
  TurnAttachment,
  TurnRecord,
  TurnReplyRef,
  TurnUsage,
} from "../protocol/targets";
import {
  createEmptyThreadStreamState,
  type ThreadStreamState,
} from "./thread-stream-state";

function replyToEqual(
  a: TurnReplyRef | undefined,
  b: TurnReplyRef | undefined,
): boolean {
  if (a === b) return true;
  if (!a || !b) return false;
  return (
    a.turnId === b.turnId &&
    (a.messageKey ?? "") === (b.messageKey ?? "") &&
    a.senderName === b.senderName &&
    a.preview === b.preview
  );
}

function attachmentsDrivePathsEqual(
  a: readonly TurnAttachment[] | undefined,
  b: readonly TurnAttachment[] | undefined,
): boolean {
  const lenA = a?.length ?? 0;
  const lenB = b?.length ?? 0;
  if (lenA !== lenB) return false;
  for (let i = 0; i < lenA; i += 1) {
    if ((a?.[i]?.drivePath ?? "") !== (b?.[i]?.drivePath ?? "")) return false;
  }
  return true;
}

function retryingEqual(a: TurnRecord["retrying"], b: TurnRecord["retrying"]): boolean {
  if (!a || !b) return !a === !b;
  return (
    a.retryAt === b.retryAt &&
    a.errorStatus === b.errorStatus &&
    a.attempt === b.attempt &&
    a.maxRetries === b.maxRetries &&
    a.message === b.message
  );
}

function isTurnUnchanged(a: TurnRecord | undefined, b: TurnRecord): boolean {
  if (!a) return false;
  return (
    a.id === b.id &&
    a.status === b.status &&
    a.delivery === b.delivery &&
    a.userMessage === b.userMessage &&
    a.completedAt === b.completedAt &&
    a.durationMs === b.durationMs &&
    a.errorCode === b.errorCode &&
    a.errorMessage === b.errorMessage &&
    a.waitingOnTasks === b.waitingOnTasks &&
    a.reconnecting === b.reconnecting &&
    retryingEqual(a.retrying, b.retrying) &&
    a.usage?.outputTokens === b.usage?.outputTokens &&
    a.usage?.totalTokens === b.usage?.totalTokens &&
    (a.steers?.length ?? 0) === (b.steers?.length ?? 0) &&
    replyToEqual(a.replyTo, b.replyTo) &&
    attachmentsDrivePathsEqual(a.attachments, b.attachments)
  );
}

function isBlockUnchanged(a: ChatBlock | undefined, b: ChatBlock): boolean {
  // Its turn too: a retried turn takes the messages over that were added to the one before (TON-551).
  if (!a || a.kind !== b.kind || a.turnId !== b.turnId || a.seq !== b.seq || a.updatedAt !== b.updatedAt) {
    return false;
  }
  switch (a.kind) {
    case "text":
      return (
        b.kind === "text" &&
        a.streaming === b.streaming &&
        a.content === b.content
      );
    case "thinking":
      return (
        b.kind === "thinking" &&
        a.streaming === b.streaming &&
        a.content === b.content &&
        a.durationMs === b.durationMs
      );
    case "tool_call":
      return (
        b.kind === "tool_call" &&
        a.status === b.status &&
        a.completedAt === b.completedAt &&
        a.error === b.error
      );
    case "task":
      return (
        b.kind === "task" &&
        a.task.status === b.task.status &&
        a.task.completedAt === b.task.completedAt &&
        a.task.liveActivity === b.task.liveActivity &&
        (a.task.steps?.length ?? 0) === (b.task.steps?.length ?? 0) &&
        (a.task.messages?.length ?? 0) === (b.task.messages?.length ?? 0) &&
        a.task.output === b.task.output &&
        a.task.error === b.task.error
      );
    case "error":
      return (
        b.kind === "error" && a.code === b.code && a.message === b.message &&
        a.errorKind === b.errorKind && a.resetsAt === b.resetsAt && (a.raisedBy?.length ?? 0) === (b.raisedBy?.length ?? 0)
      );
    case "plan":
      return (
        b.kind === "plan" &&
        a.status === b.status &&
        a.markdown === b.markdown
      );
    case "approval":
      return b.kind === "approval" && a.status === b.status;
    case "question":
      return b.kind === "question" && a.status === b.status;
    case "steer":
      return (
        b.kind === "steer" &&
        a.text === b.text &&
        replyToEqual(a.replyTo, b.replyTo) &&
        attachmentsDrivePathsEqual(a.attachments, b.attachments)
      );
    case "diff":
      return b.kind === "diff" && a.files.length === b.files.length;
  }
}

export function hydrateThreadState(
  threadId: string,
  detail: ThreadDetail,
  existingWsStatus: WSConnectionStatus,
  existing?: ThreadStreamState,
): ThreadStreamState {
  const next = createEmptyThreadStreamState(threadId, existingWsStatus);
  const steerAttachmentsByKey: Record<string, TurnAttachment[]> = existing
    ? { ...existing.steerAttachmentsByKey }
    : {};
  next.steerAttachmentsByKey = steerAttachmentsByKey;

  const incomingTurns = detail.turns ?? [];
  const incomingTurnIdSet = new Set(incomingTurns.map((t) => t.id));
  const detailOldestTurnIndex =
    detail.oldestTurnIndex !== undefined && detail.oldestTurnIndex > 0
      ? detail.oldestTurnIndex
      : incomingTurns[0]?.turnIndex !== undefined &&
          incomingTurns[0].turnIndex > 0
        ? incomingTurns[0].turnIndex
        : null;

  // Preserve already-loaded older history turns when re-hydrating a windowed detail
  // snapshot for the same thread (e.g. background refetch or WS reconnect).
  const preservedOlderTurns: TurnRecord[] = [];
  const preservedOlderTurnIds = new Set<string>();
  if (
    existing &&
    detail.hasMoreTurns &&
    detailOldestTurnIndex !== null &&
    existing.turnOrder.length > 0
  ) {
    for (const id of existing.turnOrder) {
      if (id.startsWith("optimistic-") || incomingTurnIdSet.has(id)) continue;
      const prevTurn = existing.turnsById[id];
      if (
        prevTurn &&
        prevTurn.turnIndex !== undefined &&
        prevTurn.turnIndex < detailOldestTurnIndex
      ) {
        preservedOlderTurns.push(prevTurn);
        preservedOlderTurnIds.add(id);
      }
    }
  }

  const turnsById: Record<string, TurnRecord> = {};
  const turnOrder: string[] = [];
  let activeTurnId: string | null = null;
  let lastUsage: TurnUsage | null = detail.thread.lastUsage ?? null;

  for (const oldTurn of preservedOlderTurns) {
    turnsById[oldTurn.id] = oldTurn;
    turnOrder.push(oldTurn.id);
  }

  for (const turn of incomingTurns) {
    const prevTurn = existing?.turnsById[turn.id];
    turnsById[turn.id] = isTurnUnchanged(prevTurn, turn) ? prevTurn! : turn;
    turnOrder.push(turn.id);
    if (turn.status === "running" || turn.status === "queued") {
      activeTurnId = turn.id;
    }
    if (turn.usage) {
      lastUsage = turn.usage;
    }
  }
  if (detail.liveActive && detail.activeTurnId) {
    activeTurnId = detail.activeTurnId;
    // Server confirmed this turn is still live in memory; never let a stale DB status
    // (e.g. from an earlier race) render it as "Cancelled" while it is still streaming.
    const liveTurn = turnsById[activeTurnId];
    if (liveTurn && liveTurn.status !== "running" && liveTurn.status !== "queued") {
      turnsById[activeTurnId] = {
        ...liveTurn,
        status: "running",
        completedAt: undefined,
      };
    }
  } else if (detail.liveActive === false) {
    activeTurnId = null;
  }

  // A detail that already holds this tab's pending send (it arrived before the HTTP reply) keeps
  // the send's row, but only on an unambiguous match (TON-335).
  if (existing) {
    const shown = existing.turnOrder.filter((id) => id.startsWith("optimistic-"));
    const earliest = shown.map((id) => existing.turnsById[id]?.startedAt ?? "").sort()[0] ?? "";
    // Only turns new to this client and started after the send can be it.
    const fresh = turnOrder
      .map((tid) => turnsById[tid]!)
      .filter((t) => t && !existing.turnsById[t.id] && !t.id.startsWith("optimistic-") && t.startedAt >= earliest);
    if (shown.length > 0 && fresh.length > 0) claimLocalSendByMatch(detail.thread.id, fresh, shown);
  }

  // Keep any in-flight optimistic turn across background REST refetches until
  // the server confirms a real running turn.
  if (!activeTurnId && existing) {
    for (const id of existing.turnOrder) {
      if (!id.startsWith("optimistic-")) continue;
      const opt = existing.turnsById[id];
      if (!opt) continue;
      const alreadyLanded = turnOrder.some((tid) => {
        const t = turnsById[tid];
        return t && t.userMessage === opt.userMessage && t.startedAt >= opt.startedAt;
      });
      if (!alreadyLanded) {
        turnsById[id] = opt;
        turnOrder.push(id);
        activeTurnId = id;
      }
    }
  }

  const indexedBlocks = (detail.blocks ?? []).map((block, index) => ({
    block,
    index,
  }));
  indexedBlocks.sort((a, b) => a.block.seq - b.block.seq || a.index - b.index);

  const blocksById: Record<string, ChatBlock> = {};
  const blockOrder: string[] = [];
  const pendingApprovals: Record<string, ApprovalBlock> = {};
  const pendingQuestions: Record<string, QuestionBlock> = {};
  let pendingPlan: PlanBlock | null = null;
  let maxBlockSeq = 0;

  if (existing && preservedOlderTurnIds.size > 0) {
    for (const id of existing.blockOrder) {
      const prevBlk = existing.blocksById[id];
      if (!prevBlk || !preservedOlderTurnIds.has(prevBlk.turnId)) continue;
      blocksById[prevBlk.id] = prevBlk;
      blockOrder.push(prevBlk.id);
      if (prevBlk.seq > maxBlockSeq) {
        maxBlockSeq = prevBlk.seq;
      }
      switch (prevBlk.kind) {
        case "tool_call":
          next.toolCallBlockIdByCallId[prevBlk.callId] = prevBlk.id;
          break;
        case "plan":
          next.planBlockIdByPlanId[prevBlk.planId] = prevBlk.id;
          break;
        case "approval":
          next.approvalBlockIdByApprovalId[prevBlk.approvalId] = prevBlk.id;
          break;
        case "question":
          next.questionBlockIdByQuestionId[prevBlk.questionId] = prevBlk.id;
          break;
        case "task":
          next.taskBlockIdByTaskId[prevBlk.task.taskId] = prevBlk.id;
          break;
        case "text":
        case "thinking":
        case "diff":
        case "steer":
        case "error":
          break;
      }
    }
  }

  for (const { block: rawBlock } of indexedBlocks) {
    const turn = turnsById[rawBlock.turnId];
    const turnEnded =
      rawBlock.turnId !== activeTurnId &&
      (detail.liveActive === false ||
        (turn !== undefined &&
          turn.status !== "running" &&
          turn.status !== "queued"));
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
    const prevBlock = existing?.blocksById[block.id];
    const stableBlock = isBlockUnchanged(prevBlock, block) ? prevBlock! : block;
    if (!(stableBlock.id in blocksById)) {
      blockOrder.push(stableBlock.id);
    }
    blocksById[stableBlock.id] = stableBlock;
    if (stableBlock.seq > maxBlockSeq) {
      maxBlockSeq = stableBlock.seq;
    }

    switch (stableBlock.kind) {
      case "text":
        if (stableBlock.streaming) {
          next.activeTextBlockIdByTurn[stableBlock.turnId] = stableBlock.id;
        }
        break;
      case "thinking":
        if (stableBlock.streaming) {
          next.activeThinkingBlockIdByTurn[stableBlock.turnId] = stableBlock.id;
        }
        break;
      case "tool_call":
        next.toolCallBlockIdByCallId[stableBlock.callId] = stableBlock.id;
        break;
      case "plan":
        next.planBlockIdByPlanId[stableBlock.planId] = stableBlock.id;
        if (stableBlock.status === "proposed") {
          pendingPlan = stableBlock;
        } else if (pendingPlan?.planId === stableBlock.planId) {
          pendingPlan = null;
        }
        break;
      case "approval":
        next.approvalBlockIdByApprovalId[stableBlock.approvalId] = stableBlock.id;
        if (stableBlock.status === "pending") {
          pendingApprovals[stableBlock.approvalId] = stableBlock;
        } else {
          delete pendingApprovals[stableBlock.approvalId];
        }
        break;
      case "question":
        next.questionBlockIdByQuestionId[stableBlock.questionId] = stableBlock.id;
        if (stableBlock.status === "pending") {
          pendingQuestions[stableBlock.questionId] = stableBlock;
        } else {
          delete pendingQuestions[stableBlock.questionId];
        }
        break;
      case "task":
        next.taskBlockIdByTaskId[stableBlock.task.taskId] = stableBlock.id;
        break;
      case "diff":
      case "steer":
      case "error":
        break;
    }
  }

  // Preserve chronological mid-turn steer blocks (and their attachments) from
  // existing live state across tab switches / REST refetches when the server
  // snapshot hasn't materialized them yet, while dropping blocks for rewound turns.
  if (existing) {
    const incomingSteerById = new Map<string, SteerBlock>();
    const incomingSteerBySteerId = new Map<string, SteerBlock>();
    for (const id of blockOrder) {
      const blk = blocksById[id];
      if (blk?.kind === "steer") {
        incomingSteerById.set(blk.id, blk);
        if (blk.steerId) incomingSteerBySteerId.set(blk.steerId, blk);
      }
    }

    let needsResort = false;
    for (const id of existing.blockOrder) {
      const prevBlk = existing.blocksById[id];
      if (!prevBlk || prevBlk.kind !== "steer") continue;
      if (!(prevBlk.turnId in turnsById)) continue;

      const matched =
        incomingSteerById.get(prevBlk.id) ??
        (prevBlk.steerId ? incomingSteerBySteerId.get(prevBlk.steerId) : undefined);

      if (matched) {
        if (
          (!matched.attachments || matched.attachments.length === 0) &&
          prevBlk.attachments &&
          prevBlk.attachments.length > 0
        ) {
          blocksById[matched.id] = {
            ...matched,
            attachments: prevBlk.attachments,
          };
        }
        continue;
      }

      blocksById[prevBlk.id] = prevBlk;
      blockOrder.push(prevBlk.id);
      if (prevBlk.seq > maxBlockSeq) {
        maxBlockSeq = prevBlk.seq;
      }
      needsResort = true;
    }

    // Backfill attachments on any steer blocks from client cache
    for (const id of blockOrder) {
      const blk = blocksById[id];
      if (blk?.kind !== "steer") continue;
      if (blk.attachments && blk.attachments.length > 0) continue;
      // Identified steers match by id only (TON-332 M4); turn + text is for legacy blocks.
      const textKey = `${blk.turnId}:${(blk.steerText || blk.text).trim()}`;
      const cached = blk.steerId
        ? steerAttachmentsByKey[blk.steerId]
        : steerAttachmentsByKey[textKey];
      if (cached && cached.length > 0) {
        blocksById[id] = { ...blk, attachments: cached };
      }
    }

    if (needsResort) {
      blockOrder.sort((a, b) => {
        const ba = blocksById[a];
        const bb = blocksById[b];
        return (ba?.seq ?? 0) - (bb?.seq ?? 0);
      });
    }
  }

  const computedTotalTurns =
    detail.totalTurns !== undefined && detail.totalTurns > 0
      ? Math.max(detail.totalTurns, turnOrder.length)
      : turnOrder.length;
  let computedOldestTurnIndex = detailOldestTurnIndex;
  let computedHasMoreTurns = Boolean(detail.hasMoreTurns);
  if (preservedOlderTurns.length > 0 && existing) {
    const firstTurnIdx = preservedOlderTurns[0]?.turnIndex;
    if (firstTurnIdx !== undefined && firstTurnIdx > 0) {
      computedOldestTurnIndex =
        computedOldestTurnIndex !== null
          ? Math.min(computedOldestTurnIndex, firstTurnIdx)
          : firstTurnIdx;
    } else if (existing.oldestTurnIndex !== null) {
      computedOldestTurnIndex =
        computedOldestTurnIndex !== null
          ? Math.min(computedOldestTurnIndex, existing.oldestTurnIndex)
          : existing.oldestTurnIndex;
    }
    computedHasMoreTurns =
      existing.hasMoreTurns &&
      (computedOldestTurnIndex === null || computedOldestTurnIndex > 1) &&
      turnOrder.length < computedTotalTurns;
  }

  next.blocksById = blocksById;
  next.blockOrder = blockOrder;
  next.turnsById = turnsById;
  next.turnOrder = turnOrder;
  next.lastAppliedSeq = Math.max(detail.latestSeq ?? 0, maxBlockSeq);
  next.activeTurnId = activeTurnId;
  next.pendingApprovals = pendingApprovals;
  next.pendingQuestions = pendingQuestions;
  next.pendingPlan = pendingPlan;
  next.lastUsage = lastUsage;
  next.hasMoreTurns = computedHasMoreTurns;
  next.oldestTurnIndex = computedOldestTurnIndex;
  next.totalTurns = computedTotalTurns;
  next.status =
    detail.liveActive && detail.thread.status === "idle"
      ? "running"
      : detail.thread.status;

  return next;
}

/**
 * What survives when server data replaces snapshot state: only local-only work
 * (optimistic turns, cached steer attachments). Snapshot turns and blocks are not
 * carried over as "older history" (they may have been rewound away); their objects
 * are still offered for identity reuse when the server sends identical ones.
 */
export function snapshotCarryOver(existing: ThreadStreamState): ThreadStreamState {
  return {
    ...existing,
    turnOrder: existing.turnOrder.filter((id) => id.startsWith("optimistic-")),
    blockOrder: [],
    hasMoreTurns: false,
    oldestTurnIndex: null,
  };
}
