import type {
  Outcome,
  OutcomeBudgetRequest,
  OutcomeEvent,
  QuestionAnswers,
  QuestionBlock,
  QuestionItem,
} from "@ton618/core";
import type { QuestionLike } from "../thread/question-model";
import { formatBudgetShape, formatBudgetSpent, formatMetricValue } from "./outcome-model";

/**
 * Outcome decisions waiting on the owner (budget, paused, plan change, completion), shaped like an
 * issue's "Needs you" ask (TON-341) so the outcome page renders them through the same
 * `QuestionCard`: a header, the ask and its reason, numbered option rows.
 */

export const OUTCOME_ASK_QUESTION_ID = "ask";

export type OutcomeAskChoice =
  /** Budget: approve the amount as asked (one click). */
  | "approve"
  /** Budget: edit the amounts inline, then approve those. */
  | "change"
  /** Budget: decline, with an optional note for the captain. */
  | "decline"
  /** Paused with no request yet: open the budget dialog. */
  | "add-budget"
  | "approve-plan"
  | "reject-plan"
  | "approve-proof"
  | "reject-proof"
  | "complete"
  /** Keep monitoring instead of completing. */
  | "resume";

export interface OutcomeAskOption {
  choice: OutcomeAskChoice;
  label: string;
  description?: string;
  /** The resolved line ("Asked … → Completed") for choices that decide in one click. */
  answer?: string;
}

export interface OutcomeAsk {
  kind: "budget" | "paused" | "plan" | "proof" | "complete";
  /** Stable per decision (budget: the request id), so a new request is a new question. */
  key: string;
  title: string;
  prompt: string;
  context?: string;
  askedBy?: string;
  askedAt?: string;
  options: OutcomeAskOption[];
  /** Budget asks: what was asked ("$40 + $5/mo"). */
  shape?: string;
}

const capitalize = (s: string) => s.charAt(0).toUpperCase() + s.slice(1);

function budgetAsk(outcome: Outcome, req: OutcomeBudgetRequest): OutcomeAsk {
  const paused = outcome.status === "paused_budget";
  const first = !outcome.budget.approved;
  const shape = formatBudgetShape(req.oneTimeUsd, req.recurringUsd, req.recurringPeriod);
  const who = req.auto ? "" : req.requestedByName?.trim() || outcome.captain?.title || "The captain";
  const more = first ? "" : " more";
  // An automatic top-up's reason is the server's "Budget used up": the title already says it.
  const reason = req.auto ? "" : req.reason?.trim() || "";
  return {
    kind: "budget",
    key: `budget:${req.id}`,
    title: paused ? "Paused · budget used up" : first ? "Goal and budget" : "More budget",
    prompt: who ? `${who} asks for ${shape}${more}` : `Add ${shape}${more}?`,
    context: (paused ? [capitalize(formatBudgetSpent(outcome.budget).text), reason] : [reason]).filter(Boolean).join(" · ") || undefined,
    askedBy: who || "ton618",
    askedAt: req.requestedAt,
    shape,
    options: [
      {
        choice: "approve",
        label: paused ? `Add ${shape}` : `Approve ${shape}`,
        description: paused ? "The crew resumes right away" : first ? "Crew work can start" : "Adds to the budget",
      },
      { choice: "change", label: "Change amount", description: "Approve a different amount" },
      { choice: "decline", label: "Decline", description: "Optionally tell the captain why" },
    ],
  };
}

/** Every decision waiting on the owner, in page order. The unified goal card (TON-226) owns its budget. */
export function outcomeDecisionAsks(outcome: Outcome): OutcomeAsk[] {
  const asks: OutcomeAsk[] = [];
  const captain = outcome.captain?.title || "The captain";
  const req = outcome.budget.pendingRequest;
  if (req && !outcome.pendingApproval) {
    asks.push(budgetAsk(outcome, req));
  } else if (outcome.status === "paused_budget" && !outcome.pendingApproval) {
    asks.push({
      kind: "paused",
      key: `paused:${outcome.id}`,
      title: "Paused · budget used up",
      prompt: "Add budget to resume the crew?",
      context: capitalize(formatBudgetSpent(outcome.budget).text),
      askedBy: "ton618",
      options: [{ choice: "add-budget", label: "Add budget…", description: "Choose an amount; the crew resumes once it's added" }],
    });
  }
  if (outcome.pendingPlan) {
    asks.push({
      kind: "plan",
      key: `plan:${outcome.id}:${outcome.pendingPlan.requestedAt}`,
      title: "Plan change",
      prompt: outcome.pendingPlan.summary,
      context: "The current plan keeps running until you decide.",
      askedBy: captain,
      askedAt: outcome.pendingPlan.requestedAt,
      options: [
        { choice: "approve-plan", label: "Approve", description: "Switch to the new plan", answer: "Approved" },
        { choice: "reject-plan", label: "Keep current", description: "Stay on the running plan", answer: "Kept the current plan" },
      ],
    });
  }
  if (outcome.pendingProof) {
    asks.push({
      kind: "proof",
      key: `proof:${outcome.pendingProof.id}`,
      title: "New proof",
      prompt: outcome.pendingProof.proof,
      context: "Checks use the current proof until you decide.",
      askedBy: outcome.pendingProof.requestedByName?.trim() || captain,
      askedAt: outcome.pendingProof.requestedAt,
      options: [
        { choice: "approve-proof", label: "Approve", description: "Measure this way from now on", answer: "Approved" },
        { choice: "reject-proof", label: "Keep current", description: "Go on measuring as before", answer: "Kept the current proof" },
      ],
    });
  }
  if (outcome.pendingCompletion) {
    const summary = outcome.pendingCompletion.summary?.trim();
    asks.push({
      kind: "complete",
      key: `complete:${outcome.id}:${outcome.pendingCompletion.at}`,
      title: "Ready to complete",
      prompt:
        summary ||
        `Target met: ${formatMetricValue(outcome.current, outcome.unit)} (target ${formatMetricValue(outcome.target, outcome.unit)}).`,
      context: summary ? undefined : "The captain is writing the acceptance report.",
      askedBy: captain,
      askedAt: outcome.pendingCompletion.at,
      options: [
        { choice: "complete", label: "Complete", description: "Close it with this acceptance report", answer: "Completed" },
        { choice: "resume", label: "Keep monitoring", description: "Checks keep running", answer: "Kept monitoring" },
      ],
    });
  }
  return asks;
}

/** The `QuestionBlock` that `QuestionCard` renders for a pending ask (like `issueAskToQuestionBlock`). */
export function outcomeAskToQuestionBlock(ask: OutcomeAsk): QuestionBlock {
  const item: QuestionLike = {
    id: OUTCOME_ASK_QUESTION_ID,
    header: `Needs you · ${ask.title}`,
    prompt: ask.prompt,
    context: ask.context,
    allowOther: false,
    options: ask.options.map((o) => ({ label: o.label, description: o.description })),
  };
  return {
    id: `outcome-ask:${ask.key}`,
    turnId: "",
    seq: 0,
    kind: "question",
    questionId: `outcome-ask:${ask.key}`,
    questions: [item as QuestionItem],
    status: "pending",
    createdAt: ask.askedAt,
  };
}

/** The resolved block ("Asked Goal and budget → Approved $5") once the owner decided here. */
export function resolvedOutcomeAskBlock(ask: OutcomeAsk, answer: string): QuestionBlock {
  return {
    id: `outcome-ask-resolved:${ask.key}`,
    turnId: "",
    seq: 0,
    kind: "question",
    questionId: `outcome-ask:${ask.key}`,
    questions: [{ id: OUTCOME_ASK_QUESTION_ID, header: ask.title, prompt: ask.prompt, options: [] }],
    status: "answered",
    answers: { [OUTCOME_ASK_QUESTION_ID]: answer },
    createdAt: ask.askedAt,
  };
}

/** The option the tray submitted (it submits the picked row's label), or null. */
export function outcomeAskChoice(ask: OutcomeAsk, answers: QuestionAnswers): OutcomeAskOption | null {
  const raw = answers[OUTCOME_ASK_QUESTION_ID] ?? Object.values(answers)[0];
  const label = (Array.isArray(raw) ? raw[0] : raw)?.trim();
  return label ? (ask.options.find((o) => o.label === label) ?? null) : null;
}

/** "Approved $5", "Approved $40 of $80 asked · “note”", "Declined · “note”". */
export function budgetAnswer({
  approve,
  asked,
  granted,
  note,
}: {
  approve: boolean;
  asked: string;
  /** What was granted when it differs from the ask. */
  granted?: string | null;
  note?: string;
}): string {
  const head = !approve ? "Declined" : granted && granted !== asked ? `Approved ${granted} of ${asked} asked` : `Approved ${asked}`;
  const n = note?.trim();
  return n ? `${head} · “${n}”` : head;
}

const isBudgetDecision = (ev: OutcomeEvent) => ev.kind === "budget_approved" || ev.kind === "budget_rejected";

/**
 * Pairs each budget decision event with the request it answered (the latest open
 * `budget_requested` before it). Withdrawn requests close without an answer.
 */
export function pairBudgetDecisions(events: readonly OutcomeEvent[]): Map<string, OutcomeEvent> {
  const pairs = new Map<string, OutcomeEvent>();
  let open: OutcomeEvent | null = null;
  const sorted = events.slice().sort((a, b) => Date.parse(a.createdAt) - Date.parse(b.createdAt));
  for (const ev of sorted) {
    if (ev.kind === "budget_requested") open = ev;
    else if (ev.kind === "budget_withdrawn") open = null;
    else if (isBudgetDecision(ev)) {
      if (open) pairs.set(ev.id, open);
      open = null;
    }
  }
  return pairs;
}

const num = (ev: OutcomeEvent | undefined, k: string) =>
  typeof ev?.data?.[k] === "number" ? (ev.data[k] as number) : undefined;

/** The ask and the answer of a budget decision event, for the Activity's answered row. */
export function budgetDecisionQa(
  ev: OutcomeEvent,
  request?: OutcomeEvent,
  /** The schedule before this approval (`priorSchedules`), to tell a kept rate from a granted one. */
  prior?: BudgetSchedule,
): { prompt: string; answer: string } | null {
  if (!isBudgetDecision(ev)) return null;
  let prompt = "Budget request";
  if (request) {
    const who = request.actorName || (request.actorKind === "system" ? "ton618" : "The captain");
    const shape = formatBudgetShape(num(request, "oneTimeUsd") ?? 0, num(request, "recurringUsd"), String(request.data?.recurringPeriod ?? ""));
    prompt = `${who} asked for ${shape}${request.summary ? ` · ${request.summary}` : ""}`;
  }
  if (ev.kind === "budget_rejected") return { prompt, answer: budgetAnswer({ approve: false, asked: "", note: ev.summary }) };
  return { prompt, answer: budgetApprovalAnswer(ev, request, prior) };
}

/** `budgetDecisionQa` for every decision in `events`, paired with its request and prior schedule. */
export function budgetDecisionQaFor(events: readonly OutcomeEvent[]): (ev: OutcomeEvent) => ReturnType<typeof budgetDecisionQa> {
  const requestOf = pairBudgetDecisions(events);
  const priorOf = priorSchedules(events);
  return (ev) => budgetDecisionQa(ev, requestOf.get(ev.id), priorOf.get(ev.id));
}

/** A recurring schedule: the rate and its period ("" or "monthly" = per month). */
export interface BudgetSchedule {
  rate: number;
  period: string;
}

/**
 * The schedule in force before each budget approval (the previous approval's result; none before
 * the first one), so a rate the server kept can be told apart from one the owner granted.
 */
export function priorSchedules(events: readonly OutcomeEvent[]): Map<string, BudgetSchedule> {
  const out = new Map<string, BudgetSchedule>();
  let current: BudgetSchedule = { rate: 0, period: "" };
  const sorted = events.slice().sort((a, b) => Date.parse(a.createdAt) - Date.parse(b.createdAt));
  for (const ev of sorted) {
    if (ev.kind !== "budget_approved") continue;
    out.set(ev.id, current);
    current = { rate: num(ev, "recurringUsd") ?? 0, period: String(ev.data?.recurringPeriod ?? "") };
  }
  return out;
}

const isWeekly = (p: string) => p === "weekly";
const sameSchedule = (a: BudgetSchedule, b: BudgetSchedule) => a.rate === b.rate && isWeekly(a.period) === isWeekly(b.period);

/**
 * "Approved …" for a budget_approved event (TON-341 review L2). Two separate things: what was
 * ASKED, always in the request's own period, and the RESULTING schedule the event carries. The
 * server keeps the previous rate and period when the owner sets recurring to 0, or when a one-time
 * top-up asked for none; a kept rate follows the answer ("· $8/wk unchanged"), a dropped ask reads
 * "· no recurring", and only a rate in the asked period that is not the kept one reads as granted.
 * Without the paired request the asked cadence is unknown and never inferred ("· $8/mo schedule").
 */
function budgetApprovalAnswer(ev: OutcomeEvent, request?: OutcomeEvent, prior?: BudgetSchedule): string {
  const oneTime = num(ev, "oneTimeUsd") ?? 0;
  const result: BudgetSchedule = { rate: num(ev, "recurringUsd") ?? 0, period: String(ev.data?.recurringPeriod ?? "") };
  const askedOne = num(ev, "askedOneTimeUsd") ?? oneTime;
  const ask: BudgetSchedule | null = request
    ? { rate: num(ev, "askedRecurringUsd") ?? num(request, "recurringUsd") ?? 0, period: String(request.data?.recurringPeriod ?? "") }
    : null;
  const rateWasAsked = ask ? ask.rate > 0 : (num(ev, "askedRecurringUsd") ?? 0) > 0;
  let granted = false;
  let schedule = "";
  if (result.rate === 0) {
    schedule = rateWasAsked ? "no recurring" : "";
  } else if (!ask) {
    schedule = `${formatBudgetShape(0, result.rate, result.period)} schedule`;
  } else if (ask.rate > 0 && isWeekly(ask.period) === isWeekly(result.period) && !(prior && sameSchedule(prior, result) && result.rate !== ask.rate)) {
    // A rate in the asked period, unless it is exactly the schedule kept from before (an override to 0).
    granted = true;
  } else {
    schedule = `${formatBudgetShape(0, result.rate, result.period)} unchanged`;
  }
  const asked = formatBudgetShape(askedOne, ask && ask.rate > 0 ? ask.rate : undefined, ask?.period);
  const answer = budgetAnswer({
    approve: true,
    asked,
    granted: formatBudgetShape(oneTime, granted ? result.rate : undefined, ask?.period),
    note: ev.summary,
  });
  return schedule ? answer.replace(/^(Approved [^·“]+?)( · |$)/, (_, head: string, tail: string) => `${head} · ${schedule}${tail}`) : answer;
}
