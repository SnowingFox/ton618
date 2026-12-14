// ---------------------------------------------------------------------------
// Flows — a captain's drawn plan for one owner request (mirrors server/internal/protocol/flows.go)
// ---------------------------------------------------------------------------

import type { IssueActorKind, IssueStatus } from "./issues";

export type FlowState = "active" | "done" | "cancelled";

/**
 * Effective step status. Overrides use todo/working/review/blocked/needs_you/done/skipped/failed;
 * ready and waiting are derived from the predecessors.
 */
export type FlowStepStatus =
  | "waiting"
  | "ready"
  | "todo"
  | "working"
  | "review"
  | "blocked"
  | "needs_you"
  | "failed"
  | "done"
  | "skipped";

export interface FlowStepIssueRef {
  id: string;
  code: string;
  title: string;
  status: IssueStatus;
  needsYou?: boolean;
  subIssueCount?: number;
  subIssueDoneCount?: number;
  prCount?: number;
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
  note?: string;
  /** Keys of the steps this one waits on. */
  after: string[];
  issue?: FlowStepIssueRef;
  thread?: FlowStepThreadRef;
  prs?: FlowStepPR[];
  startedAt?: string;
  finishedAt?: string;
  updatedAt: string;
}

export interface FlowProgress {
  total: number;
  done: number;
  skipped?: number;
  working: number;
  review?: number;
  needsYou: number;
  blocked: number;
  failed?: number;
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
  /** Every step done or skipped (the captain may not have closed it yet). */
  complete?: boolean;
  progress: FlowProgress;
  steps: FlowStep[];
  createdByKind?: IssueActorKind;
  createdById?: string;
  createdByName?: string;
  createdAt: string;
  updatedAt: string;
  closedAt?: string;
  lastActivityAt: string;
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
  | "step_deps";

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
