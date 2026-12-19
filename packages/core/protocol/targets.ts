import type { CaptainKind, QueuedMessage } from "./workstreams";
import type { ThreadWaiting } from "./automations";
import type { BotConfig, BtwAnswer, CaptainAvatar } from "./fleet";
import type {
  BackgroundTask,
  ChatBlock,
  DiffFileSummary,
  EffortLevel,
  HarnessId,
} from "./blocks";
import type { QuotaAuthState } from "./models";

export type NodeStatus = "online" | "offline" | "connecting" | "error";

export interface NodeInfo {
  id: string;
  name: string;
  hostname: string;
  os: string;
  arch: string;
  embedded: boolean;
  kind?: string;
  ownerUserId?: string;
  access?: string;
  status: NodeStatus;
  version?: string;
  capabilities?: string[];
  lastSeenAt: string;
  createdAt?: string;
}

/** "cloud" is the per-workspace virtual target of cloud threads (TON-203); never listed as a device. */
export type TargetKind = "local" | "ssh" | "docker" | "cloud";

export type TargetStatus =
  | "online"
  | "offline"
  | "probing"
  | "error"
  | "unknown";

export interface HarnessProbeInfo {
  harness: HarnessId;
  installed: boolean;
  path?: string;
  version?: string;
  authState?: QuotaAuthState;
  accountLabel?: string;
  planTier?: string;
  error?: string;
  probedAt?: string;
}

/**
 * An SSH host (TON-160). The server connects with the host's own stored key (write-only, never
 * returned) and checks the host key pinned when it was added. `hostAlias`, `identityFile`,
 * `proxyJump` and `controlMaster` are left from hosts imported from ~/.ssh/config before.
 */
export interface SSHTargetConfig {
  host: string;
  hostAlias?: string;
  port?: number;
  user?: string;
  identityFile?: string;
  proxyJump?: string;
  defaultCwd?: string;
  controlMaster?: boolean;
  /** Pinned host key (authorized_keys form). */
  hostKey?: string;
  hostKeyFingerprint?: string;
  /** Fingerprint of the stored private key. */
  keyFingerprint?: string;
  /** A private key is stored. */
  hasKey?: boolean;
}

export interface DockerTargetConfig {
  containerId?: string;
  containerName?: string;
  image?: string;
  user?: string;
  workdir?: string;
  composeFile?: string;
  service?: string;
}

export interface ExecutionTarget {
  id: string;
  workspaceId?: string;
  nodeId: string;
  name: string;
  kind: TargetKind;
  status: TargetStatus;
  defaultCwd?: string;
  ssh?: SSHTargetConfig;
  docker?: DockerTargetConfig;
  harnesses: HarnessProbeInfo[];
  /** Write-only values: responses carry masked values (SECRET_MASK_PREFIX). */
  env?: Record<string, string>;
  lastProbedAt?: string;
  error?: string;
  isDefault?: boolean;
  /** Set when this target is the execution target of a managed cloud machine. */
  machineId?: string;
  createdAt: string;
  updatedAt: string;
}

export type DockerContainerState =
  | "running"
  | "exited"
  | "paused"
  | "created"
  | "restarting"
  | "dead"
  | "removing";

export type DockerAction = "start" | "stop" | "restart";

export interface DockerContainerInfo {
  id: string;
  name: string;
  image: string;
  state: DockerContainerState | string;
  status: string;
  workdir?: string;
  ports?: string[];
  createdAt?: string;
  labels?: Record<string, string>;
}

export interface TargetFileEntry {
  path: string;
  name: string;
  isDir: boolean;
  size?: number;
  modifiedAt?: string;
}

export type SkillScope = "project" | "user" | "system";

export interface SkillEntry {
  name: string;
  description: string;
  scope: SkillScope | string;
  source: string;
  path: string;
  argumentHint?: string;
}

export interface DirEntry {
  path: string;
  name: string;
  isGitRepo?: boolean;
  branch?: string;
  /** The repository's origin URL, credentials stripped (folder browser). */
  remoteUrl?: string;
  hasChildren?: boolean;
  modifiedAt?: string;
}

export interface BranchList {
  current?: string;
  defaultBranch?: string;
  branches: string[];
  remoteBranches?: string[];
}

/** One entry of `git worktree list --porcelain` on a target. */
export interface WorktreeInfo {
  path: string;
  head?: string;
  /** Short branch name (`feat/x`); absent when detached or bare. */
  branch?: string;
  detached?: boolean;
  bare?: boolean;
  locked?: boolean;
  lockedReason?: string;
  prunable?: boolean;
  /** The primary checkout (first porcelain record). */
  isMain?: boolean;
}

/** Worktrees of the repository containing a cwd. `isRepo: false` means a plain folder. */
export interface WorktreeList {
  isRepo: boolean;
  mainWorktree?: string;
  worktrees: WorktreeInfo[];
}

/** Where a cwd sits in git: repository, checkout, branch. */
export interface GitHeadInfo {
  cwd: string;
  isRepo: boolean;
  /** Primary checkout of the repository. */
  repoRoot?: string;
  /** Top level of the checkout containing cwd (a linked worktree or the primary). */
  worktreeRoot?: string;
  commonDir?: string;
  gitDir?: string;
  /** cwd relative to worktreeRoot ("" at the top level). */
  prefix?: string;
  /** Empty when detached. */
  branch?: string;
  /** Commit sha; empty on an unborn branch. */
  head?: string;
  detached?: boolean;
  /** cwd is inside a linked worktree rather than the primary checkout. */
  isWorktree?: boolean;
}

export interface GitStatusSummary {
  branch?: string;
  upstream?: string;
  ahead?: number;
  behind?: number;
  dirty: boolean;
  files: number;
  staged: number;
  untracked: number;
}

/** A thread's effective working directory plus its live git state. */
export interface ThreadGitInfo {
  threadId: string;
  targetId: string;
  projectId?: string;
  cwd: string;
  worktreePath?: string;
  effectiveCwd: string;
  /** Persisted thread branch. */
  branch?: string;
  head?: GitHeadInfo;
  status?: GitStatusSummary;
}

export type ThreadWorktreeMode = "worktree" | "checkout";

export interface ThreadWorktreeResult {
  thread: Thread;
  mode: ThreadWorktreeMode;
  worktree?: WorktreeInfo;
  head?: GitHeadInfo;
  /** A new branch or worktree was created. */
  created?: boolean;
}

export interface GitHubRepo {
  id?: string | number;
  name: string;
  fullName: string;
  owner: string;
  description?: string;
  defaultBranch?: string;
  private: boolean;
  cloneUrl: string;
  sshUrl?: string;
  htmlUrl?: string;
  updatedAt?: string;
}

/** A pull request opened or changed server-side through the GitHub App (POST /api/github/pulls). */
export interface GitHubAppPull {
  number: number;
  title: string;
  htmlUrl: string;
  state: "open" | "closed" | (string & {});
  draft: boolean;
  merged: boolean;
  headRef: string;
  baseRef: string;
  updatedAt?: string;
}

export interface CreateGitHubPullInput {
  /** owner/name; defaults to the thread's or project's repository. */
  repo?: string;
  threadId?: string;
  projectId?: string;
  head?: string;
  base: string;
  title: string;
  body?: string;
  draft?: boolean;
}

export interface CreateGitHubPullResult {
  pullRequest: GitHubAppPull;
  repo: string;
  /** Whose token opened it: the user's own GitHub sign-in, or the ton618 app installation. */
  via: "user" | "app" | (string & {});
}

export interface GitHubStatus {
  installed: boolean;
  authenticated: boolean;
  username?: string;
  host?: string;
  scopes?: string[];
  error?: string;
  /** "app" when repositories come from the workspace's GitHub App installations. */
  source?: "app" | (string & {});
}

export interface EnableBypassPermissionsResult {
  enabled: boolean;
  updated: boolean;
  configPath?: string;
  stillBlockedBy?: "user" | "project" | "managed" | "";
  blockedPath?: string;
}

export type PullRequestState = "open" | "draft" | "merged" | "closed";

export interface PullRequestInfo {
  number: number;
  repo?: string;
  fullRepo?: string;
  hostKind?: "github" | "gitlab" | (string & {});
  host?: string;
  kind?: "pr" | "mr" | (string & {});
  title?: string;
  url: string;
  state: PullRequestState;
  isDraft?: boolean;
  headBranch?: string;
  baseBranch?: string;
  reviewDecision?: string;
  additions?: number;
  deletions?: number;
  updatedAt?: string;
  /** RFC 3339: when a merged PR was merged. */
  mergedAt?: string;
  /** RFC 3339: when a closed (or merged) PR was closed. */
  closedAt?: string;
  stackId?: string;
  stackPosition?: number;
  stackSize?: number;
  stackParentNumber?: number;
  checksState?: "passing" | "failing" | "pending" | "none" | string;
  matchedThreadIds?: string[];
  /** Bot issues this PR is linked to (bot PR scoping). */
  matchedIssueCodes?: string[];
}

export interface ProjectPullRequestsResponse {
  projectId: string;
  repo?: string;
  pullRequests: PullRequestInfo[];
}

export interface ThreadPullRequestsResponse {
  threadId: string;
  branch?: string;
  repo?: string;
  branchPr?: PullRequestInfo;
  pullRequests: PullRequestInfo[];
}

export type GitFileStatus =
  | "added"
  | "modified"
  | "deleted"
  | "renamed"
  | "untracked"
  | "conflicted";

export interface GitFileChange {
  path: string;
  oldPath?: string;
  status: GitFileStatus;
  staged: boolean;
  additions?: number;
  deletions?: number;
}

export interface GitStatusAndDiff {
  isRepo: boolean;
  root?: string;
  branch?: string;
  upstream?: string;
  ahead?: number;
  behind?: number;
  dirty: boolean;
  files: GitFileChange[];
  diffs: DiffFileSummary[];
  totalAdditions: number;
  totalDeletions: number;
}

export interface Project {
  id: string;
  /** User-defined sidebar position (lower first); never changes on thread activity. */
  sortOrder?: number;
  workspaceId?: string;
  name: string;
  slug?: string;
  description?: string;
  targetId: string;
  cwd: string;
  defaultBranch?: string;
  defaultHarness?: HarnessId;
  defaultModelKey?: string;
  defaultRouteId?: string;
  setupScript?: string;
  instructions?: string;
  color?: string;
  issuePrefix?: string;
  archived?: boolean;
  createdAt: string;
  updatedAt: string;
  /** Repository the project was created from (projects.repo_url). */
  repoUrl?: string;
  /** User who created the project (used to resolve creator tokens on non-GitHub hosts). */
  createdByUserId?: string;
  /** Where the server checks the project out on a cloud machine (e.g. `/workspace/skills`). */
  machineCheckoutPath?: string;
  /**
   * Where the project lives on the caller's own machines (TON-161): its home (targetId + cwd)
   * first, then every recorded checkout. Only targets the caller may use are listed; the server
   * keeps the paths, never the code.
   */
  locations?: ProjectLocation[];
  /**
   * The project's local folders in order (TON-194), at most `MAX_PROJECT_FOLDERS`. The first is
   * the primary: the thread's working directory (its paths are `locations`), the only folder a
   * worktree is made for. The others are extra roots the agent reads and edits in place.
   */
  folders?: ProjectFolder[];
}

/** The most folders one project may have (owner 2026-12-18; the server answers 422 past it). */
export const MAX_PROJECT_FOLDERS = 10;

/** One local folder of a project (TON-194). */
export interface ProjectFolder {
  id: string;
  name: string;
  /** The thread's working directory; its paths are the project's locations. */
  primary: boolean;
  /** The repository an extra folder is a checkout of. */
  repoUrl?: string;
  /** Where the folder is on each of the caller's machines; a project machine missing here is "Not on <machine>". */
  paths: ProjectFolderPath[];
}

export interface ProjectFolderPath {
  targetId: string;
  path: string;
}

/** One machine a project is checked out on, and where (TON-161). */
export interface ProjectLocation {
  targetId: string;
  path: string;
  /** The project's own target and path (`Project.targetId` / `cwd`). */
  primary: boolean;
  /** A pre-workbench checkout kept in place (TON-77). */
  legacy?: boolean;
  updatedAt?: string;
}

export interface ProjectCommit {
  hash: string;
  shortHash: string;
  subject: string;
  authorName: string;
  authorEmail?: string;
  authoredAt: string;
}

export interface ProjectOverview {
  projectId: string;
  isGitRepo: boolean;
  branch?: string;
  dirty?: boolean;
  remoteUrl?: string;
  readmePath?: string;
  readmeContent?: string;
  readmeExcerpt?: string;
  commits: ProjectCommit[];
  totalCommits?: number;
  filesCount?: number;
  error?: string;
}

export interface ProjectFileContent {
  path: string;
  content: string;
  size: number;
  truncated?: boolean;
  binary?: boolean;
}

/**
 * Permission mode of a thread. Every non-plan execution turn runs with
 * `bypassPermissions`; the server normalizes the legacy `auto`, `acceptEdits` and `default`
 * values to it (they remain in the type only so older payloads still parse).
 */
export type PermissionMode =
  | "bypassPermissions"
  | "auto"
  | "acceptEdits"
  | "default";

export const DEFAULT_PERMISSION_MODE: PermissionMode = "bypassPermissions";

export type ThreadStatus =
  | "idle"
  | "running"
  | "awaiting_approval"
  | "awaiting_question"
  | "awaiting_plan"
  | "error"
  | "archived";

export interface TurnUsage {
  inputTokens: number;
  outputTokens: number;
  cacheReadTokens?: number;
  cacheWriteTokens?: number;
  reasoningTokens?: number;
  totalTokens?: number;
  costUsd?: number;
  /** Context window fill after the turn's LATEST model request (not the summed counters above). */
  contextUsedPercent?: number;
  /** Prompt tokens of the turn's latest model request: what is in the context window now (TON-159). */
  contextUsedTokens?: number;
  contextWindow?: number;
}

/** Workspace entities that can be @-mentioned in the composer. */
export type MentionAttachmentKind =
  | "thread"
  | "issue"
  | "pr"
  | "captain"
  | "person"
  | "device"
  | "subagent";

export interface TurnAttachment {
  id: string;
  kind: "file" | "image" | "mention" | "skill" | MentionAttachmentKind;
  name: string;
  /** Mentioned entity: thread/captain code, issue code, PR URL, device id, task id or email. */
  ref?: string;
  /**
   * A mention's token as written in the message, without `@` (TON-186): `captain:ton618`,
   * `thread:TH-74`, `issue:TON-57`, `pr:37`, `person:ada`, `file:src/app.ts`.
   */
  token?: string;
  path?: string;
  mimeType?: string;
  dataUrl?: string;
  /** Server-side uploaded blob identifier (`POST /api/attachments/upload`). */
  blobId?: string;
  /** Captain Drive path (e.g. `owner/2026-12-20/shot.png`) when auto-saved to Drive (TON-239). */
  drivePath?: string;
  size?: number;
}

export interface Thread {
  id: string;
  code?: string;
  workspaceId?: string;
  projectId?: string;
  targetId: string;
  /** "cloud" when the thread runs in a cloud sandbox (its target is the hidden workspace cloud target). */
  runOn?: "cloud" | "target";
  createdByUserId?: string;
  /** General access: "workspace" = every member can view, "private" = only the creator and editors. */
  visibility?: "workspace" | "private";
  /**
   * Members the creator gave edit access (TON-116). Only the creator and editors may change the
   * thread; everyone else who can see it is read-only (the server answers 403 `read_only`).
   */
  editorUserIds?: string[];
  cwd: string;
  branch?: string;
  worktreePath?: string;
  title: string;
  titleSource?: "default" | "auto" | "user";
  harness: HarnessId;
  modelKey: string;
  routeId: string;
  effort: EffortLevel;
  fastMode?: boolean;
  planMode?: boolean;
  permissionMode?: PermissionMode;
  status: ThreadStatus;
  harnessSessionId?: string;
  lastTurnId?: string;
  lastUsage?: TurnUsage;
  totalCostUsd?: number;
  /** All-turn usage summary; set on crew listings fetched with usage (captain breakdown). */
  usageSummary?: ThreadUsageSummary;
  messageCount?: number;
  pinned?: boolean;
  archived?: boolean;
  /** The signed-in person marked this thread unread (TON-170, personal; cleared on open). */
  unread?: boolean;
  /** Captain (bot mode) thread that supervises a crew of other threads. */
  isCaptain?: boolean;
  /**
   * "workstream" for a team captain (TON-228): its creator and editors are its members, every
   * member's message makes it answer, and it runs only on Cloud machines. Absent otherwise.
   */
  captainKind?: CaptainKind;
  /** Set on crew threads: the Captain that recruited this thread. */
  captainId?: string;
  /** True when `captainId` names a captain (bot): the thread is that captain's crew. */
  crewOfCaptain?: boolean;
  captainDescription?: string;
  captainAvatar?: CaptainAvatar;
  /**
   * Set on an integration thread: one external conversation (a Lark DM, group chat or topic)
   * that this captain answers off its main thread. Runs as the captain, in its own session.
   */
  integrationBotId?: string;
  /** The thread that started this one (e.g. the integration thread that spawned this crew). */
  originThreadId?: string;
  /**
   * Set on a side thread (TON-163): a read-only thread opened beside its parent, on the parent's
   * machine and working directory, with the parent's harness and sharing. It lives in the
   * parent's side panel, never in thread lists.
   */
  parentThreadId?: string;
  /** The soonest pending wake-up (TON-168): a timer, a scheduled automation or an outcome check. */
  waiting?: ThreadWaiting;
  /** Bot (captain) home folder on its target: SOUL.md, MEMORY.md, memory/. */
  botHome?: string;
  botConfig?: BotConfig;
  /**
   * The project's repository on this thread's target is being cloned or prepared (or failed
   * to be): the last phase, kept so a reload shows it. Live updates arrive as
   * "thread.checkout" workspace events.
   */
  checkoutStatus?: ThreadCheckoutStatus;
  lastActivityAt: string;
  createdAt: string;
  updatedAt: string;
}

export type CheckoutPhase = "cloning" | "preparing" | "ready" | "error";

/** One fix action for a failed checkout; the thread shows a single button for it. */
export type CheckoutFix = "retry" | "connect_github" | "add_repo_access" | "use_cloud";

/**
 * Lifecycle state of a single step inside the thread's Setup environment block. `skipped`: the
 * step had nothing to do this time and `detail` says why ("skipped: inputs unchanged"); every
 * cloud injection step is listed on every start (TON-209).
 */
export type CheckoutStepStatus = "pending" | "running" | "completed" | "error" | "skipped";

/**
 * One structured initialization step (e.g. boot sandbox, clone repo, create worktree, run
 * setup.json). Future sandbox steps append to `ThreadCheckoutStatus.steps` without changing the UI.
 */
export interface CheckoutStep {
  id: string;
  label: string;
  status: CheckoutStepStatus;
  /** Optional muted monospace detail line ("Receiving objects", branch name, path). */
  detail?: string;
  /** Optional determinate progress 0-100 for this step. */
  percent?: number;
  /** Optional command snippet (e.g. from setup.json). */
  command?: string;
  /** Optional streamed log snippet for setup scripts / sandbox output. */
  output?: string;
  startedAt?: string;
  completedAt?: string;
  durationMs?: number;
}

/** Progress of a thread's project checkout on its device or cloud machine (TON-77 / TON-84). */
export interface ThreadCheckoutStatus {
  phase: CheckoutPhase;
  /** "acme/web" (owner/repo), else the project name. */
  repo?: string;
  targetId?: string;
  targetName?: string;
  /** git's current step ("Receiving objects") or ours ("Creating worktree"). */
  step?: string;
  /** Overall clone progress 0-100 when git reports one; absent = indeterminate. */
  percent?: number;
  path?: string;
  /** One line: "Couldn't clone acme/web: permission denied". */
  error?: string;
  fix?: CheckoutFix;
  startedAt?: string;
  updatedAt?: string;
  elapsedMs?: number;
  /** Ordered initialization timeline; populated by the server and extensible for sandbox steps. */
  steps?: CheckoutStep[];
  /**
   * The checkout failed but the turn ran anyway without it (a captain runs in its home, TON-140):
   * the error is a note on that turn, not a turn that never started.
   */
  continued?: boolean;
  /**
   * Cloud threads (TON-203): the sandbox the steps ran in. `steps` then starts with
   * `sandbox_request`, `sandbox_start` | `sandbox_resume`, optionally `agent_restart`.
   */
  sandbox?: CheckoutSandboxInfo;
}

/**
 * Stable ids of the cloud steps in ThreadCheckoutStatus.steps, in order: sandbox_request,
 * sandbox_start | sandbox_resume, then the injection steps (docs/cloud/CONTRACT.md "Injection").
 * `startup:<name>` repeats per startup entry.
 */
export type CheckoutSandboxStepId =
  | "sandbox_request"
  | "sandbox_start"
  | "sandbox_resume"
  | "sandbox_reuse"
  | "snapshot"
  | "agent_restart"
  | "agent_bootstrap"
  | "git_fetch"
  | "git_checkout"
  | "env_inject"
  | "harness_config"
  | "refresh"
  | "startup";

export interface CheckoutSandboxInfo {
  sandboxId: string;
  requestId: string;
  startedFrom?: "snapshot" | "template";
  resumed?: boolean;
  /** The snapshot it started from: "main @ a1b2c3d". */
  snapshotBranch?: string;
  snapshotCommit?: string;
  /** No snapshot for this repo yet; one is building in the background. */
  snapshotBuilding?: boolean;
  /** The snapshot was missing (evicted) or broken; set up from scratch. */
  snapshotUnavailable?: boolean;
  /** The restored snapshot: provider name ("ton618-acme-web-1a2b3c:main"), size and when taken. */
  snapshotName?: string;
  snapshotBytes?: number;
  snapshotAt?: string;
  /** The snapshot this start queued in the background ("Building a snapshot for main · View"). */
  snapshotBuildId?: string;
  snapshotBuildBranch?: string;
  projectId?: string;
  /** The sandbox has no project code; `noCodeReason` says why (TON-209). */
  noCode?: boolean;
  noCodeReason?: string;
  /** Side thread sharing its parent's sandbox (TON-217): parent thread code ("TH-7"). */
  sharedWithCode?: string;
  /** True when the side turn attached directly to an already-running parent sandbox. */
  sharedAttached?: boolean;
  providerLabel?: string;
  serviceName?: string;
  size?: string;
}

export type TurnStatus =
  | "queued"
  | "running"
  | "completed"
  | "failed"
  | "cancelled";

/** Who sent a turn's message or a steer when it was not the owner typing it. */
export type MessageSourceKind =
  | "thread"
  | "crew_update"
  | "issue_comment"
  | "connector"
  /** A scheduled (or Run now) automation woke the thread (TON-168). */
  | "automation"
  /** A wake-up the agent set for itself with `ton wake` (TON-168). */
  | "timer"
  /** A scheduled outcome check, or an outcome decision (TON-169). */
  | "outcome"
  /** Flow steps sat idle and ton618 nudged their captain (TON-205); `title` holds the FL codes. */
  | "flow";

/** One crew thread in a `crew_update` message. */
export interface MessageSourceItem {
  threadId: string;
  threadCode?: string;
  title?: string;
  status?: string;
  issueCode?: string;
  issueStatus?: string;
  branch?: string;
  summary?: string;
  /** The crew branch is a stacked layer on `stackParent`, `stackBehind` commits behind it. */
  stackParent?: string;
  stackBehind?: number;
  /** Branches stacked on this crew's branch that are behind it (need a restack). */
  restackChildren?: string[];
}

/**
 * Origin of a message delivered to a thread by an agent or an integration rather than the
 * owner. Absent on `TurnRecord` / `SteerBlock` means the owner typed it.
 */
export interface MessageSource {
  kind: MessageSourceKind;
  /** kind=thread: the sending thread. */
  threadId?: string;
  threadCode?: string;
  /** thread: sender title; issue_comment: issue title; connector: where (chat/repo). */
  title?: string;
  /** thread: the sender is a Captain. */
  isBot?: boolean;
  /** issue_comment */
  issueCode?: string;
  issueStatus?: string;
  /** issue_comment author / connector sender. */
  author?: string;
  /** issue_comment: user | bot | thread */
  authorKind?: string;
  /** connector: lark | github */
  via?: string;
  /** connector: external conversation id that originated this message (TON-229). */
  conversationId?: string;
  /** connector: specific external message id to reply to (TON-229 queued workstream turns). */
  externalMessageId?: string;
  /** crew_update: one per crew thread. */
  items?: MessageSourceItem[];
  /** automation / outcome: the automation that fired (outcome checks run through one too). */
  automationId?: string;
  automationName?: string;
  runId?: string;
  /** schedule | once | manual | test | failure | approval */
  triggerKind?: string;
  /** outcome */
  outcomeId?: string;
  metric?: string;
  /** timer / automation / outcome wake-ups: the wake-up row, when it was set and when it was due (RFC3339). */
  wakeupId?: string;
  setAt?: string;
  scheduledFor?: string;
}

/**
 * What a person's message was sent as when it was a command rather than plain chat (TON-176).
 * The harness only ever gets the text; the transcript shows the command token instead.
 */
export type TurnIntent = "outcome_new";

export interface TurnRecord {
  id: string;
  threadId: string;
  turnIndex?: number;
  /** The member who sent the message (workstreams only, TON-228). */
  senderUserId?: string;
  userMessage: string;
  attachments?: TurnAttachment[];
  /** Set when an agent or integration sent this message; absent when the owner typed it. */
  source?: MessageSource;
  /** The message was sent as a command (`/outcomes new`); absent for ordinary messages. */
  intent?: TurnIntent;
  harness: HarnessId;
  modelKey: string;
  routeId: string;
  effort?: EffortLevel;
  fastMode?: boolean;
  planMode?: boolean;
  permissionMode?: PermissionMode;
  status: TurnStatus;
  usage?: TurnUsage;
  steers?: string[];
  /** Cloud turns: sandbox_start_failed | out_of_credits | limit_reached | cloud_unavailable | harness_missing. */
  errorCode?: string;
  errorMessage?: string;
  /** Cloud turns: the sandbox request id (req_…), kept so a failed start shows it after a reload. */
  sandboxRequestId?: string;
  /**
   * Cloud turns: the Setup environment block this turn ran, kept on the turn (TON-209) so every
   * turn shows its own steps after a reload (the thread's checkoutStatus is only the newest).
   */
  setupStatus?: ThreadCheckoutStatus;
  startedAt: string;
  completedAt?: string;
  durationMs?: number;
  /** Live only: number of background tasks the idle main agent is waiting on (turn_waiting). */
  waitingOnTasks?: number;
  /** Cloud machine wake/boot progress for this turn (machine_status events); cleared at "ready". */
  machineStatus?: { stage: import("./machines").MachineStatusStage; message?: string };
  /** Cloud sandbox progress for this turn (sandbox_status events); cleared at "ready". */
  sandboxStatus?: {
    stage: import("./cloud").SandboxStatusStage;
    message?: string;
    sandboxId?: string;
    startedFrom?: "snapshot" | "template";
    requestId?: string;
  };
  /** Live only: the harness is retrying a failed model request (turn_retrying); cleared on output. */
  retrying?: {
    attempt?: number;
    maxRetries?: number;
    errorStatus?: number;
    retryAt?: string;
    message?: string;
  };
}

export interface ThreadModelUsageSummary {
  modelKey: string;
  routeId?: string;
  totalTokens: number;
  costUsd: number;
  turnCount: number;
}

export interface ThreadUsageSummary {
  inputTokens: number;
  outputTokens: number;
  cacheReadTokens: number;
  cacheWriteTokens: number;
  reasoningTokens: number;
  totalTokens: number;
  totalCostUsd: number;
  turnCount: number;
  byModel?: ThreadModelUsageSummary[];
  /** Time the thread's finished turns spent working (crew usage list only). */
  workedMs?: number;
  /** When the thread's running turn started (ISO), if one is running. */
  runningSince?: string;
}

export interface ThreadDetail {
  thread: Thread;
  turns: TurnRecord[];
  blocks: ChatBlock[];
  tasks?: BackgroundTask[];
  btwEntries?: BtwAnswer[];
  liveActive?: boolean;
  activeTurnId?: string;
  latestSeq: number;
  totalTurns?: number;
  hasMoreTurns?: boolean;
  oldestTurnIndex?: number;
  usageTotals?: ThreadUsageSummary;
  /** Members' messages waiting for another member's turn to end (workstreams, TON-228). */
  queuedMessages?: QueuedMessage[];
}

export interface ThreadHistoryPage {
  turns: TurnRecord[];
  blocks: ChatBlock[];
  totalTurns: number;
  hasMoreTurns: boolean;
  oldestTurnIndex: number;
}
