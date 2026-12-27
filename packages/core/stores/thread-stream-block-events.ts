import type {
  ChatBlock,
  DiffBlock,
  SteerBlock,
  TextBlock,
  ThinkingBlock,
  ToolCallBlock,
} from "../protocol/blocks";
import { claimLocalSteerByText } from "./local-send-registry";
import type { StreamEvent } from "../protocol/events";
import type { TurnAttachment } from "../protocol/targets";
import {
  closeOpenTurnStreams,
  computeDurationMs,
  finalizeStreamingBlock,
  inferToolCategory,
  type ThreadStreamState,
} from "./thread-stream-state";
import { withoutTurns } from "./thread-stream-history";

export type BlockStreamEvent = Extract<
  StreamEvent,
  { type: "text_delta" | "thinking_delta" | "thinking_done" | "tool_call_started" | "tool_call_delta" | "tool_call_completed" | "diff_snapshot" | "steer_cancelled" | "thread_rewound" | "turn_steered" }
>;

export function reduceBlockEvent(
  prev: ThreadStreamState,
  seq: number,
  ts: string,
  event: BlockStreamEvent,
): ThreadStreamState {
  switch (event.type) {
    case "text_delta": {
      const closedThinking = closeOpenTurnStreams(
        prev,
        event.turnId,
        ts,
        false,
        true,
      );
      let blocksById = closedThinking.blocksById;
      let blockOrder = prev.blockOrder;
      let activeTextBlockIdByTurn = closedThinking.activeTextBlockIdByTurn;

      const candidateId =
        event.blockId ?? activeTextBlockIdByTurn[event.turnId];
      const existing = candidateId ? blocksById[candidateId] : undefined;

      if (existing && existing.kind === "text") {
        const updated: TextBlock = {
          ...existing,
          content: existing.content + event.delta,
          streaming: true,
          updatedAt: ts,
        };
        blocksById = {
          ...blocksById,
          [existing.id]: updated,
        };
        if (activeTextBlockIdByTurn[event.turnId] !== existing.id) {
          activeTextBlockIdByTurn = {
            ...activeTextBlockIdByTurn,
            [event.turnId]: existing.id,
          };
        }
      } else {
        // Close any stale open text block for this turn if explicit blockId changed.
        if (
          activeTextBlockIdByTurn[event.turnId] &&
          activeTextBlockIdByTurn[event.turnId] !== candidateId
        ) {
          blocksById = finalizeStreamingBlock(
            blocksById,
            activeTextBlockIdByTurn[event.turnId],
            ts,
          );
        }
        const id = event.blockId ?? `text-${event.turnId}-${seq}`;
        const block: TextBlock = {
          id,
          turnId: event.turnId,
          seq,
          kind: "text",
          content: event.delta,
          streaming: true,
          createdAt: ts,
          updatedAt: ts,
        };
        blocksById = {
          ...blocksById,
          [id]: block,
        };
        if (!(id in prev.blocksById)) {
          blockOrder = [...blockOrder, id];
        }
        activeTextBlockIdByTurn = {
          ...activeTextBlockIdByTurn,
          [event.turnId]: id,
        };
      }

      return {
        ...prev,
        lastAppliedSeq: seq,
        blocksById,
        blockOrder,
        activeTextBlockIdByTurn,
        activeThinkingBlockIdByTurn:
          closedThinking.activeThinkingBlockIdByTurn,
      };
    }
    case "thinking_delta": {
      const closedText = closeOpenTurnStreams(
        prev,
        event.turnId,
        ts,
        true,
        false,
      );
      let blocksById = closedText.blocksById;
      let blockOrder = prev.blockOrder;
      let activeThinkingBlockIdByTurn =
        closedText.activeThinkingBlockIdByTurn;

      const candidateId =
        event.blockId ?? activeThinkingBlockIdByTurn[event.turnId];
      const existing = candidateId ? blocksById[candidateId] : undefined;

      if (existing && existing.kind === "thinking") {
        const updated: ThinkingBlock = {
          ...existing,
          content: existing.content + event.delta,
          title: event.title ?? existing.title,
          streaming: true,
          updatedAt: ts,
        };
        blocksById = {
          ...blocksById,
          [existing.id]: updated,
        };
        if (activeThinkingBlockIdByTurn[event.turnId] !== existing.id) {
          activeThinkingBlockIdByTurn = {
            ...activeThinkingBlockIdByTurn,
            [event.turnId]: existing.id,
          };
        }
      } else {
        const id = event.blockId ?? `thinking-${event.turnId}-${seq}`;
        const block: ThinkingBlock = {
          id,
          turnId: event.turnId,
          seq,
          kind: "thinking",
          content: event.delta,
          title: event.title,
          streaming: true,
          createdAt: ts,
          updatedAt: ts,
        };
        blocksById = {
          ...blocksById,
          [id]: block,
        };
        if (!(id in prev.blocksById)) {
          blockOrder = [...blockOrder, id];
        }
        activeThinkingBlockIdByTurn = {
          ...activeThinkingBlockIdByTurn,
          [event.turnId]: id,
        };
      }

      return {
        ...prev,
        lastAppliedSeq: seq,
        blocksById,
        blockOrder,
        activeTextBlockIdByTurn: closedText.activeTextBlockIdByTurn,
        activeThinkingBlockIdByTurn,
      };
    }
    case "thinking_done": {
      const candidateId =
        event.blockId ?? prev.activeThinkingBlockIdByTurn[event.turnId];
      const existing = candidateId ? prev.blocksById[candidateId] : undefined;

      let blocksById = prev.blocksById;
      if (existing && existing.kind === "thinking") {
        const durationMs =
          event.durationMs ??
          existing.durationMs ??
          computeDurationMs(existing.createdAt, ts);
        const updated: ThinkingBlock = {
          ...existing,
          title: event.title ?? existing.title,
          durationMs,
          streaming: false,
          updatedAt: ts,
        };
        blocksById = {
          ...blocksById,
          [existing.id]: updated,
        };
      }

      const nextActiveThinking = { ...prev.activeThinkingBlockIdByTurn };
      delete nextActiveThinking[event.turnId];

      return {
        ...prev,
        lastAppliedSeq: seq,
        blocksById,
        activeThinkingBlockIdByTurn: nextActiveThinking,
      };
    }
    case "tool_call_started": {
      const closed = closeOpenTurnStreams(prev, event.turnId, ts, true, true);
      const id =
        event.blockId ??
        prev.toolCallBlockIdByCallId[event.callId] ??
        `tool-${event.callId}`;
      const existing = closed.blocksById[id];
      const block: ToolCallBlock = {
        id,
        turnId: event.turnId,
        seq: existing ? existing.seq : seq,
        kind: "tool_call",
        callId: event.callId,
        toolName: event.toolName,
        category: event.category ?? inferToolCategory(event.toolName),
        ...(event.toolKind ? { toolKind: event.toolKind } : {}),
        ...(event.display ? { display: event.display } : {}),
        status: "running",
        input: event.input ?? {},
        startedAt: event.startedAt ?? ts,
        createdAt: existing?.createdAt ?? ts,
        updatedAt: ts,
      };

      const blockOrder =
        id in closed.blocksById ? prev.blockOrder : [...prev.blockOrder, id];

      return {
        ...prev,
        lastAppliedSeq: seq,
        blocksById: {
          ...closed.blocksById,
          [id]: block,
        },
        blockOrder,
        activeTextBlockIdByTurn: closed.activeTextBlockIdByTurn,
        activeThinkingBlockIdByTurn: closed.activeThinkingBlockIdByTurn,
        toolCallBlockIdByCallId: {
          ...prev.toolCallBlockIdByCallId,
          [event.callId]: id,
        },
      };
    }
    case "tool_call_delta": {
      const id = event.blockId ?? prev.toolCallBlockIdByCallId[event.callId];
      const existing = id ? prev.blocksById[id] : undefined;
      if (!existing || existing.kind !== "tool_call") {
        return {
          ...prev,
          lastAppliedSeq: seq,
        };
      }

      // A stored tool that has no input yet comes without the field.
      let nextInput = existing.input ?? {};
      if (event.input !== undefined) {
        nextInput = { ...existing.input, ...event.input };
      }
      if (event.inputDelta !== undefined) {
        const prevPartial =
          typeof nextInput._partialInput === "string"
            ? nextInput._partialInput
            : "";
        nextInput = {
          ...nextInput,
          _partialInput: prevPartial + event.inputDelta,
        };
      }

      let nextOutput = existing.output;
      if (event.outputDelta !== undefined) {
        if (typeof existing.output === "string") {
          nextOutput = existing.output + event.outputDelta;
        } else if (existing.output === undefined) {
          nextOutput = event.outputDelta;
        }
      }

      const updated: ToolCallBlock = {
        ...existing,
        input: nextInput,
        output: nextOutput,
        status: event.status ?? existing.status,
        updatedAt: ts,
      };

      return {
        ...prev,
        lastAppliedSeq: seq,
        blocksById: {
          ...prev.blocksById,
          [existing.id]: updated,
        },
      };
    }
    case "tool_call_completed": {
      const id = event.blockId ?? prev.toolCallBlockIdByCallId[event.callId];
      const existing = id ? prev.blocksById[id] : undefined;
      if (!existing || existing.kind !== "tool_call") {
        return {
          ...prev,
          lastAppliedSeq: seq,
        };
      }

      const nextStatus =
        event.status ?? (event.error ? "error" : "completed");
      const updated: ToolCallBlock = {
        ...existing,
        status: nextStatus,
        output: event.output !== undefined ? event.output : existing.output,
        outputBytes: event.output !== undefined ? undefined : existing.outputBytes,
        error: event.error ?? existing.error,
        completedAt: event.completedAt ?? ts,
        diff: event.diff ?? existing.diff,
        updatedAt: ts,
      };

      return {
        ...prev,
        lastAppliedSeq: seq,
        blocksById: {
          ...prev.blocksById,
          [existing.id]: updated,
        },
      };
    }
    case "diff_snapshot": {
      const closed = closeOpenTurnStreams(prev, event.turnId, ts, true, false);
      const id = event.blockId ?? `diff-${event.turnId}-${seq}`;
      const existing = closed.blocksById[id];
      const block: DiffBlock = {
        id,
        turnId: event.turnId,
        seq: existing ? existing.seq : seq,
        kind: "diff",
        files: event.files,
        totalAdditions: event.totalAdditions,
        totalDeletions: event.totalDeletions,
        createdAt: existing?.createdAt ?? ts,
        updatedAt: ts,
      };

      const blockOrder =
        id in closed.blocksById ? prev.blockOrder : [...prev.blockOrder, id];

      return {
        ...prev,
        lastAppliedSeq: seq,
        blocksById: {
          ...closed.blocksById,
          [id]: block,
        },
        blockOrder,
        activeTextBlockIdByTurn: closed.activeTextBlockIdByTurn,
      };
    }
    case "steer_cancelled": {
      // Queued steer rows live in the view layer; just advance the cursor.
      return { ...prev, lastAppliedSeq: seq };
    }
    case "thread_rewound": {
      const removed = new Set(event.removedTurnIds);
      if (removed.size === 0) {
        return { ...prev, lastAppliedSeq: seq };
      }
      return { ...withoutTurns(prev, removed), lastAppliedSeq: seq };
    }
    case "turn_steered": {
      const existingTurn = prev.turnsById[event.turnId];
      if (!existingTurn) {
        return {
          ...prev,
          lastAppliedSeq: seq,
        };
      }
      const closed = closeOpenTurnStreams(prev, event.turnId, ts, true, true);
      const rawText = event.steerText || event.text || "";
      const steerText = rawText.trim();
      // A person's steer that beat its HTTP reply: this tab's steer only on a unique text match.
      if (event.steerId && !event.source) claimLocalSteerByText(prev.threadId, event.steerId, steerText);
      const id = event.steerId
        ? `steer-${event.steerId}`
        : `steer-${event.turnId}-${seq}`;
      const existingSteer = closed.blocksById[id];
      const alreadyRecordedById = Boolean(event.steerId && existingSteer);

      const textKey = `${event.turnId}:${steerText}`;
      const mergedAtt: TurnAttachment[] = [];
      if (event.mergedSteerIds && event.mergedSteerIds.length > 0) {
        for (const mid of event.mergedSteerIds) {
          const list = prev.steerAttachmentsByKey[mid];
          if (list) mergedAtt.push(...list);
        }
      }
      // An identified steer only takes attachments recorded for its own id: matching by turn +
      // text would hand an earlier same-text steer's image to it (TON-332 M4). Text matching is
      // kept for legacy events without a steer id.
      const cachedAttachments = event.steerId
        ? prev.steerAttachmentsByKey[event.steerId]
        : prev.steerAttachmentsByKey[textKey];
      const resolvedAttachments =
        event.attachments && event.attachments.length > 0
          ? event.attachments
          : mergedAtt.length > 0
            ? mergedAtt
            : cachedAttachments ??
              (existingSteer?.kind === "steer"
                ? existingSteer.attachments
                : undefined);

      const prevSteers = existingTurn.steers ?? [];
      const nextSteers = alreadyRecordedById
        ? prevSteers
        : [...prevSteers, rawText];

      const steerBlock: SteerBlock = {
        id,
        turnId: event.turnId,
        seq: existingSteer ? existingSteer.seq : seq,
        kind: "steer",
        steerId: event.steerId,
        mergedSteerIds: event.mergedSteerIds,
        text: steerText || rawText,
        steerText: steerText || rawText,
        attachments: resolvedAttachments,
        source:
          event.source ??
          (existingSteer?.kind === "steer" ? existingSteer.source : undefined),
        intent:
          event.intent ??
          (existingSteer?.kind === "steer" ? existingSteer.intent : undefined),
        replyTo:
          event.replyTo ??
          (existingSteer?.kind === "steer" ? existingSteer.replyTo : undefined),
        fromPerson:
          event.fromPerson ||
          (existingSteer?.kind === "steer" ? existingSteer.fromPerson : undefined) ||
          undefined,
        createdAt: existingSteer?.createdAt ?? ts,
        updatedAt: ts,
      };
      const blockOrder =
        id in closed.blocksById ? prev.blockOrder : [...prev.blockOrder, id];

      return {
        ...prev,
        lastAppliedSeq: seq,
        blocksById: {
          ...closed.blocksById,
          [id]: steerBlock,
        },
        blockOrder,
        activeTextBlockIdByTurn: closed.activeTextBlockIdByTurn,
        activeThinkingBlockIdByTurn: closed.activeThinkingBlockIdByTurn,
        turnsById: {
          ...prev.turnsById,
          [event.turnId]: {
            ...existingTurn,
            steers: nextSteers,
          },
        },
      };
    }
  }
}
