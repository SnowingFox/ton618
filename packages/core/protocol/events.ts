import type { BackgroundJob } from "./fleet";
import type { BrowserTab } from "./browser";
import type { Issue } from "./issues";
import type {
  ApprovalDecision,
  ApprovalStatus,
  BackgroundTask,
  BackgroundTaskKind,
  BackgroundTaskStatus,
  BackgroundTaskStep,
  DiffFileSummary,
  EffortLevel,
  HarnessId,
  PlanDecision,
  PlanStatus,
  QuestionAnswers,
  QuestionItem,
  QuestionStatus,
  ToolCallDiff,
  ToolCallStatus,
  ToolCategory,
  ToolDisplay,
  ToolKind,
  TurnErrorKind,
} from "./blocks";
import type { QuotaStatus, QuotaWindow } from "./models";
import type { SteerCancelledEvent, TurnSteeredEvent } from "./steer-events";
import type {
  ExecutionTarget,
  GitHeadInfo,
  MessageSource,
  NodeInfo,
  NodeStatus,
  TargetStatus,
  Thread,
  TurnAttachment,
  TurnIntent,
  TurnReplyRef,
  TurnUsage,
} from "./targets";

export interface TurnStartedEvent {
  type: "turn_started";
  turnId: string;
  harness?: HarnessId;
  modelKey?: string;
  routeId?: string;
  effort?: EffortLevel;
  fastMode?: boolean;
  planMode?: boolean;
  userMessage?: string;
  /** Set when an agent or integration sent the message that started this turn. */
  source?: MessageSource;
  /** The message was sent as a command (TON-176). */
  intent?: TurnIntent;
  /** Earlier message in the same thread this turn replies to (TON-316). */
  replyTo?: TurnReplyRef;
  /** Workstreams (TON-228): the member who sent the message. */
  senderUserId?: string;
  startedAt?: string;
}

export interface TextDeltaEvent {
  type: "text_delta";
  turnId: string;
  blockId?: string;
  delta: string;
}

export interface ThinkingDeltaEvent {
  type: "thinking_delta";
  turnId: string;
  blockId?: string;
  delta: string;
  title?: string;
}

export interface ThinkingDoneEvent {
  type: "thinking_done";
  turnId: string;
  blockId?: string;
  durationMs?: number;
  title?: string;
}

export interface ToolCallStartedEvent {
  type: "tool_call_started";
  turnId: string;
  blockId?: string;
  callId: string;
  toolName: string;
  category?: ToolCategory;
  toolKind?: ToolKind;
  display?: ToolDisplay;
  input: Record<string, unknown>;
  startedAt?: string;
}

export interface ToolCallDeltaEvent {
  type: "tool_call_delta";
  turnId: string;
  blockId?: string;
  callId: string;
  inputDelta?: string;
  outputDelta?: string;
  input?: Record<string, unknown>;
  status?: ToolCallStatus;
}

export interface ToolCallCompletedEvent {
  type: "tool_call_completed";
  turnId: string;
  blockId?: string;
  callId: string;
  status?: Exclude<ToolCallStatus, "running">;
  output?: unknown;
  error?: string;
  completedAt?: string;
  diff?: ToolCallDiff;
}

export interface DiffSnapshotEvent {
  type: "diff_snapshot";
  turnId: string;
  blockId?: string;
  files: DiffFileSummary[];
  totalAdditions: number;
  totalDeletions: number;
}

export interface PlanProposedEvent {
  type: "plan_proposed";
  turnId: string;
  blockId?: string;
  planId: string;
  title?: string;
  overview?: string;
  markdown: string;
  /** "proceeding": the agent went ahead without review; absent: waiting for review. */
  status?: "proceeding";
}

export interface PlanDecidedEvent {
  type: "plan_decided";
  turnId?: string;
  blockId?: string;
  planId: string;
  status: Exclude<PlanStatus, "proposed">;
  markdown?: string;
  feedback?: string;
}

export interface ApprovalRequestedEvent {
  type: "approval_requested";
  turnId: string;
  blockId?: string;
  approvalId: string;
  callId?: string;
  toolName: string;
  reason?: string;
  input: Record<string, unknown>;
}

export interface ApprovalResolvedEvent {
  type: "approval_resolved";
  turnId?: string;
  blockId?: string;
  approvalId: string;
  callId?: string;
  status: Exclude<ApprovalStatus, "pending">;
  decision?: ApprovalDecision;
}

export interface QuestionRequestedEvent {
  type: "question_requested";
  turnId: string;
  blockId?: string;
  questionId: string;
  questions: QuestionItem[];
}

export interface QuestionAnsweredEvent {
  type: "question_answered";
  turnId?: string;
  blockId?: string;
  questionId: string;
  status?: Exclude<QuestionStatus, "pending">;
  answers?: QuestionAnswers;
}

export interface RateLimitUpdatedEvent {
  type: "rate_limit_updated";
  turnId?: string;
  provider?: string;
  targetId?: string;
  quota?: QuotaStatus;
  windows?: QuotaWindow[];
  retryAfterMs?: number;
  message?: string;
}

export interface TurnUsageEvent {
  type: "turn_usage";
  turnId: string;
  usage?: TurnUsage;
  inputTokens?: number;
  outputTokens?: number;
  cacheReadTokens?: number;
  cacheWriteTokens?: number;
  reasoningTokens?: number;
  totalTokens?: number;
  costUsd?: number;
  contextUsedPercent?: number;
  contextUsedTokens?: number;
  contextWindow?: number;
}

/**
 * The main agent is idle and only waiting on `waitingOn` background tasks (subagents/shells)
 * to report back. Reducers mirror it onto `TurnRecord.waitingOnTasks`; it is cleared by the
 * next main-agent stream event, by turn completion, or by `waitingOn: 0`.
 */
export interface TurnWaitingEvent {
  type: "turn_waiting";
  turnId: string;
  waitingOn?: number;
  /** The turn's device lost its connection and the turn waits for it (true), or it is back. */
  reconnecting?: boolean;
  /** false: the model answers again, so the wait of an earlier `turn_retrying` is over (TON-459). */
  retrying?: false;
}

/**
 * The turn is waiting for its cloud machine (admission, waking, restoring a checkpoint, boot
 * hooks). Reducers mirror it onto `TurnRecord.machineStatus` until the stage is "ready".
 */
export interface MachineStatusEvent {
  type: "machine_status";
  turnId: string;
  status: import("./machines").MachineStatusStage;
  message?: string;
}

/**
 * The turn is waiting for its cloud sandbox (TON-203): requesting → starting|resuming →
 * connecting → ready (or failed). Reducers mirror it onto `TurnRecord.sandboxStatus` until
 * the stage is "ready". `startedFrom` says whether a new sandbox came from the project
 * snapshot or the base template.
 */
export interface SandboxStatusEvent {
  type: "sandbox_status";
  turnId: string;
  status: import("./cloud").SandboxStatusStage;
  message?: string;
  sandboxId?: string;
  startedFrom?: "snapshot" | "template";
  /** The sandbox's request id (req_…). */
  requestId?: string;
}

/** A model call failed, and the agent asks again at `retryAt`, after `retryAfterMs`. */
export interface TurnRetry {
  attempt?: number;
  maxRetries?: number;
  errorStatus?: number;
  retryAfterMs?: number;
  retryAt?: string;
  message?: string;
}

/**
 * The harness is backing off after a retryable API error (429, 5xx, overloaded). Reducers mirror
 * it onto `TurnRecord.retrying` until the main agent produces output or the turn ends.
 */
export interface TurnRetryingEvent extends TurnRetry {
  type: "turn_retrying";
  turnId: string;
  code?: string;
}

export interface TurnCompletedEvent {
  type: "turn_completed";
  turnId: string;
  /** Earlier turns whose messages the agent has read with that of this one (TON-635). */
  readTurnIds?: string[];
  completedAt?: string;
  durationMs?: number;
  usage?: TurnUsage;
  stopReason?: string;
}

export interface TurnFailedEvent {
  type: "turn_failed";
  turnId: string;
  /** Earlier turns whose messages the agent has read with that of this one (TON-635). */
  readTurnIds?: string[];
  code?: string;
  message: string;
  errorKind?: TurnErrorKind;
  resetsAt?: string;
  raisedBy?: { userId: string; name: string }[];
  completedAt?: string;
}

export interface TurnCancelledEvent {
  type: "turn_cancelled";
  turnId: string;
  /** Earlier turns whose messages the agent has read with that of this one (TON-635). */
  readTurnIds?: string[];
  /** "cancelled" (the user stopped it) or "server_restarted" (a server update ended it). */
  reason?: string;
  /** The turn ended before its agent had read the message (TON-635). */
  unread?: boolean;
  /** Set when the server, not the user, ended the turn: "server_restarted" (TON-145). */
  code?: string;
  message?: string;
  completedAt?: string;
}

/** Conversation was rewound to just before `turnId`; later turns are gone. */
export interface ThreadRewoundEvent {
  type: "thread_rewound";
  turnId: string;
  removedTurnIds: string[];
  filesRestored: boolean;
  ts?: string;
}

export interface TaskStartedEvent {
  type: "task_started";
  turnId: string;
  blockId?: string;
  taskId: string;
  kind?: BackgroundTaskKind;
  title: string;
  role?: string;
  model?: string;
  command?: string;
  cwd?: string;
  liveActivity?: string;
  startedAt?: string;
  /** Server-side task snapshot (metadata such as usage, agentId, prompt; steps omitted). */
  task?: Partial<BackgroundTask> & { id?: string };
}

export interface TaskUpdatedEvent {
  type: "task_updated";
  turnId: string;
  blockId?: string;
  taskId: string;
  status?: BackgroundTaskStatus;
  title?: string;
  role?: string;
  model?: string;
  liveActivity?: string;
  outputDelta?: string;
  output?: string;
  step?: BackgroundTaskStep;
  steps?: BackgroundTaskStep[];
  /** Server-side task snapshot (metadata such as usage, agentId, prompt; steps omitted). */
  task?: Partial<BackgroundTask> & { id?: string };
}

export interface TaskCompletedEvent {
  type: "task_completed";
  turnId: string;
  blockId?: string;
  taskId: string;
  status?: Exclude<BackgroundTaskStatus, "running" | "waiting">;
  liveActivity?: string;
  output?: string;
  error?: string;
  exitCode?: number;
  completedAt?: string;
  durationMs?: number;
  /** Server-side task snapshot (metadata such as usage, agentId, prompt; steps omitted). */
  task?: Partial<BackgroundTask> & { id?: string };
}

export type { SteerCancelledEvent, TurnSteeredEvent } from "./steer-events";

export type StreamEvent =
  | TurnStartedEvent
  | TextDeltaEvent
  | ThinkingDeltaEvent
  | ThinkingDoneEvent
  | ToolCallStartedEvent
  | ToolCallDeltaEvent
  | ToolCallCompletedEvent
  | DiffSnapshotEvent
  | PlanProposedEvent
  | PlanDecidedEvent
  | ApprovalRequestedEvent
  | ApprovalResolvedEvent
  | QuestionRequestedEvent
  | QuestionAnsweredEvent
  | RateLimitUpdatedEvent
  | TurnUsageEvent
  | TurnWaitingEvent
  | MachineStatusEvent
  | SandboxStatusEvent
  | TurnRetryingEvent
  | TurnCompletedEvent
  | TurnFailedEvent
  | TurnCancelledEvent
  | TurnSteeredEvent
  | SteerCancelledEvent
  | ThreadRewoundEvent
  | TaskStartedEvent
  | TaskUpdatedEvent
  | TaskCompletedEvent;

export type StreamEventType = StreamEvent["type"];

export type WSServerMessage =
  | {
      type: "hello";
      threadId: string;
      latestSeq: number;
      /**
       * The turn this server (or a draining older one) is running on the thread right now;
       * absent when none. Sent on every (re)subscribe, so a client that missed `turn_started`
       * (e.g. across a hot reload) still learns a turn is live (TON-138).
       */
      activeTurnId?: string;
      serverTime?: string;
    }
  | {
      type: "replay_start";
      threadId: string;
      fromSeq: number;
      toSeq: number;
    }
  | {
      type: "event";
      threadId: string;
      seq: number;
      ts: string;
      event: StreamEvent;
    }
  | {
      type: "replay_end";
      threadId: string;
      latestSeq: number;
    }
  | {
      type: "pong";
      ts?: string;
    }
  | {
      type: "error";
      code: string;
      message: string;
    };

export type WSClientMessage =
  | {
      type: "subscribe";
      threadId: string;
      afterSeq?: number;
    }
  | {
      type: "turn.cancel";
      threadId?: string;
      turnId?: string;
    }
  | {
      type: "turn.steer";
      threadId?: string;
      turnId?: string;
      text: string;
    }
  | {
      type: "approval.decide";
      approvalId: string;
      decision: ApprovalDecision;
    }
  | {
      type: "question.answer";
      questionId: string;
      answers?: QuestionAnswers;
      skipped?: boolean;
    }
  | {
      type: "plan.decide";
      planId: string;
      decision: PlanDecision;
      markdown?: string;
      feedback?: string;
    }
  | {
      type: "ping";
      ts?: string;
    };

export type WorkspaceEvent =
  | {
      type: "thread.created";
      thread: Thread;
      ts?: string;
    }
  | {
      type: "thread.updated";
      threadId: string;
      thread?: Partial<Thread>;
      ts?: string;
    }
  | {
      type: "thread.deleted";
      threadId: string;
      ts?: string;
    }
  | {
      type: "target.status";
      targetId: string;
      status: TargetStatus;
      target?: Partial<ExecutionTarget>;
      ts?: string;
    }
  | {
      type: "node.status";
      nodeId: string;
      status: NodeStatus;
      node?: Partial<NodeInfo>;
      ts?: string;
    }
  | {
      type: "quota.updated";
      targetId?: string;
      provider?: string;
      quota?: QuotaStatus;
      ts?: string;
    }
  | {
      type: "providers.updated";
      providerId?: string;
      ts?: string;
    }
  | {
      type: "job.started" | "job.progress" | "job.completed" | "job.failed";
      job: BackgroundJob;
      targetId?: string;
      ts?: string;
    }
  | {
      /** A watched checkout moved: branch switch, commit, worktree added/removed. */
      type: "git.changed";
      targetId: string;
      cwd: string;
      head?: GitHeadInfo;
      /** Threads whose effective cwd is this checkout. */
      threadIds?: string[];
      ts?: string;
    }
  | {
      /** Project list or order changed (create, rename, reorder). */
      type: "projects.updated";
      ts?: string;
    }
  | { /** Somebody was invited to the workspace, or joined it. */ type: "workspace.members_changed"; ts?: string }
  | {
      /** A cloud machine changed state / leases / instance (full detail when available). */
      type: "machine.updated";
      machineId: string;
      machine?: import("./machines").MachineDetail;
      ts?: string;
    }
  | {
      type: "machine.deleted";
      machineId: string;
      ts?: string;
    }
  | {
      /** Prebuild progress for an environment. */
      type: "prebuild.updated";
      environmentId: string;
      prebuild?: import("./machines").Prebuild;
      ts?: string;
    }
  | {
      /** Balance / usage changed (metering tick, top-up, plan change). */
      type: "billing.updated";
      ts?: string;
    }
  | {
      type: "devices.changed";
      ts?: string;
    }
  | {
      /** A device pairing request arrived or changed state. */
      type: "device.pairing";
      pairing?: import("./machines").DevicePairing;
      ts?: string;
    }
  | {
      /** A connector was created, changed, deleted, or its runner status changed. */
      type: "connectors.updated";
      status?: string;
      ts?: string;
    }
  | {
      /** A chat account was linked to, or unlinked from, the signed-in user (sent to them only). */
      type: "connector.account_linked" | "connector.account_unlinked";
      linked?: import("./connectors").ConnectorLinkedAccount;
      ts?: string;
    }
  | {
      /** The desktop browser's tab list changed (or its host went online/offline). */
      type: "browser.tabs";
      status?: "online" | "offline";
      tabs?: BrowserTab[];
      ts?: string;
    }
  | {
      /** A workstream's queued member messages changed (TON-228): the whole list, oldest first. */
      type: "thread.queue";
      threadId: string;
      queue?: import("./workstreams").QueuedMessage[];
      ts?: string;
    }
  | {
      /** A persisted turn reaction changed, scoped to viewers of the thread. */
      type: "turn.reaction";
      threadId: string;
      turnId: string;
      reaction?: { actorKind?: import("./workstreams").ReactionActorKind; userId?: string; botId?: string; emoji: string; messageKey?: string; turnId?: string; threadId?: string; createdAt?: string; updatedAt?: string };
      ts?: string;
    }
  | {
      /** A thread's project checkout moved on (cloning → preparing → ready | error), or cleared on cancel. */
      type: "thread.checkout";
      threadId: string;
      checkout?: import("./targets").ThreadCheckoutStatus;
      ts?: string;
    }
  | {
      /** An issue was created, updated, or deleted. */
      type: "issue.created" | "issue.updated" | "issue.deleted";
      issueId?: string;
      issue?: Issue;
      ts?: string;
    }
  | {
      /** A captain flow was drawn, reshaped (or its derived status moved), or deleted. */
      type: "flow.created" | "flow.updated" | "flow.deleted";
      flowId?: string;
      flow?: import("./flows").Flow;
      ts?: string;
    }
  | {
      /** An automation changed, or one of its runs did (TON-168). */
      type: "automation.created" | "automation.updated" | "automation.deleted" | "automation.run";
      automationId?: string;
      automation?: import("./automations").Automation;
      automationRun?: import("./automations").AutomationRun;
      ts?: string;
    }
  | {
      /** A thread's pending wake-ups changed (set, cancelled, fired). */
      type: "wakeup.changed";
      threadId?: string;
      wakeup?: import("./automations").ThreadWakeup;
      ts?: string;
    }
  | {
      /** A captain outcome was proposed, changed (reading, budget, status), or deleted. */
      type: "outcome.created" | "outcome.updated" | "outcome.deleted";
      outcomeId?: string;
      outcome?: import("./outcomes").Outcome;
      ts?: string;
    }
  | {
      /**
       * A cloud sandbox changed state, busy, cost or run time (TON-203). Owner + admins only. Without `sandbox`: read the
       * sandbox of `threadId` again, it works in a shared one or has just left it (TON-430).
       */
      type: "cloud_sandbox.updated";
      sandbox?: import("./cloud").CloudSandbox;
      threadId?: string;
      ts?: string;
    }
  | {
      /** A git-keyed cloud snapshot changed (queued, building, ready, failed, missing, expired). */
      type: "cloud_snapshot.updated";
      cloudSnapshot?: import("./cloud").CloudSnapshot;
      /** Every project on that repo (snapshots are shared). */
      projectIds?: string[];
      /** True when the snapshot expired or was removed. */
      deleted?: boolean;
      ts?: string;
    }
  | import("./memory").SharedContextWorkspaceEvent
  | {
      /** A provider service changed (health, priority, enabled). Operator only. */
      type: "cloud_service.updated";
      cloudService?: import("./cloud").CloudService;
      ts?: string;
    };

export type WorkspaceEventType = WorkspaceEvent["type"];
