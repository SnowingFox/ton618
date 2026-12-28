import type {
  MCPServer,
  MCPServerScope,
  MCPTransport,
  UserPreferences,
} from "../protocol/providers";
import type {
  MachineDetail,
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
  ConnectorAccount,
  ConnectorId,
  ConnectorInfo,
  CreateGrantInput,
  GrantAction,
  LocalDiscoveryResult,
  LocalMCPCandidate,
  LocalSkillCandidate,
  PermissionGrant,
  WorkspaceSkill,
} from "../protocol/auth";
import type {
  AdminOverview,
  AdminRun,
  AdminStability,
  AdminTrace,
  AdminUsageOverview,
  AdminUsageRange,
  AdminUsageScope,
  AuditLogEntry,
  GatewayRequestLog,
  MachineMetricsSeries,
  TelemetryEvent,
} from "../protocol/admin";
import {
  type Ton618ApiTransport,
  type StripThis,
  enc,
  asArray,
} from "./client-transport";
import type {
  MachineMetricsRange,
} from "./client-machines";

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

/** GET /api/admin/usage-overview */
export interface AdminUsageOverviewQuery {
  range?: AdminUsageRange;
  scope?: AdminUsageScope;
  tz?: string;
}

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

export const billingAdminClientMethods = {
  // Preferences
  getPreferences(this: Ton618ApiTransport, signal?: AbortSignal): Promise<UserPreferences> {
    return this.request<UserPreferences>("/api/preferences", { signal });
  },

  updatePreferences(
    this: Ton618ApiTransport,
    patch: Partial<UserPreferences>,
  ): Promise<UserPreferences> {
    return this.request<UserPreferences>("/api/preferences", {
      method: "PATCH",
      body: patch,
    });
  },

  // MCP Servers
  async listMcpServers(this: Ton618ApiTransport, signal?: AbortSignal): Promise<MCPServer[]> {
    const data = await this.request<unknown>("/api/mcp-servers", { signal });
    return asArray<MCPServer>(data);
  },

  createMcpServer(this: Ton618ApiTransport, input: CreateMcpServerInput): Promise<MCPServer> {
    return this.request<MCPServer>("/api/mcp-servers", {
      method: "POST",
      body: input,
    });
  },

  deleteMcpServer(this: Ton618ApiTransport, id: string): Promise<void> {
    return this.request<void>(`/api/mcp-servers/${enc(id)}`, {
      method: "DELETE",
    });
  },

  importMCPServers(
    this: Ton618ApiTransport,
    input: ImportMCPServersInput,
  ): Promise<{ imported: number; servers: MCPServer[] }> {
    return this.request<{ imported: number; servers: MCPServer[] }>(
      "/api/mcp-servers/import",
      {
        method: "POST",
        body: input,
      },
    );
  },

  // Workspace & Personal Skills
  async listWorkspaceSkills(this: Ton618ApiTransport, signal?: AbortSignal): Promise<WorkspaceSkill[]> {
    const data = await this.request<unknown>("/api/skills", { signal });
    return asArray<WorkspaceSkill>(data);
  },

  discoverLocalSkillsAndMCP(this: Ton618ApiTransport): Promise<LocalDiscoveryResult> {
    return this.request<LocalDiscoveryResult>("/api/skills/discover-local", {
      method: "POST",
    });
  },

  importWorkspaceSkills(
    this: Ton618ApiTransport,
    input: ImportWorkspaceSkillsInput,
  ): Promise<{ imported: number; skills: WorkspaceSkill[] }> {
    return this.request<{ imported: number; skills: WorkspaceSkill[] }>(
      "/api/skills/import",
      {
        method: "POST",
        body: input,
      },
    );
  },

  updateWorkspaceSkill(
    this: Ton618ApiTransport,
    id: string,
    input: UpdateWorkspaceSkillInput,
  ): Promise<WorkspaceSkill> {
    return this.request<WorkspaceSkill>(`/api/skills/${enc(id)}`, {
      method: "PATCH",
      body: input,
    });
  },

  deleteWorkspaceSkill(this: Ton618ApiTransport, id: string): Promise<void> {
    return this.request<void>(`/api/skills/${enc(id)}`, {
      method: "DELETE",
    });
  },

  // Billing
  async listBillingPlans(this: Ton618ApiTransport, signal?: AbortSignal): Promise<BillingPlan[]> {
    const data = await this.request<unknown>("/api/billing/plans", { signal });
    return asArray<BillingPlan>(data);
  },

  getBillingAccount(this: Ton618ApiTransport, signal?: AbortSignal): Promise<BillingAccount> {
    return this.request<BillingAccount>("/api/billing/account", { signal });
  },

  async listLedger(
    this: Ton618ApiTransport,
    query: CursorPageQuery = {},
    signal?: AbortSignal,
  ): Promise<LedgerEntry[]> {
    const data = await this.request<unknown>("/api/billing/ledger", {
      query: { limit: query.limit, before: query.before },
      signal,
    });
    return asArray<LedgerEntry>(data);
  },

  getBillingUsage(
    this: Ton618ApiTransport,
    query: BillingUsageQuery = {},
    signal?: AbortSignal,
  ): Promise<BillingUsageReport> {
    return this.request<BillingUsageReport>("/api/billing/usage", {
      query: { from: query.from, to: query.to, groupBy: query.groupBy },
      signal,
    });
  },

  getUsageSummary(this: Ton618ApiTransport, query: UsageSummaryQuery = {}, signal?: AbortSignal): Promise<UsageSummary> {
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
  },

  topUp(this: Ton618ApiTransport, input: TopUpInput): Promise<BillingAccount> {
    return this.request<BillingAccount>("/api/admin/billing/topup", {
      method: "POST",
      body: input,
    });
  },

  changePlan(this: Ton618ApiTransport, input: ChangePlanInput): Promise<BillingAccount> {
    return this.request<BillingAccount>("/api/admin/billing/plan", {
      method: "POST",
      body: input,
    });
  },

  updateBillingPolicy(this: Ton618ApiTransport, input: BillingPolicyInput): Promise<BillingAccount> {
    return this.request<BillingAccount>("/api/billing/policy", {
      method: "PATCH",
      body: input,
    });
  },

  checkoutCredits(this: Ton618ApiTransport, input: CheckoutCreditsInput): Promise<BillingCheckoutResult> {
    return this.request<BillingCheckoutResult>("/api/billing/checkout/credits", {
      method: "POST",
      body: input,
    });
  },

  checkoutPlan(this: Ton618ApiTransport, input: CheckoutPlanInput): Promise<BillingCheckoutResult> {
    return this.request<BillingCheckoutResult>("/api/billing/checkout/plan", {
      method: "POST",
      body: input,
    });
  },

  createBillingPortal(this: Ton618ApiTransport, returnUrl?: string): Promise<{ portalUrl: string }> {
    return this.request<{ portalUrl: string }>("/api/billing/portal", {
      method: "POST",
      body: returnUrl ? { returnUrl } : {},
    });
  },

  async listGrants(this: Ton618ApiTransport, signal?: AbortSignal): Promise<PermissionGrant[]> {
    const data = await this.request<unknown>("/api/grants", { signal });
    return asArray<PermissionGrant>(data);
  },

  createGrant(this: Ton618ApiTransport, input: CreateGrantInput): Promise<PermissionGrant> {
    return this.request<PermissionGrant>("/api/grants", {
      method: "POST",
      body: input,
    });
  },

  deleteGrant(this: Ton618ApiTransport, id: string): Promise<void> {
    return this.request<void>(`/api/grants/${enc(id)}`, { method: "DELETE" });
  },

  checkGrant(this: Ton618ApiTransport, input: CheckGrantInput): Promise<CheckGrantResult> {
    return this.request<CheckGrantResult>("/api/grants/check", {
      method: "POST",
      body: input,
    });
  },

  async discoverPermissionConnector(this: Ton618ApiTransport, id: string): Promise<ConnectorAccount[]> {
    const data = await this.request<unknown>(
      `/api/permissions/connectors/${enc(id)}/discover`,
      { method: "POST" },
    );
    return asArray<ConnectorAccount>(data);
  },

  getAdminMachineMetrics(
    this: Ton618ApiTransport,
    id: string,
    range: MachineMetricsRange = "1h",
    signal?: AbortSignal,
  ): Promise<MachineMetricsSeries> {
    return this.request<MachineMetricsSeries>(
      `/api/admin/machines/${enc(id)}/metrics`,
      { query: { range }, signal },
    );
  },

  async listAdminMachines(this: Ton618ApiTransport, signal?: AbortSignal): Promise<MachineDetail[]> {
    const data = await this.request<unknown>("/api/admin/machines", { signal });
    return asArray<MachineDetail>(data);
  },

  // Permission connectors & grants (connector accounts the credential broker mints from;
  // distinct from the bot connectors at /api/connectors)
  async listPermissionConnectors(this: Ton618ApiTransport, signal?: AbortSignal): Promise<ConnectorInfo[]> {
    const data = await this.request<unknown>("/api/permissions/connectors", {
      signal,
    });
    return asArray<ConnectorInfo>(data);
  },

  // Admin observability
  getAdminOverview(
    this: Ton618ApiTransport,
    range: AdminRange = "24h",
    signal?: AbortSignal,
  ): Promise<AdminOverview> {
    return this.request<AdminOverview>("/api/admin/overview", {
      query: { range },
      signal,
    });
  },

  getAdminUsageOverview(
    this: Ton618ApiTransport,
    query: AdminUsageOverviewQuery = {},
    signal?: AbortSignal,
  ): Promise<AdminUsageOverview> {
    return this.request<AdminUsageOverview>("/api/admin/usage-overview", {
      query: {
        range: query.range ?? "30d",
        scope: query.scope ?? "workspace",
        tz: query.tz,
      },
      signal,
    });
  },

  getAdminStorage(this: Ton618ApiTransport, signal?: AbortSignal): Promise<AdminStorageStatus> {
    return this.request<AdminStorageStatus>("/api/admin/storage", { signal });
  },

  async listAdminEvents(
    this: Ton618ApiTransport,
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
  },

  async listAdminRuns(
    this: Ton618ApiTransport,
    query: AdminRunsQuery = {},
    signal?: AbortSignal,
  ): Promise<AdminRun[]> {
    const data = await this.request<unknown>("/api/admin/runs", {
      query: { status: query.status, limit: query.limit, before: query.before },
      signal,
    });
    return asArray<AdminRun>(data);
  },

  getAdminTrace(this: Ton618ApiTransport, turnId: string, signal?: AbortSignal): Promise<AdminTrace> {
    return this.request<AdminTrace>(`/api/admin/runs/${enc(turnId)}/trace`, {
      signal,
    });
  },

  getAdminStability(
    this: Ton618ApiTransport,
    range: AdminRange = "7d",
    signal?: AbortSignal,
  ): Promise<AdminStability> {
    return this.request<AdminStability>("/api/admin/stability", {
      query: { range },
      signal,
    });
  },

  async listGatewayRequests(
    this: Ton618ApiTransport,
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
  },

  async listAuditLog(
    this: Ton618ApiTransport,
    query: AuditLogQuery = {},
    signal?: AbortSignal,
  ): Promise<AuditLogEntry[]> {
    const data = await this.request<unknown>("/api/admin/audit", {
      query: { action: query.action, limit: query.limit, before: query.before },
      signal,
    });
    return asArray<AuditLogEntry>(data);
  },
};

export type BillingAdminClientMethods = StripThis<typeof billingAdminClientMethods>;
