import type { ChatBlock, ErrorBlock } from "../protocol/blocks";
import { claimLocalSendByMatch, localSendIdFor, parkLocalSendAsSteer } from "./local-send-registry";
import type { StreamEvent } from "../protocol/events";
import type { TurnAttachment, TurnRecord, TurnUsage } from "../protocol/targets";
import {
  closeOpenTurnStreams,
  computeDurationMs,
  deriveThreadStatus,
  normalizeUsageEvent,
  type ThreadStreamState,
} from "./thread-stream-state";

export type TurnLifecycleStreamEvent = Extract<
  StreamEvent,
  { type: "machine_status" | "sandbox_status" | "turn_retrying" | "turn_waiting" | "turn_started" | "rate_limit_updated" | "turn_usage" | "turn_completed" | "turn_failed" | "turn_cancelled" }
>;

export function reduceTurnLifecycleEvent(
  prev: ThreadStreamState,
  seq: number,
  ts: string,
  event: TurnLifecycleStreamEvent,
): ThreadStreamState {
  const read = "readTurnIds" in event ? event.readTurnIds : undefined;
  return reduceLifecycle(read?.length ? withRead(prev, read) : prev, seq, ts, event);
}

/** The messages of these stopped turns came with a later one, and its agent has read them (TON-635). */
function withRead(prev: ThreadStreamState, turnIds: readonly string[]): ThreadStreamState {
  const turnsById = { ...prev.turnsById };
  for (const id of turnIds) {
    const turn = turnsById[id];
    if (turn) turnsById[id] = { ...turn, delivery: "delivered" };
  }
  return { ...prev, turnsById };
}

function reduceLifecycle(
  prev: ThreadStreamState,
  seq: number,
  ts: string,
  event: TurnLifecycleStreamEvent,
): ThreadStreamState {
  switch (event.type) {
    case "machine_status": {
      const existingTurn = prev.turnsById[event.turnId];
      if (!existingTurn) {
        return { ...prev, lastAppliedSeq: seq };
      }
      const { machineStatus: _prevStatus, ...rest } = existingTurn;
      const done = event.status === "ready";
      return {
        ...prev,
        lastAppliedSeq: seq,
        turnsById: {
          ...prev.turnsById,
          [event.turnId]: done
            ? rest
            : {
                ...rest,
                machineStatus: { stage: event.status, message: event.message },
              },
        },
      };
    }
    case "sandbox_status": {
      const existingTurn = prev.turnsById[event.turnId];
      if (!existingTurn) {
        return { ...prev, lastAppliedSeq: seq };
      }
      // Keep stage="ready" on the live turn so the Cloud footer reads Running until
      // cloud_sandbox.updated(busy: true) arrives; turn-view ignores ready/failed stages.
      return {
        ...prev,
        lastAppliedSeq: seq,
        turnsById: {
          ...prev.turnsById,
          [event.turnId]: {
            ...existingTurn,
            sandboxStatus: {
              stage: event.status,
              message: event.message,
              sandboxId: event.sandboxId,
              startedFrom: event.startedFrom,
              requestId: event.requestId,
            },
          },
        },
      };
    }
    case "turn_retrying": {
      const existingTurn = prev.turnsById[event.turnId];
      if (!existingTurn) {
        return { ...prev, lastAppliedSeq: seq };
      }
      return {
        ...prev,
        lastAppliedSeq: seq,
        turnsById: {
          ...prev.turnsById,
          [event.turnId]: {
            ...existingTurn,
            retrying: {
              attempt: event.attempt,
              maxRetries: event.maxRetries,
              errorStatus: event.errorStatus,
              retryAt:
                event.retryAt ??
                (event.retryAfterMs !== undefined
                  ? new Date(Date.parse(ts) + event.retryAfterMs).toISOString()
                  : undefined),
              retryAfterMs: event.retryAfterMs,
              message: event.message,
            },
          },
        },
      };
    }
    case "turn_waiting": {
      const existingTurn = prev.turnsById[event.turnId];
      if (!existingTurn) {
        return { ...prev, lastAppliedSeq: seq };
      }
      const waitingOn = event.waitingOn ?? 0;
      const { waitingOnTasks: _previous, reconnecting: wasReconnecting, retrying: wasRetrying, ...rest } = existingTurn;
      const reconnecting = event.reconnecting ?? wasReconnecting ?? false;
      return {
        ...prev,
        lastAppliedSeq: seq,
        turnsById: {
          ...prev.turnsById,
          [event.turnId]: {
            ...rest,
            ...(waitingOn > 0 ? { waitingOnTasks: waitingOn } : {}),
            ...(reconnecting ? { reconnecting } : {}),
            ...(wasRetrying && event.retrying !== false ? { retrying: wasRetrying } : {}),
          },
        },
      };
    }
    case "turn_started": {
      const existingTurn = prev.turnsById[event.turnId];
      // Replace any pending optimistic placeholder turns once the real turn_started arrives.
      let optimisticAttachments: TurnAttachment[] | undefined;
      let optimisticIntent: TurnRecord["intent"];
      let optimisticReplyTo: TurnRecord["replyTo"];
      let nextTurnsById = prev.turnsById;
      let nextTurnOrder = prev.turnOrder;
      // A workstream turn started by another member (TON-228) is not this person's send: their
      // optimistic bubble stays (the send answers with a queued message and removes it).
      const otherSender =
        Boolean(event.senderUserId) &&
        prev.turnOrder.some((id) => {
          if (!id.startsWith("optimistic-")) return false;
          const sender = prev.turnsById[id]?.senderUserId;
          return Boolean(sender) && sender !== event.senderUserId;
        });
      const hasOptimistic = !otherSender && prev.turnOrder.some((id) => id.startsWith("optimistic-"));
      if (hasOptimistic) {
        // This tab's send keeps its row only when it is the one pending send on screen (TON-335).
        const shown = prev.turnOrder.filter((id) => id.startsWith("optimistic-"));
        claimLocalSendByMatch(
          prev.threadId,
          [{ id: event.turnId, userMessage: event.userMessage, senderUserId: event.senderUserId, source: event.source }],
          shown,
        );
        // Placeholders removed here without being claimed can no longer keep a row; their sends
        // may still come back as steers of this turn, so their submission time is kept for that.
        for (const id of shown) if (localSendIdFor(event.turnId) !== id) parkLocalSendAsSteer(id);
        nextTurnsById = { ...prev.turnsById };
        nextTurnOrder = prev.turnOrder.filter((id) => {
          if (!id.startsWith("optimistic-")) return true;
          const opt = nextTurnsById[id];
          if (opt?.attachments && opt.attachments.length > 0 && !optimisticAttachments) {
            optimisticAttachments = opt.attachments;
          }
          if (opt?.intent && !optimisticIntent) optimisticIntent = opt.intent;
          if (opt?.replyTo && !optimisticReplyTo) optimisticReplyTo = opt.replyTo;
          delete nextTurnsById[id];
          return false;
        });
      }
      const turn: TurnRecord = {
        id: event.turnId,
        threadId: prev.threadId,
        turnIndex: existingTurn?.turnIndex,
        userMessage: event.userMessage ?? existingTurn?.userMessage ?? "",
        attachments: existingTurn?.attachments ?? optimisticAttachments,
        source: event.source ?? existingTurn?.source,
        intent: event.intent ?? existingTurn?.intent ?? optimisticIntent,
        replyTo: event.replyTo ?? existingTurn?.replyTo ?? optimisticReplyTo,
        senderUserId: event.senderUserId ?? existingTurn?.senderUserId,
        harness: event.harness ?? existingTurn?.harness ?? "claude-code",
        modelKey: event.modelKey ?? existingTurn?.modelKey ?? "",
        routeId: event.routeId ?? existingTurn?.routeId ?? "",
        effort: event.effort ?? existingTurn?.effort,
        fastMode: event.fastMode ?? existingTurn?.fastMode,
        planMode: event.planMode ?? existingTurn?.planMode,
        permissionMode: existingTurn?.permissionMode,
        status: "running",
        usage: existingTurn?.usage,
        steers: existingTurn?.steers,
        startedAt: event.startedAt ?? existingTurn?.startedAt ?? ts,
      };
      const isNewTurn = !nextTurnsById[event.turnId];
      const turnOrder = isNewTurn
        ? [...nextTurnOrder, event.turnId]
        : nextTurnOrder;
      return {
        ...prev,
        lastAppliedSeq: seq,
        turnsById: {
          ...nextTurnsById,
          [event.turnId]: turn,
        },
        turnOrder,
        totalTurns: isNewTurn
          ? Math.max(prev.totalTurns + 1, turnOrder.length)
          : Math.max(prev.totalTurns, turnOrder.length),
        activeTurnId: event.turnId,
        status: deriveThreadStatus(
          prev.pendingApprovals,
          prev.pendingQuestions,
          prev.pendingPlan,
          event.turnId,
          "running",
        ),
      };
    }
    case "rate_limit_updated": {
      return {
        ...prev,
        lastAppliedSeq: seq,
        rateLimit: {
          provider: event.provider,
          targetId: event.targetId,
          quota: event.quota,
          windows: event.windows,
          retryAfterMs: event.retryAfterMs,
          message: event.message,
          updatedAt: ts,
        },
      };
    }
    case "turn_usage": {
      const incoming = normalizeUsageEvent(event);
      const existingTurn = prev.turnsById[event.turnId];
      const mergedUsage: TurnUsage = existingTurn?.usage
        ? {
            ...existingTurn.usage,
            ...Object.fromEntries(
              Object.entries(incoming).filter(([, v]) => v !== undefined),
            ),
            inputTokens: incoming.inputTokens || existingTurn.usage.inputTokens,
            outputTokens:
              incoming.outputTokens || existingTurn.usage.outputTokens,
          }
        : incoming;

      const turnsById = existingTurn
        ? {
            ...prev.turnsById,
            [event.turnId]: {
              ...existingTurn,
              usage: mergedUsage,
            },
          }
        : prev.turnsById;

      return {
        ...prev,
        lastAppliedSeq: seq,
        turnsById,
        lastUsage: mergedUsage,
      };
    }
    case "turn_completed": {
      const closed = closeOpenTurnStreams(prev, event.turnId, ts, true, true);
      const existingTurn = prev.turnsById[event.turnId];
      const usage: TurnUsage | undefined = event.usage
        ? existingTurn?.usage
          ? {
              ...existingTurn.usage,
              ...event.usage,
            }
          : { ...event.usage }
        : existingTurn?.usage;
      const completedAt = event.completedAt ?? ts;
      let blocksById = closed.blocksById;
      const pendingQuestions = { ...prev.pendingQuestions };
      // A planning turn ended by its plan decision (TON-92): its open approvals can no longer
      // be answered.
      const planDecided = event.stopReason === "plan_decided";
      const pendingApprovals = planDecided
        ? { ...prev.pendingApprovals }
        : prev.pendingApprovals;

      for (const blockId of prev.blockOrder) {
        const blk = blocksById[blockId];
        if (!blk || blk.turnId !== event.turnId) continue;
        if (blk.kind === "tool_call" && blk.status === "running") {
          blocksById = {
            ...blocksById,
            [blockId]: {
              ...blk,
              status: "completed",
              completedAt,
              updatedAt: ts,
            },
          };
        } else if (
          blk.kind === "task" &&
          (blk.task.status === "running" || blk.task.status === "waiting")
        ) {
          blocksById = {
            ...blocksById,
            [blockId]: {
              ...blk,
              task: {
                ...blk.task,
                status: "completed",
                liveActivity: undefined,
                completedAt,
                durationMs:
                  blk.task.durationMs ??
                  computeDurationMs(blk.task.startedAt, completedAt),
              },
              updatedAt: ts,
            },
          };
        } else if (planDecided && blk.kind === "approval" && blk.status === "pending") {
          blocksById = {
            ...blocksById,
            [blockId]: { ...blk, status: "expired", updatedAt: ts },
          };
          delete pendingApprovals[blk.approvalId];
        } else if (blk.kind === "question" && blk.status === "pending") {
          blocksById = {
            ...blocksById,
            [blockId]: {
              ...blk,
              status: "skipped",
              updatedAt: ts,
            },
          };
          delete pendingQuestions[blk.questionId];
        }
      }

      const turnsById = existingTurn
        ? {
            ...prev.turnsById,
            [event.turnId]: {
              ...existingTurn,
              status: "completed" as const,
              completedAt,
              durationMs:
                event.durationMs ??
                existingTurn.durationMs ??
                computeDurationMs(existingTurn.startedAt, completedAt),
              usage,
            },
          }
        : prev.turnsById;

      const activeTurnId =
        prev.activeTurnId === event.turnId ? null : prev.activeTurnId;

      return {
        ...prev,
        lastAppliedSeq: seq,
        blocksById,
        turnsById,
        pendingApprovals,
        pendingQuestions,
        activeTextBlockIdByTurn: closed.activeTextBlockIdByTurn,
        activeThinkingBlockIdByTurn: closed.activeThinkingBlockIdByTurn,
        activeTurnId,
        lastUsage: usage ?? prev.lastUsage,
        status: deriveThreadStatus(
          pendingApprovals,
          pendingQuestions,
          prev.pendingPlan,
          activeTurnId,
          "idle",
        ),
      };
    }
    case "turn_failed": {
      const closed = closeOpenTurnStreams(prev, event.turnId, ts, true, true);
      const completedAt = event.completedAt ?? ts;
      let blocksById = closed.blocksById;
      const pendingQuestions = { ...prev.pendingQuestions };

      // Mark any still-running tool calls and background tasks for this turn as errored.
      for (const blockId of prev.blockOrder) {
        const blk = blocksById[blockId];
        if (!blk || blk.turnId !== event.turnId) continue;
        if (blk.kind === "tool_call" && blk.status === "running") {
          blocksById = {
            ...blocksById,
            [blockId]: {
              ...blk,
              status: "error",
              completedAt,
              updatedAt: ts,
            },
          };
        } else if (
          blk.kind === "task" &&
          (blk.task.status === "running" || blk.task.status === "waiting")
        ) {
          blocksById = {
            ...blocksById,
            [blockId]: {
              ...blk,
              task: {
                ...blk.task,
                status: "error",
                liveActivity: undefined,
                completedAt,
                durationMs:
                  blk.task.durationMs ??
                  computeDurationMs(blk.task.startedAt, completedAt),
              },
              updatedAt: ts,
            },
          };
        } else if (blk.kind === "question" && blk.status === "pending") {
          blocksById = {
            ...blocksById,
            [blockId]: {
              ...blk,
              status: "skipped",
              updatedAt: ts,
            },
          };
          delete pendingQuestions[blk.questionId];
        }
      }

      const errorId = `error-${event.turnId}-${seq}`;
      const errorBlock: ErrorBlock = {
        id: errorId,
        turnId: event.turnId,
        seq,
        kind: "error",
        code: event.code ?? "turn_failed",
        message: event.message,
        errorKind: event.errorKind,
        resetsAt: event.resetsAt,
        raisedBy: event.raisedBy,
        createdAt: ts,
        updatedAt: ts,
      };
      blocksById = {
        ...blocksById,
        [errorId]: errorBlock,
      };
      const blockOrder = [...prev.blockOrder, errorId];

      const existingTurn = prev.turnsById[event.turnId];
      const turnsById = existingTurn
        ? {
            ...prev.turnsById,
            [event.turnId]: {
              ...existingTurn,
              status: "failed" as const,
              errorCode: event.code ?? "turn_failed",
              errorMessage: event.message,
              completedAt,
              durationMs: computeDurationMs(existingTurn.startedAt, completedAt),
            },
          }
        : prev.turnsById;

      const activeTurnId =
        prev.activeTurnId === event.turnId ? null : prev.activeTurnId;

      return {
        ...prev,
        lastAppliedSeq: seq,
        blocksById,
        blockOrder,
        turnsById,
        pendingQuestions,
        activeTextBlockIdByTurn: closed.activeTextBlockIdByTurn,
        activeThinkingBlockIdByTurn: closed.activeThinkingBlockIdByTurn,
        activeTurnId,
        status: "error",
      };
    }
    case "turn_cancelled": {
      const closed = closeOpenTurnStreams(prev, event.turnId, ts, true, true);
      const completedAt = event.completedAt ?? ts;
      let blocksById = closed.blocksById;
      const pendingApprovals = { ...prev.pendingApprovals };
      const pendingQuestions = { ...prev.pendingQuestions };

      for (const blockId of prev.blockOrder) {
        const blk = blocksById[blockId];
        if (!blk || blk.turnId !== event.turnId) continue;

        if (blk.kind === "tool_call" && blk.status === "running") {
          blocksById = {
            ...blocksById,
            [blockId]: {
              ...blk,
              status: "cancelled",
              completedAt,
              updatedAt: ts,
            },
          };
        } else if (
          blk.kind === "task" &&
          (blk.task.status === "running" || blk.task.status === "waiting")
        ) {
          blocksById = {
            ...blocksById,
            [blockId]: {
              ...blk,
              task: {
                ...blk.task,
                status: "stopped",
                liveActivity: undefined,
                completedAt,
                durationMs:
                  blk.task.durationMs ??
                  computeDurationMs(blk.task.startedAt, completedAt),
              },
              updatedAt: ts,
            },
          };
        } else if (blk.kind === "approval" && blk.status === "pending") {
          blocksById = {
            ...blocksById,
            [blockId]: {
              ...blk,
              status: "expired",
              updatedAt: ts,
            },
          };
          delete pendingApprovals[blk.approvalId];
        } else if (blk.kind === "question" && blk.status === "pending") {
          blocksById = {
            ...blocksById,
            [blockId]: {
              ...blk,
              status: "skipped",
              updatedAt: ts,
            },
          };
          delete pendingQuestions[blk.questionId];
        }
      }

      const existingTurn = prev.turnsById[event.turnId];
      const turnsById = existingTurn
        ? {
            ...prev.turnsById,
            [event.turnId]: {
              ...existingTurn,
              status: "cancelled" as const,
              delivery: event.unread ? ("pending" as const) : ("delivered" as const),
              ...(event.code
                ? { errorCode: event.code, errorMessage: event.message }
                : {}),
              completedAt,
              durationMs: computeDurationMs(existingTurn.startedAt, completedAt),
            },
          }
        : prev.turnsById;

      const activeTurnId =
        prev.activeTurnId === event.turnId ? null : prev.activeTurnId;

      return {
        ...prev,
        lastAppliedSeq: seq,
        blocksById,
        turnsById,
        pendingApprovals,
        pendingQuestions,
        activeTextBlockIdByTurn: closed.activeTextBlockIdByTurn,
        activeThinkingBlockIdByTurn: closed.activeThinkingBlockIdByTurn,
        activeTurnId,
        status: deriveThreadStatus(
          pendingApprovals,
          pendingQuestions,
          prev.pendingPlan,
          activeTurnId,
          "idle",
        ),
      };
    }
  }
}
