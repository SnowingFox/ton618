import * as React from "react";
import type { Outcome, OutcomeBudgetRequest, QuestionAnswers, QuestionBlock } from "@ton618/core";
import { Button, DotGridLoader } from "@ton618/ui";
import { formatRelativeTime, formatRelativeTimeAgo } from "../common/format";
import { QuestionCard } from "../thread/question-card";
import { isImeComposing, questionFlowStore } from "../thread/question-model";
import { ActorAvatar, IssueStatusIcon } from "../workspace-panel/issue-primitives";
import { BudgetFigures, DecisionNote, type BudgetDecision } from "./budget-decision";
import { PendingOutcomeApprovalCard, useBoundBudgetDecision } from "./outcome-action-card";
import {
  budgetAnswer,
  outcomeAskChoice,
  outcomeAskToQuestionBlock,
  outcomeDecisionAsks,
  resolvedOutcomeAskBlock,
  type OutcomeAsk,
  type OutcomeAskChoice,
} from "./outcome-decision-ask-model";

/** The outcome actions a decision ask can run (a subset of `OutcomeDetailAction`). */
export type OutcomeAskAction = "request-budget" | "approve-plan" | "reject-plan" | "approve-proof" | "reject-proof" | "complete" | "resume";

interface Resolved {
  outcomeId: string;
  key: string;
  block: QuestionBlock;
}

/**
 * Decisions waiting on the owner at the top of the outcome page (TON-341), each the issue
 * "Needs you" ask card: the needs-you glyph, asker and age, the ask and its reason, numbered
 * option rows. Budget asks approve in one click; Change amount and Decline open inline under the
 * options. Once decided here, the card folds into the resolved "Asked … → …" row.
 */
export function OutcomeDecisionCards({
  outcome,
  onAction,
  pending,
}: {
  outcome: Outcome;
  /** Resolves true only once the server confirmed it; the card records an answer only then (M3). */
  onAction: (action: OutcomeAskAction) => void | Promise<boolean>;
  pending: string | null;
}): React.JSX.Element | null {
  const asks = React.useMemo(() => outcomeDecisionAsks(outcome), [outcome]);
  const [resolved, setResolved] = React.useState<Resolved[]>([]);
  const onResolved = React.useCallback(
    (ask: OutcomeAsk, answer: string) =>
      setResolved((prev) => [
        ...prev.filter((r) => r.key !== ask.key),
        { outcomeId: outcome.id, key: ask.key, block: resolvedOutcomeAskBlock(ask, answer) },
      ]),
    [outcome.id],
  );
  const live = new Set(asks.map((a) => a.key));
  const done = resolved.filter((r) => r.outcomeId === outcome.id && !live.has(r.key));
  if (!outcome.pendingApproval && asks.length === 0 && done.length === 0) return null;
  return (
    <div data-slot="outcome-decisions" className="flex flex-col gap-2">
      {outcome.pendingApproval && (
        <PendingOutcomeApprovalCard outcome={outcome} approval={outcome.pendingApproval} className="max-w-none" />
      )}
      {done.map((r) => (
        <div key={r.key} data-slot="outcome-ask-resolved">
          <QuestionCard block={r.block} />
        </div>
      ))}
      {asks.map((ask) =>
        ask.kind === "budget" && outcome.budget.pendingRequest ? (
          <BudgetAskCard
            key={ask.key}
            outcome={outcome}
            ask={ask}
            request={outcome.budget.pendingRequest}
            onResolved={onResolved}
          />
        ) : (
          <ActionAskCard key={ask.key} ask={ask} onAction={onAction} pending={pending} onResolved={onResolved} />
        ),
      )}
    </div>
  );
}

function askMeta(ask: OutcomeAsk, busy: boolean, label: string): React.JSX.Element {
  const parts = [ask.askedBy?.trim(), ask.askedAt ? formatRelativeTimeAgo(ask.askedAt) : ""].filter(Boolean);
  return (
    <span className="flex shrink-0 items-center gap-1.5 truncate text-[11.5px] text-muted-foreground-3 tabular-nums">
      {busy && <DotGridLoader size={9} label={label} className="text-foreground/60" />}
      {parts.join(" · ")}
    </span>
  );
}

const NEEDS_YOU_ICON = <IssueStatusIcon status="needs_you" size={13} />;

/** A budget ask: Approve as asked (one click), Change amount (inline figures), Decline (note). */
function BudgetAskCard({
  outcome,
  ask,
  request,
  onResolved,
}: {
  outcome: Outcome;
  ask: OutcomeAsk;
  request: OutcomeBudgetRequest;
  onResolved: (ask: OutcomeAsk, answer: string) => void;
}): React.JSX.Element {
  const base = useBoundBudgetDecision(outcome.id, request.id, request);
  const block = React.useMemo(() => outcomeAskToQuestionBlock(ask), [ask]);
  const asked = ask.shape ?? "";
  React.useEffect(() => () => questionFlowStore.clear(block.questionId), [block.questionId]);

  const d: BudgetDecision = {
    ...base,
    reset: () => {
      base.reset();
      questionFlowStore.clear(block.questionId);
    },
    submit: (approve, asAsked = false) => {
      if (base.busy) return Promise.resolve(false);
      const note = asAsked ? "" : base.note;
      const granted = approve && !asAsked && base.mode === "change" ? base.grantedShape : null;
      return base.submit(approve, asAsked).then((ok) => {
        // The picked row stays checked until the card folds away; a failed one-click unchecks it.
        if (ok) onResolved(ask, budgetAnswer({ approve, asked, granted, note }));
        else if (asAsked) questionFlowStore.clear(block.questionId);
        return ok;
      });
    },
  };

  const pick = (choice: OutcomeAskChoice) => {
    if (choice === "approve") void d.submit(true, true);
    else if (choice === "change") base.setMode("change");
    else if (choice === "decline") {
      base.setMode("decline");
      base.setNoteOpen(true);
    }
  };
  const onSubmit = (answers: QuestionAnswers, skipped: boolean) => {
    const option = skipped ? null : outcomeAskChoice(ask, answers);
    if (option && !base.busy) pick(option.choice);
  };

  return (
    <div data-slot="outcome-ask" data-kind={ask.kind} data-mode={base.mode}>
      <QuestionCard
        block={block}
        onSubmit={onSubmit}
        submitting={base.busy}
        allowSkip={false}
        autoFocus={false}
        headerIcon={NEEDS_YOU_ICON}
        headerExtra={askMeta(ask, base.busy, "Saving")}
      >
        {base.mode !== "idle" && <BudgetAskEditor outcome={outcome} request={request} d={d} />}
      </QuestionCard>
    </div>
  );
}

/** Under the options while changing the amount or declining: the figures or the note, then confirm. */
function BudgetAskEditor({
  outcome,
  request,
  d,
}: {
  outcome: Outcome;
  request: OutcomeBudgetRequest;
  d: BudgetDecision;
}): React.JSX.Element {
  const declining = d.mode === "decline";
  return (
    <div
      data-slot="outcome-ask-editor"
      className="flex flex-col gap-3 px-2.5 pt-2.5"
      onKeyDown={(e) => {
        // Enter or Escape that confirms an IME composition is never a command (TON-341 M2).
        if (isImeComposing(e.nativeEvent)) return;
        if (e.key === "Escape") {
          e.preventDefault();
          d.reset();
        } else if (e.key === "Enter" && e.target instanceof HTMLInputElement) {
          e.preventDefault();
          void d.submit(true);
        }
      }}
    >
      {!declining && <BudgetFigures outcome={outcome} ask={request} d={d} />}
      <DecisionNote
        d={d}
        placeholder={declining ? "Why not? (optional)" : "A note for the captain (optional)"}
        className="min-h-8 py-1.5 text-[13px]"
      />
      <div className="flex items-center justify-end gap-1.5">
        <Button variant="ghost" size="sm" disabled={d.busy} onClick={d.reset}>
          Cancel
        </Button>
        <Button
          variant="outline"
          size="sm"
          data-slot="outcome-ask-confirm"
          disabled={d.busy || (!declining && !d.valid)}
          onClick={() => void d.submit(!declining)}
        >
          {d.busy && <DotGridLoader size={9} label={declining ? "Declining" : "Approving"} />}
          {declining ? "Decline" : d.approveLabel}
        </Button>
      </div>
    </div>
  );
}

const ACTION_FOR: Partial<Record<OutcomeAskChoice, OutcomeAskAction>> = {
  "add-budget": "request-budget",
  "approve-plan": "approve-plan",
  "reject-plan": "reject-plan",
  "approve-proof": "approve-proof",
  "reject-proof": "reject-proof",
  complete: "complete",
  resume: "resume",
};

/** Paused (no request yet), plan change and completion: each option runs one outcome action. */
function ActionAskCard({
  ask,
  onAction,
  pending,
  onResolved,
}: {
  ask: OutcomeAsk;
  onAction: (action: OutcomeAskAction) => void | Promise<boolean>;
  pending: string | null;
  onResolved: (ask: OutcomeAsk, answer: string) => void;
}): React.JSX.Element {
  const block = React.useMemo(() => outcomeAskToQuestionBlock(ask), [ask]);
  const actions = ask.options.map((o) => ACTION_FOR[o.choice]);
  const busy = pending !== null && actions.includes(pending as OutcomeAskAction);
  // The picked row stays checked while its action runs, and clears if the ask is still here after.
  React.useEffect(() => {
    if (!busy) questionFlowStore.clear(block.questionId);
  }, [busy, block.questionId]);
  React.useEffect(() => () => questionFlowStore.clear(block.questionId), [block.questionId]);
  const onSubmit = (answers: QuestionAnswers, skipped: boolean) => {
    const option = skipped ? null : outcomeAskChoice(ask, answers);
    const action = option ? ACTION_FOR[option.choice] : undefined;
    if (!option || !action || busy) return;
    // Only a confirmed success becomes "Asked … → Completed"; a failure (409: someone else decided)
    // leaves the page to the refetched outcome, never an optimistic answer (TON-341 M3).
    void Promise.resolve(onAction(action)).then((ok) => {
      if (ok === true && option.answer) onResolved(ask, option.answer);
      else questionFlowStore.clear(block.questionId);
    });
  };
  return (
    <div data-slot="outcome-ask" data-kind={ask.kind}>
      <QuestionCard
        block={block}
        onSubmit={onSubmit}
        submitting={busy}
        allowSkip={false}
        autoFocus={false}
        headerIcon={NEEDS_YOU_ICON}
        headerExtra={askMeta(ask, busy, "Working")}
      />
    </div>
  );
}

/**
 * An Activity row for a decided budget ask, laid out like the issue's answered row
 * (`AnsweredAskActivityRow`): who answered and when, then the ask and the answer under a rule.
 */
export function OutcomeAnsweredRow({
  actorKind,
  actorName,
  prompt,
  answer,
  at,
}: {
  actorKind: string;
  actorName: string;
  prompt: string;
  answer: string;
  at: string;
}): React.JSX.Element {
  return (
    <div data-slot="outcome-activity-answered" className="flex flex-col gap-1.5 px-3.5 py-2.5">
      <div className="flex min-w-0 items-center gap-1.5 text-caption leading-4">
        <ActorAvatar kind={actorKind} name={actorName} size={16} />
        <span className="min-w-0 shrink truncate font-medium text-foreground">{actorName}</span>
        <span className="shrink-0 text-muted-foreground-2">answered</span>
        <span className="ml-auto w-12 shrink-0 text-right text-micro text-muted-foreground-3 tabular-nums">
          {formatRelativeTime(at)}
        </span>
      </div>
      <div className="flex flex-col gap-1 border-l border-border-2 pl-2.5 text-caption">
        <p className="leading-snug break-words text-muted-foreground-2">{prompt}</p>
        <p className="leading-snug font-medium break-words text-foreground">{answer}</p>
      </div>
    </div>
  );
}
