// ---------------------------------------------------------------------------
// Outcomes — a captain's measurable goal, one-time or ongoing (mirrors server/internal/protocol/outcomes.go)
//
// One metric with a baseline and a target, readings the captain records on its own cadence,
// a USD budget (estimated cost of the turns in linked threads) and a task plan. A captain has
// at most one open outcome. Nothing is created or spent before the owner says yes.
// ---------------------------------------------------------------------------

import type { IssueActorKind, IssueStatus } from "./issues";

/**
 * Lifecycle:
 * - `proposed`: the captain suggested it in chat; nothing exists until Track goal.
 * - `scoping`: tracked; the captain measures the baseline and drafts target, tasks and budget.
 *   It may measure and plan but not start crew work.
 * - `awaiting_approval`: goal and budget sent for approval.
 * - `running`: approved; crew work counts against the budget.
 * - `met_monitoring`: the newest reading meets the target; checks keep running. A one-time goal
 *   gets a completion card here (the captain writes the report, the owner confirms Complete); an
 *   ongoing goal is held here and goes back to `running` when it drifts.
 * - `paused_budget`: the budget ran out; new crew work waits for more budget.
 * - `paused`: the owner paused it by hand; only they resume it.
 * - `completed`: closed with an acceptance report.
 * - `stopped`: stopped tracking; history stays, read-only.
 * - `dismissed`: a proposal the owner declined.
 */
export type OutcomeStatus =
  | "proposed"
  | "scoping"
  | "awaiting_approval"
  | "running"
  | "met_monitoring"
  | "paused_budget"
  | "paused"
  | "completed"
  | "stopped"
  | "dismissed";

/**
 * One-time: reach the target once, then complete ("cut flaky failures in half").
 * Ongoing: reach the target and keep it there ("keep the flaky rate below 2%").
 */
export type OutcomeKind = "one_time" | "ongoing";

/** Lower is better (CI time, latency, bug count) or higher is better (pass rate, coverage). */
export type OutcomeDirection = "lower" | "higher";

export type OutcomeCadence = "hourly" | "daily" | "weekly";

/** Recurring top-up on top of the one-time amount; "" = none. */
export type OutcomeBudgetPeriod = "" | "weekly" | "monthly";

export interface OutcomeBudget {
  /** One-time startup amount (USD). */
  oneTimeUsd: number;
  /** Optional recurring amount (USD) per period. */
  recurringUsd?: number;
  recurringPeriod?: OutcomeBudgetPeriod;
  /** Total available so far: one-time + every recurring period started since approval. */
  totalUsd: number;
  /** Estimated cost of the turns in linked threads since the outcome started. */
  spentUsd: number;
  /** totalUsd - spentUsd, never below 0. */
  leftUsd: number;
  /** Start of the current recurring period (RFC3339), when recurring. */
  periodStart?: string;
  /** When the next recurring amount lands (RFC3339). */
  nextResetAt?: string;
  /** Approved at least once (crew work may run). */
  approved: boolean;
  /** A budget request waiting for an approver (amounts the captain asked for). */
  pendingRequest?: OutcomeBudgetRequest;
}

export interface OutcomeBudgetRequest {
  id: string;
  oneTimeUsd: number;
  recurringUsd?: number;
  recurringPeriod?: OutcomeBudgetPeriod;
  reason?: string;
  requestedByName?: string;
  /** ton618 suggested it when the budget ran out (not the captain's own ask). */
  auto?: boolean;
  requestedAt: string;
  /** Where its card is (the captain's chat and the turn that raised it). */
  threadId?: string;
  turnId?: string;
}

/**
 * How a metric is measured (its 口径, TON-192). Set when the captain proposes, approved with Track
 * goal, versioned. A reading measured differently is kept but flagged off-definition.
 */
export type OutcomeStatistic = "p50" | "p90" | "p95" | "p99" | "mean" | "count" | "sum" | "rate" | "value";

export type OutcomeWindow =
  | { kind: "rolling"; days: number }
  | { kind: "calendar"; period: "day" | "week" | "month" | "quarter" }
  | { kind: "point" };

export interface OutcomeDefinition {
  statistic: OutcomeStatistic;
  window: OutcomeWindow;
  /** What is counted, in plain words ("merged MRs that ran Frontend typecheck, main"). */
  population?: string;
  /** Where the numbers come from (CI system, query, script path). */
  source?: string;
  /** A reproducible command (`python measure_ci_wall.py --days 14 --stat p90`). */
  command?: string;
  /** Smallest sample a reading may use (0/absent = none). */
  minSample?: number;
  /** ton618 guessed it from the title (outcomes from before definitions). */
  derived?: boolean;
}

/** One approved version of the definition; the chart marks where each one starts. */
export interface OutcomeDefinitionVersion {
  version: number;
  definition: OutcomeDefinition;
  /** The baseline measured under this version (absent until re-measured after a change). */
  baseline?: number | null;
  effectiveAt: string;
  approvedByName?: string;
}

/** A definition change waiting for the owner (a card in the captain's chat). */
export interface OutcomePendingDefinition {
  requestId: string;
  definition: OutcomeDefinition;
  reason?: string;
  requestedAt: string;
  threadId?: string;
  turnId?: string;
}

/** As the CLI and API send it: window is a short spec ("14d", "week", "calendar month", "point"). */
export interface OutcomeDefinitionInput {
  statistic: string;
  window: string;
  population?: string;
  source?: string;
  command?: string;
  minSample?: number;
}

/**
 * ok: checked against its definition and passed. off: measured differently (kept in Activity,
 * off the chart and the weekly change, never moves the status). unknown: recorded before
 * definitions existed (no window; kept on the chart, "window not recorded").
 */
export type OutcomeReadingConformance = "ok" | "off" | "unknown";

export interface OutcomeReading {
  id: string;
  value: number;
  note?: string;
  source?: string;
  measuredAt: string;
  recordedByName?: string;
  /** The period and sample it was measured over (TON-192). */
  windowStart?: string;
  windowEnd?: string;
  sampleSize?: number | null;
  /** The definition version it was measured under. */
  definitionVersion?: number;
  conformance?: OutcomeReadingConformance;
  /** Why it is off-definition. */
  offReason?: string;
}

/** The window and sample one value covers: start + end, or days ending when it was measured. */
export interface ReadingWindowInput {
  windowStart?: string;
  windowEnd?: string;
  windowDays?: number;
  sampleSize?: number;
}

export interface OutcomeTask {
  key: string;
  title: string;
  /** Expected effect on the metric, in the captain's words ("-1.5 min"). */
  effect?: string;
  /** Estimated cost (USD). */
  costUsd?: number;
  /** todo | in_progress | done | cancelled (issue words). */
  status: IssueStatus;
  /** Keys of the plan items this one depends on (empty: independent). */
  after?: string[];
  /** The crew thread on it, when there is one. */
  threadId?: string;
  threadCode?: string;
  /** The step's one-line note. */
  note?: string;
}

export type OutcomeLinkKind = "thread" | "issue";

export interface OutcomeThreadLink {
  kind: "thread";
  id: string;
  code?: string;
  title?: string;
  status: string;
  costUsd?: number;
  lastActivityAt?: string;
  /** started = crew the captain started for this outcome; linked = attached by hand. */
  via?: "started" | "linked";
}

export interface OutcomeIssueLink {
  kind: "issue";
  id: string;
  code: string;
  title: string;
  status: IssueStatus;
}

export type OutcomeLink = OutcomeThreadLink | OutcomeIssueLink;

export interface OutcomeCaptainRef {
  id: string;
  code?: string;
  title: string;
  avatar?: { kind: string; value: string; background?: string } | null;
  status?: string;
}

export interface OutcomeReport {
  summary: string;
  evidence?: string[];
  at: string;
}

export interface Outcome {
  id: string;
  workspaceId?: string;
  code: string;
  captainId: string;
  captain?: OutcomeCaptainRef;
  title: string;
  /** The owner's words this outcome answers. */
  goal?: string;
  metric: string;
  unit?: string;
  direction: OutcomeDirection;
  /** One-time (reach it, then complete) or ongoing (reach it, then hold it). */
  kind: OutcomeKind;
  /** How the metric is measured, at definitionVersion (TON-192). */
  definition?: OutcomeDefinition | null;
  definitionVersion?: number;
  /** Every approved version, oldest first. */
  definitions?: OutcomeDefinitionVersion[];
  /** A definition change waiting for the owner. */
  pendingDefinition?: OutcomePendingDefinition | null;
  baseline?: number | null;
  target?: number | null;
  /** Latest reading, when any. */
  current?: number | null;
  /** Change over the last 7 days (current - value 7 days ago), when there are readings. */
  weekChange?: number | null;
  /** 0..1: how far from baseline to target the current value is (clamped). */
  progress?: number | null;
  status: OutcomeStatus;
  cadence?: OutcomeCadence;
  /** The TON-168 automation that runs the scheduled check (when wired). */
  checkAutomationId?: string;
  nextCheckAt?: string;
  budget: OutcomeBudget;
  tasks: OutcomeTask[];
  /** Recent readings, oldest first (the card chart). */
  readings: OutcomeReading[];
  links: OutcomeLink[];
  /** Plan change waiting for approval (the running plan keeps going). */
  pendingPlan?: { summary: string; requestedAt: string } | null;
  report?: OutcomeReport | null;
  /** The captain proposed Complete with this acceptance report; the owner confirms on the card. */
  pendingCompletion?: OutcomeReport | null;
  /** Where the captain proposed it (the proposal card renders under that turn). */
  proposedThreadId?: string;
  proposedTurnId?: string;
  /** The person's "new outcome" command it came from (TON-176): its turn (and steer, when sent mid-turn). */
  kickoffThreadId?: string;
  kickoffTurnId?: string;
  kickoffSteerId?: string;
  createdByKind?: IssueActorKind | string;
  createdById?: string;
  createdByName?: string;
  /** The person who said yes (Track goal / approve). */
  approvedByName?: string;
  approvedAt?: string;
  createdAt: string;
  updatedAt: string;
  closedAt?: string;
  /** The caller may approve budgets / complete / stop (captain editor or admin). */
  canManage?: boolean;
}

export type OutcomeEventKind =
  /** First in the Activity when it came from a "new outcome" command (TON-176); links to that turn. */
  | "started_from_chat"
  | "proposed"
  | "tracked"
  | "dismissed"
  | "goal_set"
  | "tasks_set"
  | "budget_requested"
  | "budget_approved"
  | "budget_rejected"
  /** An automatic top-up request withdrawn: spend fell back under the total (TON-185). */
  | "budget_withdrawn"
  | "approved"
  | "reading"
  | "paused"
  | "resumed"
  | "met"
  /** A one-time goal reached its target: the completion card was posted (TON-179). */
  | "complete_offered"
  | "goal_kind"
  | "plan_change"
  | "report"
  | "completed"
  | "stopped"
  | "linked"
  | "budget_warning"
  | "complete_requested"
  /** The captain proposed a new measurement definition (a card for the owner, TON-192). */
  | "definition_requested"
  /** The owner approved it: a new version (the chart marks it). */
  | "definition_changed"
  /** A guessed definition confirmed (same version). */
  | "definition_confirmed"
  | "definition_declined"
  /** The proposal's definition rewritten before Track goal. */
  | "definition_set";

export interface OutcomeEvent {
  id: string;
  outcomeId?: string;
  kind: OutcomeEventKind | string;
  /** The captain turn that raised it (budget request, completion), for transcript cards. */
  threadId?: string;
  turnId?: string;
  actorKind: IssueActorKind | string;
  actorId?: string;
  actorName?: string;
  summary?: string;
  data?: Record<string, unknown>;
  createdAt: string;
}

export interface OutcomeDetail {
  outcome: Outcome;
  /** Every reading, oldest first. */
  readings: OutcomeReading[];
  events: OutcomeEvent[];
}

/** Open = proposed..paused (not completed, stopped or dismissed). */
export const OPEN_OUTCOME_STATUSES: readonly OutcomeStatus[] = [
  "proposed",
  "scoping",
  "awaiting_approval",
  "running",
  "met_monitoring",
  "paused_budget",
  "paused",
];

export function isOpenOutcome(status: OutcomeStatus): boolean {
  return (OPEN_OUTCOME_STATUSES as readonly string[]).includes(status);
}

export interface ListOutcomesParams {
  captainId?: string;
  /** open | closed | all | a single status (default all but dismissed). */
  status?: OutcomeStatus | "open" | "closed" | "all";
  /** mine = started by me; others = started by someone else. */
  startedBy?: "mine" | "others";
  limit?: number;
}

export interface OutcomeProposalInput {
  captainId?: string;
  title?: string;
  goal?: string;
  metric: string;
  unit?: string;
  direction: OutcomeDirection;
  /** Default one_time. */
  kind?: OutcomeKind;
  baseline?: number | null;
  target?: number | null;
  cadence?: OutcomeCadence;
  budgetOneTimeUsd?: number;
  budgetRecurringUsd?: number;
  budgetRecurringPeriod?: OutcomeBudgetPeriod;
  /** How it is measured (required from agents). */
  definition?: OutcomeDefinitionInput;
  /** The window and sample the baseline covers. */
  baselineWindow?: ReadingWindowInput;
}

export interface CreateOutcomeInput extends OutcomeProposalInput {
  /** proposed (card in chat, default for agents) or scoping (tracked right away, people only). */
  status?: "proposed" | "scoping";
}

export interface UpdateOutcomeInput {
  title?: string;
  metric?: string;
  unit?: string;
  direction?: OutcomeDirection;
  kind?: OutcomeKind;
  baseline?: number | null;
  target?: number | null;
  cadence?: OutcomeCadence;
  goal?: string;
  /** Plan change summary (needs approval once running). */
  planChange?: string;
  /** A new measurement definition: from the captain once tracked, a card the owner approves. */
  definition?: OutcomeDefinitionInput;
  definitionReason?: string;
}

export interface DecideOutcomeDefinitionInput {
  approve: boolean;
  note?: string;
}

export interface SetOutcomeTasksInput {
  tasks: Array<Pick<OutcomeTask, "title"> & Partial<Pick<OutcomeTask, "key" | "effect" | "costUsd" | "status" | "after">>>;
}

export interface RecordOutcomeReadingInput extends ReadingWindowInput {
  value: number;
  note?: string;
  source?: string;
  measuredAt?: string;
  /** The definition version it was measured under (default: the current one). */
  definitionVersion?: number;
}

export interface EditOutcomeReadingInput extends ReadingWindowInput {
  value?: number;
  note?: string;
  measuredAt?: string;
  delete?: boolean;
}

export interface RequestOutcomeBudgetInput {
  oneTimeUsd: number;
  recurringUsd?: number;
  recurringPeriod?: OutcomeBudgetPeriod;
  reason?: string;
}

export interface DecideOutcomeBudgetInput {
  approve: boolean;
  /** Approve a different amount than asked (lifetime / recurring). */
  oneTimeUsd?: number;
  recurringUsd?: number;
  /** Optional one-line note for the captain (shown in Activity and in its wake). */
  note?: string;
}

export interface CompleteOutcomeInput {
  summary: string;
  evidence?: string[];
}

export interface LinkOutcomeInput {
  thread?: string;
  issue?: string;
  unlink?: boolean;
}

/** One decision card's state (GET /api/outcomes/{id}/requests/{rid}). */
export interface OutcomeRequestView {
  id: string;
  outcomeId: string;
  /** track | budget | complete | definition */
  kind: string;
  /** pending | accepted | declined */
  state: string;
  payload: Record<string, unknown>;
  decision?: Record<string, unknown>;
  threadId?: string;
  fromName?: string;
  decidedByName?: string;
  createdAt: string;
  decidedAt?: string;
}

export interface OutcomeRequestDetail {
  request: OutcomeRequestView;
  outcome: Outcome;
}
