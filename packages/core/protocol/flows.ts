// ---------------------------------------------------------------------------
// Flows — a captain's drawn plan for one owner request (mirrors server/internal/protocol/flows.go)
// ---------------------------------------------------------------------------

import type { IssueActorKind, IssueStatus } from "./issues";

export type FlowState = "active" | "done" | "cancelled";

/**
 * A step's status is an issue status (same words, same glyphs as the issue tracker): its
 * linked issue's, else derived from its crew thread, else todo. `waiting` on the step marks a
 * todo step whose predecessors are not finished yet.
 */
export type FlowStepStatus = IssueStatus;

export interface FlowStepIssueRef {
  id: string;
  code: string;
  title: string;
  status: IssueStatus;
  needsYou?: boolean;
  subIssueCount?: number;
  subIssueDoneCount?: number;
  prCount?: number;
  /** The thread the issue is assigned to (the crew on it), when there is one. */
  assignee?: FlowStepThreadRef;
}

export interface FlowStepThreadRef {
  id: string;
  code?: string;
  title?: string;
  status: string;
  modelKey?: string;
  archived?: boolean;
  lastActivityAt?: string;
}

export interface FlowStepIdle {
  /** The step's last activity (RFC3339). */
  since: string;
  /** Its crew thread was released while its issue is still open. */
  released?: boolean;
  /** Its crew finished its turn and nothing runs, so the shorter window applied (TON-350). */
  quiet?: boolean;
  /** ton618 delivered a [flow stale] wake about this idle window to the captain. */
  nudged?: boolean;
}

export interface FlowStepPR {
  repo?: string;
  number?: number;
  url: string;
}

export interface FlowStep {
  id: string;
  key: string;
  title: string;
  position: number;
  status: FlowStepStatus;
  override?: FlowStepStatus;
  /** A todo step whose predecessors are not all finished. */
  waiting?: boolean;
  /**
   * A gate step (nothing linked, no manual status) whose predecessors are all finished, in an
   * active flow (TON-350): nothing is left but to start it. Never auto-completed.
   */
  ready?: boolean;
  note?: string;
  /** Keys of the steps this one waits on. */
  after: string[];
  issue?: FlowStepIssueRef;
  thread?: FlowStepThreadRef;
  prs?: FlowStepPR[];
  startedAt?: string;
  finishedAt?: string;
  updatedAt: string;
  /**
   * In progress or needs you in an active flow, with nothing moving on the step, its issue or its
   * crew thread for the idle window (TON-205). Shown as a quiet "idle 14h".
   */
  idle?: FlowStepIdle;
}

/** Steps per issue status. */
export interface FlowProgress {
  total: number;
  done: number;
  cancelled?: number;
  inProgress: number;
  inReview?: number;
  needsYou: number;
  todo: number;
}

export interface FlowRequest {
  text?: string;
  threadId?: string;
  threadCode?: string;
  /** Set when the request came from an integration conversation (e.g. "Feishu · Web Platform"). */
  threadTitle?: string;
  integration?: boolean;
  turnId?: string;
  turnIndex: number;
  at?: string;
}

export interface Flow {
  id: string;
  workspaceId?: string;
  captainId: string;
  code: string;
  number: number;
  title: string;
  summary?: string;
  request: FlowRequest;
  state: FlowState;
  /** Every step done or skipped; ton618 then closes an active flow by itself (TON-350). */
  complete?: boolean;
  /**
   * Every step is finished, but a person reopened this flow once, so ton618 never closes it again:
   * it waits for a person (or the captain's `ton flows close`). Shown as a quiet "ready to close".
   */
  awaitingClose?: boolean;
  awaitingCloseSince?: string;
  progress: FlowProgress;
  steps: FlowStep[];
  /** Changes crew (or the owner) asked for, waiting for the captain. */
  proposals?: FlowProposal[];
  createdByKind?: IssueActorKind;
  createdById?: string;
  createdByName?: string;
  createdAt: string;
  updatedAt: string;
  closedAt?: string;
  lastActivityAt: string;
  /** This flow is the task plan of that outcome (OC-n). */
  outcomeCode?: string;
}

export type FlowProposalState = "pending" | "accepted" | "declined";

export interface FlowProposal {
  id: string;
  flowId: string;
  kind: "add_step" | "split_step" | "reorder" | "drop_step" | "other" | string;
  summary: string;
  detail?: string;
  stepKey?: string;
  spec?: ApplyFlowSpecInput;
  state: FlowProposalState;
  fromKind: IssueActorKind | string;
  fromId?: string;
  fromName?: string;
  fromThreadCode?: string;
  decidedByName?: string;
  createdAt: string;
  decidedAt?: string;
}

export interface CreateFlowProposalInput {
  kind?: string;
  summary: string;
  detail?: string;
  stepKey?: string;
  spec?: ApplyFlowSpecInput;
}

export type FlowEventKind =
  | "created"
  | "renamed"
  | "summary"
  | "state_changed"
  | "step_added"
  | "step_removed"
  | "step_renamed"
  | "step_status"
  | "step_note"
  | "step_linked"
  | "step_deps"
  /** ton618 nudged the captain about an idle step (TON-205). */
  | "step_idle"
  /** The step's linked issue closed, so ton618 dropped its manual status (TON-350). */
  | "step_unpinned"
  /** Every step was finished, so ton618 closed the flow (TON-350). */
  | "auto_closed"
  /** ton618 asked the captain to close a finished flow a person reopened (TON-350). */
  | "close_nudge"
  | "proposal_created"
  | "proposal_accepted"
  | "proposal_declined";

export interface FlowEvent {
  id: string;
  flowId: string;
  kind: FlowEventKind | string;
  actorKind: IssueActorKind | string;
  actorId?: string;
  actorName?: string;
  stepKey?: string;
  from?: string;
  to?: string;
  createdAt: string;
}

export interface FlowDetail {
  flow: Flow;
  events: FlowEvent[];
}

export interface ListFlowsParams {
  captainId?: string;
  /** active | done | cancelled | finished | all (default all). */
  state?: FlowState | "finished" | "all";
  threadId?: string;
  limit?: number;
}

export interface FlowStepSpec {
  key: string;
  title?: string;
  after?: string[];
  status?: string;
  note?: string;
  issue?: string;
  thread?: string;
}

export interface CreateFlowInput {
  captainId?: string;
  title: string;
  summary?: string;
  request?: string;
  requestThread?: string;
  steps?: FlowStepSpec[];
}

export interface ApplyFlowSpecInput {
  title?: string;
  summary?: string;
  steps: FlowStepSpec[];
  prune?: boolean;
}

export interface UpdateFlowInput {
  title?: string;
  summary?: string;
  state?: FlowState;
}

export interface UpdateFlowStepInput {
  title?: string;
  /** "" or "auto" clears the override. */
  status?: string;
  note?: string;
  /** Issue id or code; "" clears. */
  issue?: string;
  /** Thread id or code; "" clears. */
  thread?: string;
  after?: string[];
  before?: string[];
}

export interface AddFlowStepInput extends FlowStepSpec {
  before?: string[];
}
