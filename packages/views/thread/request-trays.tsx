import * as React from "react";
import { FileText, HelpCircle, ShieldAlert, X } from "lucide-react";
import type { PermissionMode, Thread } from "@ton618/core";
import { Pressable, cn } from "@ton618/ui";
import { DOCK_PILL_CLASS } from "./activity-tray";
import { ApprovalTray } from "./approval-tray";
import { PlanTray } from "./plan-tray";
import { QuestionTray } from "./question-tray";
import type { RequestTraysState } from "./use-request-trays";

/** The minimized approval, question and plan, as pills over the end of the transcript. */
export function RequestTrayPills({ trays }: { trays: RequestTraysState }): React.JSX.Element {
  const { activeApproval, activeQuestion, activePlan } = trays;
  return (
    <>
      {activeApproval && trays.approvalMinimized && (
        <Pressable
          type="button"
          onClick={() => trays.setMinimizedApprovalId(null)}
          className={DOCK_PILL_CLASS}
        >
          <ShieldAlert className="size-3.5 text-muted-foreground-2" />
          <span>
            Approval
            {trays.pendingApprovals.length > 1
              ? ` (${trays.pendingApprovals.length})`
              : ""}
          </span>
        </Pressable>
      )}

      {activeQuestion &&
        (trays.questionMinimized || trays.activeTrayKind !== "question") && (
          <Pressable
            type="button"
            onClick={() => {
              trays.setMinimizedQuestionId(null);
              if (activeApproval) {
                trays.setMinimizedApprovalId(activeApproval.approvalId);
              }
            }}
            className={DOCK_PILL_CLASS}
          >
            <HelpCircle className="size-3.5 text-muted-foreground-2" />
            <span>Question</span>
          </Pressable>
        )}

      {activePlan && trays.planDock === "pill" && (
        <span
          data-slot="plan-pill"
          className={cn(DOCK_PILL_CLASS, "group/plan-pill gap-1 pr-1")}
        >
          <Pressable
            type="button"
            onClick={() => {
              trays.setMinimizedPlanId(null);
              if (activeApproval) {
                trays.setMinimizedApprovalId(activeApproval.approvalId);
              }
              if (activeQuestion) {
                trays.setMinimizedQuestionId(activeQuestion.questionId);
              }
            }}
            className="inline-flex cursor-pointer items-center gap-1.5 outline-none"
          >
            <FileText className="size-3.5 text-foreground/75" />
            <span>Plan</span>
          </Pressable>
          <Pressable
            type="button"
            aria-label="Dismiss plan"
            title="Dismiss until the next plan"
            onClick={() => trays.setDismissedPlanId(activePlan.planId)}
            className="inline-flex size-5 cursor-pointer items-center justify-center rounded-sm text-muted-foreground-2 opacity-60 outline-none transition-[opacity,background-color] group-hover/plan-pill:opacity-100 hover:bg-secondary hover:text-foreground focus-visible:opacity-100"
          >
            <X className="size-3" />
          </Pressable>
        </span>
      )}
    </>
  );
}

/** The open approval, question or plan above the composer. */
export function RequestTrays({ threadId, thread, cwd, trays, ownsKeyboard = true, onPlanApproved }: {
  threadId: string;
  thread: Pick<Thread, "targetId" | "harness"> | undefined;
  cwd: string | undefined;
  trays: RequestTraysState;
  /**
   * The question takes the focus and the number keys while nothing else has them. Off in the right
   * pane: a key pressed on the page must never answer the other thread's question.
   */
  ownsKeyboard?: boolean;
  onPlanApproved?: (mode: PermissionMode) => void;
}): React.JSX.Element {
  const { activeApproval, activeQuestion, activePlan } = trays;
  return (
    <>
      {trays.activeTrayKind === "approval" && activeApproval && (
        <ApprovalTray
          threadId={threadId}
          targetId={thread?.targetId}
          cwd={cwd}
          approvals={trays.pendingApprovals}
          minimized={trays.approvalMinimized}
          onMinimizedChange={(min) =>
            trays.setMinimizedApprovalId(min ? activeApproval.approvalId : null)
          }
        />
      )}

      {trays.activeTrayKind === "question" && activeQuestion && (
        <QuestionTray
          threadId={threadId}
          block={activeQuestion}
          harness={thread?.harness}
          autoFocus={ownsKeyboard}
          minimized={trays.questionMinimized}
          onMinimizedChange={(min) =>
            trays.setMinimizedQuestionId(min ? activeQuestion.questionId : null)
          }
        />
      )}

      {activePlan && trays.planDock !== "hidden" && (
        <PlanTray
          threadId={threadId}
          plan={activePlan}
          minimized={trays.activeTrayKind !== "plan"}
          onMinimizedChange={(min) =>
            trays.setMinimizedPlanId(min ? activePlan.planId : null)
          }
          onPlanApproved={onPlanApproved}
        />
      )}
    </>
  );
}
