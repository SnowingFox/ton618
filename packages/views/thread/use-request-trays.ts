import * as React from "react";
import type { ApprovalBlock, QuestionBlock, ThreadStreamState } from "@ton618/core";
import { isPlanStale, resolvePlanDockState } from "./dock-model";
import { useQuestionComposerRouting } from "./question-tray";

/**
 * What a thread's live turn waits for (an approval, a question, a plan) and which of it is open
 * above the composer: approval, then question, then the captain's requests, then plan. The thread
 * page and the right pane (TON-219) both show these, each for its own thread.
 */
export function useRequestTrays({ threadId, stream, harness, requestsOpen = false }: {
  threadId: string | undefined;
  stream: ThreadStreamState | undefined;
  harness: string | undefined;
  /** The captain's open requests are in front of the plan (TON-387). */
  requestsOpen?: boolean;
}) {
  // Per-item minimized tracking so new plans/questions/approvals always pop open cleanly
  const [minimizedPlanId, setMinimizedPlanId] = React.useState<string | null>(null);
  const [minimizedQuestionId, setMinimizedQuestionId] = React.useState<string | null>(null);
  const [minimizedApprovalId, setMinimizedApprovalId] = React.useState<string | null>(null);
  // A plan whose pill was dismissed stays out of the dock until a new plan arrives
  const [dismissedPlanId, setDismissedPlanId] = React.useState<string | null>(null);

  // Trays never carry stale state or flash between threads.
  React.useLayoutEffect(() => {
    setMinimizedPlanId(null);
    setMinimizedQuestionId(null);
    setMinimizedApprovalId(null);
    setDismissedPlanId(null);
  }, [threadId]);

  const pendingApprovals = React.useMemo<ApprovalBlock[]>(() => {
    if (!stream) return [];
    return Object.values(stream.pendingApprovals).sort((a, b) => a.seq - b.seq);
  }, [stream]);
  const pendingQuestions = React.useMemo<QuestionBlock[]>(() => {
    if (!stream) return [];
    return Object.values(stream.pendingQuestions).sort((a, b) => a.seq - b.seq);
  }, [stream]);

  const activeApproval = pendingApprovals[0] ?? null;
  const activeQuestion = pendingQuestions[0] ?? null;
  // A proposed plan from an earlier turn was never reviewed: no tray or pill
  const activePlan =
    stream?.pendingPlan &&
    stream.pendingPlan.status === "proposed" &&
    !isPlanStale(stream.pendingPlan.turnId, stream.turnOrder)
      ? stream.pendingPlan
      : null;

  const approvalMinimized = Boolean(activeApproval && minimizedApprovalId === activeApproval.approvalId);
  const questionMinimized = Boolean(activeQuestion && minimizedQuestionId === activeQuestion.questionId);
  const planDock = resolvePlanDockState(
    activePlan?.planId,
    minimizedPlanId,
    dismissedPlanId,
    Boolean((activeApproval && !approvalMinimized) || (activeQuestion && !questionMinimized) || requestsOpen),
  );
  const activeTrayKind: "approval" | "question" | "requests" | "plan" | null =
    activeApproval && !approvalMinimized
      ? "approval"
      : activeQuestion && !questionMinimized
        ? "question"
        : requestsOpen
          ? "requests"
          : planDock === "open"
            ? "plan"
            : null;

  // Text typed in the composer answers an open question that takes free text.
  const questionRouting = useQuestionComposerRouting(
    threadId,
    activeTrayKind === "question" ? activeQuestion : null,
    harness,
  );

  return {
    pendingApprovals,
    activeApproval,
    approvalMinimized,
    setMinimizedApprovalId,
    activeQuestion,
    questionMinimized,
    setMinimizedQuestionId,
    activePlan,
    planDock,
    setMinimizedPlanId,
    setDismissedPlanId,
    activeTrayKind,
    hasPill: Boolean(approvalMinimized || (activeQuestion && activeTrayKind !== "question") || planDock === "pill"),
    questionRouting,
  };
}

export type RequestTraysState = Omit<ReturnType<typeof useRequestTrays>, "questionRouting">;
