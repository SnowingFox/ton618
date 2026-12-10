import type {
  ApprovalDecision,
  EffortLevel,
  HarnessId,
  PlanDecision,
  QuestionAnswers,
} from "../protocol/blocks";
import type {
  Connector,
  ConnectorReplyResult,
  ConnectorTestResult,
  CreateConnectorInput,
  ExternalConversation,
  ListExternalConversationsParams,
  UpdateConnectorInput,
} from "../protocol/connectors";
import type { ModelCatalogEntry, ModelRouteKind, QuotaStatus } from "../protocol/models";
import type {
  BackgroundJob,
  CaptainCard,
  CreateCaptainInput,
  FleetSummary,
  GatewayRelayStatus,
  BtwAnswer,
  BtwQuestionInput,
  ProvisionCloudDevboxInput,
  RewindTurnInput,
  RewindTurnResult,
  SteerReceipt,
  ThreadContextUsage,
  UpdateCaptainInput,
  UsageAnalyticsResponse,
  UsageQuery,
} from "../protocol/fleet";
import type { BotMemory, BotSoul } from "../protocol/fleet";
import type {
  BootstrapResponse,
  DiscoveredProvider,
  MCPServer,
  MCPServerScope,
  MCPTransport,
  ProviderConfig,
  ProviderKind,
  ProviderWireApi,
  UserPreferences,
} from "../protocol/providers";
import type {
  BranchList,
  DirEntry,
  DockerAction,
  DockerContainerInfo,
  DockerTargetConfig,
  ExecutionTarget,
  GitHubRepo,
  GitHeadInfo,
  GitHubStatus,
  GitStatusAndDiff,
  NodeInfo,
  PermissionMode,
  Project,
  ProjectFileContent,
  ProjectOverview,
  SSHConfigHost,
  SSHTargetConfig,
  SkillEntry,
  TargetFileEntry,
  TargetKind,
  Thread,
  ThreadDetail,
  ThreadGitInfo,
  ThreadStatus,
  ThreadWorktreeMode,
  ThreadWorktreeResult,
  TurnAttachment,
  TurnRecord,
  WorktreeInfo,
  WorktreeList,
} from "../protocol/targets";
import type {
  BrowserCommand,
  BrowserHostStatus,
  BrowserTab,
  OpenBrowserTabInput,
} from "../protocol/browser";

export interface HealthResponse {
  ok: boolean;
  status: string;
  version?: string;
  time?: string;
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

export interface ListThreadsParams {
  projectId?: string;
  targetId?: string;
  status?: ThreadStatus;
  archived?: boolean;
  captainId?: string;
  isCaptain?: boolean;
  q?: string;
  limit?: number;
  offset?: number;
}

export interface CreateThreadInput {
  projectId?: string;
  targetId?: string;
  cwd?: string;
  branch?: string;
  createWorktree?: boolean;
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
}

/**
 * POST /threads/{id}/turns answered with 202 when a live turn on the thread accepted the
 * message as a steer (e.g. Claude waiting on background subagents) instead of starting a turn.
 */
export interface SteeredTurnResponse extends SteerReceipt {
  steered: true;
}

/** Either the newly started turn, or a steer receipt when the message joined a live turn. */
export type SendTurnResult = TurnRecord | SteeredTurnResponse;

export function isSteeredTurnResponse(
  res: SendTurnResult | undefined,
): res is SteeredTurnResponse {
  return Boolean(res && (res as SteeredTurnResponse).steered === true);
}

export interface EditTurnInput {
  message: string;
  harness?: HarnessId;
  modelKey?: string;
  routeId?: string;
  effort?: EffortLevel;
  fastMode?: boolean;
  planMode?: boolean;
  permissionMode?: PermissionMode;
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

export interface Ton618ApiClientOptions {
  baseUrl: string;
  fetch?: typeof globalThis.fetch;
  headers?: Record<string, string>;
  getAuthToken?: () => string | null | undefined;
}

export class Ton618ApiError extends Error {
  readonly status: number;
  readonly code: string;
  readonly details?: unknown;

  constructor(
    message: string,
    options: { status: number; code?: string; details?: unknown },
  ) {
    super(message);
    this.name = "Ton618ApiError";
    this.status = options.status;
    this.code = options.code ?? `http_${options.status}`;
    this.details = options.details;
  }
}

interface RequestOptions {
  method?: "GET" | "POST" | "PUT" | "PATCH" | "DELETE";
  body?: unknown;
  query?: Record<string, string | number | boolean | undefined | null>;
  signal?: AbortSignal;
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

  private async request<T>(path: string, options: RequestOptions = {}): Promise<T> {
    const method = options.method ?? "GET";
    const headers: Record<string, string> = {
      Accept: "application/json",
      ...this.defaultHeaders,
    };

    const token = this.getAuthToken?.();
    if (token) {
      headers.Authorization = `Bearer ${token}`;
    }

    let bodyStr: string | undefined;
    if (options.body !== undefined) {
      headers["Content-Type"] = "application/json";
      bodyStr = JSON.stringify(options.body);
    }

    const response = await this.fetchImpl(this.buildUrl(path, options.query), {
      method,
      headers,
      body: bodyStr,
      signal: options.signal,
    });

    if (!response.ok) {
      let code: string | undefined;
      let message = `${method} ${path} failed with status ${response.status}`;
      let details: unknown;
      try {
        const text = await response.text();
        if (text) {
          const parsed = JSON.parse(text) as Record<string, unknown>;
          details = parsed;
          if (typeof parsed.code === "string") {
            code = parsed.code;
          }
          if (typeof parsed.error === "string") {
            message = parsed.error;
          } else if (typeof parsed.message === "string") {
            message = parsed.message;
          }
        }
      } catch {
        // Response body was not JSON; keep default message.
      }
      throw new Ton618ApiError(message, {
        status: response.status,
        code,
        details,
      });
    }

    if (response.status === 204) {
      return undefined as T;
    }

    const text = await response.text();
    if (!text) {
      return undefined as T;
    }
    return JSON.parse(text) as T;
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

  async discoverSshHosts(
    nodeId?: string,
    signal?: AbortSignal,
  ): Promise<SSHConfigHost[]> {
    const data = await this.request<unknown>("/api/targets/discover/ssh", {
      query: { nodeId },
      signal,
    });
    return asArray<SSHConfigHost>(data);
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
            captainId: params.captainId,
            isCaptain: params.isCaptain,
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
      body: input,
    });
  }

  getThread(id: string, signal?: AbortSignal): Promise<ThreadDetail> {
    return this.request<ThreadDetail>(`/api/threads/${enc(id)}`, { signal });
  }

  updateThread(id: string, patch: UpdateThreadInput): Promise<Thread> {
    return this.request<Thread>(`/api/threads/${enc(id)}`, {
      method: "PATCH",
      body: patch,
    });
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

  setThreadWorktree(
    id: string,
    input: SetThreadWorktreeInput,
  ): Promise<ThreadWorktreeResult> {
    return this.request<ThreadWorktreeResult>(
      `/api/threads/${enc(id)}/worktree`,
      { method: "POST", body: input },
    );
  }

  // Turns & Thread Controls
  /** Start a turn, or steer the live one when the thread already has a running turn. */
  sendTurn(threadId: string, input: SendTurnInput): Promise<SendTurnResult> {
    return this.request<SendTurnResult>(`/api/threads/${enc(threadId)}/turns`, {
      method: "POST",
      body: input,
    });
  }

  editTurn(
    threadId: string,
    turnId: string,
    input: EditTurnInput,
  ): Promise<TurnRecord> {
    return this.request<TurnRecord>(
      `/api/threads/${enc(threadId)}/turns/${enc(turnId)}/edit`,
      {
        method: "POST",
        body: input,
      },
    );
  }

  cancelTurn(threadId: string): Promise<void> {
    return this.request<void>(`/api/threads/${enc(threadId)}/cancel`, {
      method: "POST",
    });
  }

  /** Queue a steer message; resolves with a receipt (older servers return nothing). */
  steerTurn(
    threadId: string,
    text: string,
    attachments?: TurnAttachment[],
  ): Promise<SteerReceipt | undefined> {
    return this.request<SteerReceipt | undefined>(
      `/api/threads/${enc(threadId)}/steer`,
      {
        method: "POST",
        body: attachments?.length ? { text, attachments } : { text },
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

  /** Ask a /btw side question without affecting the main conversation. */
  askBtw(threadId: string, input: BtwQuestionInput): Promise<BtwAnswer> {
    return this.request<BtwAnswer>(`/api/threads/${enc(threadId)}/btw`, {
      method: "POST",
      body: input,
    });
  }

  deleteBtw(threadId: string, btwId: string): Promise<void> {
    return this.request<void>(
      `/api/threads/${enc(threadId)}/btw/${enc(btwId)}`,
      { method: "DELETE" },
    );
  }

  clearBtw(threadId: string): Promise<void> {
    return this.request<void>(`/api/threads/${enc(threadId)}/btw`, {
      method: "DELETE",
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

  // Background jobs (harness install, cloud devbox provisioning)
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

  provisionCloudDevbox(
    input: ProvisionCloudDevboxInput = {},
  ): Promise<BackgroundJob> {
    return this.request<BackgroundJob>("/api/targets/cloud", {
      method: "POST",
      body: input,
    });
  }

  // Gateway relay
  getGatewayStatus(signal?: AbortSignal): Promise<GatewayRelayStatus> {
    return this.request<GatewayRelayStatus>("/api/gateway/status", { signal });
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
  ): Promise<Thread[]> {
    const data = await this.request<unknown>(
      `/api/captains/${enc(captainId)}/crew`,
      { query: { archived: includeArchived ? "true" : undefined }, signal },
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

  /** Send a reply into an external conversation (Lark chat, GitHub issue/PR) through its connector. */
  replyExternalConversation(
    conversationId: string,
    text: string,
  ): Promise<ConnectorReplyResult> {
    return this.request<ConnectorReplyResult>(
      `/api/connectors/conversations/${enc(conversationId)}/reply`,
      { method: "POST", body: { text } },
    );
  }
}
