import type { CaptainKind, ChatLayout, WorkstreamConfig } from "./workstreams";
import type { BackgroundTask, HarnessId } from "./blocks";
import type { IssueStatus } from "./issues";
import type { PullRequestInfo, Thread, ThreadStatus, TurnAttachment, TurnIntent, TurnStatus } from "./targets";

// ---------------------------------------------------------------------------
// Captains (bot mode) & fleet supervision — mirrors server/internal/protocol
// ---------------------------------------------------------------------------

export interface CaptainAvatar {
  kind: "preset" | "emoji" | "pixel" | string;
  value: string;
  background?: string;
}

/** A Captain thread plus live crew telemetry for sidebar / dashboard cards. */
export interface CaptainCard extends Thread {
  targetName?: string;
  ownerName?: string;
  ownerAvatarUrl?: string;
  crewCount: number;
  openCrewCount: number;
  needsYou: boolean;
  preview?: string;
}

/** Default cap for a captain's live crew threads when unset; mirrors the server. */
export const DEFAULT_MAX_CONCURRENT_CREW = 10;

/** Upper bound for a captain's live crew threads; mirrors the server. */
export const MAX_CONCURRENT_CREW = 32;

export interface BotConfig {
  crewTargetId?: string;
  crewMachineId?: string;
  crewHarness?: HarnessId;
  crewModelKey?: string;
  crewRouteId?: string;
  crewEffort?: string;
  maxConcurrentCrew?: number;
  branchPrefix?: string;
  prDefaultDraft?: boolean;
  autoWakeOnCrewDone?: boolean;
  /** Save pasted/uploaded images and files to Captain Drive under owner/YYYY-MM-DD/<name> (default: true). */
  autoSaveUploadsToDrive?: boolean;
  envVars?: Record<string, string>;
  /** How the conversation is drawn: "" (transcript) or "chat" (TON-228; workstreams default). */
  chatLayout?: ChatLayout;
  /** A workstream's goal and template (TON-228). */
  workstream?: WorkstreamConfig;
}

export interface FleetThreadStatus {
  threadId: string;
  code?: string;
  title: string;
  status: ThreadStatus;
  harness: HarnessId;
  modelKey?: string;
  targetName?: string;
  targetId?: string;
  projectId?: string;
  cwd?: string;
  worktreePath?: string;
  branch?: string;
  captainId?: string;
  activeTasksCount: number;
  needsAttention: boolean;
  liveActive?: boolean;
  lastPreview?: string;
  lastActivityAt: string;
  totalCostUsd: number;
}

/** Fleet-wide background task (server attaches `threadId`/`turnId`). */
export type FleetBackgroundTask = BackgroundTask & {
  id?: string;
  threadId?: string;
  turnId?: string;
  harness?: HarnessId;
};

export interface FleetSummary {
  totalThreads: number;
  workingCount: number;
  waitingCount: number;
  needsAttentionCount: number;
  idleCount: number;
  activeTasks: FleetBackgroundTask[];
  threads: FleetThreadStatus[];
  captains: CaptainCard[];
}

export interface CreateCaptainInput {
  name: string;
  description?: string;
  avatar?: CaptainAvatar;
  captainKind?: CaptainKind;
  visibility?: "workspace" | "private";
  runOn?: "cloud" | "target";
  projectId?: string;
  targetId?: string;
  machineId?: string;
  cwd?: string;
  branch?: string;
  harness?: HarnessId;
  modelKey?: string;
  routeId?: string;
  effort?: string;
  fastMode?: boolean;
  permissionMode?: string;
  pinned?: boolean;
  initialMessage?: string;
  /** Seeds the bot's SOUL.md (default: a starter built from name + description). */
  soul?: string;
  botConfig?: BotConfig;
  crewRules?: string;
  notes?: string;
}

export interface UpdateCaptainInput {
  name?: string;
  description?: string;
  avatar?: CaptainAvatar;
  runOn?: "cloud" | "target";
  projectId?: string;
  targetId?: string;
  machineId?: string;
  harness?: HarnessId;
  modelKey?: string;
  routeId?: string;
  effort?: string;
  permissionMode?: string;
  pinned?: boolean;
  archived?: boolean;
  botConfig?: BotConfig;
  isCaptain?: boolean;
}

// ---------------------------------------------------------------------------
// Bots (Captains with a home folder) — SOUL.md and MEMORY.md
// ---------------------------------------------------------------------------

/** A bot's SOUL.md: who it is, how it talks and what it must never do. */
export interface BotSoul {
  botId: string;
  /** Absolute path of the bot's home on its target. */
  home: string;
  soul: string;
  /** True while SOUL.md still holds only the starter line. */
  starter: boolean;
}

/** One Markdown note under the bot's memory/ folder. */
export interface BotMemoryNote {
  name: string;
  /** Relative to the bot's home, e.g. `memory/deploys.md`. */
  path: string;
  size: number;
  content: string;
  truncated?: boolean;
}

/** A bot's MEMORY.md plus its memory/*.md notes. */
export interface BotMemory {
  botId: string;
  home: string;
  memory: string;
  lineCount: number;
  /** Sessions load the first `lineCap` lines of MEMORY.md. */
  lineCap: number;
  notes: BotMemoryNote[];
  /** Set by addBotMemory: false when the fact was already there. */
  added?: boolean;
}

export type BotFileCategory =
  | "rule"
  | "memory"
  | "note"
  | "report"
  | "render"
  | "other";

export interface BotFileEntry {
  path: string;
  name: string;
  category: BotFileCategory;
  size: number;
  modifiedAt?: string;
  excerpt?: string;
  editable: boolean;
}

export interface BotFilesResponse {
  botId: string;
  home: string;
  files: BotFileEntry[];
}

export interface BotFileContent {
  botId: string;
  home: string;
  path: string;
  content: string;
  size: number;
  truncated?: boolean;
  editable: boolean;
}

export interface BotPullRequestsResponse {
  botId: string;
  pullRequests: PullRequestInfo[];
  /** Repositories whose Git host gave no answer in time: nobody knows what is there. */
  missing?: string[];
  /** Only what the server knew already (`known`): a request without it reads the lists again. */
  stale?: boolean;
}

/**
 * One branch's place in a stacked-diff chain, read from git metadata
 * (`branch.<name>.ton-parent` / `ton-landed`) on the checkout that holds it.
 */
export interface BranchLayer {
  branch: string;
  /** Branch this layer is stacked on (a layer, a batch branch or trunk). */
  parent?: string;
  head?: string;
  parentHead?: string;
  /** Commits relative to `parent`; `behind > 0` means the parent moved since the last restack. */
  ahead: number;
  behind: number;
  /** Set once `ton prs land` merged the layer into that branch. */
  landedInto?: string;
}

/** A crew thread's branch as a layer of the bot's stacked diffs. */
export interface BotStackLayer extends BranchLayer {
  threadId?: string;
  threadCode?: string;
  threadTitle?: string;
  status?: string;
  /** Crew thread working on `parent`, when one does. */
  parentThreadId?: string;
  /** Branches stacked on this one. */
  children?: string[];
  needsRestack?: boolean;
}

export interface BotStackResponse {
  botId: string;
  layers: BotStackLayer[];
}

// ---------------------------------------------------------------------------
// Background jobs (harness install)
// ---------------------------------------------------------------------------

export type BackgroundJobKind = "harness_install" | string;
export type BackgroundJobStatus = "running" | "completed" | "failed";

export interface BackgroundJob {
  id: string;
  kind: BackgroundJobKind;
  title: string;
  subtitle?: string;
  targetId?: string;
  harness?: HarnessId | string;
  status: BackgroundJobStatus;
  /** 0..100 */
  progress: number;
  stage: string;
  logs?: string[];
  error?: string;
  startedAt: string;
  completedAt?: string;
}

// ---------------------------------------------------------------------------
// Gateway relay (daemon-relayed local Magpie; no hosting)
// ---------------------------------------------------------------------------

export interface GatewayRelayStatus {
  mode: "relay" | string;
  daemonOnline: boolean;
  activeNodeId?: string;
  activeNodeName?: string;
  magpieReachable: boolean;
  magpieUrl?: string;
  relayBaseUrl: string;
  officialAvailable: boolean;
  /** The server has an Official gateway upstream configured (TON618_OFFICIAL_UPSTREAM_URL). */
  officialConfigured?: boolean;
  /** Why Official can't serve requests ("Official gateway not configured"). */
  officialReason?: string;
  /**
   * The server has no Official provider at all (TON618_OFFICIAL_ROUTES=off): hide every Official
   * surface instead of showing it unavailable.
   */
  officialOff?: boolean;
}

// ---------------------------------------------------------------------------
// Usage analytics (per harness / model / day / turn)
// ---------------------------------------------------------------------------

export type UsageRange = "24h" | "7d" | "30d" | "90d" | "all" | "custom";

export interface UsageQuery {
  range?: UsageRange;
  /** ISO date (YYYY-MM-DD) or RFC3339, used when range = custom */
  from?: string;
  to?: string;
  harness?: HarnessId | "all";
  /** The days of `daily` are those of this time zone (IANA). */
  tz?: string;
  limit?: number;
}

export interface UsageTotals {
  totalTokens: number;
  inputTokens: number;
  outputTokens: number;
  cacheReadTokens: number;
  cacheWriteTokens: number;
  reasoningTokens: number;
  totalCostUsd: number;
  turnCount: number;
  threadCount: number;
}

export interface UsageBreakdownRow {
  key: string;
  label: string;
  tokens: number;
  inputTokens: number;
  outputTokens: number;
  cacheTokens: number;
  turns: number;
  sessions: number;
  costUsd: number;
}

export interface UsageDailyPoint {
  /** YYYY-MM-DD */
  day: string;
  totalTokens: number;
  inputTokens: number;
  outputTokens: number;
  cacheTokens: number;
  costUsd: number;
  turns: number;
  /** 0..4 */
  intensity: number;
}

export interface UsageTurnRow {
  turnId: string;
  threadId: string;
  threadTitle: string;
  harness: HarnessId | string;
  model: string;
  inputTokens: number;
  outputTokens: number;
  cacheReadTokens: number;
  cacheWriteTokens: number;
  reasoningTokens: number;
  totalTokens: number;
  costUsd: number;
  durationMs?: number;
  createdAt: string;
}

export interface UsageAnalyticsResponse {
  range: string;
  from?: string;
  to?: string;
  /** The one that was asked for, or UTC when the server doesn't know it. An older server counts in UTC and leaves it out. */
  timeZone?: string;
  harness?: string;
  totals: UsageTotals;
  byHarness: UsageBreakdownRow[];
  byModel: UsageBreakdownRow[];
  daily: UsageDailyPoint[];
  turns: UsageTurnRow[];
}

// ---------------------------------------------------------------------------
// Context window usage (per thread) — GET /api/threads/{id}/context
// ---------------------------------------------------------------------------

export type ContextCategoryKind = "used" | "deferred" | "buffer" | "free";

export interface ContextCategory {
  /** Stable id, e.g. system_prompt, system_tools, mcp_tools, memory_files, skills, subagents, messages, summary, autocompact_buffer, free_space */
  id: string;
  label: string;
  tokens: number;
  kind: ContextCategoryKind;
}

export interface ThreadContextUsage {
  threadId: string;
  harness: HarnessId;
  /**
   * "harness" = exact breakdown reported by the harness; "estimate" = the prompt size of the last
   * turn's latest model request. An estimate with maxTokens 0 means no reading is known yet.
   */
  source: "harness" | "estimate";
  usedTokens: number;
  maxTokens: number;
  /** 0..100 */
  percent: number;
  categories: ContextCategory[];
  model?: string;
  updatedAt: string;
}

// ---------------------------------------------------------------------------
// Steer queue, rewind and /btw side questions
// ---------------------------------------------------------------------------

export interface SteerReceipt {
  steerId: string;
  turnId: string;
  /** "queued" = harness will consume it at the next boundary; "delivered" = already consumed */
  status: "queued" | "delivered";
}

export interface RewindTurnInput {
  /** Also restore files on disk to their state before this turn (when the harness kept checkpoints). */
  restoreFiles?: boolean;
}

export interface RewindTurnResult {
  threadId: string;
  /** The turn we rewound to (it and everything after it is removed; its text is returned for re-editing). */
  turnId: string;
  removedTurnIds: string[];
  filesRestored: boolean;
  /** Original user message of the rewound turn, so the composer can be prefilled. */
  userMessage: string;
  /**
   * Its attachments, ready for the composer: uploaded images point at `/api/attachments/{blobId}`
   * (the turn's own attachment URL is gone with the turn). Absent on older servers.
   */
  attachments?: TurnAttachment[];
  /** The rewound message was sent in plan mode. */
  planMode?: boolean;
  /** The rewound message was a command (TON-176): it goes back as `/outcomes new <goal>`. */
  intent?: TurnIntent;
  /** The rewound message replied to an earlier surviving turn (TON-316). */
  replyTo?: import("./targets").TurnReplyRef;
}

export interface BtwQuestionInput {
  question: string;
  /** Images (and files) for the side question; same limits and validation as turn attachments. */
  attachments?: TurnAttachment[];
}

/** A side question answered from the thread's context without touching the main conversation. */
export interface BtwAnswer {
  id: string;
  threadId: string;
  question: string;
  answer: string;
  model?: string;
  durationMs?: number;
  createdAt: string;
}

// ---------------------------------------------------------------------------
// Thread activity (GET /api/threads/{id}/activity, `ton threads peek`)
// ---------------------------------------------------------------------------

export interface ThreadActivityTurn {
  id: string;
  index?: number;
  status: TurnStatus;
  startedAt?: string;
  completedAt?: string;
  durationMs?: number;
  /** How long the turn has run (server clock), or its duration once finished. */
  elapsedMs?: number;
  /** The user message that started the turn (collapsed, truncated). */
  prompt?: string;
  /** Sender when another thread or an integration sent the prompt (e.g. TH-74). */
  from?: string;
  error?: string;
}

export interface ThreadActivityStep {
  tool: string;
  /** "Tool: target", e.g. "Bash: go test ./..." or "Edit: router.go". */
  summary: string;
  status?: string;
}

export interface ThreadActivityTodo {
  content: string;
  /** pending | in_progress | completed */
  status: string;
}

export interface ThreadActivityPending {
  kind: "approval" | "question" | "plan" | string;
  id: string;
  summary: string;
}

export interface ThreadActivityTask {
  kind: string;
  title: string;
  status: string;
  activity?: string;
}

export interface ThreadActivityIssue {
  code: string;
  title: string;
  status: IssueStatus;
  assigned: boolean;
}

export interface ThreadActivityPR {
  number?: number;
  url: string;
  state?: string;
  title?: string;
  isDraft?: boolean;
}

/** Compact summary of what a thread is doing now, built from its latest turn. */
export interface ThreadActivity {
  threadId: string;
  code?: string;
  title: string;
  status: ThreadStatus;
  liveActive: boolean;
  needsYou?: boolean;
  /** bot | crew | standalone */
  role: string;
  captainId?: string;
  captainCode?: string;
  harness?: HarnessId;
  modelKey?: string;
  projectId?: string;
  branch?: string;
  worktreePath?: string;
  cwd?: string;
  turnCount: number;
  lastActivityAt?: string;
  turn?: ThreadActivityTurn;
  lastText?: string;
  steps?: ThreadActivityStep[];
  todos?: ThreadActivityTodo[];
  pending?: ThreadActivityPending[];
  tasks?: ThreadActivityTask[];
  issues?: ThreadActivityIssue[];
  pr?: ThreadActivityPR;
}

/** A thread that matters to another one (GET /api/threads/{id}/related, `ton threads related`). */
export interface RelatedThread {
  threadId: string;
  code?: string;
  title: string;
  status: ThreadStatus;
  liveActive: boolean;
  needsYou?: boolean;
  /** bot | crew | standalone */
  role: string;
  /** Why it is related: captain, crew, fellow crew, same issue TON-7, parent issue TON-6, sub-issue TON-8, same branch. */
  relations: string[];
  branch?: string;
  /** The open issue assigned to the related thread. */
  issueCode?: string;
  /** One line: the running tool step, or the latest assistant text. */
  nowDoing?: string;
  lastActivityAt?: string;
}

export interface RelatedThreads {
  threadId: string;
  code?: string;
  /** Running first, then waiting on the owner, then idle. */
  items: RelatedThread[];
  truncated?: boolean;
}
