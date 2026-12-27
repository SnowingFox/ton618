// ---------------------------------------------------------------------------
// Outcomes — a captain's measurable goal, one-time or ongoing (mirrors server/internal/protocol/outcomes.go)
//
// One metric with a baseline and a target, readings the captain records on its own cadence,
// a USD budget (estimated cost of the turns in linked threads) and a task plan. A captain or
// workstream can run multiple open outcomes at once. Nothing is created or spent before the owner says yes.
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

export interface OutcomeBudgetTier {
  oneTimeUsd: number;
  recurringUsd?: number;
  recurringPeriod?: OutcomeBudgetPeriod;
  label: string;
  suggested?: boolean;
}

export interface OutcomeApprovalRequest {
  id: string;
  tiers: OutcomeBudgetTier[];
  recurringUsd?: number;
  recurringPeriod?: OutcomeBudgetPeriod;
  summary?: string;
  machine?: string;
  machineLabel?: string;
  models?: string;
  proof?: string;
  requestedByName?: string;
  requestedAt: string;
  threadId?: string;
  turnId?: string;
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

export interface OutcomeReading {
  id: string;
  value: number;
  note?: string;
  source?: string;
  measuredAt: string;
  recordedByName?: string;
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
  /** It is linked beyond the plan's steps, so unlinking takes it out. */
  linked?: boolean;
}

export interface OutcomeIssueLink {
  kind: "issue";
  id: string;
  code: string;
  title: string;
  status: IssueStatus;
  linked?: boolean;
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
  /** How success is measured: measuring method, window, sample size (TON-226). */
  proof?: string;
  /** Execution machine spec ("cloud:medium", "local", …). */
  machine?: string;
  /** Human-readable machine label ("Cloud · Medium (4 vCPU, 8 GB)"). */
  machineLabel?: string;
  /** Models used ("Recommended" or comma-separated list). */
  models?: string;
  /** Unified goal + budget approval card waiting on the owner (TON-226). */
  pendingApproval?: OutcomeApprovalRequest | null;
  /** Plan change waiting for approval (the running plan keeps going). */
  pendingPlan?: { summary: string; requestedAt: string } | null;
  /** Another measuring method waiting for approval (checks keep using the current one). */
  pendingProof?: { id: string; proof: string; requestedByName?: string; requestedAt: string } | null;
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
  | "proof_change"
  | "proof_set"
  | "proof_rejected"
  | "report"
  | "completed"
  | "stopped"
  | "linked"
  | "budget_warning"
  | "complete_requested";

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
  /** open | active (open + proposed) | closed | all | a single status (default all but dismissed). */
  status?: OutcomeStatus | "open" | "active" | "closed" | "all";
  /** mine = started by me; others = started by someone else. */
  startedBy?: "mine" | "others";
  /** Filter by the kickoff chat turn (and optional steer) that started an outcome. */
  kickoffTurnId?: string;
  kickoffSteerId?: string;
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
  budgetTiers?: OutcomeBudgetTier[];
  machine?: string;
  machineLabel?: string;
  models?: string;
  proof?: string;
  summary?: string;
}

export interface ApproveOutcomeInput {
  requestId?: string;
  oneTimeUsd?: number;
  recurringUsd?: number;
  recurringPeriod?: OutcomeBudgetPeriod;
  tierIndex?: number;
  machine?: string;
  machineLabel?: string;
  models?: string;
  note?: string;
}

export interface CreateOutcomeInput extends OutcomeProposalInput {
  /** proposed (card in chat, default for agents) or scoping (tracked right away, people only). */
  status?: "proposed" | "scoping";
  kickoffTurnId?: string;
  kickoffSteerId?: string;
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
  proof?: string;
  machine?: string;
  machineLabel?: string;
  models?: string;
  /** Plan change summary (needs approval once running). */
  planChange?: string;
}

export interface SetOutcomeTasksInput {
  tasks: Array<Pick<OutcomeTask, "title"> & Partial<Pick<OutcomeTask, "key" | "effect" | "costUsd" | "status" | "after">>>;
}

export interface RecordOutcomeReadingInput {
  value: number;
  note?: string;
  source?: string;
  measuredAt?: string;
}

export interface RequestOutcomeBudgetInput {
  oneTimeUsd: number;
  recurringUsd?: number;
  recurringPeriod?: OutcomeBudgetPeriod;
  reason?: string;
}

export interface DecideOutcomeProofInput {
  requestId: string;
  approve: boolean;
}

export interface DecideOutcomeBudgetInput {
  requestId?: string;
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
  /** approve | track | budget | complete */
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
