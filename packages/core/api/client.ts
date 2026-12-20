import type { DesktopDownloadInfo } from "../platform/desktop-download";
import {
  buildCaptainMemoryQuery,
  type CaptainMemory,
  type CaptainMemoryDeleteResponse,
  type CaptainMemoryListResponse,
  type CaptainMemoryMutationResponse,
  type CreateCaptainMemoryInput,
  type ListCaptainMemoryParams,
  type UpdateCaptainMemoryInput,
} from "../protocol/memory";
import {
  buildDriveFilePath,
  validateDriveCaptainId,
  validateDrivePathSegments,
  type DeleteDriveEntryInput,
  type DriveDeleteResponse,
  type DriveEntry,
  type DriveListParams,
  type DriveListResponse,
  type DriveStatResponse,
  type DriveSummary,
  type DriveUploadResponse,
  type DriveVersionsResponse,
  type MoveDriveEntryInput,
  type RestoreDriveVersionInput,
  type UploadDriveFileInput,
} from "../protocol/drive";
import type {
  CloudAdminOverview,
  CloudApplyResult,
  CloudConfig,
  CloudDesktopSession,
  CloudFolderCopyInfo,
  CloudThreadUsage,
  ThreadCloudChanges,
  CloudMetricsRange,
  CloudService,
  CloudServiceInput,
  CloudServiceTestResult,
  ListAdminCloudSandboxesParams,
  CloudProjectSnapshots,
  CloudSnapshot,
  CloudSandbox,
  CloudSandboxDetail,
  CloudSandboxEvent,
  CloudSandboxLogPage,
  CloudSandboxMetric,
  CloudSandboxPage,
  ListCloudSandboxesParams,
} from "../protocol/cloud";
import type {
  CreateWorkstreamInput,
  PutWorkstreamChatBindingInput,
  QueuedSendResponse,
  WorkstreamCard,
  WorkstreamChatBinding,
  WorkstreamDetail,
} from "../protocol/workstreams";
import type {
  Automation,
  AutomationDetail,
  AutomationRun,
  CreateAutomationInput,
  CreateThreadWakeupInput,
  ListAutomationsParams,
  ThreadWakeup,
  UpdateAutomationInput,
} from "../protocol/automations";
import type {
  ApprovalDecision,
  EffortLevel,
  HarnessId,
  PlanDecision,
  QuestionAnswers,
} from "../protocol/blocks";
import type {
  ChatGroup,
  Connector,
  ConnectorIdentity,
  ConnectorReplyFile,
  ConnectorReplyResult,
  ConversationFile,
  LarkBindInfo,
  LarkBindVerify,
  ConnectorLinkedAccount,
  ConnectorTestResult,
  CreateConnectorInput,
  ExternalConversation,
  BotIntegrations,
  IntegrationConversationDetail,
  UpdateConversationInput,
  LarkRegistrationInput,
  LarkRegistrationSession,
  ListExternalConversationsParams,
  UpdateConnectorInput,
} from "../protocol/connectors";
import type {
  CodexDeviceSession,
  ConnectClaudeInput,
  ModelCatalogEntry,
  ModelConnection,
  ModelRouteKind,
  QuotaStatus,
} from "../protocol/models";
import type {
  BackgroundJob,
  BotFileContent,
  BotFilesResponse,
  BotMemory,
  BotPullRequestsResponse,
  BotStackResponse,
  BotSoul,
  BtwAnswer,
  BtwQuestionInput,
  CaptainCard,
  CreateCaptainInput,
  FleetSummary,
  GatewayRelayStatus,
  RewindTurnInput,
  RewindTurnResult,
  SteerReceipt,
  RelatedThreads,
  ThreadActivity,
  ThreadContextUsage,
  UpdateCaptainInput,
  UsageAnalyticsResponse,
  UsageQuery,
} from "../protocol/fleet";
import type {
  AnswerIssueAskInput,
  AskIssueInput,
  CreateIssueInput,
  CreateIssueLinkInput,
  GitHubIssueSummary,
  Issue,
  IssueComment,
  IssueDetail,
  IssueEvent,
  IssueEventsFilter,
  IssueLink,
  ListIssuesParams,
  UpdateIssueInput,
} from "../protocol/issues";
import {
  addIssueCommentReq,
  addIssueLinkReq,
  answerIssueAskReq,
  askIssueReq,
  createIssueReq,
  deleteIssueReq,
  getIssueReq,
  listIssueEventsReq,
  listIssuesReq,
  removeIssueLinkReq,
  updateIssueReq,
} from "./issues";
import type {
  AddFlowStepInput,
  ApplyFlowSpecInput,
  CreateFlowInput,
  CreateFlowProposalInput,
  FlowProposal,
  Flow,
  FlowDetail,
  FlowEvent,
  ListFlowsParams,
  UpdateFlowInput,
  UpdateFlowStepInput,
} from "../protocol/flows";
import type {
  CompleteOutcomeInput,
  CreateOutcomeInput,
  DecideOutcomeBudgetInput,
  LinkOutcomeInput,
  ListOutcomesParams,
  Outcome,
  OutcomeDetail,
  OutcomeReading,
  OutcomeRequestDetail,
  RecordOutcomeReadingInput,
  RequestOutcomeBudgetInput,
  SetOutcomeTasksInput,
  UpdateOutcomeInput,
} from "../protocol/outcomes";
import type {
  BootstrapResponse,
  DiscoveredProvider,
  MCPServer,
  MCPServerScope,
  MCPTransport,
  ProviderConfig,
  ProviderKind,
  ProviderWireApi,
  User,
  UserPreferences,
  Workspace,
} from "../protocol/providers";
import type {
  BranchList,
  DirEntry,
  DockerAction,
  DockerContainerInfo,
  DockerTargetConfig,
  EnableBypassPermissionsResult,
  ExecutionTarget,
  GitHubRepo,
  GitHubAppPull,
  CreateGitHubPullInput,
  CreateGitHubPullResult,
  GitHeadInfo,
  GitHubStatus,
  GitStatusAndDiff,
  NodeInfo,
  PermissionMode,
  Project,
  ProjectFileContent,
  ProjectOverview,
  ProjectPullRequestsResponse,
  SSHTargetConfig,
  SkillEntry,
  TargetFileEntry,
  TargetKind,
  Thread,
  ThreadDetail,
  ThreadGitInfo,
  ThreadHistoryPage,
  ThreadPullRequestsResponse,
  ThreadStatus,
  ThreadWorktreeMode,
  ThreadWorktreeResult,
  TurnAttachment,
  TurnIntent,
  TurnRecord,
  WorktreeInfo,
  WorktreeList,
} from "../protocol/targets";
import type {
  CreateMachineInput,
  DevicePairing,
  Environment,
  EnvironmentVersion,
  MachineCheckpoint,
  MachineDetail,
  MachinesConfig,
  PairedDevice,
  DeviceFacts,
  SSHHostCreated,
  SSHHostInput,
  SSHHostTest,
  Prebuild,
  UpdateEnvironmentInput,
} from "../protocol/machines";
import type {
  BillingAccount,
  BillingCheckoutResult,
  BillingPlan,
  BillingPolicyInput,
  BillingUsageReport,
  UsageSummary,
  UsageSummaryBucket,
  UsageSummarySource,
  ChangePlanInput,
  LedgerEntry,
  TopUpInput,
} from "../protocol/billing";
import type {
  ApiKey,
  ConnectorAccount,
  ConnectorId,
  ConnectorInfo,
  CreateApiKeyInput,
  CreatedApiKey,
  CreateGrantInput,
  DesktopEnrollInput,
  DesktopEnrollResult,
  EmailOtpStartResult,
  EmailOtpVerifyResult,
  GrantAction,
  LocalDiscoveryResult,
  LocalMCPCandidate,
  LocalSkillCandidate,
  OnboardingCompleteInput,
  PermissionGrant,
  WhoAmI,
  AuthMe,
  AuthProviders,
  AuthSession,
  DevAuthLoginInput,
  DevAuthLoginResult,
  DevPersonasResponse,
  DeletedGitHubApp,
  GitHubAppInfo,
  GitHubAppManifestForm,
  GitHubAppManifestInput,
  GitHubAppStatus,
  GitHubInstallation,
  WorkspaceInvitation,
  WorkspaceInviteLink,
  InviteLinkInfo,
  WorkspaceMember,
  WorkspaceSkill,
  WorkspaceUser,
} from "../protocol/auth";
import type {
  AdminOverview,
  AdminRun,
  AdminStability,
  AdminTrace,
  AuditLogEntry,
  GatewayRequestLog,
  MachineMetricsSeries,
  TelemetryEvent,
} from "../protocol/admin";
import type {
  BrowserCommand,
  BrowserHostStatus,
  BrowserTab,
  OpenBrowserTabInput,
} from "../protocol/browser";
import type {
  ConnectGitHubIntegrationInput,
  ConnectGitHubIntegrationResult,
  GitHubIntegration,
  GitHubIntegrationRepo,
  IntegrationSummary,
  SyncGitHubIntegrationResult,
} from "../protocol/integrations";
import { getActiveWorkspaceId, getCsrfToken, useWorkspaceStore } from "../stores/workspace-store";
import { notifyApiRequestListeners } from "./request-listeners";

export interface StorageHealthSummary {
  ok: boolean;
  driver: "local" | "s3" | string;
  provider: "local" | "r2" | "s3" | "s3-compatible" | string;
  presignable: boolean;
  latencyMs: number;
  error?: string;
}

export interface AdminStorageStatus {
  configured: boolean;
  ok: boolean;
  driver: "local" | "s3" | string;
  provider: "local" | "r2" | "s3" | "s3-compatible" | string;
  bucket?: string;
  prefix?: string;
  endpoint?: string;
  region?: string;
  root?: string;
  presignable: boolean;
  presignRedirect: boolean;
  latencyMs: number;
  error?: string;
  checkedAt?: string;
}

export interface HealthResponse {
  ok: boolean;
  status: string;
  version?: string;
  time?: string;
  storage?: StorageHealthSummary;
}

export interface UpdateCheckResponse {
  currentVersion: string;
  latestVersion: string;
  available: boolean;
  releaseUrl?: string;
  releaseNotes?: string;
  publishedAt?: string;
  checkedAt: string;
  source: string;
  error?: string;
}

export interface CreateProviderInput {
  name: string;
  kind: ProviderKind | string;
  routeKind?: ModelRouteKind;
  scope?: "workspace" | "personal";
  baseUrl?: string;
  wireApi?: ProviderWireApi;
  apiKey?: string;
  headers?: Record<string, string>;
  models?: string[];
  enabled?: boolean;
}

export interface UpdateProviderInput {
  name?: string;
  kind?: ProviderKind | string;
  routeKind?: ModelRouteKind;
  scope?: "workspace" | "personal";
  baseUrl?: string;
  wireApi?: ProviderWireApi;
  apiKey?: string;
  clearApiKey?: boolean;
  headers?: Record<string, string>;
  models?: string[];
  enabled?: boolean;
}

export interface ProbeProviderInput {
  providerId?: string;
  kind?: ProviderKind | string;
  baseUrl?: string;
  wireApi?: ProviderWireApi;
  apiKey?: string;
  /** With providerId: check without the provider's saved key. */
  clearApiKey?: boolean;
  /** Saved values come back masked; send them unchanged to keep them. */
  headers?: Record<string, string>;
}

export interface ProbeProviderResult {
  ok: boolean;
  statusCode?: number;
  latencyMs: number;
  models: string[];
  endpoint?: string;
  message?: string;
  error?: string;
}

export interface RefreshProviderResult {
  ok: boolean;
  providerId: string;
  models: ModelCatalogEntry[];
  modelCount: number;
  provider?: DiscoveredProvider;
  latencyMs?: number;
  disconnected?: boolean;
  error?: string;
}

export interface DisconnectProviderResult {
  ok: boolean;
  providerId: string;
  disconnected: boolean;
}

export interface ReconnectProviderResult {
  ok: boolean;
  providerId: string;
  disconnected: boolean;
  providers?: DiscoveredProvider[];
  models?: ModelCatalogEntry[];
  modelCount?: number;
}

export interface CreateTargetInput {
  nodeId?: string;
  name: string;
  kind: TargetKind;
  defaultCwd?: string;
  ssh?: SSHTargetConfig;
  docker?: DockerTargetConfig;
  env?: Record<string, string>;
  isDefault?: boolean;
}

export interface UpdateTargetInput {
  name?: string;
  defaultCwd?: string;
  ssh?: Partial<SSHTargetConfig>;
  docker?: Partial<DockerTargetConfig>;
  env?: Record<string, string>;
  isDefault?: boolean;
}

export interface CreateProjectInput {
  name: string;
  slug?: string;
  description?: string;
  targetId: string;
  cwd: string;
  repoUrl?: string;
  clone?: boolean;
  defaultBranch?: string;
  defaultHarness?: HarnessId;
  defaultModelKey?: string;
  defaultRouteId?: string;
  setupScript?: string;
  instructions?: string;
  color?: string;
  issuePrefix?: string;
  /**
   * A new, empty folder on a device (`targetId` must be a device): created and git-initialized
   * there, at `~/.ton618/workbench/<name>` unless `cwd` is given (TON-161).
   */
  empty?: boolean;
  /**
   * Several existing folders on `targetId`, in order (TON-194): the first is the primary (the
   * thread working directory, used as `cwd` when it is empty), the rest are extra folders. At
   * most MAX_PROJECT_FOLDERS (422 past it).
   */
  folders?: string[];
}

/** POST /api/projects/{id}/folders: more folders that exist on one machine, in order (TON-194). */
export interface AddProjectFoldersInput {
  targetId: string;
  folders: { path: string; name?: string }[];
}

/** POST /api/projects/{id}/locations: the project also lives on this machine (TON-161). */
export interface AddProjectLocationInput {
  targetId: string;
  /** Folder on that machine; defaults to the workbench clone path for a repository project. */
  path?: string;
  /** Clone the project's repository there when the folder is missing. */
  clone?: boolean;
}

export interface UpdateProjectInput {
  name?: string;
  description?: string;
  targetId?: string;
  cwd?: string;
  defaultBranch?: string;
  defaultHarness?: HarnessId;
  defaultModelKey?: string;
  defaultRouteId?: string;
  setupScript?: string;
  instructions?: string;
  color?: string;
  issuePrefix?: string;
  archived?: boolean;
  /** Sidebar position (lower first). Projects never reorder on activity. */
  sortOrder?: number;
}

export interface CreateBranchInput {
  cwd: string;
  name: string;
  /** Start point; defaults to the current HEAD. */
  base?: string;
}

export interface CreateWorktreeInput {
  cwd: string;
  branch: string;
  /** Start point for a new branch; defaults to the current HEAD. */
  base?: string;
  /** Create `branch` (fails if it exists). Otherwise reuse an existing branch. */
  newBranch?: boolean;
}

export interface DeleteBranchInput {
  cwd: string;
  name: string;
  /** `git branch -D`: delete even when the branch has unmerged commits. */
  force?: boolean;
}

export interface RemoveWorktreeInput {
  cwd: string;
  path: string;
  force?: boolean;
  deleteBranch?: boolean;
}

export interface SetThreadWorktreeInput {
  branch: string;
  base?: string;
  /** Create `branch` first (fails if it exists). */
  newBranch?: boolean;
  /**
   * `worktree`: run the thread in an isolated checkout for `branch` (reused if one exists).
   * `checkout`: switch the thread's current checkout to `branch` in place.
   */
  mode?: ThreadWorktreeMode;
}

export interface GetThreadOptions {
  limitTurns?: number;
  compactAttachments?: boolean;
  /**
   * Also return the top-level `tasks` list. It repeats the task carried by each task
   * block (a large share of a big window), so the web app derives tasks from blocks.
   */
  includeTasks?: boolean;
}

export interface GetThreadHistoryParams {
  beforeTurnIndex: number;
  limit?: number;
  compactAttachments?: boolean;
}

export interface ListThreadsParams {
  projectId?: string;
  targetId?: string;
  status?: ThreadStatus;
  /** true includes archived threads; "only" lists archived threads only. */
  archived?: boolean | "only";
  /**
   * "me" (or a user id): only threads that user created or may edit (TON-161). Never widens
   * visibility: another member's private threads stay hidden.
   */
  participant?: string;
  /** With `participant`: "creator" keeps only threads that user created (the sidebar). */
  participantRole?: "creator";
  captainId?: string;
  isCaptain?: boolean;
  /** Threads automation runs started (TON-168): hidden unless "shown"; "only" lists just them. */
  automations?: "shown" | "only";
  /** One automation's run threads. */
  automationId?: string;
  q?: string;
  limit?: number;
  offset?: number;
}

/** Body of POST /api/threads/{id}/side-threads (TON-163). The harness is always the parent's. */
export interface CreateSideThreadInput {
  message?: string;
  attachments?: TurnAttachment[];
  modelKey?: string;
  routeId?: string;
  effort?: EffortLevel;
}

export interface CreateThreadInput {
  projectId?: string;
  targetId?: string;
  /** Run on this cloud machine (woken on send when asleep). */
  machineId?: string;
  /** "cloud" runs the thread in a cloud sandbox (TON-203); "target" on targetId. */
  runOn?: "cloud" | "target";
  /** Explicit opt-in (TON-213): upload local folder / git overlay on first cloud turn. */
  carryLocal?: boolean;
  /** Size id from the Cloud size ladder (GET /api/cloud); default: the project's or "large". */
  cloudSize?: string;
  /** @deprecated cloud machines (operator-only). */
  machineSize?: string;
  machineProvider?: string;
  visibility?: "workspace" | "private";
  cwd?: string;
  branch?: string;
  baseBranch?: string;
  createWorktree?: boolean;
  issueId?: string;
  /** Link the new crew thread to this step of its captain's flow (FL-n + step key). */
  flowId?: string;
  flowStep?: string;
  /** The outcome (OC-n) this crew works for when it is not on the plan flow (TON-185). */
  outcomeId?: string;
  title?: string;
  harness?: HarnessId;
  modelKey?: string;
  routeId?: string;
  effort?: EffortLevel;
  fastMode?: boolean;
  planMode?: boolean;
  permissionMode?: PermissionMode;
  isCaptain?: boolean;
  captainId?: string;
  captainDescription?: string;
  initialMessage?: string;
  attachments?: TurnAttachment[];
}

export interface UpdateThreadInput {
  title?: string;
  /** General access; the creator and workspace owners/admins only. */
  visibility?: "workspace" | "private";
  /** Replaces the thread's editors (workspace member ids); the creator and owners/admins only. */
  editorUserIds?: string[];
  harness?: HarnessId;
  modelKey?: string;
  routeId?: string;
  effort?: EffortLevel;
  fastMode?: boolean;
  planMode?: boolean;
  permissionMode?: PermissionMode;
  isCaptain?: boolean;
  captainId?: string;
  captainDescription?: string;
  pinned?: boolean;
  archived?: boolean;
  /** Re-point the thread. Validated on the server (must exist on the target). */
  cwd?: string;
  branch?: string;
  /** Linked worktree the thread runs in; "" clears it. */
  worktreePath?: string;
  /** Switch runtime to a target (local / SSH host) or a cloud machine. */
  targetId?: string;
  machineId?: string;
  /** "Continue in cloud" (TON-203): the next turn runs in a cloud sandbox. Refused while a turn is live. */
  runOn?: "cloud";
  /** Explicit handoff toggle (TON-213): carry local folder / git commits & edits into Cloud. */
  carryLocal?: boolean;
}

export interface SendTurnInput {
  message: string;
  attachments?: TurnAttachment[];
  harness?: HarnessId;
  modelKey?: string;
  routeId?: string;
  effort?: EffortLevel;
  fastMode?: boolean;
  planMode?: boolean;
  permissionMode?: PermissionMode;
  /** Sent as a command (TON-176); the message text stays what the harness reads. */
  intent?: TurnIntent;
}

/** Response returned by `POST /api/attachments/upload`. */
export interface UploadedAttachmentResponse {
  id: string;
  blobId: string;
  kind: "image" | "file";
  name: string;
  mimeType: string;
  size: number;
  url?: string;
  sha256?: string;
}

export interface UploadAttachmentOptions {
  name?: string;
  kind?: "image" | "file";
  mimeType?: string;
  onProgress?: (fraction: number) => void;
  signal?: AbortSignal;
  /** Injectable XHR factory for unit tests. */
  createXHR?: () => XMLHttpRequest;
}

/**
 * POST /threads/{id}/turns answered with 202 when a live turn on the thread accepted the
 * message as a steer (e.g. Claude waiting on background subagents) instead of starting a turn.
 */
export interface SteeredTurnResponse extends SteerReceipt {
  steered: true;
}

/** Either the newly started turn, or a steer receipt when the message joined a live turn. */
export type SendTurnResult = TurnRecord | SteeredTurnResponse | QueuedSendResponse;

/**
 * A send to a workstream while another member's turn runs (TON-228): the message waits on the
 * server, visible to every member, and is sent when that turn ends.
 */
export function isQueuedSendResponse(res: SendTurnResult | undefined): res is QueuedSendResponse {
  return Boolean(res && (res as QueuedSendResponse).queued && typeof (res as QueuedSendResponse).queued.id === "string");
}

/** Body of POST /api/threads/{id}/messages (agent-to-thread message). */
export interface TellThreadInput {
  message: string;
  attachments?: TurnAttachment[];
}

export function isSteeredTurnResponse(
  res: SendTurnResult | undefined,
): res is SteeredTurnResponse {
  return Boolean(res && (res as SteeredTurnResponse).steered === true);
}

export interface EditTurnInput {
  message: string;
  attachments?: TurnAttachment[];
  harness?: HarnessId;
  modelKey?: string;
  routeId?: string;
  effort?: EffortLevel;
  fastMode?: boolean;
  planMode?: boolean;
  permissionMode?: PermissionMode;
  /** Keeps an edited command a command (TON-176). */
  intent?: TurnIntent;
}

export interface DecidePlanInput {
  decision: PlanDecision;
  markdown?: string;
  feedback?: string;
  permissionMode?: PermissionMode;
}

export interface AnswerQuestionInput {
  answers?: QuestionAnswers;
  skipped?: boolean;
}

export interface CreateMcpServerInput {
  projectId?: string;
  name: string;
  transport: MCPTransport;
  scope?: MCPServerScope;
  command?: string;
  args?: string[];
  env?: Record<string, string>;
  url?: string;
  headers?: Record<string, string>;
  enabled?: boolean;
}

export interface ListMachinesParams {
  projectId?: string;
}

export interface UpdateMachineInput {
  name?: string;
  /** Applies on the next boot. */
  size?: string;
}

export interface ApprovePairingInput {
  name: string;
  access: PairedDevice["access"];
}

export interface UpdateDeviceInput {
  name?: string;
  access?: PairedDevice["access"];
}

/** `POST /api/devices/setup-keys`: a single-use key for `ton618-daemon pair --key`. */
export interface DeviceSetupKey {
  key: string;
  access: PairedDevice["access"];
  expiresAt: string;
  /** URL devices reach the server at (its public URL, else the request origin). */
  serverUrl: string;
}

/** POST /api/environments/{id}/prebuilds (`test` builds don't become current). */
export interface StartPrebuildInput {
  test?: boolean;
}

/** GET /api/billing/ledger */
export interface ListLedgerParams {
  limit?: number;
  before?: string | number;
}

/** GET /api/billing/usage */
export interface BillingUsageParams {
  from?: string;
  to?: string;
  groupBy?: BillingUsageReport["groupBy"];
}

/** POST /api/grants/check */
export interface CheckGrantInput {
  connector: ConnectorId;
  resource: string;
  action: GrantAction;
  principalType: PermissionGrant["principalType"];
  principalId?: string;
}

export interface GrantCheckResult {
  allowed: boolean;
  reason: string;
}

export type AdminRange = "24h" | "7d" | "30d";

/** GET /api/admin/events */
export interface ListAdminEventsParams {
  type?: string;
  machineId?: string;
  threadId?: string;
  severity?: TelemetryEvent["severity"];
  limit?: number;
  before?: string;
}

/** GET /api/admin/runs */
export interface ListAdminRunsParams {
  status?: string;
  limit?: number;
  before?: string;
}

/** GET /api/admin/gateway */
export interface ListGatewayRequestsParams {
  limit?: number;
  before?: string;
  apiKeyId?: string;
}

/** GET /api/admin/audit */
export interface ListAuditLogParams {
  limit?: number;
  before?: string;
  action?: string;
}

/** Range for machine metric series. */
export type MachineMetricsRange = "1h" | "24h";

/**
 * Cursor pages: `before` is the cursor of the last row already shown. Ledger and audit rows
 * page by numeric `id`; telemetry rows (events, runs, gateway) page by RFC3339 time.
 */
export interface CursorPageQuery {
  limit?: number;
  before?: string;
}

export interface BillingUsageQuery {
  /** RFC3339; defaults to the current billing period on the server. */
  from?: string;
  to?: string;
  groupBy?: BillingUsageReport["groupBy"];
}

export interface UsageSummaryQuery {
  /** RFC3339; defaults to the current billing period start on the server. */
  from?: string;
  to?: string;
  source?: UsageSummarySource;
  /** Defaults to hour for ranges of 2 days or less, day otherwise. */
  bucket?: UsageSummaryBucket;
  /** IANA time zone for bucket boundaries (local hours and days). */
  tz?: string;
}

export interface AdminEventsQuery extends CursorPageQuery {
  type?: string;
  machineId?: string;
  threadId?: string;
  severity?: TelemetryEvent["severity"];
}

export interface AdminRunsQuery extends CursorPageQuery {
  status?: string;
}

export interface GatewayRequestsQuery extends CursorPageQuery {
  apiKeyId?: string;
}

export interface AuditLogQuery extends CursorPageQuery {
  action?: string;
}

export interface CheckGrantResult {
  allowed: boolean;
  reason: string;
}

export interface VerifyEmailOtpInput {
  email: string;
  code: string;
  desktopNonce?: string;
  return?: string;
}

/** POST /api/auth/password/login (TON618_PASSWORD_SIGNIN servers only, testing). */
export interface PasswordLoginInput {
  /** Username or email. */
  username: string;
  password: string;
  desktopNonce?: string;
  return?: string;
}

export interface ChangePasswordInput {
  currentPassword: string;
  newPassword: string;
}

export interface ApproveCliAuthInput {
  state: string;
  callbackUrl: string;
}

export interface CreateWorkspaceInput {
  name: string;
  kind?: "personal" | "team";
  defaultThreadVisibility?: "workspace" | "private";
  allowPrivateThreads?: boolean;
}

export interface TurnReaction {
  turnId: string; threadId: string; messageKey: string; userId: string; userName?: string; emoji: string; createdAt: string; updatedAt: string;
}

export interface TurnReactionsResponse {
  reactions: TurnReaction[]; viewerEmoji?: string; viewerEmojis?: string[];
}

export type UpdateWorkspaceInput = Partial<{
  name: string;
  kind: "personal" | "team";
  defaultThreadVisibility: "workspace" | "private";
  allowPrivateThreads: boolean;
  creditsFallback: "ask_before_credits" | "auto_credits" | "block";
}>;

export interface CreateWorkspaceInvitationInput {
  email: string;
  role?: "admin" | "member";
}

export interface CreateWorkspaceInviteLinkInput {
  role?: "admin" | "member";
  /** 1–30, default 7. */
  expiresInDays?: number;
  /** Unset or 0 = no limit. */
  maxUses?: number;
}

export interface ImportWorkspaceSkillsInput {
  scope: "workspace" | "personal";
  skills: LocalSkillCandidate[];
}

export type UpdateWorkspaceSkillInput = Partial<{
  enabled: boolean;
  scope: "workspace" | "personal";
  description: string;
  content: string;
}>;

export interface ImportMCPServersInput {
  scope: "workspace" | "personal";
  servers: LocalMCPCandidate[];
}

export interface CheckoutCreditsInput {
  amountMicros: number;
  returnUrl?: string;
}

export interface CheckoutPlanInput {
  planId: BillingPlan["id"];
  interval?: "monthly" | "annual";
  returnUrl?: string;
}

/**
 * Legacy author hint for POST /api/issues/{id}/comments. Current servers ignore it and attribute
 * the comment to the authenticated caller (TON-125): a turn token or the acting-thread header
 * makes it the agent thread's, anything else the signed-in person's. Only older servers read it.
 */
export interface IssueCommentAuthor {
  kind?: string;
  id?: string;
  name?: string;
}

export interface ImportGitHubIssuesInput {
  projectId: string;
  captainId?: string;
  numbers?: number[];
  state?: string;
}

export interface Ton618ApiClientOptions {
  baseUrl: string;
  fetch?: typeof globalThis.fetch;
  headers?: Record<string, string>;
  getAuthToken?: () => string | null | undefined;
}

/**
 * Only inline `data:` URLs carry image bytes. A `blob:` URL (the composer's local preview) or a
 * server attachment URL (`/api/attachments/{id}`, `/api/threads/{id}/attachments/{attId}`, also
 * absolute) is a reference the server must resolve, never base64 (TON-87).
 */
export function isInlineAttachmentData(dataUrl: string | undefined | null): boolean {
  return typeof dataUrl === "string" && dataUrl.trim().startsWith("data:");
}

const ATTACHMENT_URL_RE =
  /\/api\/(?:attachments\/([^/?#]+)|threads\/[^/?#]+\/attachments\/[^/?#]+)(?:[?#].*)?$/;

/** The uploaded blob id an `/api/attachments/{id}` URL carries, if any. */
export function blobIdFromAttachmentUrl(dataUrl: string | undefined | null): string | undefined {
  if (typeof dataUrl !== "string") return undefined;
  const m = ATTACHMENT_URL_RE.exec(dataUrl.trim());
  if (!m || !m[1] || m[1] === "upload") return undefined;
  try {
    return decodeURIComponent(m[1]);
  } catch {
    return m[1];
  }
}

/**
 * Wire form of outgoing attachments: uploaded attachments travel as `blobId` only, and a
 * `blob:` or `/api/...` URL is never sent as `dataUrl` (the server would try to decode it as
 * base64). A compact `/api/threads/{id}/attachments/{attId}` URL is dropped and the attachment
 * keeps its `id`, which the server resolves within the thread. Inline `data:` URLs (CLI, older
 * clients, offline fallback) pass through unchanged.
 */
export function toWireAttachments(
  attachments: readonly TurnAttachment[] | undefined,
): TurnAttachment[] | undefined {
  if (!attachments) return undefined;
  return attachments.map((att) => {
    const dataUrl = att.dataUrl;
    if (dataUrl === undefined || isInlineAttachmentData(dataUrl)) return att;
    const { dataUrl: _dropped, ...rest } = att;
    const blobId = att.blobId || blobIdFromAttachmentUrl(dataUrl);
    return blobId ? { ...rest, blobId } : rest;
  });
}

export class Ton618ApiError extends Error {
  readonly status: number;
  readonly code: string;
  readonly details?: unknown;
  /** Seconds the server asked us to wait before retrying (Retry-After on a 429/503). */
  readonly retryAfterSeconds?: number;

  constructor(
    message: string,
    options: { status: number; code?: string; details?: unknown; retryAfterSeconds?: number },
  ) {
    super(message);
    this.name = "Ton618ApiError";
    this.status = options.status;
    this.code = options.code ?? `http_${options.status}`;
    this.details = options.details;
    this.retryAfterSeconds = options.retryAfterSeconds;
  }
}

/** A Retry-After header (delta-seconds or an HTTP date) as whole seconds from now. */
export function parseRetryAfterSeconds(value: string | null | undefined): number | undefined {
  const trimmed = value?.trim();
  if (!trimmed) return undefined;
  if (/^\d+(\.\d+)?$/.test(trimmed)) return Math.ceil(Number(trimmed));
  const at = Date.parse(trimmed);
  if (Number.isFinite(at)) return Math.max(0, Math.ceil((at - Date.now()) / 1000));
  return undefined;
}

/** At most this much of a non-JSON body is kept on an error, enough to see what answered. */
const ERROR_BODY_SNIPPET = 512;

interface RequestOptions {
  method?: "GET" | "HEAD" | "POST" | "PUT" | "PATCH" | "DELETE";
  body?: unknown;
  query?: Record<string, string | number | boolean | undefined | null>;
  signal?: AbortSignal;
  /** Extra request headers (e.g. Idempotency-Key). */
  headers?: Record<string, string>;
  /** Internal: this is the one retry after a csrf_rejected (never retried again). */
  csrfRetried?: boolean;
}

function normalizeBaseUrl(baseUrl: string): string {
  return baseUrl.replace(/\/+$/, "");
}

function enc(segment: string): string {
  return encodeURIComponent(segment);
}

function asArray<T>(value: unknown): T[] {
  if (Array.isArray(value)) {
    return value as T[];
  }
  if (
    value !== null &&
    typeof value === "object" &&
    "items" in value &&
    Array.isArray((value as { items: unknown }).items)
  ) {
    return (value as { items: T[] }).items;
  }
  return [];
}

/** `POST /api/devices/pairings/{id}/approve` response. */
export interface ApprovedPairing {
  pairing: DevicePairing;
  device: PairedDevice;
}

export class Ton618ApiClient {
  readonly baseUrl: string;
  private readonly fetchImpl: typeof globalThis.fetch;
  private readonly defaultHeaders: Record<string, string>;
  private readonly getAuthToken?: () => string | null | undefined;

  constructor(options: Ton618ApiClientOptions) {
    this.baseUrl = normalizeBaseUrl(options.baseUrl);
    this.fetchImpl = options.fetch ?? globalThis.fetch.bind(globalThis);
    this.defaultHeaders = options.headers ?? {};
    this.getAuthToken = options.getAuthToken;
  }

  private buildUrl(
    path: string,
    query?: Record<string, string | number | boolean | undefined | null>,
  ): string {
    const normalizedPath = path.startsWith("/") ? path : `/${path}`;
    const url = `${this.baseUrl}${normalizedPath}`;
    if (!query) {
      return url;
    }
    const params = new URLSearchParams();
    for (const [key, value] of Object.entries(query)) {
      if (value !== undefined && value !== null && value !== "") {
        params.set(key, String(value));
      }
    }
    const qs = params.toString();
    return qs ? `${url}?${qs}` : url;
  }

  /** GET a binary endpoint with the usual auth headers; throws Ton618ApiError on failure. */
  private async requestRaw(path: string): Promise<Response> {
    const headers: Record<string, string> = { ...this.defaultHeaders };
    const token = this.getAuthToken?.();
    if (token) headers.Authorization = `Bearer ${token}`;
    const activeWorkspaceId = getActiveWorkspaceId();
    if (activeWorkspaceId) headers["X-Workspace-ID"] = activeWorkspaceId;
    const response = await this.fetchImpl(this.buildUrl(path), { method: "GET", headers });
    if (!response.ok) {
      let message = `GET ${path} failed with status ${response.status}`;
      let code: string | undefined;
      try {
        const parsed = JSON.parse(await response.text()) as Record<string, unknown>;
        if (typeof parsed.message === "string") message = parsed.message;
        else if (typeof parsed.error === "string") message = parsed.error;
        if (typeof parsed.code === "string") code = parsed.code;
      } catch {
        // not JSON
      }
      throw new Ton618ApiError(message, { status: response.status, code });
    }
    return response;
  }

  private async request<T>(path: string, options: RequestOptions = {}): Promise<T> {
    const method = options.method ?? "GET";
    const headers: Record<string, string> = {
      Accept: "application/json",
      ...this.defaultHeaders,
      ...options.headers,
    };

    const token = this.getAuthToken?.();
    if (token) {
      headers.Authorization = `Bearer ${token}`;
    }

    const activeWorkspaceId = getActiveWorkspaceId();
    if (activeWorkspaceId) {
      headers["X-Workspace-ID"] = activeWorkspaceId;
    }

    if (method !== "GET" && method !== "HEAD") {
      const csrfToken = getCsrfToken();
      if (csrfToken) {
        headers["X-Ton618-CSRF"] = csrfToken;
      }
    }

    let bodyStr: string | undefined;
    if (method !== "GET" && method !== "HEAD") {
      // Every mutation is JSON, even bodiless ones (POST /codex/device, DELETE …): the server's
      // CSRF guard refuses browser mutations without a JSON Content-Type, and proxies such as
      // the Cloudflare tunnel can make an empty body look like a typeless one.
      headers["Content-Type"] = "application/json";
    }
    if (options.body !== undefined) {
      headers["Content-Type"] = "application/json";
      bodyStr = JSON.stringify(options.body);
    }

    const startedAt = Date.now();
    let response: Response;
    try {
      response = await this.fetchImpl(this.buildUrl(path, options.query), {
        method,
        headers,
        body: bodyStr,
        signal: options.signal,
      });
    } catch (error) {
      notifyApiRequestListeners({
        method,
        path,
        status: null,
        failure: options.signal?.aborted ? "aborted" : "network",
        startedAt,
        durationMs: Date.now() - startedAt,
      });
      throw error;
    }
    notifyApiRequestListeners({
      method,
      path,
      status: response.status,
      startedAt,
      durationMs: Date.now() - startedAt,
      mockSession: response.headers?.get?.("X-Ton618-Mock-Session") === "1",
    });

    if (!response.ok) {
      let code: string | undefined;
      let message = `${method} ${path} failed with status ${response.status}`;
      let details: unknown;
      let retryAfterSeconds = parseRetryAfterSeconds(response.headers?.get?.("Retry-After"));
      let text = "";
      try {
        text = await response.text();
      } catch {
        // Body unreadable; keep the status message.
      }
      if (text) {
        let parsed: Record<string, unknown> | undefined;
        try {
          parsed = JSON.parse(text) as Record<string, unknown>;
        } catch {
          // A proxy's plain-text 502/504 or an HTML error page: keep a snippet so the failure
          // can be diagnosed instead of dropping it (TON-38).
          details = text.trim().slice(0, ERROR_BODY_SNIPPET) || undefined;
        }
        if (parsed && typeof parsed === "object") {
          details = parsed;
          if (typeof parsed.code === "string") {
            code = parsed.code;
          }
          if (typeof parsed.error === "string") {
            message = parsed.error;
          } else if (typeof parsed.message === "string") {
            message = parsed.message;
          }
          const fromBody = parsed.retryAfterSeconds;
          if (retryAfterSeconds === undefined && typeof fromBody === "number" && Number.isFinite(fromBody) && fromBody >= 0) {
            retryAfterSeconds = Math.ceil(fromBody);
          }
        }
      }
      // The session's CSRF token is stale (a deploy that changed the CSRF key, or a rotated
      // session): fetch a fresh one from /api/auth/me and retry the mutation once (TON-118).
      if (
        response.status === 403 &&
        code === "csrf_rejected" &&
        method !== "GET" &&
        method !== "HEAD" &&
        !options.csrfRetried &&
        (await this.refreshCsrfToken(options.signal))
      ) {
        return this.request<T>(path, { ...options, csrfRetried: true });
      }
      throw new Ton618ApiError(message, {
        status: response.status,
        code,
        details,
        retryAfterSeconds,
      });
    }

    if (response.status === 204) {
      return undefined as T;
    }

    const text = await response.text();
    if (!text) {
      return undefined as T;
    }
    try {
      return JSON.parse(text) as T;
    } catch {
      // A 2xx that isn't JSON (an HTML fallback page behind a proxy) used to escape as a raw
      // SyntaxError, past every `instanceof Ton618ApiError` handler (TON-38).
      throw new Ton618ApiError(`${method} ${path} returned a non-JSON response (status ${response.status})`, {
        status: response.status,
        code: "invalid_json",
        details: text.trim().slice(0, ERROR_BODY_SNIPPET),
      });
    }
  }

  /**
   * Re-read the session's CSRF token from /api/auth/me into the workspace store. True when a
   * different token was stored (worth retrying a refused mutation with it).
   */
  private async refreshCsrfToken(signal?: AbortSignal): Promise<boolean> {
    const before = getCsrfToken();
    try {
      const me = await this.request<AuthMe>("/api/auth/me", { signal });
      const next = me?.csrfToken?.trim();
      if (!next || next === before) return false;
      useWorkspaceStore.getState().setCsrfToken(next);
      return true;
    } catch {
      return false;
    }
  }

  // Health & Bootstrap
  health(signal?: AbortSignal): Promise<HealthResponse> {
    return this.request<HealthResponse>("/api/health", { signal });
  }

  bootstrap(signal?: AbortSignal): Promise<BootstrapResponse> {
    return this.request<BootstrapResponse>("/api/bootstrap", { signal });
  }

  // Updates
  getUpdates(signal?: AbortSignal): Promise<UpdateCheckResponse> {
    return this.request<UpdateCheckResponse>("/api/updates", { signal });
  }

  checkUpdates(signal?: AbortSignal): Promise<UpdateCheckResponse> {
    return this.request<UpdateCheckResponse>("/api/updates/check", {
      method: "POST",
      signal,
    });
  }

  // Nodes
  async listNodes(signal?: AbortSignal): Promise<NodeInfo[]> {
    const data = await this.request<unknown>("/api/nodes", { signal });
    return asArray<NodeInfo>(data);
  }

  // Providers
  async listProviders(signal?: AbortSignal): Promise<ProviderConfig[]> {
    const data = await this.request<unknown>("/api/providers", { signal });
    return asArray<ProviderConfig>(data);
  }

  createProvider(input: CreateProviderInput): Promise<ProviderConfig> {
    return this.request<ProviderConfig>("/api/providers", {
      method: "POST",
      body: input,
    });
  }

  updateProvider(
    id: string,
    input: UpdateProviderInput,
  ): Promise<ProviderConfig> {
    return this.request<ProviderConfig>(`/api/providers/${enc(id)}`, {
      method: "PATCH",
      body: input,
    });
  }

  probeProvider(input: ProbeProviderInput): Promise<ProbeProviderResult> {
    return this.request<ProbeProviderResult>("/api/providers/probe", {
      method: "POST",
      body: input,
    });
  }

  deleteProvider(id: string): Promise<void> {
    return this.request<void>(`/api/providers/${enc(id)}`, {
      method: "DELETE",
    });
  }

  async discoverProviders(nodeId?: string): Promise<DiscoveredProvider[]> {
    const data = await this.request<unknown>("/api/providers/discover", {
      method: "POST",
      body: nodeId ? { nodeId } : {},
    });
    return asArray<DiscoveredProvider>(data);
  }

  refreshProvider(
    id: string,
    opts?: { nodeId?: string; targetId?: string },
  ): Promise<RefreshProviderResult> {
    return this.request<RefreshProviderResult>(
      `/api/providers/${enc(id)}/refresh`,
      {
        method: "POST",
        body: opts ?? {},
      },
    );
  }

  disconnectProvider(id: string): Promise<DisconnectProviderResult> {
    return this.request<DisconnectProviderResult>(
      `/api/providers/${enc(id)}/disconnect`,
      {
        method: "POST",
        body: {},
      },
    );
  }

  reconnectProvider(id: string): Promise<ReconnectProviderResult> {
    return this.request<ReconnectProviderResult>(
      `/api/providers/${enc(id)}/reconnect`,
      {
        method: "POST",
        body: {},
      },
    );
  }

  // Execution Targets
  async listTargets(signal?: AbortSignal): Promise<ExecutionTarget[]> {
    const data = await this.request<unknown>("/api/targets", { signal });
    return asArray<ExecutionTarget>(data);
  }

  createTarget(input: CreateTargetInput): Promise<ExecutionTarget> {
    return this.request<ExecutionTarget>("/api/targets", {
      method: "POST",
      body: input,
    });
  }

  updateTarget(id: string, patch: UpdateTargetInput): Promise<ExecutionTarget> {
    return this.request<ExecutionTarget>(`/api/targets/${enc(id)}`, {
      method: "PATCH",
      body: patch,
    });
  }

  deleteTarget(id: string): Promise<void> {
    return this.request<void>(`/api/targets/${enc(id)}`, {
      method: "DELETE",
    });
  }

  probeTarget(id: string): Promise<ExecutionTarget> {
    return this.request<ExecutionTarget>(`/api/targets/${enc(id)}/probe`, {
      method: "POST",
    });
  }

  async discoverDockerContainers(
    nodeId?: string,
    signal?: AbortSignal,
  ): Promise<DockerContainerInfo[]> {
    const data = await this.request<unknown>("/api/targets/discover/docker", {
      query: { nodeId },
      signal,
    });
    return asArray<DockerContainerInfo>(data);
  }

  dockerAction(id: string, action: DockerAction): Promise<ExecutionTarget | void> {
    return this.request<ExecutionTarget | void>(
      `/api/targets/${enc(id)}/docker`,
      {
        method: "POST",
        body: { action },
      },
    );
  }

  async listTargetFiles(
    id: string,
    cwd: string,
    query?: string,
    signal?: AbortSignal,
    limit?: number,
  ): Promise<TargetFileEntry[]> {
    const data = await this.request<unknown>(`/api/targets/${enc(id)}/files`, {
      query: { cwd, q: query, limit },
      signal,
    });
    return asArray<TargetFileEntry>(data);
  }

  async listProjectFiles(id: string, query?: string, signal?: AbortSignal): Promise<TargetFileEntry[]> {
    const data = await this.request<unknown>(`/api/projects/${enc(id)}/files`, { query: { q: query }, signal });
    return asArray<TargetFileEntry>(data);
  }

  getTargetFile(
    id: string,
    cwd: string,
    filePath: string,
    signal?: AbortSignal,
  ): Promise<ProjectFileContent> {
    return this.request<ProjectFileContent>(`/api/targets/${enc(id)}/file`, {
      query: { cwd, path: filePath },
      signal,
    });
  }

  async listTargetSkills(
    id: string,
    cwd?: string,
    harness?: HarnessId,
    signal?: AbortSignal,
  ): Promise<SkillEntry[]> {
    const data = await this.request<unknown>(`/api/targets/${enc(id)}/skills`, {
      query: { cwd, harness },
      signal,
    });
    return asArray<SkillEntry>(data);
  }

  getTargetGit(
    id: string,
    cwd: string,
    signal?: AbortSignal,
  ): Promise<GitStatusAndDiff> {
    return this.request<GitStatusAndDiff>(`/api/targets/${enc(id)}/git`, {
      query: { cwd },
      signal,
    });
  }

  async listTargetDirs(
    targetId: string,
    query?: string,
    limit?: number,
    signal?: AbortSignal,
  ): Promise<DirEntry[]> {
    const data = await this.request<unknown>(
      `/api/targets/${enc(targetId)}/dirs`,
      {
        query: { q: query, limit },
        signal,
      },
    );
    return asArray<DirEntry>(data);
  }

  listTargetBranches(
    targetId: string,
    cwd: string,
    signal?: AbortSignal,
  ): Promise<BranchList> {
    return this.request<BranchList>(`/api/targets/${enc(targetId)}/branches`, {
      query: { cwd },
      signal,
    });
  }

  enableTargetBypassPermissions(
    targetId: string,
    cwd?: string,
  ): Promise<EnableBypassPermissionsResult> {
    return this.request<EnableBypassPermissionsResult>(
      `/api/targets/${enc(targetId)}/enable-bypass-permissions`,
      {
        method: "POST",
        body: cwd ? { cwd } : {},
      },
    );
  }

  getTargetHead(
    targetId: string,
    cwd: string,
    signal?: AbortSignal,
  ): Promise<GitHeadInfo> {
    return this.request<GitHeadInfo>(`/api/targets/${enc(targetId)}/head`, {
      query: { cwd },
      signal,
    });
  }

  listTargetWorktrees(
    targetId: string,
    cwd: string,
    signal?: AbortSignal,
  ): Promise<WorktreeList> {
    return this.request<WorktreeList>(
      `/api/targets/${enc(targetId)}/worktrees`,
      { query: { cwd }, signal },
    );
  }

  createTargetBranch(
    targetId: string,
    input: CreateBranchInput,
  ): Promise<GitHeadInfo> {
    return this.request<GitHeadInfo>(`/api/targets/${enc(targetId)}/branches`, {
      method: "POST",
      body: input,
    });
  }

  createTargetWorktree(
    targetId: string,
    input: CreateWorktreeInput,
  ): Promise<WorktreeInfo> {
    return this.request<WorktreeInfo>(
      `/api/targets/${enc(targetId)}/worktrees`,
      { method: "POST", body: input },
    );
  }

  deleteTargetBranch(targetId: string, input: DeleteBranchInput): Promise<void> {
    return this.request<void>(`/api/targets/${enc(targetId)}/branches`, {
      method: "DELETE",
      body: input,
    });
  }

  removeTargetWorktree(
    targetId: string,
    input: RemoveWorktreeInput,
  ): Promise<void> {
    return this.request<void>(`/api/targets/${enc(targetId)}/worktrees`, {
      method: "DELETE",
      body: input,
    });
  }

  // GitHub
  getGitHubStatus(signal?: AbortSignal): Promise<GitHubStatus> {
    return this.request<GitHubStatus>("/api/github/status", { signal });
  }

  async listGitHubRepos(
    query?: string,
    limit?: number,
    signal?: AbortSignal,
  ): Promise<GitHubRepo[]> {
    const data = await this.request<unknown>("/api/github/repos", {
      query: { q: query, limit },
      signal,
    });
    return asArray<GitHubRepo>(data);
  }

  /** Opens a pull request server-side through the ton618 GitHub App (no gh CLI). */
  createGitHubPull(input: CreateGitHubPullInput): Promise<CreateGitHubPullResult> {
    return this.request<CreateGitHubPullResult>("/api/github/pulls", { method: "POST", body: input });
  }

  mergeGitHubPull(
    number: number,
    input: { repo?: string; threadId?: string; projectId?: string; method?: "squash" | "merge" | "rebase" },
  ): Promise<{ merged: boolean; sha: string; repo: string; number: number }> {
    return this.request(`/api/github/pulls/${number}/merge`, { method: "POST", body: input });
  }

  updateGitHubPullBase(
    number: number,
    input: { repo?: string; threadId?: string; projectId?: string; base: string },
  ): Promise<{ pullRequest: GitHubAppPull; repo: string }> {
    return this.request(`/api/github/pulls/${number}`, { method: "PATCH", body: input });
  }

  listGitHubBranches(
    owner: string,
    repo: string,
    signal?: AbortSignal,
  ): Promise<BranchList> {
    return this.request<BranchList>(
      `/api/github/repos/${enc(owner)}/${enc(repo)}/branches`,
      { signal },
    );
  }

  // Models & Quotas
  async listModels(signal?: AbortSignal): Promise<ModelCatalogEntry[]> {
    const data = await this.request<unknown>("/api/models", { signal });
    return asArray<ModelCatalogEntry>(data);
  }

  async listQuotas(signal?: AbortSignal): Promise<QuotaStatus[]> {
    const data = await this.request<unknown>("/api/quotas", { signal });
    return asArray<QuotaStatus>(data);
  }

  async probeQuotas(targetId?: string): Promise<QuotaStatus[]> {
    const data = await this.request<unknown>("/api/quotas/probe", {
      method: "POST",
      body: targetId ? { targetId } : {},
    });
    return asArray<QuotaStatus>(data);
  }

  // Projects
  async listProjects(signal?: AbortSignal): Promise<Project[]> {
    const data = await this.request<unknown>("/api/projects", { signal });
    return asArray<Project>(data);
  }

  getProject(id: string, signal?: AbortSignal): Promise<Project> {
    return this.request<Project>(`/api/projects/${enc(id)}`, { signal });
  }

  getProjectOverview(
    id: string,
    opts?: { commitLimit?: number; summaryOnly?: boolean },
    signal?: AbortSignal,
  ): Promise<ProjectOverview> {
    return this.request<ProjectOverview>(
      `/api/projects/${enc(id)}/overview`,
      {
        query: {
          commitLimit: opts?.commitLimit,
          summaryOnly: opts?.summaryOnly ? "true" : undefined,
        },
        signal,
      },
    );
  }

  getProjectFile(
    id: string,
    filePath: string,
    signal?: AbortSignal,
  ): Promise<ProjectFileContent> {
    return this.request<ProjectFileContent>(`/api/projects/${enc(id)}/file`, {
      query: { path: filePath },
      signal,
    });
  }

  createProject(input: CreateProjectInput): Promise<Project> {
    return this.request<Project>("/api/projects", {
      method: "POST",
      body: input,
    });
  }

  updateProject(id: string, patch: UpdateProjectInput): Promise<Project> {
    return this.request<Project>(`/api/projects/${enc(id)}`, {
      method: "PATCH",
      body: patch,
    });
  }

  addProjectLocation(projectId: string, input: AddProjectLocationInput): Promise<Project> {
    return this.request<Project>(`/api/projects/${enc(projectId)}/locations`, {
      method: "POST",
      body: input,
    });
  }

  removeProjectLocation(projectId: string, targetId: string): Promise<Project> {
    return this.request<Project>(
      `/api/projects/${enc(projectId)}/locations/${enc(targetId)}`,
      { method: "DELETE" },
    );
  }

  addProjectFolders(projectId: string, input: AddProjectFoldersInput): Promise<Project> {
    return this.request<Project>(`/api/projects/${enc(projectId)}/folders`, {
      method: "POST",
      body: input,
    });
  }

  removeProjectFolder(projectId: string, folderId: string): Promise<Project> {
    return this.request<Project>(`/api/projects/${enc(projectId)}/folders/${enc(folderId)}`, {
      method: "DELETE",
    });
  }

  setPrimaryProjectFolder(projectId: string, folderId: string, targetId?: string): Promise<Project> {
    return this.request<Project>(`/api/projects/${enc(projectId)}/folders/${enc(folderId)}/primary`, {
      method: "POST",
      body: targetId ? { targetId } : {},
    });
  }

  putProjectFolderPath(projectId: string, folderId: string, targetId: string, path: string): Promise<Project> {
    return this.request<Project>(
      `/api/projects/${enc(projectId)}/folders/${enc(folderId)}/paths/${enc(targetId)}`,
      { method: "PUT", body: { path } },
    );
  }

  deleteProjectFolderPath(projectId: string, folderId: string, targetId: string): Promise<Project> {
    return this.request<Project>(
      `/api/projects/${enc(projectId)}/folders/${enc(folderId)}/paths/${enc(targetId)}`,
      { method: "DELETE" },
    );
  }

  deleteProject(id: string): Promise<void> {
    return this.request<void>(`/api/projects/${enc(id)}`, {
      method: "DELETE",
    });
  }

  // Threads
  async listThreads(
    params?: ListThreadsParams,
    signal?: AbortSignal,
  ): Promise<Thread[]> {
    const data = await this.request<unknown>("/api/threads", {
      query: params
        ? {
            projectId: params.projectId,
            targetId: params.targetId,
            status: params.status,
            archived: params.archived,
            participant: params.participant,
            role: params.participantRole,
            captainId: params.captainId,
            isCaptain: params.isCaptain,
            automations: params.automations,
            automationId: params.automationId,
            q: params.q,
            limit: params.limit,
            offset: params.offset,
          }
        : undefined,
      signal,
    });
    return asArray<Thread>(data);
  }

  createThread(input: CreateThreadInput): Promise<Thread> {
    return this.request<Thread>("/api/threads", {
      method: "POST",
      body: input.attachments
        ? { ...input, attachments: toWireAttachments(input.attachments) }
        : input,
    });
  }

  /** Side threads of a thread (TON-163), newest activity first. */
  async listSideThreads(threadId: string, signal?: AbortSignal): Promise<Thread[]> {
    const data = await this.request<unknown>(`/api/threads/${enc(threadId)}/side-threads`, { signal });
    return asArray<Thread>(data);
  }

  /** Open a side thread of `threadId`, optionally with its first message (TON-163). */
  createSideThread(threadId: string, input: CreateSideThreadInput = {}): Promise<Thread> {
    return this.request<Thread>(`/api/threads/${enc(threadId)}/side-threads`, {
      method: "POST",
      body: input.attachments
        ? { ...input, attachments: toWireAttachments(input.attachments) }
        : input,
    });
  }

  private resolveAttachmentDataUrls(
    turns: TurnRecord[] | undefined,
    blocks: ThreadDetail["blocks"] | undefined,
  ): void {
    if (!this.baseUrl) return;
    const resolveList = (atts: TurnAttachment[] | undefined) => {
      if (!atts) return;
      for (const att of atts) {
        if (att.dataUrl && att.dataUrl.startsWith("/api/")) {
          att.dataUrl = `${this.baseUrl}${att.dataUrl}`;
        }
      }
    };
    if (turns) {
      for (const turn of turns) {
        resolveList(turn.attachments);
      }
    }
    if (blocks) {
      for (const blk of blocks) {
        if (blk.kind === "steer") {
          resolveList(blk.attachments);
        }
      }
    }
  }

  async getThread(
    id: string,
    signal?: AbortSignal,
    opts?: GetThreadOptions,
  ): Promise<ThreadDetail> {
    const query: Record<string, string | number | boolean | undefined> = {};
    if (opts?.limitTurns !== undefined && opts.limitTurns > 0) {
      query.limitTurns = opts.limitTurns;
    }
    if (opts?.compactAttachments) {
      query.compactAttachments = "1";
    }
    if (opts?.includeTasks) {
      query.includeTasks = "1";
    }
    const detail = await this.request<ThreadDetail>(`/api/threads/${enc(id)}`, {
      signal,
      query,
    });
    this.resolveAttachmentDataUrls(detail.turns, detail.blocks);
    return detail;
  }

  async getThreadHistory(
    id: string,
    params: GetThreadHistoryParams,
    signal?: AbortSignal,
  ): Promise<ThreadHistoryPage> {
    const query: Record<string, string | number | boolean | undefined> = {
      beforeTurnIndex: params.beforeTurnIndex,
      limit: params.limit,
    };
    if (params.compactAttachments) {
      query.compactAttachments = "1";
    }
    const page = await this.request<ThreadHistoryPage>(
      `/api/threads/${enc(id)}/history`,
      { signal, query },
    );
    this.resolveAttachmentDataUrls(page.turns, page.blocks);
    return page;
  }

  updateThread(id: string, patch: UpdateThreadInput): Promise<Thread> {
    return this.request<Thread>(`/api/threads/${enc(id)}`, {
      method: "PATCH",
      body: patch,
    });
  }

  /** The caller's personal read state (TON-170): unread=true is "Mark as unread". */
  setThreadUnread(id: string, unread: boolean): Promise<{ id: string; unread: boolean }> {
    return this.request<{ id: string; unread: boolean }>(
      `/api/threads/${enc(id)}/${unread ? "unread" : "read"}`,
      { method: "POST" },
    );
  }

  deleteThread(id: string): Promise<void> {
    return this.request<void>(`/api/threads/${enc(id)}`, {
      method: "DELETE",
    });
  }

  getThreadGit(id: string, signal?: AbortSignal): Promise<ThreadGitInfo> {
    return this.request<ThreadGitInfo>(`/api/threads/${enc(id)}/git`, {
      signal,
    });
  }

  getThreadPRs(
    id: string,
    refresh = false,
    signal?: AbortSignal,
  ): Promise<ThreadPullRequestsResponse> {
    const qs = refresh ? "?refresh=1" : "";
    return this.request<ThreadPullRequestsResponse>(
      `/api/threads/${enc(id)}/prs${qs}`,
      { signal },
    );
  }

  listProjectPRs(
    id: string,
    refresh = false,
    signal?: AbortSignal,
  ): Promise<ProjectPullRequestsResponse> {
    const qs = refresh ? "?refresh=1" : "";
    return this.request<ProjectPullRequestsResponse>(
      `/api/projects/${enc(id)}/prs${qs}`,
      { signal },
    );
  }

  setThreadWorktree(
    id: string,
    input: SetThreadWorktreeInput,
  ): Promise<ThreadWorktreeResult> {
    return this.request<ThreadWorktreeResult>(
      `/api/threads/${enc(id)}/worktree`,
      { method: "POST", body: input },
    );
  }

  // Composer Attachment Uploads (streaming multipart upload via XHR with real progress + abort)
  uploadAttachment(
    file: Blob,
    options: UploadAttachmentOptions = {},
  ): Promise<UploadedAttachmentResponse> {
    const { name, kind, mimeType, onProgress, signal, createXHR } = options;

    const makeAbortError = () => {
      const err = new Error("Attachment upload aborted");
      err.name = "AbortError";
      return err;
    };

    if (signal?.aborted) {
      return Promise.reject(makeAbortError());
    }

    const url = this.buildUrl("/api/attachments/upload");
    const form = new FormData();
    // Send lightweight metadata fields BEFORE `file` so the server's streaming MultipartReader
    // reads them before piping file bytes straight to blobstore.
    if (kind) form.append("kind", kind);
    const filename =
      name || (typeof File !== "undefined" && file instanceof File ? file.name : "") || "attachment";
    if (filename) form.append("name", filename);
    const resolvedMime = mimeType || file.type;
    if (resolvedMime) form.append("mimeType", resolvedMime);
    form.append("file", file, filename);

    const headers: Record<string, string> = {
      Accept: "application/json",
      "X-Requested-With": "XMLHttpRequest",
      ...this.defaultHeaders,
    };
    // Never set Content-Type manually for FormData — the browser generates the multipart boundary.
    delete headers["Content-Type"];
    delete headers["content-type"];

    const token = this.getAuthToken?.();
    if (token) headers.Authorization = `Bearer ${token}`;
    const activeWorkspaceId = getActiveWorkspaceId();
    if (activeWorkspaceId) headers["X-Workspace-ID"] = activeWorkspaceId;
    const csrfToken = getCsrfToken();
    if (csrfToken) headers["X-Ton618-CSRF"] = csrfToken;

    const resolveUploadedUrl = (res: UploadedAttachmentResponse): UploadedAttachmentResponse => {
      if (this.baseUrl && res.url && res.url.startsWith("/api/")) {
        return { ...res, url: `${this.baseUrl}${res.url}` };
      }
      return res;
    };

    const xhrFactory =
      createXHR ??
      (typeof XMLHttpRequest !== "undefined" ? () => new XMLHttpRequest() : undefined);

    if (xhrFactory) {
      return new Promise<UploadedAttachmentResponse>((resolve, reject) => {
        const xhr = xhrFactory();
        let settled = false;
        const startedAt = Date.now();

        const cleanup = () => {
          signal?.removeEventListener("abort", handleAbort);
        };
        const finishError = (err: Error, failure?: "aborted" | "network", status: number | null = null) => {
          if (settled) return;
          settled = true;
          cleanup();
          notifyApiRequestListeners({
            method: "POST",
            path: "/api/attachments/upload",
            status,
            failure,
            startedAt,
            durationMs: Date.now() - startedAt,
          });
          reject(err);
        };
        const handleAbort = () => {
          try {
            xhr.abort();
          } catch {
            // Ignore abort errors on already-closed XHR.
          }
          finishError(makeAbortError(), "aborted", null);
        };

        signal?.addEventListener("abort", handleAbort, { once: true });

        xhr.open("POST", url, true);
        try {
          xhr.withCredentials = true;
        } catch {
          // Ignore in non-browser/stubbed XHR implementations.
        }
        for (const [k, v] of Object.entries(headers)) {
          xhr.setRequestHeader(k, v);
        }

        if (xhr.upload) {
          xhr.upload.onprogress = (ev: ProgressEvent) => {
            if (ev.lengthComputable && ev.total > 0) {
              onProgress?.(Math.min(1, Math.max(0, ev.loaded / ev.total)));
            }
          };
        }

        xhr.onload = () => {
          if (settled) return;
          settled = true;
          cleanup();
          notifyApiRequestListeners({
            method: "POST",
            path: "/api/attachments/upload",
            status: xhr.status,
            startedAt,
            durationMs: Date.now() - startedAt,
          });
          const text = typeof xhr.responseText === "string" ? xhr.responseText : "";
          if (xhr.status >= 200 && xhr.status < 300) {
            try {
              const parsed = JSON.parse(text) as UploadedAttachmentResponse;
              onProgress?.(1);
              resolve(resolveUploadedUrl(parsed));
            } catch {
              reject(new Ton618ApiError("Invalid upload response from server", { status: xhr.status }));
            }
            return;
          }
          let code: string | undefined = xhr.status === 413 ? "payload_too_large" : undefined;
          let message =
            xhr.status === 413
              ? "File exceeds the 95 MB upload limit."
              : `Upload failed (${xhr.status})`;
          let details: unknown;
          try {
            if (text) {
              const parsed = JSON.parse(text) as Record<string, unknown>;
              details = parsed;
              if (typeof parsed.code === "string") code = parsed.code;
              if (typeof parsed.error === "string") message = parsed.error;
              else if (typeof parsed.message === "string") message = parsed.message;
            }
          } catch {
            // Non-JSON error body (e.g. raw Cloudflare 413/502 HTML page) — keep clean message & code.
          }
          reject(new Ton618ApiError(message, { status: xhr.status, code, details }));
        };

        xhr.onerror = () => {
          finishError(new Error("Upload failed — check your connection."), "network", null);
        };

        xhr.onabort = () => {
          finishError(makeAbortError(), "aborted", null);
        };

        xhr.send(form);
      });
    }

    // Fallback for non-browser runtimes without XMLHttpRequest (e.g. Bun/Node CLI).
    return (async () => {
      const response = await this.fetchImpl(url, {
        method: "POST",
        headers,
        body: form,
        signal,
      });
      if (!response.ok) {
        let code: string | undefined = response.status === 413 ? "payload_too_large" : undefined;
        let message =
          response.status === 413
            ? "File exceeds the 95 MB upload limit."
            : `Upload failed (${response.status})`;
        try {
          const text = await response.text();
          if (text) {
            const parsed = JSON.parse(text) as Record<string, unknown>;
            if (typeof parsed.code === "string") code = parsed.code;
            if (typeof parsed.error === "string") message = parsed.error;
            else if (typeof parsed.message === "string") message = parsed.message;
          }
        } catch {
          // Non-JSON error body (e.g. raw Cloudflare 413/502 HTML page) — keep clean message & code.
        }
        throw new Ton618ApiError(message, { status: response.status, code });
      }
      const parsed = (await response.json()) as UploadedAttachmentResponse;
      onProgress?.(1);
      return resolveUploadedUrl(parsed);
    })();
  }

  /** Delete an unattached draft upload when the user removes it before sending. */
  deleteUploadedAttachment(blobId: string): Promise<void> {
    return this.request<void>(`/api/attachments/${enc(blobId)}`, {
      method: "DELETE",
    });
  }

  // Turns & Thread Controls
  /** Start a turn, or steer the live one when the thread already has a running turn. */
  async sendTurn(threadId: string, input: SendTurnInput): Promise<SendTurnResult> {
    const res = await this.request<SendTurnResult>(`/api/threads/${enc(threadId)}/turns`, {
      method: "POST",
      body: input.attachments
        ? { ...input, attachments: toWireAttachments(input.attachments) }
        : input,
    });
    if (!isSteeredTurnResponse(res) && !isQueuedSendResponse(res)) {
      this.resolveAttachmentDataUrls([res], undefined);
    }
    return res;
  }

  listTurnReactions(threadId: string, turnId: string, signal?: AbortSignal): Promise<TurnReactionsResponse> {
    return this.request<TurnReactionsResponse>(
      `/api/threads/${enc(threadId)}/turns/${enc(turnId)}/reactions`,
      { signal },
    );
  }

  setTurnReaction(
    threadId: string,
    turnId: string,
    emoji: string | null,
    opts?: { messageKey?: string; toggle?: boolean },
  ): Promise<TurnReactionsResponse> {
    return this.request<TurnReactionsResponse>(
      `/api/threads/${enc(threadId)}/turns/${enc(turnId)}/reactions`,
      { method: "PUT", body: { emoji: emoji ?? "", messageKey: opts?.messageKey, toggle: opts?.toggle } },
    );
  }

  /**
   * Message another thread as the calling agent thread (not the owner): steers its live turn,
   * or starts a turn when it is idle. Only agent threads may call this (400 `no_sender` otherwise).
   */
  tellThread(threadId: string, input: TellThreadInput): Promise<SendTurnResult> {
    return this.request<SendTurnResult>(`/api/threads/${enc(threadId)}/messages`, {
      method: "POST",
      body: input.attachments
        ? { ...input, attachments: toWireAttachments(input.attachments) }
        : input,
    });
  }

  async editTurn(
    threadId: string,
    turnId: string,
    input: EditTurnInput,
  ): Promise<TurnRecord> {
    const res = await this.request<TurnRecord>(
      `/api/threads/${enc(threadId)}/turns/${enc(turnId)}/edit`,
      {
        method: "POST",
        body: input.attachments
          ? { ...input, attachments: toWireAttachments(input.attachments) }
          : input,
      },
    );
    this.resolveAttachmentDataUrls([res], undefined);
    return res;
  }

  cancelTurn(threadId: string): Promise<void> {
    return this.request<void>(`/api/threads/${enc(threadId)}/cancel`, {
      method: "POST",
    });
  }

  /** Re-run a thread whose project checkout failed (the Retry fix action). */
  retryCheckout(threadId: string): Promise<TurnRecord | undefined> {
    return this.request<TurnRecord | undefined>(
      `/api/threads/${enc(threadId)}/checkout/retry`,
      { method: "POST" },
    );
  }

  /** Queue a steer message; resolves with a receipt (older servers return nothing). */
  steerTurn(
    threadId: string,
    text: string,
    attachments?: TurnAttachment[],
    intent?: TurnIntent,
  ): Promise<SteerReceipt | undefined> {
    return this.request<SteerReceipt | undefined>(
      `/api/threads/${enc(threadId)}/steer`,
      {
        method: "POST",
        body: {
          text,
          ...(attachments?.length ? { attachments: toWireAttachments(attachments) } : {}),
          ...(intent ? { intent } : {}),
        },
      },
    );
  }

  /** Withdraw a queued steer message before the harness consumes it (used for edit/remove). */
  cancelSteer(threadId: string, steerId: string): Promise<void> {
    return this.request<void>(
      `/api/threads/${enc(threadId)}/steers/${enc(steerId)}`,
      { method: "DELETE" },
    );
  }

  /** Rewind the conversation to just before `turnId`. */
  rewindTurn(
    threadId: string,
    turnId: string,
    input: RewindTurnInput = {},
  ): Promise<RewindTurnResult> {
    return this.request<RewindTurnResult>(
      `/api/threads/${enc(threadId)}/turns/${enc(turnId)}/rewind`,
      { method: "POST", body: input },
    );
  }

  /** Ask a side-chat question without affecting the main conversation (server `/btw` endpoint). */
  askBtw(threadId: string, input: BtwQuestionInput): Promise<BtwAnswer> {
    return this.request<BtwAnswer>(`/api/threads/${enc(threadId)}/btw`, {
      method: "POST",
      body: input.attachments
        ? { ...input, attachments: toWireAttachments(input.attachments) }
        : input,
    });
  }

  compactThread(threadId: string): Promise<void> {
    return this.request<void>(`/api/threads/${enc(threadId)}/compact`, {
      method: "POST",
    });
  }

  // Plans, Approvals & Questions
  decidePlan(
    threadId: string,
    planId: string,
    input: DecidePlanInput,
  ): Promise<void> {
    return this.request<void>(
      `/api/threads/${enc(threadId)}/plans/${enc(planId)}/decide`,
      {
        method: "POST",
        body: input,
      },
    );
  }

  decideApproval(
    threadId: string,
    approvalId: string,
    decision: ApprovalDecision,
  ): Promise<void> {
    return this.request<void>(
      `/api/threads/${enc(threadId)}/approvals/${enc(approvalId)}/decide`,
      {
        method: "POST",
        body: { decision },
      },
    );
  }

  answerQuestion(
    threadId: string,
    questionId: string,
    input: AnswerQuestionInput,
  ): Promise<void> {
    return this.request<void>(
      `/api/threads/${enc(threadId)}/questions/${enc(questionId)}/answer`,
      {
        method: "POST",
        body: input,
      },
    );
  }

  stopTask(threadId: string, taskId: string): Promise<void> {
    return this.request<void>(
      `/api/threads/${enc(threadId)}/tasks/${enc(taskId)}/stop`,
      {
        method: "POST",
      },
    );
  }

  resumeTask(threadId: string, taskId: string, message?: string): Promise<void> {
    return this.request<void>(
      `/api/threads/${enc(threadId)}/tasks/${enc(taskId)}/resume`,
      {
        method: "POST",
        body: message ? { message } : {},
      },
    );
  }

  /** What a thread is doing now (`ton threads peek`); `idOrCode` may be a code like TH-12. */
  getThreadActivity(
    idOrCode: string,
    signal?: AbortSignal,
  ): Promise<ThreadActivity> {
    return this.request<ThreadActivity>(
      `/api/threads/${enc(idOrCode)}/activity`,
      { signal },
    );
  }

  /** Threads related to `idOrCode` (captain, fellow crew, same/parent/child issues, same branch). */
  getRelatedThreads(
    idOrCode: string,
    params?: { limit?: number },
    signal?: AbortSignal,
  ): Promise<RelatedThreads> {
    return this.request<RelatedThreads>(
      `/api/threads/${enc(idOrCode)}/related`,
      { query: { limit: params?.limit }, signal },
    );
  }

  // Context window usage
  getThreadContext(
    threadId: string,
    signal?: AbortSignal,
  ): Promise<ThreadContextUsage> {
    return this.request<ThreadContextUsage>(
      `/api/threads/${enc(threadId)}/context`,
      { signal },
    );
  }

  // Background jobs (harness install)
  async listJobs(signal?: AbortSignal): Promise<BackgroundJob[]> {
    const data = await this.request<unknown>("/api/jobs", { signal });
    return asArray<BackgroundJob>(data);
  }

  installHarness(targetId: string, harness: HarnessId): Promise<BackgroundJob> {
    return this.request<BackgroundJob>(
      `/api/targets/${enc(targetId)}/harnesses/${enc(harness)}/install`,
      { method: "POST" },
    );
  }

  // Cloud machines
  getMachinesConfig(signal?: AbortSignal): Promise<MachinesConfig> {
    return this.request<MachinesConfig>("/api/machines/config", { signal });
  }

  async listMachines(
    params?: ListMachinesParams,
    signal?: AbortSignal,
  ): Promise<MachineDetail[]> {
    const data = await this.request<unknown>("/api/machines", {
      query: { projectId: params?.projectId },
      signal,
    });
    return asArray<MachineDetail>(data);
  }

  createMachine(input: CreateMachineInput): Promise<MachineDetail> {
    return this.request<MachineDetail>("/api/machines", {
      method: "POST",
      body: input,
    });
  }

  getMachine(id: string, signal?: AbortSignal): Promise<MachineDetail> {
    return this.request<MachineDetail>(`/api/machines/${enc(id)}`, { signal });
  }

  updateMachine(id: string, patch: UpdateMachineInput): Promise<MachineDetail> {
    return this.request<MachineDetail>(`/api/machines/${enc(id)}`, {
      method: "PATCH",
      body: patch,
    });
  }

  deleteMachine(id: string): Promise<void> {
    return this.request<void>(`/api/machines/${enc(id)}`, {
      method: "DELETE",
    });
  }

  wakeMachine(id: string): Promise<MachineDetail> {
    return this.request<MachineDetail>(`/api/machines/${enc(id)}/wake`, {
      method: "POST",
    });
  }

  sleepMachine(id: string): Promise<MachineDetail> {
    return this.request<MachineDetail>(`/api/machines/${enc(id)}/sleep`, {
      method: "POST",
    });
  }

  /** Hold the machine awake for `hours` (1..4, server default 4). */
  keepMachineAwake(id: string, hours?: number): Promise<MachineDetail> {
    return this.request<MachineDetail>(`/api/machines/${enc(id)}/keep-awake`, {
      method: "POST",
      body: hours === undefined ? {} : { hours },
    });
  }

  cancelKeepAwake(id: string): Promise<MachineDetail> {
    return this.request<MachineDetail>(`/api/machines/${enc(id)}/keep-awake`, {
      method: "DELETE",
    });
  }

  checkpointMachine(id: string): Promise<MachineCheckpoint> {
    return this.request<MachineCheckpoint>(
      `/api/machines/${enc(id)}/checkpoint`,
      { method: "POST" },
    );
  }

  restoreMachine(id: string, checkpointId: string): Promise<MachineDetail> {
    return this.request<MachineDetail>(`/api/machines/${enc(id)}/restore`, {
      method: "POST",
      body: { checkpointId },
    });
  }

  async listMachineEvents(
    id: string,
    limit?: number,
    signal?: AbortSignal,
  ): Promise<TelemetryEvent[]> {
    const data = await this.request<unknown>(
      `/api/machines/${enc(id)}/events`,
      { query: { limit }, signal },
    );
    return asArray<TelemetryEvent>(data);
  }

  getMachineMetrics(
    id: string,
    range?: string,
    signal?: AbortSignal,
  ): Promise<MachineMetricsSeries> {
    return this.request<MachineMetricsSeries>(
      `/api/machines/${enc(id)}/metrics`,
      { query: { range }, signal },
    );
  }

  // Paired devices (always-on devboxes running ton618-daemon)
  async listDevices(signal?: AbortSignal): Promise<PairedDevice[]> {
    const data = await this.request<unknown>("/api/devices", { signal });
    return asArray<PairedDevice>(data);
  }

  /** A device's agent CLIs and whether Magpie answers there (TON-196). */
  getDeviceFacts(nodeId: string, signal?: AbortSignal): Promise<DeviceFacts> {
    return this.request<DeviceFacts>(`/api/devices/${enc(nodeId)}/facts`, { signal });
  }

  /** Mint a single-use setup key: `pair --key` then connects with this scope, no approval step. */
  createDeviceSetupKey(access: PairedDevice["access"]): Promise<DeviceSetupKey> {
    return this.request<DeviceSetupKey>("/api/devices/setup-keys", {
      method: "POST",
      body: { access },
    });
  }

  async listDevicePairings(signal?: AbortSignal): Promise<DevicePairing[]> {
    const data = await this.request<unknown>("/api/devices/pairings", {
      signal,
    });
    return asArray<DevicePairing>(data);
  }

  /** Approve a pending pairing; the server returns the decided pairing and the new device. */
  approvePairing(id: string, input: ApprovePairingInput): Promise<ApprovedPairing> {
    return this.request<ApprovedPairing>(
      `/api/devices/pairings/${enc(id)}/approve`,
      { method: "POST", body: input },
    );
  }

  rejectPairing(id: string): Promise<void> {
    return this.request<void>(`/api/devices/pairings/${enc(id)}/reject`, {
      method: "POST",
    });
  }

  updateDevice(nodeId: string, patch: UpdateDeviceInput): Promise<PairedDevice> {
    return this.request<PairedDevice>(`/api/devices/${enc(nodeId)}`, {
      method: "PATCH",
      body: patch,
    });
  }

  /**
   * Test an SSH host (TON-160): connects once with the key and reports the host key to
   * confirm. A failure is `ok: false` with a short reason; nothing is stored.
   */
  testSshHost(input: SSHHostInput): Promise<SSHHostTest> {
    return this.request<SSHHostTest>("/api/devices/ssh/test", {
      method: "POST",
      body: input,
    });
  }

  /** Add an SSH host with its key and the host key the person confirmed. */
  createSshHost(input: SSHHostInput): Promise<SSHHostCreated> {
    return this.request<SSHHostCreated>("/api/devices/ssh", {
      method: "POST",
      body: input,
    });
  }

  /**
   * Add or replace an SSH host's key. Without `hostKey` (a host with none pinned) the server
   * answers 422 with the host key to confirm.
   */
  setSshHostKey(
    nodeId: string,
    input: { privateKey: string; passphrase?: string; hostKey?: string },
  ): Promise<SSHHostCreated> {
    return this.request<SSHHostCreated>(`/api/devices/${enc(nodeId)}/ssh-key`, {
      method: "PUT",
      body: input,
    });
  }

  /**
   * Ask a connected device to check for a new ton618-daemon now and install it (TON-198); it
   * restarts on it once no agent is running. Owner or admin only.
   */
  updateDeviceDaemon(nodeId: string): Promise<PairedDevice> {
    return this.request<PairedDevice>(`/api/devices/${enc(nodeId)}/update`, {
      method: "POST",
    });
  }

  /** Revoke the device's token and disconnect it (an SSH host is removed). */
  revokeDevice(nodeId: string): Promise<void> {
    return this.request<void>(`/api/devices/${enc(nodeId)}`, {
      method: "DELETE",
    });
  }

  /** Auto-enroll the signed-in user's Desktop app as a personal device node. */
  enrollDesktopDevice(input: DesktopEnrollInput): Promise<DesktopEnrollResult> {
    return this.request<DesktopEnrollResult>("/api/devices/enroll", {
      method: "POST",
      body: input,
    });
  }

  // Environments & prebuilds
  getProjectEnvironment(
    projectId: string,
    signal?: AbortSignal,
  ): Promise<Environment> {
    return this.request<Environment>(
      `/api/projects/${enc(projectId)}/environment`,
      { signal },
    );
  }

  updateProjectEnvironment(
    projectId: string,
    input: UpdateEnvironmentInput,
  ): Promise<Environment> {
    return this.request<Environment>(
      `/api/projects/${enc(projectId)}/environment`,
      { method: "PUT", body: input },
    );
  }

  async listEnvironmentVersions(
    environmentId: string,
    signal?: AbortSignal,
  ): Promise<EnvironmentVersion[]> {
    const data = await this.request<unknown>(
      `/api/environments/${enc(environmentId)}/versions`,
      { signal },
    );
    return asArray<EnvironmentVersion>(data);
  }

  rollbackEnvironment(environmentId: string, version: number): Promise<Environment> {
    return this.request<Environment>(
      `/api/environments/${enc(environmentId)}/rollback`,
      { method: "POST", body: { version } },
    );
  }

  /** Re-read `.ton618/setup.json` from the repository's default branch. */
  syncEnvironmentRepo(environmentId: string): Promise<Environment> {
    return this.request<Environment>(
      `/api/environments/${enc(environmentId)}/sync-repo`,
      { method: "POST" },
    );
  }

  async listPrebuilds(
    environmentId: string,
    signal?: AbortSignal,
  ): Promise<Prebuild[]> {
    const data = await this.request<unknown>(
      `/api/environments/${enc(environmentId)}/prebuilds`,
      { signal },
    );
    return asArray<Prebuild>(data);
  }

  startPrebuild(
    environmentId: string,
    input: StartPrebuildInput = {},
  ): Promise<Prebuild> {
    return this.request<Prebuild>(
      `/api/environments/${enc(environmentId)}/prebuilds`,
      { method: "POST", body: input },
    );
  }

  /** One prebuild, including its build log. */
  getPrebuild(id: string, signal?: AbortSignal): Promise<Prebuild> {
    return this.request<Prebuild>(`/api/prebuilds/${enc(id)}`, { signal });
  }

  // Auth & API keys
  whoami(signal?: AbortSignal): Promise<WhoAmI> {
    return this.request<WhoAmI>("/api/auth/whoami", { signal });
  }

  // GitHub App & sign-in (W14)
  /** The caller with their GitHub link (401 when signed out on a remote server). */
  authMe(signal?: AbortSignal): Promise<AuthMe> {
    return this.request<AuthMe>("/api/auth/me", { signal });
  }

  /** Where this server's desktop app and daemon come from (public, TON-190). */
  desktopDownload(signal?: AbortSignal): Promise<DesktopDownloadInfo> {
    return this.request<DesktopDownloadInfo>("/api/desktop/download", { signal });
  }

  /** Sign-in options (public). */
  getAuthProviders(signal?: AbortSignal): Promise<AuthProviders> {
    return this.request<AuthProviders>("/api/auth/providers", { signal });
  }

  /** End the caller's session (cookie or session bearer token). `revoked` says one was ended. */
  logout(): Promise<{ ok: boolean; revoked?: boolean }> {
    return this.request<{ ok: boolean; revoked?: boolean }>("/api/auth/logout", { method: "POST" });
  }

  /** Where the caller is signed in (browsers, desktop app, CLI), most recently used first. */
  async listAuthSessions(signal?: AbortSignal): Promise<AuthSession[]> {
    const data = await this.request<unknown>("/api/auth/sessions", { signal });
    return asArray<AuthSession>(data);
  }

  /** End one of the caller's sessions. */
  revokeAuthSession(id: string): Promise<void> {
    return this.request<void>(`/api/auth/sessions/${enc(id)}`, { method: "DELETE" });
  }

  /** End every session of the caller except the current one. */
  revokeOtherAuthSessions(): Promise<{ revoked: number }> {
    return this.request<{ revoked: number }>("/api/auth/sessions/revoke-others", {
      method: "POST",
      body: {},
    });
  }

  // Developer mock sign-in (TON618_DEV_AUTH servers only; 404 elsewhere)
  devAuthPersonas(signal?: AbortSignal): Promise<DevPersonasResponse> {
    return this.request<DevPersonasResponse>("/api/dev/auth/personas", { signal });
  }

  devAuthLogin(input: DevAuthLoginInput): Promise<DevAuthLoginResult> {
    return this.request<DevAuthLoginResult>("/api/dev/auth/login", {
      method: "POST",
      body: input,
    });
  }

  devAuthResetOnboarding(): Promise<{ ok: boolean; user: User }> {
    return this.request<{ ok: boolean; user: User }>("/api/dev/auth/reset-onboarding", {
      method: "POST",
      body: {},
    });
  }

  devAuthLogoutAllMock(): Promise<{ ok: boolean; revoked: number }> {
    return this.request<{ ok: boolean; revoked: number }>("/api/dev/auth/logout-all-mock", {
      method: "POST",
      body: {},
    });
  }

  devAuthDeleteMockData(): Promise<{ ok: boolean; users: number; workspaces: number }> {
    return this.request<{ ok: boolean; users: number; workspaces: number }>(
      "/api/dev/auth/mock-data",
      { method: "DELETE" },
    );
  }

  /** Where the browser goes to sign in with GitHub (server route, then github.com). */
  githubLoginUrl(returnTo = "/", desktopNonce?: string): string {
    return this.buildUrl("/api/auth/github/login", {
      return: returnTo,
      desktop_nonce: desktopNonce,
    });
  }

  /** Where the browser goes to sign in with Google (server route, then accounts.google.com). */
  googleLoginUrl(returnTo = "/", desktopNonce?: string): string {
    return this.buildUrl("/api/auth/google/login", {
      return: returnTo,
      desktop_nonce: desktopNonce,
    });
  }

  startEmailOtp(email: string): Promise<EmailOtpStartResult> {
    return this.request<EmailOtpStartResult>("/api/auth/email/start", {
      method: "POST",
      body: { email },
    });
  }

  verifyEmailOtp(input: VerifyEmailOtpInput): Promise<EmailOtpVerifyResult> {
    return this.request<EmailOtpVerifyResult>("/api/auth/email/verify", {
      method: "POST",
      body: input,
    });
  }

  passwordLogin(input: PasswordLoginInput): Promise<EmailOtpVerifyResult> {
    return this.request<EmailOtpVerifyResult>("/api/auth/password/login", {
      method: "POST",
      body: input,
    });
  }

  changePassword(input: ChangePasswordInput): Promise<{ ok: boolean; revokedSessions: number }> {
    return this.request<{ ok: boolean; revokedSessions: number }>("/api/auth/password/change", {
      method: "POST",
      body: input,
    });
  }

  approveCliAuth(input: ApproveCliAuthInput): Promise<{ redirectUrl: string }> {
    return this.request<{ redirectUrl: string }>("/api/auth/cli/approve", {
      method: "POST",
      body: input,
    });
  }

  completeOnboarding(
    input: OnboardingCompleteInput,
  ): Promise<{ ok: boolean; user: User; workspace: Workspace }> {
    return this.request<{ ok: boolean; user: User; workspace: Workspace }>(
      "/api/auth/onboarding/complete",
      {
        method: "POST",
        body: input,
      },
    );
  }

  // Workspaces, Members & Invitations
  async listWorkspaces(signal?: AbortSignal): Promise<Workspace[]> {
    const data = await this.request<unknown>("/api/workspaces", { signal });
    return asArray<Workspace>(data);
  }

  createWorkspace(input: CreateWorkspaceInput): Promise<Workspace> {
    return this.request<Workspace>("/api/workspaces", {
      method: "POST",
      body: input,
    });
  }

  updateWorkspace(id: string, input: UpdateWorkspaceInput): Promise<Workspace> {
    return this.request<Workspace>(`/api/workspaces/${enc(id)}`, {
      method: "PATCH",
      body: input,
    });
  }

  switchWorkspace(workspaceId: string): Promise<Workspace> {
    return this.request<Workspace>("/api/workspaces/switch", {
      method: "POST",
      body: { workspaceId },
    });
  }

  async listWorkspaceMembers(
    workspaceId: string,
    signal?: AbortSignal,
  ): Promise<WorkspaceMember[]> {
    const data = await this.request<unknown>(
      `/api/workspaces/${enc(workspaceId)}/members`,
      { signal },
    );
    return asArray<WorkspaceMember>(data);
  }

  updateWorkspaceMember(
    workspaceId: string,
    userId: string,
    role: "owner" | "admin" | "member",
  ): Promise<{ userId: string; role: string }> {
    return this.request<{ userId: string; role: string }>(
      `/api/workspaces/${enc(workspaceId)}/members/${enc(userId)}`,
      {
        method: "PATCH",
        body: { role },
      },
    );
  }

  removeWorkspaceMember(workspaceId: string, userId: string): Promise<void> {
    return this.request<void>(
      `/api/workspaces/${enc(workspaceId)}/members/${enc(userId)}`,
      { method: "DELETE" },
    );
  }

  async listWorkspaceInvitations(
    workspaceId: string,
    signal?: AbortSignal,
  ): Promise<WorkspaceInvitation[]> {
    const data = await this.request<unknown>(
      `/api/workspaces/${enc(workspaceId)}/invitations`,
      { signal },
    );
    return asArray<WorkspaceInvitation>(data);
  }

  createWorkspaceInvitation(
    workspaceId: string,
    input: CreateWorkspaceInvitationInput,
  ): Promise<WorkspaceInvitation> {
    return this.request<WorkspaceInvitation>(
      `/api/workspaces/${enc(workspaceId)}/invitations`,
      {
        method: "POST",
        body: input,
      },
    );
  }

  revokeWorkspaceInvitation(workspaceId: string, invId: string): Promise<void> {
    return this.request<void>(
      `/api/workspaces/${enc(workspaceId)}/invitations/${enc(invId)}`,
      { method: "DELETE" },
    );
  }

  async listPendingInvitations(
    signal?: AbortSignal,
  ): Promise<WorkspaceInvitation[]> {
    const data = await this.request<unknown>("/api/invitations/pending", {
      signal,
    });
    return asArray<WorkspaceInvitation>(data);
  }

  acceptInvitation(id: string): Promise<WorkspaceInvitation> {
    return this.request<WorkspaceInvitation>(
      `/api/invitations/${enc(id)}/accept`,
      { method: "POST" },
    );
  }

  declineInvitation(id: string): Promise<void> {
    return this.request<void>(`/api/invitations/${enc(id)}/decline`, {
      method: "POST",
    });
  }

  // Invite links (TON-197). The token only travels in POST bodies, never in a URL path.
  async listWorkspaceInviteLinks(
    workspaceId: string,
    signal?: AbortSignal,
  ): Promise<WorkspaceInviteLink[]> {
    const data = await this.request<unknown>(
      `/api/workspaces/${enc(workspaceId)}/invite-links`,
      { signal },
    );
    return asArray<WorkspaceInviteLink>(data);
  }

  createWorkspaceInviteLink(
    workspaceId: string,
    input: CreateWorkspaceInviteLinkInput,
  ): Promise<WorkspaceInviteLink> {
    return this.request<WorkspaceInviteLink>(
      `/api/workspaces/${enc(workspaceId)}/invite-links`,
      { method: "POST", body: input },
    );
  }

  revokeWorkspaceInviteLink(workspaceId: string, linkId: string): Promise<void> {
    return this.request<void>(
      `/api/workspaces/${enc(workspaceId)}/invite-links/${enc(linkId)}`,
      { method: "DELETE" },
    );
  }

  lookupInviteLink(token: string, signal?: AbortSignal): Promise<InviteLinkInfo> {
    return this.request<InviteLinkInfo>("/api/invite-links/lookup", {
      method: "POST",
      body: { token },
      signal,
    });
  }

  acceptInviteLink(token: string): Promise<InviteLinkInfo> {
    return this.request<InviteLinkInfo>("/api/invite-links/accept", {
      method: "POST",
      body: { token },
    });
  }

  getGitHubApp(options: { refresh?: boolean } = {}, signal?: AbortSignal): Promise<GitHubAppStatus> {
    return this.request<GitHubAppStatus>("/api/github-app", {
      query: { refresh: options.refresh ? "1" : undefined },
      signal,
    });
  }

  createGitHubAppManifest(input: GitHubAppManifestInput = {}): Promise<GitHubAppManifestForm> {
    return this.request<GitHubAppManifestForm>("/api/github-app/manifest", { method: "POST", body: input });
  }

  completeGitHubApp(input: { code: string; state: string }): Promise<GitHubAppInfo> {
    return this.request<GitHubAppInfo>("/api/github-app/conversions", { method: "POST", body: input });
  }

  deleteGitHubApp(): Promise<DeletedGitHubApp> {
    return this.request<DeletedGitHubApp>("/api/github-app", { method: "DELETE" });
  }

  syncGitHubInstallations(): Promise<GitHubInstallation[]> {
    return this.request<GitHubInstallation[]>("/api/github-app/installations/sync", { method: "POST" });
  }

  /** Installations the signed-in user can see (their GitHub token). */
  async listMyGitHubInstallations(signal?: AbortSignal): Promise<GitHubInstallation[]> {
    const data = await this.request<unknown>("/api/github/installations", { signal });
    return asArray<GitHubInstallation>(data);
  }

  // Settings → Integrations
  async listIntegrations(signal?: AbortSignal): Promise<IntegrationSummary[]> {
    const data = await this.request<unknown>("/api/integrations", { signal });
    return asArray<IntegrationSummary>(data);
  }

  getGitHubIntegration(signal?: AbortSignal): Promise<GitHubIntegration> {
    return this.request<GitHubIntegration>("/api/integrations/github", { signal });
  }

  /** The GitHub page to open next: account authorization, or the app's install page. */
  connectGitHubIntegration(
    input: ConnectGitHubIntegrationInput = {},
  ): Promise<ConnectGitHubIntegrationResult> {
    return this.request<ConnectGitHubIntegrationResult>("/api/integrations/github/connect", {
      method: "POST",
      body: input,
    });
  }

  async listGitHubIntegrationRepos(
    params: { q?: string; installationId?: number; limit?: number } = {},
    signal?: AbortSignal,
  ): Promise<GitHubIntegrationRepo[]> {
    const data = await this.request<unknown>("/api/integrations/github/repos", {
      query: { q: params.q || undefined, installationId: params.installationId, limit: params.limit },
      signal,
    });
    return asArray<GitHubIntegrationRepo>(data);
  }

  syncGitHubIntegration(): Promise<SyncGitHubIntegrationResult> {
    return this.request<SyncGitHubIntegrationResult>("/api/integrations/github/sync", {
      method: "POST",
      body: {},
    });
  }

  unlinkGitHubInstallation(id: number): Promise<{ unlinked: boolean; id: number }> {
    return this.request<{ unlinked: boolean; id: number }>(
      `/api/integrations/github/installations/${enc(String(id))}`,
      { method: "DELETE" },
    );
  }

  disconnectGitHubAccount(): Promise<{ disconnected: boolean }> {
    return this.request<{ disconnected: boolean }>("/api/integrations/github/account", {
      method: "DELETE",
    });
  }

  async listWorkspaceUsers(signal?: AbortSignal): Promise<WorkspaceUser[]> {
    const data = await this.request<unknown>("/api/admin/users", { signal });
    return asArray<WorkspaceUser>(data);
  }

  setWorkspaceUserRole(id: string, role: WorkspaceUser["role"]): Promise<WorkspaceUser> {
    return this.request<WorkspaceUser>(`/api/admin/users/${enc(id)}`, { method: "PATCH", body: { role } });
  }

  async listApiKeys(signal?: AbortSignal): Promise<ApiKey[]> {
    const data = await this.request<unknown>("/api/api-keys", { signal });
    return asArray<ApiKey>(data);
  }

  /** The returned `secret` is shown once and never again. */
  createApiKey(input: CreateApiKeyInput): Promise<CreatedApiKey> {
    return this.request<CreatedApiKey>("/api/api-keys", {
      method: "POST",
      body: input,
    });
  }

  revokeApiKey(id: string): Promise<void> {
    return this.request<void>(`/api/api-keys/${enc(id)}`, {
      method: "DELETE",
    });
  }

  // Gateway relay
  getGatewayStatus(signal?: AbortSignal): Promise<GatewayRelayStatus> {
    return this.request<GatewayRelayStatus>("/api/gateway/status", { signal });
  }

  // Model connections: user-level subscriptions signed in on the web.
  async listModelConnections(signal?: AbortSignal): Promise<ModelConnection[]> {
    const data = await this.request<ModelConnection[] | null>("/api/model-connections", { signal });
    return Array.isArray(data) ? data : [];
  }

  /** Start an OpenAI device-code sign-in for a Codex (ChatGPT) subscription. */
  startCodexDevice(): Promise<CodexDeviceSession> {
    return this.request<CodexDeviceSession>("/api/model-connections/codex/device", {
      method: "POST",
    });
  }

  getCodexDevice(sessionId: string, signal?: AbortSignal): Promise<CodexDeviceSession> {
    return this.request<CodexDeviceSession>(
      `/api/model-connections/codex/device/${enc(sessionId)}`,
      { signal },
    );
  }

  cancelCodexDevice(sessionId: string): Promise<void> {
    return this.request<void>(`/api/model-connections/codex/device/${enc(sessionId)}`, {
      method: "DELETE",
    });
  }

  /** Save a Claude subscription from a `claude setup-token` token. */
  connectClaude(input: ConnectClaudeInput): Promise<ModelConnection> {
    return this.request<ModelConnection>("/api/model-connections/claude", {
      method: "POST",
      body: input,
    });
  }

  deleteModelConnection(id: string): Promise<void> {
    return this.request<void>(`/api/model-connections/${enc(id)}`, { method: "DELETE" });
  }

  // Usage analytics
  getUsage(
    query: UsageQuery = {},
    signal?: AbortSignal,
  ): Promise<UsageAnalyticsResponse> {
    const { range, from, to, harness, limit } = query;
    return this.request<UsageAnalyticsResponse>("/api/usage", {
      query: {
        range: range === "custom" ? undefined : range,
        from: range === "custom" ? from : undefined,
        to: range === "custom" ? to : undefined,
        harness: harness && harness !== "all" ? harness : undefined,
        limit,
      },
      signal,
    });
  }

  // Workstreams (TON-228): team captains
  async listWorkstreams(signal?: AbortSignal): Promise<WorkstreamCard[]> {
    const data = await this.request<unknown>("/api/workstreams", { signal });
    return asArray<WorkstreamCard>(data);
  }

  getWorkstream(id: string, signal?: AbortSignal): Promise<WorkstreamDetail> {
    return this.request<WorkstreamDetail>(`/api/workstreams/${enc(id)}`, { signal });
  }

  createWorkstream(input: CreateWorkstreamInput): Promise<WorkstreamDetail> {
    return this.request<WorkstreamDetail>("/api/workstreams", { method: "POST", body: input });
  }

  updateWorkstream(id: string, patch: { goal?: string }): Promise<WorkstreamDetail> {
    return this.request<WorkstreamDetail>(`/api/workstreams/${enc(id)}`, { method: "PATCH", body: patch });
  }

  setWorkstreamMembers(id: string, userIds: string[]): Promise<WorkstreamDetail> {
    return this.request<WorkstreamDetail>(`/api/workstreams/${enc(id)}/members`, {
      method: "PUT",
      body: { userIds },
    });
  }

  async leaveWorkstream(id: string): Promise<void> {
    await this.request<unknown>(`/api/workstreams/${enc(id)}/members/me`, { method: "DELETE" });
  }

  /** Withdraw a queued workstream message (the sender's own; owners/admins any). */
  async withdrawQueuedMessage(threadId: string, queuedId: string): Promise<void> {
    await this.request<unknown>(`/api/threads/${enc(threadId)}/queue/${enc(queuedId)}`, { method: "DELETE" });
  }

  // Captains & fleet supervision
  async listCaptains(signal?: AbortSignal): Promise<CaptainCard[]> {
    const data = await this.request<unknown>("/api/captains", { signal });
    return asArray<CaptainCard>(data);
  }

  createCaptain(input: CreateCaptainInput): Promise<CaptainCard> {
    return this.request<CaptainCard>("/api/captains", {
      method: "POST",
      body: input,
    });
  }

  updateCaptain(id: string, patch: UpdateCaptainInput): Promise<CaptainCard> {
    return this.request<CaptainCard>(`/api/captains/${enc(id)}`, {
      method: "PATCH",
      body: patch,
    });
  }

  async listCaptainCrew(
    captainId: string,
    includeArchived = false,
    signal?: AbortSignal,
    includeUsage = false,
  ): Promise<Thread[]> {
    const data = await this.request<unknown>(
      `/api/captains/${enc(captainId)}/crew`,
      {
        query: {
          archived: includeArchived ? "true" : undefined,
          usage: includeUsage ? "true" : undefined,
        },
        signal,
      },
    );
    return asArray<Thread>(data);
  }

  recruitCaptainCrew(captainId: string, threadId: string): Promise<Thread> {
    return this.request<Thread>(`/api/captains/${enc(captainId)}/crew`, {
      method: "POST",
      body: { threadId },
    });
  }

  releaseCaptainCrew(captainId: string, threadId: string): Promise<void> {
    return this.request<void>(
      `/api/captains/${enc(captainId)}/crew/${enc(threadId)}`,
      { method: "DELETE" },
    );
  }

  getFleetSummary(signal?: AbortSignal): Promise<FleetSummary> {
    return this.request<FleetSummary>("/api/fleet/summary", { signal });
  }

  // Bots (Captains with a home folder; /api/bots aliases /api/captains)
  async listBots(signal?: AbortSignal): Promise<CaptainCard[]> {
    const data = await this.request<unknown>("/api/bots", { signal });
    return asArray<CaptainCard>(data);
  }

  getBot(id: string, signal?: AbortSignal): Promise<CaptainCard> {
    return this.request<CaptainCard>(`/api/bots/${enc(id)}`, { signal });
  }

  createBot(input: CreateCaptainInput): Promise<CaptainCard> {
    return this.request<CaptainCard>("/api/bots", {
      method: "POST",
      body: input,
    });
  }

  updateBot(id: string, patch: UpdateCaptainInput): Promise<CaptainCard> {
    return this.request<CaptainCard>(`/api/bots/${enc(id)}`, {
      method: "PATCH",
      body: patch,
    });
  }

  deleteBot(botId: string): Promise<void> {
    return this.request<void>(`/api/bots/${enc(botId)}`, {
      method: "DELETE",
    });
  }

  getBotPRs(
    botId: string,
    refresh = false,
    signal?: AbortSignal,
  ): Promise<BotPullRequestsResponse> {
    return this.request<BotPullRequestsResponse>(
      `/api/bots/${enc(botId)}/prs`,
      {
        query: { refresh: refresh ? "1" : undefined },
        signal,
      },
    );
  }

  /** Stacked-diff layers of a bot's live crew (parent, ahead/behind, needs restack). */
  getBotStack(botId: string, signal?: AbortSignal): Promise<BotStackResponse> {
    return this.request<BotStackResponse>(`/api/bots/${enc(botId)}/stack`, { signal });
  }

  listBotFiles(
    botId: string,
    signal?: AbortSignal,
  ): Promise<BotFilesResponse> {
    return this.request<BotFilesResponse>(`/api/bots/${enc(botId)}/files`, {
      signal,
    });
  }

  getBotFile(
    botId: string,
    path: string,
    signal?: AbortSignal,
  ): Promise<BotFileContent> {
    return this.request<BotFileContent>(`/api/bots/${enc(botId)}/file`, {
      query: { path },
      signal,
    });
  }

  /** Create or replace a file inside the bot's home folder. `by` is the editing thread id, if any. */
  saveBotFile(
    botId: string,
    path: string,
    content: string,
    by?: string,
  ): Promise<BotFileContent> {
    return this.request<BotFileContent>(`/api/bots/${enc(botId)}/file`, {
      method: "PUT",
      body: { path, content, by },
    });
  }

  // Automations (scheduled runs) and wake-ups (TON-168)
  async listAutomations(params?: ListAutomationsParams, signal?: AbortSignal): Promise<Automation[]> {
    const data = await this.request<unknown>("/api/automations", {
      query: params
        ? {
            captainId: params.captainId,
            projectId: params.projectId,
            enabled: params.enabled,
            mine: params.mine ? "true" : undefined,
            limit: params.limit,
          }
        : undefined,
      signal,
    });
    return asArray<Automation>(data);
  }

  getAutomation(id: string, signal?: AbortSignal): Promise<AutomationDetail> {
    return this.request<AutomationDetail>(`/api/automations/${enc(id)}`, { signal });
  }

  createAutomation(input: CreateAutomationInput, requestId?: string): Promise<Automation> {
    return this.request<Automation>("/api/automations", {
      method: "POST",
      body: input,
      headers: requestId ? { "Idempotency-Key": requestId } : undefined,
    });
  }

  updateAutomation(id: string, patch: UpdateAutomationInput): Promise<Automation> {
    return this.request<Automation>(`/api/automations/${enc(id)}`, { method: "PATCH", body: patch });
  }

  deleteAutomation(id: string): Promise<void> {
    return this.request<void>(`/api/automations/${enc(id)}`, { method: "DELETE" });
  }

  async listAutomationRuns(id: string, limit?: number, signal?: AbortSignal): Promise<AutomationRun[]> {
    const data = await this.request<unknown>(`/api/automations/${enc(id)}/runs`, { query: { limit }, signal });
    return asArray<AutomationRun>(data);
  }

  runAutomation(id: string, test = false): Promise<AutomationRun> {
    return this.request<AutomationRun>(`/api/automations/${enc(id)}/${test ? "test" : "run"}`, { method: "POST", body: {} });
  }

  decideAutomation(id: string, approve: boolean): Promise<Automation> {
    return this.request<Automation>(`/api/automations/${enc(id)}/${approve ? "approve" : "reject"}`, { method: "POST", body: {} });
  }

  duplicateAutomation(id: string, to: { captainId?: string; projectId?: string; name?: string }): Promise<Automation> {
    return this.request<Automation>(`/api/automations/${enc(id)}/duplicate`, { method: "POST", body: to });
  }

  async listWakeups(params?: { threadId?: string; status?: string }, signal?: AbortSignal): Promise<ThreadWakeup[]> {
    const data = await this.request<unknown>("/api/wakeups", { query: params, signal });
    return asArray<ThreadWakeup>(data);
  }

  async listThreadWakeups(threadId: string, signal?: AbortSignal): Promise<ThreadWakeup[]> {
    const data = await this.request<unknown>(`/api/threads/${enc(threadId)}/wakeups`, { signal });
    return asArray<ThreadWakeup>(data);
  }

  createThreadWakeup(threadId: string, input: CreateThreadWakeupInput): Promise<ThreadWakeup> {
    return this.request<ThreadWakeup>(`/api/threads/${enc(threadId)}/wakeups`, { method: "POST", body: input });
  }

  stopThreadWakeups(threadId: string): Promise<{ cancelled: number }> {
    return this.request<{ cancelled: number }>(`/api/threads/${enc(threadId)}/wakeups`, { method: "DELETE" });
  }

  cancelWakeup(id: string): Promise<void> {
    return this.request<void>(`/api/wakeups/${enc(id)}`, { method: "DELETE" });
  }

  // Flows (captain plan graphs)
  async listFlows(params?: ListFlowsParams, signal?: AbortSignal): Promise<Flow[]> {
    const data = await this.request<unknown>("/api/flows", {
      query: params
        ? {
            captainId: params.captainId,
            state: params.state,
            threadId: params.threadId,
            limit: params.limit,
          }
        : undefined,
      signal,
    });
    return asArray<Flow>(data);
  }

  getFlow(idOrCode: string, signal?: AbortSignal): Promise<FlowDetail> {
    return this.request<FlowDetail>(`/api/flows/${enc(idOrCode)}`, { signal });
  }

  async listFlowEvents(idOrCode: string, signal?: AbortSignal): Promise<FlowEvent[]> {
    const data = await this.request<unknown>(`/api/flows/${enc(idOrCode)}/events`, { signal });
    return asArray<FlowEvent>(data);
  }

  createFlow(input: CreateFlowInput): Promise<Flow> {
    return this.request<Flow>("/api/flows", { method: "POST", body: input });
  }

  updateFlow(idOrCode: string, patch: UpdateFlowInput): Promise<Flow> {
    return this.request<Flow>(`/api/flows/${enc(idOrCode)}`, { method: "PATCH", body: patch });
  }

  applyFlowSpec(idOrCode: string, spec: ApplyFlowSpecInput): Promise<Flow> {
    return this.request<Flow>(`/api/flows/${enc(idOrCode)}/spec`, { method: "PUT", body: spec });
  }

  addFlowStep(idOrCode: string, step: AddFlowStepInput): Promise<Flow> {
    return this.request<Flow>(`/api/flows/${enc(idOrCode)}/steps`, { method: "POST", body: step });
  }

  updateFlowStep(idOrCode: string, key: string, patch: UpdateFlowStepInput): Promise<Flow> {
    return this.request<Flow>(`/api/flows/${enc(idOrCode)}/steps/${enc(key)}`, {
      method: "PATCH",
      body: patch,
    });
  }

  removeFlowStep(idOrCode: string, key: string): Promise<Flow> {
    return this.request<Flow>(`/api/flows/${enc(idOrCode)}/steps/${enc(key)}`, {
      method: "DELETE",
    });
  }

  proposeFlowChange(idOrCode: string, input: CreateFlowProposalInput): Promise<FlowProposal> {
    return this.request<FlowProposal>(`/api/flows/${enc(idOrCode)}/proposals`, { method: "POST", body: input });
  }

  decideFlowProposal(idOrCode: string, proposalId: string, accept: boolean): Promise<FlowProposal> {
    return this.request<FlowProposal>(
      `/api/flows/${enc(idOrCode)}/proposals/${enc(proposalId)}/${accept ? "accept" : "decline"}`,
      { method: "POST" },
    );
  }

  deleteFlow(idOrCode: string): Promise<void> {
    return this.request<void>(`/api/flows/${enc(idOrCode)}`, { method: "DELETE" });
  }

  // Cloud sandboxes (TON-203). docs/cloud/CONTRACT.md
  getCloudConfig(signal?: AbortSignal): Promise<CloudConfig> {
    return this.request<CloudConfig>("/api/cloud", { signal });
  }

  /** The workspace's default sandbox size (owners/admins; "" = the deployment default). */
  setCloudDefaultSize(size: string): Promise<CloudConfig> {
    return this.request<CloudConfig>("/api/cloud/default-size", { method: "PATCH", body: { size } });
  }

  /** Every sandbox the thread used and its newest one, live or ended (TON-209). */
  getThreadCloudUsage(threadId: string, signal?: AbortSignal): Promise<CloudThreadUsage> {
    return this.request<CloudThreadUsage>(`/api/threads/${enc(threadId)}/cloud-usage`, { signal });
  }

  async listCloudSandboxes(params?: ListCloudSandboxesParams, signal?: AbortSignal): Promise<CloudSandboxPage> {
    const data = await this.request<CloudSandboxPage | null>("/api/cloud/sandboxes", {
      query: params
        ? {
            state: params.state?.length ? params.state.join(",") : undefined,
            threadId: params.threadId,
            projectId: params.projectId,
            ownerId: params.ownerId,
            kind: params.kind,
            from: params.from,
            to: params.to,
            cursor: params.cursor,
            limit: params.limit,
          }
        : undefined,
      signal,
    });
    return { sandboxes: asArray<CloudSandbox>(data?.sandboxes), next: data?.next || undefined };
  }

  getCloudSandbox(id: string, signal?: AbortSignal): Promise<CloudSandboxDetail> {
    return this.request<CloudSandboxDetail>(`/api/cloud/sandboxes/${enc(id)}`, { signal });
  }

  async listCloudSandboxEvents(
    id: string,
    params?: { cursor?: string; limit?: number },
    signal?: AbortSignal,
  ): Promise<{ events: CloudSandboxEvent[]; next?: string }> {
    const data = await this.request<{ events?: CloudSandboxEvent[]; next?: string } | null>(
      `/api/cloud/sandboxes/${enc(id)}/events`,
      { query: { cursor: params?.cursor, limit: params?.limit }, signal },
    );
    return { events: asArray<CloudSandboxEvent>(data?.events), next: data?.next || undefined };
  }

  async getCloudSandboxMetrics(id: string, range: CloudMetricsRange = "1h", signal?: AbortSignal): Promise<CloudSandboxMetric[]> {
    const data = await this.request<unknown>(`/api/cloud/sandboxes/${enc(id)}/metrics`, { query: { range }, signal });
    return asArray<CloudSandboxMetric>(data);
  }

  async getCloudSandboxLogs(
    id: string,
    params?: { cursor?: string; level?: string; limit?: number },
    signal?: AbortSignal,
  ): Promise<CloudSandboxLogPage> {
    const data = await this.request<CloudSandboxLogPage | null>(`/api/cloud/sandboxes/${enc(id)}/logs`, {
      query: { cursor: params?.cursor, level: params?.level, limit: params?.limit },
      signal,
    });
    return { lines: asArray(data?.lines), next: data?.next || undefined };
  }

  pauseCloudSandbox(id: string): Promise<CloudSandbox> {
    return this.request<CloudSandbox>(`/api/cloud/sandboxes/${enc(id)}/pause`, { method: "POST", body: {} });
  }

  resumeCloudSandbox(id: string): Promise<CloudSandbox> {
    return this.request<CloudSandbox>(`/api/cloud/sandboxes/${enc(id)}/resume`, { method: "POST", body: {} });
  }

  killCloudSandbox(id: string): Promise<CloudSandbox> {
    return this.request<CloudSandbox>(`/api/cloud/sandboxes/${enc(id)}/kill`, { method: "POST", body: {} });
  }

  /** Extend a running sandbox: its idle timer restarts `minutes` from now (1..240, default 60). */
  extendCloudSandbox(id: string, minutes = 60): Promise<CloudSandbox> {
    return this.request<CloudSandbox>(`/api/cloud/sandboxes/${enc(id)}/timeout`, { method: "POST", body: { minutes } });
  }

  /** The thread's live sandbox, or null (204) when it has none. */
  async getThreadSandbox(threadId: string, signal?: AbortSignal): Promise<CloudSandbox | null> {
    const data = await this.request<CloudSandbox | null | undefined>(`/api/threads/${enc(threadId)}/sandbox`, { signal });
    return data && typeof data === "object" && "id" in data ? data : null;
  }

  /** GET /api/threads/{id}/cloud-changes (TON-213): metadata for downloadable cloud changes. */
  getThreadCloudChanges(threadId: string, signal?: AbortSignal): Promise<ThreadCloudChanges> {
    return this.request<ThreadCloudChanges>(`/api/threads/${enc(threadId)}/cloud-changes`, { signal });
  }

  /** GET /api/threads/{id}/cloud-changes/download?format=zip|patch (TON-213, works offline). */
  async downloadThreadCloudChanges(
    threadId: string,
    format: "zip" | "patch" = "zip",
  ): Promise<{ blob: Blob; filename: string }> {
    const path = `/api/threads/${enc(threadId)}/cloud-changes/download?format=${encodeURIComponent(format)}`;
    const response = await this.requestRaw(path);
    const cd = response.headers.get("Content-Disposition") ?? "";
    const m = /filename="?([^";]+)"?/i.exec(cd);
    const filename = m?.[1]?.trim() || `cloud-changes.${format}`;
    return { blob: await response.blob(), filename };
  }

  /** POST /api/threads/{id}/cloud-changes/apply (TON-213): apply pending cloud changes to device. */
  applyThreadCloudChanges(threadId: string): Promise<{ applied: boolean; result?: CloudApplyResult }> {
    return this.request<{ applied: boolean; result?: CloudApplyResult }>(
      `/api/threads/${enc(threadId)}/cloud-changes/apply`,
      { method: "POST" },
    );
  }

  /** GET /api/projects/{id}/cloud-folder-copy (TON-213). */
  async getProjectCloudFolderCopies(projectId: string, signal?: AbortSignal): Promise<CloudFolderCopyInfo[]> {
    const data = await this.request<{ copies?: CloudFolderCopyInfo[] }>(
      `/api/projects/${enc(projectId)}/cloud-folder-copy`,
      { signal },
    );
    return asArray<CloudFolderCopyInfo>(data?.copies);
  }

  /** Wake a paused sandbox or start a fresh cloud sandbox for an interactive tab (TON-224/225). */
  wakeThreadSandbox(threadId: string): Promise<CloudSandbox> {
    return this.request<CloudSandbox>(`/api/threads/${enc(threadId)}/sandbox/wake`, { method: "POST", body: {} });
  }

  /** Start (or attach read-only to) the sandbox's on-demand XFCE/VNC desktop stack (TON-225). */
  startCloudSandboxDesktop(
    id: string,
    opts?: { width?: number; height?: number },
  ): Promise<CloudDesktopSession> {
    return this.request<CloudDesktopSession>(`/api/cloud/sandboxes/${enc(id)}/desktop/start`, {
      method: "POST",
      body: opts ?? {},
    });
  }

  /** Resize a running cloud machine's remote desktop to match the pane dimensions (TON-225). */
  resizeCloudSandboxDesktop(
    id: string,
    width: number,
    height: number,
  ): Promise<CloudDesktopSession> {
    return this.request<CloudDesktopSession>(`/api/cloud/sandboxes/${enc(id)}/desktop/resize`, {
      method: "POST",
      body: { width, height },
    });
  }
  getProjectCloudSnapshots(projectId: string, signal?: AbortSignal): Promise<CloudProjectSnapshots> {
    return this.request<CloudProjectSnapshots>(`/api/projects/${enc(projectId)}/cloud-snapshots`, { signal });
  }

  /** Rebuild a branch's snapshot (no branch = the default branch). */
  rebuildCloudSnapshot(projectId: string, branch?: string): Promise<CloudSnapshot> {
    return this.request<CloudSnapshot>(`/api/projects/${enc(projectId)}/cloud-snapshots/rebuild`, {
      method: "POST",
      body: branch ? { branch } : {},
    });
  }

  async getCloudSnapshotLog(projectId: string, snapshotId: string, signal?: AbortSignal): Promise<string> {
    const data = await this.request<{ log?: string } | null>(
      `/api/projects/${enc(projectId)}/cloud-snapshots/${enc(snapshotId)}/log`,
      { signal },
    );
    return data?.log ?? "";
  }

  // Cloud providers and services (operator only): /api/admin/cloud/*
  getAdminCloud(signal?: AbortSignal): Promise<CloudAdminOverview> {
    return this.request<CloudAdminOverview>("/api/admin/cloud", { signal });
  }

  createCloudService(input: CloudServiceInput): Promise<CloudService> {
    return this.request<CloudService>("/api/admin/cloud/services", { method: "POST", body: input });
  }

  updateCloudService(id: string, patch: CloudServiceInput): Promise<CloudService> {
    return this.request<CloudService>(`/api/admin/cloud/services/${enc(id)}`, { method: "PATCH", body: patch });
  }

  deleteCloudService(id: string): Promise<void> {
    return this.request<void>(`/api/admin/cloud/services/${enc(id)}`, { method: "DELETE" });
  }

  /** New priority order, first = tried first. */
  async reorderCloudServices(ids: string[]): Promise<CloudService[]> {
    const data = await this.request<unknown>("/api/admin/cloud/services/reorder", { method: "POST", body: { ids } });
    return asArray<CloudService>(data);
  }

  testCloudService(id: string): Promise<CloudServiceTestResult> {
    return this.request<CloudServiceTestResult>(`/api/admin/cloud/services/${enc(id)}/test`, { method: "POST", body: {} });
  }

  async listAdminCloudSandboxes(params?: ListAdminCloudSandboxesParams, signal?: AbortSignal): Promise<CloudSandboxPage> {
    const data = await this.request<CloudSandboxPage | null>("/api/admin/cloud/sandboxes", {
      query: params
        ? {
            q: params.q,
            workspaceId: params.workspaceId,
            serviceId: params.serviceId,
            state: params.state?.length ? params.state.join(",") : undefined,
            threadId: params.threadId,
            projectId: params.projectId,
            ownerId: params.ownerId,
            kind: params.kind,
            from: params.from,
            to: params.to,
            cursor: params.cursor,
            limit: params.limit,
          }
        : undefined,
      signal,
    });
    return { sandboxes: asArray<CloudSandbox>(data?.sandboxes), next: data?.next || undefined };
  }

  /** Operator view of any sandbox (cross-workspace), same shape as the member detail. */
  getAdminCloudSandbox(id: string, signal?: AbortSignal): Promise<CloudSandboxDetail> {
    return this.request<CloudSandboxDetail>(`/api/admin/cloud/sandboxes/${enc(id)}`, { signal });
  }

  // Outcomes (a captain's measurable goal: readings, budget, task plan)
  async listOutcomes(params?: ListOutcomesParams, signal?: AbortSignal): Promise<Outcome[]> {
    const data = await this.request<unknown>("/api/outcomes", {
      query: params
        ? {
            captainId: params.captainId,
            status: params.status,
            startedBy: params.startedBy,
            limit: params.limit,
          }
        : undefined,
      signal,
    });
    return asArray<Outcome>(data);
  }

  getOutcome(idOrCode: string, signal?: AbortSignal): Promise<OutcomeDetail> {
    return this.request<OutcomeDetail>(`/api/outcomes/${enc(idOrCode)}`, { signal });
  }

  createOutcome(input: CreateOutcomeInput): Promise<Outcome> {
    return this.request<Outcome>("/api/outcomes", { method: "POST", body: input });
  }

  updateOutcome(idOrCode: string, patch: UpdateOutcomeInput): Promise<Outcome> {
    return this.request<Outcome>(`/api/outcomes/${enc(idOrCode)}`, { method: "PATCH", body: patch });
  }

  /** Lifecycle actions: track (a proposal), dismiss, pause, resume, stop, reopen. */
  outcomeAction(
    idOrCode: string,
    action: "track" | "dismiss" | "pause" | "resume" | "stop" | "approve-plan" | "reject-plan",
    body?: { reason?: string },
  ): Promise<Outcome> {
    return this.request<Outcome>(`/api/outcomes/${enc(idOrCode)}/${action}`, {
      method: "POST",
      body: body ?? {},
    });
  }

  approveOutcome(idOrCode: string, input: import("../protocol/outcomes").ApproveOutcomeInput): Promise<Outcome> {
    return this.request<Outcome>(`/api/outcomes/${enc(idOrCode)}/approve`, {
      method: "POST",
      body: input,
    });
  }

  completeOutcome(idOrCode: string, input: CompleteOutcomeInput): Promise<Outcome> {
    return this.request<Outcome>(`/api/outcomes/${enc(idOrCode)}/complete`, { method: "POST", body: input });
  }

  setOutcomeTasks(idOrCode: string, input: SetOutcomeTasksInput): Promise<Outcome> {
    return this.request<Outcome>(`/api/outcomes/${enc(idOrCode)}/tasks`, { method: "PUT", body: input });
  }

  recordOutcomeReading(idOrCode: string, input: RecordOutcomeReadingInput): Promise<OutcomeReading> {
    return this.request<OutcomeReading>(`/api/outcomes/${enc(idOrCode)}/readings`, { method: "POST", body: input });
  }

  editOutcomeReading(
    idOrCode: string,
    readingId: string,
    input: Partial<RecordOutcomeReadingInput> & { delete?: boolean },
  ): Promise<OutcomeReading | void> {
    if (input.delete) {
      return this.request<void>(`/api/outcomes/${enc(idOrCode)}/readings/${enc(readingId)}`, { method: "DELETE" });
    }
    return this.request<OutcomeReading>(`/api/outcomes/${enc(idOrCode)}/readings/${enc(readingId)}`, {
      method: "PATCH",
      body: input,
    });
  }

  requestOutcomeBudget(idOrCode: string, input: RequestOutcomeBudgetInput): Promise<Outcome> {
    return this.request<Outcome>(`/api/outcomes/${enc(idOrCode)}/budget/request`, { method: "POST", body: input });
  }

  decideOutcomeBudget(idOrCode: string, input: DecideOutcomeBudgetInput): Promise<Outcome> {
    return this.request<Outcome>(`/api/outcomes/${enc(idOrCode)}/budget/decide`, { method: "POST", body: input });
  }

  linkOutcome(idOrCode: string, input: LinkOutcomeInput): Promise<Outcome> {
    return this.request<Outcome>(`/api/outcomes/${enc(idOrCode)}/links`, { method: "POST", body: input });
  }

  getOutcomeRequest(idOrCode: string, requestId: string, signal?: AbortSignal): Promise<OutcomeRequestDetail> {
    return this.request<OutcomeRequestDetail>(`/api/outcomes/${enc(idOrCode)}/requests/${enc(requestId)}`, { signal });
  }

  deleteOutcome(idOrCode: string): Promise<void> {
    return this.request<void>(`/api/outcomes/${enc(idOrCode)}`, { method: "DELETE" });
  }

  // Issues, sub-issues, links & comments
  listIssues(params?: ListIssuesParams, signal?: AbortSignal): Promise<Issue[]> {
    return listIssuesReq(this.request.bind(this), params, signal);
  }
  listIssueEvents(idOrCode: string, filter?: IssueEventsFilter, signal?: AbortSignal): Promise<IssueEvent[]> {
    return listIssueEventsReq(this.request.bind(this), idOrCode, filter, signal);
  }
  getIssue(idOrCode: string, signal?: AbortSignal): Promise<IssueDetail> {
    return getIssueReq(this.request.bind(this), idOrCode, signal);
  }
  createIssue(input: CreateIssueInput): Promise<Issue> {
    return createIssueReq(this.request.bind(this), input);
  }
  updateIssue(idOrCode: string, patch: UpdateIssueInput): Promise<Issue> {
    return updateIssueReq(this.request.bind(this), idOrCode, patch);
  }
  deleteIssue(idOrCode: string): Promise<void> {
    return deleteIssueReq(this.request.bind(this), idOrCode);
  }
  addIssueLink(idOrCode: string, input: CreateIssueLinkInput): Promise<IssueLink> {
    return addIssueLinkReq(this.request.bind(this), idOrCode, input);
  }
  removeIssueLink(idOrCode: string, linkId: string): Promise<void> {
    return removeIssueLinkReq(this.request.bind(this), idOrCode, linkId);
  }
  addIssueComment(idOrCode: string, body: string, author?: IssueCommentAuthor): Promise<IssueComment> {
    return addIssueCommentReq(this.request.bind(this), idOrCode, body, author);
  }
  askIssue(idOrCode: string, input: AskIssueInput): Promise<Issue> {
    return askIssueReq(this.request.bind(this), idOrCode, input);
  }
  answerIssueAsk(idOrCode: string, input: AnswerIssueAskInput): Promise<Issue> {
    return answerIssueAskReq(this.request.bind(this), idOrCode, input);
  }

  async listProjectGitHubIssues(
    projectId: string,
    state?: string,
    signal?: AbortSignal,
  ): Promise<GitHubIssueSummary[]> {
    const data = await this.request<unknown>(
      `/api/projects/${enc(projectId)}/github-issues`,
      {
        query: { state },
        signal,
      },
    );
    if (Array.isArray(data)) {
      return data as GitHubIssueSummary[];
    }
    if (data !== null && typeof data === "object") {
      if (
        "issues" in data &&
        Array.isArray((data as { issues: unknown }).issues)
      ) {
        return (data as { issues: GitHubIssueSummary[] }).issues;
      }
    }
    return asArray<GitHubIssueSummary>(data);
  }

  async importGitHubIssues(input: ImportGitHubIssuesInput): Promise<Issue[]> {
    const data = await this.request<unknown>("/api/issues/import-github", {
      method: "POST",
      body: input,
    });
    if (Array.isArray(data)) {
      return data as Issue[];
    }
    if (data !== null && typeof data === "object") {
      if (
        "issues" in data &&
        Array.isArray((data as { issues: unknown }).issues)
      ) {
        return (data as { issues: Issue[] }).issues;
      }
      if (
        "imported" in data &&
        Array.isArray((data as { imported: unknown }).imported)
      ) {
        return (data as { imported: Issue[] }).imported;
      }
    }
    return asArray<Issue>(data);
  }

  getBotSoul(id: string, signal?: AbortSignal): Promise<BotSoul> {
    return this.request<BotSoul>(`/api/bots/${enc(id)}/soul`, { signal });
  }

  /** Replace SOUL.md. `by` is the thread making the edit ($TON618_THREAD_ID), if any. */
  setBotSoul(id: string, soul: string, by?: string): Promise<BotSoul> {
    return this.request<BotSoul>(`/api/bots/${enc(id)}/soul`, {
      method: "PUT",
      body: { soul, by },
    });
  }

  // Desktop browser (runs in the ton618 desktop app; 503 browser_host_unavailable without it)
  getBrowserStatus(
    threadId?: string,
    signal?: AbortSignal,
  ): Promise<BrowserHostStatus> {
    return this.request<BrowserHostStatus>("/api/browser/status", {
      query: { threadId },
      signal,
    });
  }

  async listBrowserTabs(
    threadId?: string,
    signal?: AbortSignal,
  ): Promise<BrowserTab[]> {
    const data = await this.request<unknown>("/api/browser/tabs", {
      query: { threadId },
      signal,
    });
    return asArray<BrowserTab>(data);
  }

  openBrowserTab(input: OpenBrowserTabInput): Promise<BrowserTab> {
    return this.request<BrowserTab>("/api/browser/tabs", {
      method: "POST",
      body: input,
    });
  }

  /** Run one command on a tab; the result shape depends on the command (see protocol/browser). */
  execBrowserCommand<T = unknown>(
    tabId: string,
    command: BrowserCommand,
    args?: Record<string, unknown>,
    options?: { timeoutMs?: number; signal?: AbortSignal },
  ): Promise<T> {
    return this.request<T>(`/api/browser/tabs/${enc(tabId)}/exec`, {
      method: "POST",
      body: {
        command,
        ...(args ? { args } : {}),
        ...(options?.timeoutMs ? { timeoutMs: options.timeoutMs } : {}),
      },
      signal: options?.signal,
    });
  }

  closeBrowserTab(tabId: string): Promise<void> {
    return this.request<void>(`/api/browser/tabs/${enc(tabId)}`, {
      method: "DELETE",
    });
  }

  getBotMemory(id: string, signal?: AbortSignal): Promise<BotMemory> {
    return this.request<BotMemory>(`/api/bots/${enc(id)}/memory`, { signal });
  }

  /** Add one dated fact to MEMORY.md (newest first; a fact already there is not repeated). */
  addBotMemory(
    id: string,
    fact: string,
    options: { date?: string; by?: string } = {},
  ): Promise<BotMemory> {
    return this.request<BotMemory>(`/api/bots/${enc(id)}/memory`, {
      method: "POST",
      body: { fact, date: options.date, by: options.by },
    });
  }

  // Captain & Workstream structured Memory (TON-245)
  listCaptainMemory(
    captainId: string,
    params?: ListCaptainMemoryParams,
    signal?: AbortSignal,
  ): Promise<CaptainMemoryListResponse> {
    return this.request<CaptainMemoryListResponse>(
      `/api/captains/${enc(captainId)}/memory${buildCaptainMemoryQuery(params)}`,
      { signal },
    );
  }

  getCaptainMemoryEntry(
    captainId: string,
    entryId: string,
    signal?: AbortSignal,
  ): Promise<CaptainMemory> {
    return this.request<CaptainMemory>(
      `/api/captains/${enc(captainId)}/memory/${enc(entryId)}`,
      { signal },
    );
  }

  createCaptainMemory(
    input: CreateCaptainMemoryInput,
  ): Promise<CaptainMemoryMutationResponse> {
    const { captainId, ...body } = input;
    return this.request<CaptainMemoryMutationResponse>(
      `/api/captains/${enc(captainId)}/memory`,
      { method: "POST", body },
    );
  }

  updateCaptainMemory(
    input: UpdateCaptainMemoryInput,
  ): Promise<CaptainMemoryMutationResponse> {
    const { captainId, entryId, ...body } = input;
    return this.request<CaptainMemoryMutationResponse>(
      `/api/captains/${enc(captainId)}/memory/${enc(entryId)}`,
      { method: "PATCH", body },
    );
  }

  deleteCaptainMemory(
    captainId: string,
    entryId: string,
  ): Promise<CaptainMemoryDeleteResponse> {
    return this.request<CaptainMemoryDeleteResponse>(
      `/api/captains/${enc(captainId)}/memory/${enc(entryId)}`,
      { method: "DELETE" },
    );
  }

  // Preferences
  getPreferences(signal?: AbortSignal): Promise<UserPreferences> {
    return this.request<UserPreferences>("/api/preferences", { signal });
  }

  updatePreferences(
    patch: Partial<UserPreferences>,
  ): Promise<UserPreferences> {
    return this.request<UserPreferences>("/api/preferences", {
      method: "PATCH",
      body: patch,
    });
  }

  // MCP Servers
  async listMcpServers(signal?: AbortSignal): Promise<MCPServer[]> {
    const data = await this.request<unknown>("/api/mcp-servers", { signal });
    return asArray<MCPServer>(data);
  }

  createMcpServer(input: CreateMcpServerInput): Promise<MCPServer> {
    return this.request<MCPServer>("/api/mcp-servers", {
      method: "POST",
      body: input,
    });
  }

  deleteMcpServer(id: string): Promise<void> {
    return this.request<void>(`/api/mcp-servers/${enc(id)}`, {
      method: "DELETE",
    });
  }

  importMCPServers(
    input: ImportMCPServersInput,
  ): Promise<{ imported: number; servers: MCPServer[] }> {
    return this.request<{ imported: number; servers: MCPServer[] }>(
      "/api/mcp-servers/import",
      {
        method: "POST",
        body: input,
      },
    );
  }

  // Workspace & Personal Skills
  async listWorkspaceSkills(signal?: AbortSignal): Promise<WorkspaceSkill[]> {
    const data = await this.request<unknown>("/api/skills", { signal });
    return asArray<WorkspaceSkill>(data);
  }

  discoverLocalSkillsAndMCP(): Promise<LocalDiscoveryResult> {
    return this.request<LocalDiscoveryResult>("/api/skills/discover-local", {
      method: "POST",
    });
  }

  importWorkspaceSkills(
    input: ImportWorkspaceSkillsInput,
  ): Promise<{ imported: number; skills: WorkspaceSkill[] }> {
    return this.request<{ imported: number; skills: WorkspaceSkill[] }>(
      "/api/skills/import",
      {
        method: "POST",
        body: input,
      },
    );
  }

  updateWorkspaceSkill(
    id: string,
    input: UpdateWorkspaceSkillInput,
  ): Promise<WorkspaceSkill> {
    return this.request<WorkspaceSkill>(`/api/skills/${enc(id)}`, {
      method: "PATCH",
      body: input,
    });
  }

  deleteWorkspaceSkill(id: string): Promise<void> {
    return this.request<void>(`/api/skills/${enc(id)}`, {
      method: "DELETE",
    });
  }

  // Billing
  async listBillingPlans(signal?: AbortSignal): Promise<BillingPlan[]> {
    const data = await this.request<unknown>("/api/billing/plans", { signal });
    return asArray<BillingPlan>(data);
  }

  getBillingAccount(signal?: AbortSignal): Promise<BillingAccount> {
    return this.request<BillingAccount>("/api/billing/account", { signal });
  }

  async listLedger(
    query: CursorPageQuery = {},
    signal?: AbortSignal,
  ): Promise<LedgerEntry[]> {
    const data = await this.request<unknown>("/api/billing/ledger", {
      query: { limit: query.limit, before: query.before },
      signal,
    });
    return asArray<LedgerEntry>(data);
  }

  getBillingUsage(
    query: BillingUsageQuery = {},
    signal?: AbortSignal,
  ): Promise<BillingUsageReport> {
    return this.request<BillingUsageReport>("/api/billing/usage", {
      query: { from: query.from, to: query.to, groupBy: query.groupBy },
      signal,
    });
  }

  getUsageSummary(query: UsageSummaryQuery = {}, signal?: AbortSignal): Promise<UsageSummary> {
    return this.request<UsageSummary>("/api/usage/summary", {
      query: {
        from: query.from,
        to: query.to,
        source: query.source && query.source !== "all" ? query.source : undefined,
        bucket: query.bucket,
        tz: query.tz,
      },
      signal,
    });
  }

  topUp(input: TopUpInput): Promise<BillingAccount> {
    return this.request<BillingAccount>("/api/admin/billing/topup", {
      method: "POST",
      body: input,
    });
  }

  changePlan(input: ChangePlanInput): Promise<BillingAccount> {
    return this.request<BillingAccount>("/api/admin/billing/plan", {
      method: "POST",
      body: input,
    });
  }

  updateBillingPolicy(input: BillingPolicyInput): Promise<BillingAccount> {
    return this.request<BillingAccount>("/api/billing/policy", {
      method: "PATCH",
      body: input,
    });
  }

  checkoutCredits(input: CheckoutCreditsInput): Promise<BillingCheckoutResult> {
    return this.request<BillingCheckoutResult>("/api/billing/checkout/credits", {
      method: "POST",
      body: input,
    });
  }

  checkoutPlan(input: CheckoutPlanInput): Promise<BillingCheckoutResult> {
    return this.request<BillingCheckoutResult>("/api/billing/checkout/plan", {
      method: "POST",
      body: input,
    });
  }

  createBillingPortal(returnUrl?: string): Promise<{ portalUrl: string }> {
    return this.request<{ portalUrl: string }>("/api/billing/portal", {
      method: "POST",
      body: returnUrl ? { returnUrl } : {},
    });
  }

  async listGrants(signal?: AbortSignal): Promise<PermissionGrant[]> {
    const data = await this.request<unknown>("/api/grants", { signal });
    return asArray<PermissionGrant>(data);
  }

  createGrant(input: CreateGrantInput): Promise<PermissionGrant> {
    return this.request<PermissionGrant>("/api/grants", {
      method: "POST",
      body: input,
    });
  }

  deleteGrant(id: string): Promise<void> {
    return this.request<void>(`/api/grants/${enc(id)}`, { method: "DELETE" });
  }

  checkGrant(input: CheckGrantInput): Promise<CheckGrantResult> {
    return this.request<CheckGrantResult>("/api/grants/check", {
      method: "POST",
      body: input,
    });
  }

  async discoverPermissionConnector(id: string): Promise<ConnectorAccount[]> {
    const data = await this.request<unknown>(
      `/api/permissions/connectors/${enc(id)}/discover`,
      { method: "POST" },
    );
    return asArray<ConnectorAccount>(data);
  }

  getAdminMachineMetrics(
    id: string,
    range: MachineMetricsRange = "1h",
    signal?: AbortSignal,
  ): Promise<MachineMetricsSeries> {
    return this.request<MachineMetricsSeries>(
      `/api/admin/machines/${enc(id)}/metrics`,
      { query: { range }, signal },
    );
  }

  async listAdminMachines(signal?: AbortSignal): Promise<MachineDetail[]> {
    const data = await this.request<unknown>("/api/admin/machines", { signal });
    return asArray<MachineDetail>(data);
  }

  // Permission connectors & grants (connector accounts the credential broker mints from;
  // distinct from the bot connectors at /api/connectors)
  async listPermissionConnectors(signal?: AbortSignal): Promise<ConnectorInfo[]> {
    const data = await this.request<unknown>("/api/permissions/connectors", {
      signal,
    });
    return asArray<ConnectorInfo>(data);
  }

  // Admin observability
  getAdminOverview(
    range: AdminRange = "24h",
    signal?: AbortSignal,
  ): Promise<AdminOverview> {
    return this.request<AdminOverview>("/api/admin/overview", {
      query: { range },
      signal,
    });
  }

  getAdminStorage(signal?: AbortSignal): Promise<AdminStorageStatus> {
    return this.request<AdminStorageStatus>("/api/admin/storage", { signal });
  }

  async listAdminEvents(
    query: AdminEventsQuery = {},
    signal?: AbortSignal,
  ): Promise<TelemetryEvent[]> {
    const data = await this.request<unknown>("/api/admin/events", {
      query: {
        type: query.type,
        machineId: query.machineId,
        threadId: query.threadId,
        severity: query.severity,
        limit: query.limit,
        before: query.before,
      },
      signal,
    });
    return asArray<TelemetryEvent>(data);
  }

  async listAdminRuns(
    query: AdminRunsQuery = {},
    signal?: AbortSignal,
  ): Promise<AdminRun[]> {
    const data = await this.request<unknown>("/api/admin/runs", {
      query: { status: query.status, limit: query.limit, before: query.before },
      signal,
    });
    return asArray<AdminRun>(data);
  }

  getAdminTrace(turnId: string, signal?: AbortSignal): Promise<AdminTrace> {
    return this.request<AdminTrace>(`/api/admin/runs/${enc(turnId)}/trace`, {
      signal,
    });
  }

  getAdminStability(
    range: AdminRange = "7d",
    signal?: AbortSignal,
  ): Promise<AdminStability> {
    return this.request<AdminStability>("/api/admin/stability", {
      query: { range },
      signal,
    });
  }

  async listGatewayRequests(
    query: GatewayRequestsQuery = {},
    signal?: AbortSignal,
  ): Promise<GatewayRequestLog[]> {
    const data = await this.request<unknown>("/api/admin/gateway", {
      query: {
        apiKeyId: query.apiKeyId,
        limit: query.limit,
        before: query.before,
      },
      signal,
    });
    return asArray<GatewayRequestLog>(data);
  }

  async listAuditLog(
    query: AuditLogQuery = {},
    signal?: AbortSignal,
  ): Promise<AuditLogEntry[]> {
    const data = await this.request<unknown>("/api/admin/audit", {
      query: { action: query.action, limit: query.limit, before: query.before },
      signal,
    });
    return asArray<AuditLogEntry>(data);
  }

  // Connectors (Lark, GitHub) routing external conversations into bots
  async listConnectors(signal?: AbortSignal): Promise<Connector[]> {
    const data = await this.request<unknown>("/api/connectors", { signal });
    return asArray<Connector>(data);
  }

  getConnector(id: string, signal?: AbortSignal): Promise<Connector> {
    return this.request<Connector>(`/api/connectors/${enc(id)}`, { signal });
  }

  createConnector(input: CreateConnectorInput): Promise<Connector> {
    return this.request<Connector>("/api/connectors", {
      method: "POST",
      body: input,
    });
  }

  updateConnector(id: string, patch: UpdateConnectorInput): Promise<Connector> {
    return this.request<Connector>(`/api/connectors/${enc(id)}`, {
      method: "PATCH",
      body: patch,
    });
  }

  deleteConnector(id: string): Promise<void> {
    return this.request<void>(`/api/connectors/${enc(id)}`, {
      method: "DELETE",
    });
  }

  testConnector(id: string): Promise<ConnectorTestResult> {
    return this.request<ConnectorTestResult>(
      `/api/connectors/${enc(id)}/test`,
      { method: "POST" },
    );
  }

  /** Start a QR (device-flow) setup of a new Feishu/Lark bot routed to `input.botId`. */
  beginLarkRegistration(
    input: LarkRegistrationInput,
  ): Promise<LarkRegistrationSession> {
    return this.request<LarkRegistrationSession>("/api/connectors/lark/register", {
      method: "POST",
      body: input,
    });
  }

  /** Poll a QR setup session (404 once it is unknown, cancelled or someone else's). */
  getLarkRegistration(
    sessionId: string,
    signal?: AbortSignal,
  ): Promise<LarkRegistrationSession> {
    return this.request<LarkRegistrationSession>(
      `/api/connectors/lark/register/${enc(sessionId)}`,
      { signal },
    );
  }

  /** Stop polling a QR setup session. */
  cancelLarkRegistration(sessionId: string): Promise<void> {
    return this.request<void>(
      `/api/connectors/lark/register/${enc(sessionId)}`,
      { method: "DELETE" },
    );
  }

  async listExternalConversations(
    params: ListExternalConversationsParams = {},
    signal?: AbortSignal,
  ): Promise<ExternalConversation[]> {
    const data = await this.request<unknown>("/api/connectors/conversations", {
      query: {
        connectorId: params.connectorId,
        botId: params.botId,
        limit: params.limit,
      },
      signal,
    });
    return asArray<ExternalConversation>(data);
  }

  /**
   * Send a reply into an external conversation (Lark chat, GitHub issue/PR) through its
   * connector. `files` (Lark only) go out as inline images or file messages.
   */
  replyExternalConversation(
    conversationId: string,
    text: string,
    files?: ConnectorReplyFile[],
  ): Promise<ConnectorReplyResult> {
    return this.request<ConnectorReplyResult>(
      `/api/connectors/conversations/${enc(conversationId)}/reply`,
      { method: "POST", body: files && files.length > 0 ? { text, files } : { text } },
    );
  }

  /** A captain's integration conversations (Lark DMs, groups, topics) with per-provider counts. */
  getBotIntegrations(botId: string, signal?: AbortSignal): Promise<BotIntegrations> {
    return this.request<BotIntegrations>(`/api/bots/${enc(botId)}/integrations`, { signal });
  }

  /** One integration conversation: its message log, thread, crew threads and issues. */
  getConversationDetail(
    conversationId: string,
    signal?: AbortSignal,
  ): Promise<IntegrationConversationDetail> {
    return this.request<IntegrationConversationDetail>(
      `/api/connectors/conversations/${enc(conversationId)}/detail`,
      { signal },
    );
  }

  /** Mute, pause or mark an integration conversation read. */
  updateConversation(
    conversationId: string,
    patch: UpdateConversationInput,
  ): Promise<ExternalConversation> {
    return this.request<ExternalConversation>(
      `/api/connectors/conversations/${enc(conversationId)}`,
      { method: "PATCH", body: patch },
    );
  }

  /** Download an image or file a Lark user sent (`key` is its image_key / file_key). */
  async getConversationFile(
    conversationId: string,
    key: string,
    messageId?: string,
  ): Promise<ConversationFile> {
    const qs = messageId ? `?messageId=${enc(messageId)}` : "";
    const res = await this.requestRaw(
      `/api/connectors/conversations/${enc(conversationId)}/files/${enc(key)}${qs}`,
    );
    const rawName = res.headers.get("X-File-Name") ?? key;
    let name = rawName;
    try {
      name = decodeURIComponent(rawName);
    } catch {
      // keep the raw header value
    }
    return {
      name,
      mimeType: res.headers.get("Content-Type") ?? "application/octet-stream",
      data: new Uint8Array(await res.arrayBuffer()),
    };
  }

  /** Lark users linked to ton618 accounts on a connector. */
  async listConnectorIdentities(connectorId: string, signal?: AbortSignal): Promise<ConnectorIdentity[]> {
    const data = await this.request<unknown>(`/api/connectors/${enc(connectorId)}/identities`, { signal });
    return asArray<ConnectorIdentity>(data);
  }

  /** External group chats / channels a connector's bot belongs to (for Workstream group binding). */
  async listConnectorGroups(connectorId: string, signal?: AbortSignal): Promise<ChatGroup[]> {
    const data = await this.request<unknown>(`/api/connectors/${enc(connectorId)}/groups`, { signal });
    return asArray<ChatGroup>(data);
  }

  /** Gets the single external chat group bound to a Workstream. */
  getWorkstreamChatBinding(workstreamId: string, signal?: AbortSignal): Promise<WorkstreamChatBinding> {
    return this.request<WorkstreamChatBinding>(`/api/workstreams/${enc(workstreamId)}/chat-binding`, { signal });
  }

  /** Binds a Workstream to one external chat group (Lark oc_…). */
  putWorkstreamChatBinding(
    workstreamId: string,
    input: PutWorkstreamChatBindingInput,
  ): Promise<WorkstreamChatBinding> {
    return this.request<WorkstreamChatBinding>(`/api/workstreams/${enc(workstreamId)}/chat-binding`, {
      method: "PUT",
      body: input,
    });
  }

  /** Unbinds a Workstream's external chat group. */
  deleteWorkstreamChatBinding(workstreamId: string): Promise<void> {
    return this.request<void>(`/api/workstreams/${enc(workstreamId)}/chat-binding`, {
      method: "DELETE",
    });
  }

  unlinkConnectorIdentity(connectorId: string, identityId: string): Promise<void> {
    return this.request<void>(
      `/api/connectors/${enc(connectorId)}/identities/${enc(identityId)}`,
      { method: "DELETE" },
    );
  }

  /** The account binding link a Lark user got from a bot. */
  getLarkBind(token: string, signal?: AbortSignal): Promise<LarkBindInfo> {
    return this.request<LarkBindInfo>(`/api/connectors/lark/bind/${enc(token)}`, { signal });
  }

  /** Start (or resume) the Feishu/Lark check of a binding link. */
  startLarkBindVerify(token: string): Promise<LarkBindVerify> {
    return this.request<LarkBindVerify>(`/api/connectors/lark/bind/${enc(token)}/verify`, { method: "POST" });
  }

  /** Poll the check; it links once Feishu/Lark confirms the account the link was sent to. */
  pollLarkBindVerify(token: string, id: string): Promise<LarkBindVerify> {
    return this.request<LarkBindVerify>(`/api/connectors/lark/bind/${enc(token)}/verify/${enc(id)}`, {
      method: "POST",
    });
  }

  /** Link the Lark account the check approved to the signed-in user. */
  confirmLarkBindVerify(token: string, id: string): Promise<LarkBindVerify> {
    return this.request<LarkBindVerify>(`/api/connectors/lark/bind/${enc(token)}/verify/${enc(id)}/confirm`, {
      method: "POST",
    });
  }

  /** Chat accounts linked to the signed-in user in the current workspace. */
  async listMyLinkedAccounts(signal?: AbortSignal): Promise<ConnectorLinkedAccount[]> {
    const data = await this.request<unknown>("/api/connectors/lark/linked-accounts", { signal });
    return asArray<ConnectorLinkedAccount>(data);
  }

  unlinkMyLinkedAccount(id: string): Promise<void> {
    return this.request<void>(`/api/connectors/lark/linked-accounts/${enc(id)}`, { method: "DELETE" });
  }

  // ==================== Captain Drive (TON-222) ====================

  driveFileUrl(
    captainId: string,
    filePath: string,
    options?: { version?: number; sha?: string; download?: boolean },
  ): string {
    return this.buildUrl(buildDriveFilePath(captainId, filePath, options));
  }

  getDriveSummary(captainId: string, signal?: AbortSignal): Promise<DriveSummary> {
    const safeCaptainId = validateDriveCaptainId(captainId);
    return this.request<DriveSummary>(`/api/drive/${enc(safeCaptainId)}/summary`, { signal });
  }

  async listDriveEntries(
    captainId: string,
    params?: DriveListParams,
    signal?: AbortSignal,
  ): Promise<DriveListResponse> {
    const safeCaptainId = validateDriveCaptainId(captainId);
    const cleanPath = params?.path
      ? validateDrivePathSegments(params.path, { allowEmpty: true }).join("/")
      : undefined;
    const data = await this.request<DriveListResponse>(`/api/drive/${enc(safeCaptainId)}/entries`, {
      query: {
        path: cleanPath || undefined,
        recursive: params?.recursive ? "1" : undefined,
        q: params?.q || undefined,
        limit: params?.limit,
      },
      signal,
    });
    return { ...data, entries: asArray<DriveEntry>(data?.entries) };
  }

  statDriveEntry(captainId: string, path: string, signal?: AbortSignal): Promise<DriveStatResponse> {
    const safeCaptainId = validateDriveCaptainId(captainId);
    const cleanPath = validateDrivePathSegments(path).join("/");
    return this.request<DriveStatResponse>(`/api/drive/${enc(safeCaptainId)}/stat`, {
      query: { path: cleanPath },
      signal,
    });
  }

  listDriveVersions(captainId: string, path: string, signal?: AbortSignal): Promise<DriveVersionsResponse> {
    const safeCaptainId = validateDriveCaptainId(captainId);
    const cleanPath = validateDrivePathSegments(path).join("/");
    return this.request<DriveVersionsResponse>(`/api/drive/${enc(safeCaptainId)}/versions`, {
      query: { path: cleanPath },
      signal,
    });
  }

  /** Fetch raw bytes of a Drive file (for CLI `ton drive get` and text/markdown preview). */
  async fetchDriveFileBytes(
    captainId: string,
    filePath: string,
    options?: { version?: number; sha?: string; signal?: AbortSignal },
  ): Promise<{ bytes: Uint8Array; contentType: string }> {
    const url = this.driveFileUrl(captainId, filePath, { version: options?.version, sha: options?.sha });
    const headers: Record<string, string> = {
      ...this.defaultHeaders,
    };
    const token = this.getAuthToken?.();
    if (token) headers.Authorization = `Bearer ${token}`;
    const activeWorkspaceId = getActiveWorkspaceId();
    if (activeWorkspaceId) headers["X-Workspace-ID"] = activeWorkspaceId;
    const response = await this.fetchImpl(url, {
      method: "GET",
      headers,
      credentials: "include",
      signal: options?.signal,
    });
    if (!response.ok) {
      let code: string | undefined;
      let message = `Failed to read Drive file (${response.status})`;
      try {
        const text = await response.text();
        if (text) {
          const parsed = JSON.parse(text) as Record<string, unknown>;
          if (typeof parsed.code === "string") code = parsed.code;
          if (typeof parsed.error === "string") message = parsed.error;
          else if (typeof parsed.message === "string") message = parsed.message;
        }
      } catch {
        // Non-JSON error body
      }
      throw new Ton618ApiError(message, { status: response.status, code });
    }
    const buf = await response.arrayBuffer();
    return {
      bytes: new Uint8Array(buf),
      contentType: response.headers.get("Content-Type") || "application/octet-stream",
    };
  }

  /** Stream a file upload into a captain's Drive (multipart/form-data, up to 100 MiB). */
  async uploadDriveFile(input: UploadDriveFileInput): Promise<DriveUploadResponse> {
    const { captainId, file, path, name, mimeType, note, onProgress, signal } = input;
    const safeCaptainId = validateDriveCaptainId(captainId);
    const normalizedPath = path
      ? `${validateDrivePathSegments(path).join("/")}${path.trim().endsWith("/") ? "/" : ""}`
      : undefined;
    const apiPath = `/api/drive/${enc(safeCaptainId)}/upload`;
    const url = this.buildUrl(apiPath);
    const filename =
      name ||
      (typeof File !== "undefined" && file instanceof File ? file.name : "") ||
      (normalizedPath ? normalizedPath.replace(/\/+$/, "").split("/").pop() || "file" : "file");

    const form = new FormData();
    if (normalizedPath) form.append("path", normalizedPath);
    const resolvedMime = mimeType || file.type;
    if (resolvedMime) form.append("mimeType", resolvedMime);
    if (note) form.append("note", note);
    form.append("file", file, filename);

    const headers: Record<string, string> = {
      Accept: "application/json",
      "X-Requested-With": "XMLHttpRequest",
      ...this.defaultHeaders,
    };
    delete headers["Content-Type"];
    delete headers["content-type"];
    const token = this.getAuthToken?.();
    if (token) headers.Authorization = `Bearer ${token}`;
    const activeWorkspaceId = getActiveWorkspaceId();
    if (activeWorkspaceId) headers["X-Workspace-ID"] = activeWorkspaceId;
    const csrfToken = getCsrfToken();
    if (csrfToken) headers["X-Ton618-CSRF"] = csrfToken;

    if (typeof XMLHttpRequest !== "undefined" && onProgress) {
      return new Promise<DriveUploadResponse>((resolve, reject) => {
        const xhr = new XMLHttpRequest();
        let settled = false;
        const onAbort = () => {
          if (!settled) xhr.abort();
        };
        signal?.addEventListener("abort", onAbort, { once: true });
        const done = () => signal?.removeEventListener("abort", onAbort);

        xhr.open("POST", url, true);
        xhr.withCredentials = true;
        for (const [k, v] of Object.entries(headers)) xhr.setRequestHeader(k, v);
        xhr.upload.onprogress = (ev) => {
          if (ev.lengthComputable && ev.total > 0) {
            onProgress(Math.min(0.99, ev.loaded / ev.total));
          }
        };
        xhr.onload = () => {
          if (settled) return;
          settled = true;
          done();
          const text = typeof xhr.responseText === "string" ? xhr.responseText : "";
          if (xhr.status >= 200 && xhr.status < 300) {
            try {
              onProgress(1);
              resolve(JSON.parse(text) as DriveUploadResponse);
            } catch {
              reject(new Ton618ApiError("Invalid upload response from server", { status: xhr.status }));
            }
            return;
          }
          let code: string | undefined = xhr.status === 413 ? "payload_too_large" : undefined;
          let message = xhr.status === 413 ? "File exceeds the 100 MiB Drive limit." : `Upload failed (${xhr.status})`;
          try {
            if (text) {
              const parsed = JSON.parse(text) as Record<string, unknown>;
              if (typeof parsed.code === "string") code = parsed.code;
              if (typeof parsed.error === "string") message = parsed.error;
              else if (typeof parsed.message === "string") message = parsed.message;
            }
          } catch {
            // Non-JSON error body
          }
          reject(new Ton618ApiError(message, { status: xhr.status, code }));
        };
        xhr.onerror = () => {
          if (settled) return;
          settled = true;
          done();
          reject(new Error("Upload failed — check your connection."));
        };
        xhr.onabort = () => {
          if (settled) return;
          settled = true;
          done();
          const err = new Error("Upload cancelled");
          err.name = "AbortError";
          reject(err);
        };
        xhr.send(form);
      });
    }

    const response = await this.fetchImpl(url, {
      method: "POST",
      headers,
      body: form,
      credentials: "include",
      signal,
    });
    if (!response.ok) {
      let code: string | undefined = response.status === 413 ? "payload_too_large" : undefined;
      let message = response.status === 413 ? "File exceeds the 100 MiB Drive limit." : `Upload failed (${response.status})`;
      try {
        const text = await response.text();
        if (text) {
          const parsed = JSON.parse(text) as Record<string, unknown>;
          if (typeof parsed.code === "string") code = parsed.code;
          if (typeof parsed.error === "string") message = parsed.error;
          else if (typeof parsed.message === "string") message = parsed.message;
        }
      } catch {
        // Non-JSON error body
      }
      throw new Ton618ApiError(message, { status: response.status, code });
    }
    onProgress?.(1);
    return (await response.json()) as DriveUploadResponse;
  }

  createDriveFolder(captainId: string, path: string): Promise<DriveEntry> {
    const safeCaptainId = validateDriveCaptainId(captainId);
    const cleanPath = validateDrivePathSegments(path).join("/");
    return this.request<DriveEntry>(`/api/drive/${enc(safeCaptainId)}/folders`, {
      method: "POST",
      body: { path: cleanPath },
    });
  }

  moveDriveEntry(input: MoveDriveEntryInput): Promise<DriveEntry> {
    const safeCaptainId = validateDriveCaptainId(input.captainId);
    const cleanFrom = validateDrivePathSegments(input.from).join("/");
    const cleanTo = validateDrivePathSegments(input.to).join("/");
    return this.request<DriveEntry>(`/api/drive/${enc(safeCaptainId)}/move`, {
      method: "POST",
      body: { from: cleanFrom, to: cleanTo, overwrite: input.overwrite ?? false },
    });
  }

  restoreDriveVersion(input: RestoreDriveVersionInput): Promise<DriveEntry> {
    const safeCaptainId = validateDriveCaptainId(input.captainId);
    const cleanPath = validateDrivePathSegments(input.path).join("/");
    return this.request<DriveEntry>(`/api/drive/${enc(safeCaptainId)}/restore`, {
      method: "POST",
      body: { path: cleanPath, version: input.version },
    });
  }

  deleteDriveEntry(input: DeleteDriveEntryInput): Promise<DriveDeleteResponse> {
    const fileUrl = buildDriveFilePath(input.captainId, input.path);
    return this.request<DriveDeleteResponse>(fileUrl, {
      method: "DELETE",
      query: { recursive: input.recursive ? "1" : undefined },
    });
  }
}
