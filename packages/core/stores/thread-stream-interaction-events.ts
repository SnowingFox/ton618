import type {
  ApprovalBlock,
  PlanBlock,
  QuestionBlock,
} from "../protocol/blocks";
import type { StreamEvent } from "../protocol/events";
import {
  closeOpenTurnStreams,
  deriveThreadStatus,
  type ThreadStreamState,
} from "./thread-stream-state";

export type InteractionStreamEvent = Extract<
  StreamEvent,
  { type: "plan_proposed" | "plan_decided" | "approval_requested" | "approval_resolved" | "question_requested" | "question_answered" }
>;

export function reduceInteractionEvent(
  prev: ThreadStreamState,
  seq: number,
  ts: string,
  event: InteractionStreamEvent,
): ThreadStreamState {
  switch (event.type) {
    case "plan_proposed": {
      const closed = closeOpenTurnStreams(prev, event.turnId, ts, true, true);
      let blocksById = closed.blocksById;
      // A plan the agent carried on with by itself is a record, not a review request.
      const proceeding = event.status === "proceeding";

      if (!proceeding && prev.pendingPlan && prev.pendingPlan.planId !== event.planId) {
        const oldPlanBlock = blocksById[prev.pendingPlan.id];
        if (oldPlanBlock && oldPlanBlock.kind === "plan") {
          blocksById = {
            ...blocksById,
            [oldPlanBlock.id]: {
              ...oldPlanBlock,
              status: "superseded",
              updatedAt: ts,
            },
          };
        }
      }

      const id =
        event.blockId ??
        prev.planBlockIdByPlanId[event.planId] ??
        `plan-${event.planId}`;
      const existing = blocksById[id];
      const block: PlanBlock = {
        id,
        turnId: event.turnId,
        seq: existing ? existing.seq : seq,
        kind: "plan",
        planId: event.planId,
        title: event.title,
        overview: event.overview,
        markdown: event.markdown,
        status: proceeding ? "proceeding" : "proposed",
        createdAt: existing?.createdAt ?? ts,
        updatedAt: ts,
      };

      const blockOrder =
        id in blocksById ? prev.blockOrder : [...prev.blockOrder, id];

      return {
        ...prev,
        lastAppliedSeq: seq,
        blocksById: {
          ...blocksById,
          [id]: block,
        },
        blockOrder,
        activeTextBlockIdByTurn: closed.activeTextBlockIdByTurn,
        activeThinkingBlockIdByTurn: closed.activeThinkingBlockIdByTurn,
        planBlockIdByPlanId: {
          ...prev.planBlockIdByPlanId,
          [event.planId]: id,
        },
        pendingPlan: proceeding ? prev.pendingPlan : block,
        status: proceeding
          ? prev.status
          : deriveThreadStatus(
              prev.pendingApprovals,
              prev.pendingQuestions,
              block,
              prev.activeTurnId,
              "awaiting_plan",
            ),
      };
    }
    case "plan_decided": {
      const id = event.blockId ?? prev.planBlockIdByPlanId[event.planId];
      const existing = id ? prev.blocksById[id] : undefined;
      let blocksById = prev.blocksById;

      if (existing && existing.kind === "plan") {
        const updated: PlanBlock = {
          ...existing,
          status: event.status,
          markdown: event.markdown ?? existing.markdown,
          feedback: event.feedback ?? existing.feedback,
          updatedAt: ts,
        };
        blocksById = {
          ...blocksById,
          [existing.id]: updated,
        };
      }

      const pendingPlan =
        prev.pendingPlan?.planId === event.planId ? null : prev.pendingPlan;

      return {
        ...prev,
        lastAppliedSeq: seq,
        blocksById,
        pendingPlan,
        status: deriveThreadStatus(
          prev.pendingApprovals,
          prev.pendingQuestions,
          pendingPlan,
          prev.activeTurnId,
        ),
      };
    }
    case "approval_requested": {
      const closed = closeOpenTurnStreams(prev, event.turnId, ts, true, true);
      const id =
        event.blockId ??
        prev.approvalBlockIdByApprovalId[event.approvalId] ??
        `approval-${event.approvalId}`;
      const existing = closed.blocksById[id];
      const block: ApprovalBlock = {
        id,
        turnId: event.turnId,
        seq: existing ? existing.seq : seq,
        kind: "approval",
        approvalId: event.approvalId,
        callId: event.callId,
        toolName: event.toolName,
        reason: event.reason,
        input: event.input ?? {},
        status: "pending",
        createdAt: existing?.createdAt ?? ts,
        updatedAt: ts,
      };

      const blockOrder =
        id in closed.blocksById ? prev.blockOrder : [...prev.blockOrder, id];
      const pendingApprovals = {
        ...prev.pendingApprovals,
        [event.approvalId]: block,
      };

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
        approvalBlockIdByApprovalId: {
          ...prev.approvalBlockIdByApprovalId,
          [event.approvalId]: id,
        },
        pendingApprovals,
        status: "awaiting_approval",
      };
    }
    case "approval_resolved": {
      const id =
        event.blockId ?? prev.approvalBlockIdByApprovalId[event.approvalId];
      const existing = id ? prev.blocksById[id] : undefined;
      let blocksById = prev.blocksById;

      if (existing && existing.kind === "approval") {
        const updated: ApprovalBlock = {
          ...existing,
          status: event.status,
          updatedAt: ts,
        };
        blocksById = {
          ...blocksById,
          [existing.id]: updated,
        };
      }

      const callId =
        event.callId ??
        (existing && existing.kind === "approval"
          ? existing.callId
          : undefined);
      if (event.status === "denied" && callId) {
        const toolBlockId = prev.toolCallBlockIdByCallId[callId];
        const toolBlock = toolBlockId ? blocksById[toolBlockId] : undefined;
        if (
          toolBlock &&
          toolBlock.kind === "tool_call" &&
          toolBlock.status === "running"
        ) {
          blocksById = {
            ...blocksById,
            [toolBlock.id]: {
              ...toolBlock,
              status: "denied",
              completedAt: ts,
              updatedAt: ts,
            },
          };
        }
      }

      const pendingApprovals = { ...prev.pendingApprovals };
      delete pendingApprovals[event.approvalId];

      return {
        ...prev,
        lastAppliedSeq: seq,
        blocksById,
        pendingApprovals,
        status: deriveThreadStatus(
          pendingApprovals,
          prev.pendingQuestions,
          prev.pendingPlan,
          prev.activeTurnId,
        ),
      };
    }
    case "question_requested": {
      const closed = closeOpenTurnStreams(prev, event.turnId, ts, true, true);
      const id =
        event.blockId ??
        prev.questionBlockIdByQuestionId[event.questionId] ??
        `question-${event.questionId}`;
      const existing = closed.blocksById[id];
      const block: QuestionBlock = {
        id,
        turnId: event.turnId,
        seq: existing ? existing.seq : seq,
        kind: "question",
        questionId: event.questionId,
        questions: event.questions,
        status: "pending",
        createdAt: existing?.createdAt ?? ts,
        updatedAt: ts,
      };

      const blockOrder =
        id in closed.blocksById ? prev.blockOrder : [...prev.blockOrder, id];
      const pendingQuestions = {
        ...prev.pendingQuestions,
        [event.questionId]: block,
      };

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
        questionBlockIdByQuestionId: {
          ...prev.questionBlockIdByQuestionId,
          [event.questionId]: id,
        },
        pendingQuestions,
        status: deriveThreadStatus(
          prev.pendingApprovals,
          pendingQuestions,
          prev.pendingPlan,
          prev.activeTurnId,
          "awaiting_question",
        ),
      };
    }
    case "question_answered": {
      const id =
        event.blockId ?? prev.questionBlockIdByQuestionId[event.questionId];
      const existing = id ? prev.blocksById[id] : undefined;
      let blocksById = prev.blocksById;

      if (existing && existing.kind === "question") {
        const updated: QuestionBlock = {
          ...existing,
          status: event.status ?? "answered",
          answers: event.answers ?? existing.answers,
          updatedAt: ts,
        };
        blocksById = {
          ...blocksById,
          [existing.id]: updated,
        };
      }

      const pendingQuestions = { ...prev.pendingQuestions };
      delete pendingQuestions[event.questionId];

      return {
        ...prev,
        lastAppliedSeq: seq,
        blocksById,
        pendingQuestions,
        status: deriveThreadStatus(
          prev.pendingApprovals,
          pendingQuestions,
          prev.pendingPlan,
          prev.activeTurnId,
        ),
      };
    }
  }
}
