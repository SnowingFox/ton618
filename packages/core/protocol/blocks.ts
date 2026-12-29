import type { MessageSource, TurnAttachment, TurnIntent, TurnReplyRef, TurnUsage } from "./targets";

export type HarnessId = "claude-code" | "codex" | "opencode";

export type EffortLevel = "low" | "medium" | "high" | "xhigh" | "max";

export type ToolCategory =
  | "read"
  | "search"
  | "edit"
  | "shell"
  | "mcp"
  | "web"
  | "subagent"
  | "other";

/**
 * What a tool call does, whatever the harness calls the tool (Claude `Bash`, Codex
 * `commandExecution`, OpenCode `bash` are all "shell"). Set by the server's tool table.
 */
export type ToolKind =
  | "read"
  | "list"
  | "search"
  | "edit"
  | "shell"
  | "web_fetch"
  | "web_search"
  | "subagent"
  | "mcp"
  | "peer_message"
  | "peer_list"
  | "task_stop"
  | "task_output"
  | "plan_enter"
  | "plan_exit"
  | "question"
  | "tool_search"
  | "todo"
  | "skill"
  | "compaction"
  /** ton618 carried the conversation into a new native session, or moved the session file (TON-141). */
  | "carryover"
  /** Why the agent has no current `ton` CLI on someone's computer (TON-370); hidden, one line above the turn's work. */
  | "runtime_cli"
  | "image_view"
  | "schedule"
  /** A decision card ton618 adds to a captain's turn (outcome / automation request). */
  | "action_card"
  /** What a captain told one of its crew threads (TON-349); hidden, read by the crew update line. */
  | "crew_reply"
  /** The captain marked its turn as one for its owner (TON-357); hidden from steps. */
  | "for_owner"
  | "other";

/**
 * How the transcript shows a tool call: a rich card, one step line, one muted line that never
 * shows the CLI's raw output, or nothing (harness plumbing / a call with its own card).
 */
export type ToolDisplay = "card" | "line" | "quiet" | "hidden";

export type DiffFileStatus = "added" | "modified" | "deleted" | "renamed";

export interface DiffFileSummary {
  path: string;
  oldPath?: string;
  status: DiffFileStatus;
  additions: number;
  deletions: number;
  patch: string;
}

export interface QuestionOption {
  label: string;
  description?: string;
  preview?: string;
}

export interface QuestionItem {
  id: string;
  header?: string;
  prompt: string;
  multiSelect?: boolean;
  allowOther?: boolean;
  secret?: boolean;
  preview?: string;
  options: QuestionOption[];
}

export type ToolCallStatus =
  | "running"
  | "completed"
  | "error"
  | "denied"
  | "cancelled";

export type PlanStatus =
  | "proposed"
  | "approved"
  | "changes_requested"
  | "edited_and_approved"
  | "superseded"
  /** The agent entered plan mode on its own and carried on with the plan (no review). */
  | "proceeding";

export type PlanDecision = "approve" | "request_changes" | "edit_and_approve";

export type ApprovalStatus =
  | "pending"
  | "approved"
  | "approved_for_session"
  | "denied"
  | "expired";

export type ApprovalDecision = "approve" | "approve_for_session" | "deny";

export type QuestionStatus = "pending" | "answered" | "skipped";

export type QuestionAnswers = Record<string, string | string[]>;

export type ToolCallDiff = DiffFileSummary | DiffFileSummary[] | string;

export interface ChatBlockBase {
  id: string;
  turnId: string;
  seq: number;
  createdAt?: string;
  updatedAt?: string;
}

export interface TextBlock extends ChatBlockBase {
  kind: "text";
  content: string;
  streaming?: boolean;
}

export interface ThinkingBlock extends ChatBlockBase {
  kind: "thinking";
  content: string;
  title?: string;
  durationMs?: number;
  streaming?: boolean;
}

export interface ToolCallBlock extends ChatBlockBase {
  kind: "tool_call";
  callId: string;
  toolName: string;
  category: ToolCategory;
  /** Absent on servers older than the tool table; the client falls back to the name. */
  toolKind?: ToolKind;
  display?: ToolDisplay;
  status: ToolCallStatus;
  input: Record<string, unknown>;
  output?: unknown;
  /** `output` is only the beginning of this many bytes. */
  outputBytes?: number;
  error?: string;
  startedAt: string;
  completedAt?: string;
  diff?: ToolCallDiff;
}

export interface DiffBlock extends ChatBlockBase {
  kind: "diff";
  files: DiffFileSummary[];
  totalAdditions: number;
  totalDeletions: number;
}

export interface PlanBlock extends ChatBlockBase {
  kind: "plan";
  planId: string;
  title?: string;
  overview?: string;
  markdown: string;
  status: PlanStatus;
  feedback?: string;
}

export interface ApprovalBlock extends ChatBlockBase {
  kind: "approval";
  approvalId: string;
  callId?: string;
  toolName: string;
  reason?: string;
  input: Record<string, unknown>;
  status: ApprovalStatus;
}

export interface QuestionBlock extends ChatBlockBase {
  kind: "question";
  questionId: string;
  questions: QuestionItem[];
  status: QuestionStatus;
  answers?: QuestionAnswers;
}

export type BackgroundTaskKind = "subagent" | "shell" | "workflow" | "other";

export type BackgroundTaskStatus =
  | "running"
  | "waiting"
  | "completed"
  | "error"
  | "stopped";

export interface BackgroundTaskStep {
  id: string;
  kind: "thinking" | "tool_call" | "text" | "error";
  title?: string;
  toolName?: string;
  category?: ToolCategory;
  status?: ToolCallStatus | "pending";
  content?: string;
  output?: string;
  error?: string;
  startedAt?: string;
  completedAt?: string;
  durationMs?: number;
}

export interface BackgroundTask {
  taskId: string;
  callId?: string;
  kind: BackgroundTaskKind;
  title: string;
  role?: string;
  model?: string;
  harness?: HarnessId;
  command?: string;
  cwd?: string;
  status: BackgroundTaskStatus;
  liveActivity?: string;
  output?: string;
  error?: string;
  exitCode?: number;
  steps?: BackgroundTaskStep[];
  startedAt: string;
  completedAt?: string;
  durationMs?: number;
  /** Subagent detail (Claude Code Task/Agent tool). */
  prompt?: string;
  subagentType?: string;
  /** Native harness agent id (Claude Code `agentId`), used to resume via SendMessage. */
  agentId?: string;
  usage?: TurnUsage;
  messages?: SubagentMessage[];
  /** Stopped/interrupted but can be continued by the harness. */
  resumable?: boolean;
  /** Did not finish because the harness session ended (restart / process exit). */
  interrupted?: boolean;
  resumedFrom?: string;
  parentTaskId?: string;
}

export interface SubagentMessage {
  id: string;
  direction: "to_subagent" | "from_subagent";
  kind?: "prompt" | "send_message" | "result" | "notification";
  text: string;
  ts?: string;
}

export interface TaskBlock extends ChatBlockBase {
  kind: "task";
  task: BackgroundTask;
}

export interface SteerBlock extends ChatBlockBase {
  kind: "steer";
  steerId?: string;
  mergedSteerIds?: string[];
  text: string;
  steerText?: string;
  attachments?: TurnAttachment[];
  /** Set when an agent or integration sent this steer; absent when the owner typed it. */
  source?: MessageSource;
  /** The steer was sent as a command (TON-176: `/outcomes new` while a turn runs). */
  intent?: TurnIntent;
  /** Earlier message in the same thread this steer replies to (TON-316). */
  replyTo?: TurnReplyRef;
  /** A person typed this steer (no `source`). Older blocks have neither (TON-332). */
  fromPerson?: boolean;
}

/** What stopped a turn (server: turnerror.Kind). `unknown`: nothing shows why, so say no cause. */
export type TurnErrorKind =
  | "unknown"
  | "usage_limit"
  | "rate_limit"
  | "provider_credits"
  | "provider_unavailable"
  | "model_access"
  | "access_denied"
  | "model_unavailable"
  | "auth"
  | "context_too_long"
  | "declined";

export interface ErrorBlock extends ChatBlockBase {
  kind: "error";
  code: string;
  message: string;
  /** What stopped the turn, as the server read it. Missing from an older server. */
  errorKind?: TurnErrorKind;
  /** When the limit that stopped it ends (RFC 3339), if the provider said so. */
  resetsAt?: string;
  /** Who can add the credits or raise the cap that stopped it. */
  raisedBy?: { userId: string; name: string }[];
}

export type ChatBlock =
  | TextBlock
  | ThinkingBlock
  | ToolCallBlock
  | DiffBlock
  | PlanBlock
  | ApprovalBlock
  | QuestionBlock
  | TaskBlock
  | SteerBlock
  | ErrorBlock;

export type ChatBlockKind = ChatBlock["kind"];
