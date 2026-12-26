import type {
  CodexDeviceSession,
  SubscriptionComputer,
  ComputerSignIn,
  ComputerAction,
  ModelCatalogEntry,
  ModelConnection,
  ModelRouteKind,
  QuotaStatus,
} from "../protocol/models";
import type {
  GatewayRelayStatus,
  UsageAnalyticsResponse,
  UsageQuery,
} from "../protocol/fleet";
import type {
  BootstrapResponse,
  DiscoveredProvider,
  ProviderConfig,
  ProviderKind,
  ProviderWireApi,
} from "../protocol/providers";
import type {
  NodeInfo,
} from "../protocol/targets";
import type { StorageHealthSummary } from "./client-billing-admin";
import {
  type Ton618ApiTransport,
  type StripThis,
  enc,
  asArray,
} from "./client-transport";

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

export const providerClientMethods = {
  // Health & Bootstrap
  health(this: Ton618ApiTransport, signal?: AbortSignal): Promise<HealthResponse> {
    return this.request<HealthResponse>("/api/health", { signal });
  },

  bootstrap(this: Ton618ApiTransport, signal?: AbortSignal): Promise<BootstrapResponse> {
    return this.request<BootstrapResponse>("/api/bootstrap", { signal });
  },

  // Updates
  getUpdates(this: Ton618ApiTransport, signal?: AbortSignal): Promise<UpdateCheckResponse> {
    return this.request<UpdateCheckResponse>("/api/updates", { signal });
  },

  checkUpdates(this: Ton618ApiTransport, signal?: AbortSignal): Promise<UpdateCheckResponse> {
    return this.request<UpdateCheckResponse>("/api/updates/check", {
      method: "POST",
      signal,
    });
  },

  // Nodes
  async listNodes(this: Ton618ApiTransport, signal?: AbortSignal): Promise<NodeInfo[]> {
    const data = await this.request<unknown>("/api/nodes", { signal });
    return asArray<NodeInfo>(data);
  },

  /** Keep a Mac awake while agents work on it (TON-473). Its owner only. */
  setKeepAwake(this: Ton618ApiTransport, nodeId: string, on: boolean): Promise<NodeInfo> {
    return this.request<NodeInfo>(`/api/nodes/${enc(nodeId)}/keep-awake`, { method: "PUT", body: { on } });
  },

  // Providers
  async listProviders(this: Ton618ApiTransport, signal?: AbortSignal): Promise<ProviderConfig[]> {
    const data = await this.request<unknown>("/api/providers", { signal });
    return asArray<ProviderConfig>(data);
  },

  createProvider(this: Ton618ApiTransport, input: CreateProviderInput): Promise<ProviderConfig> {
    return this.request<ProviderConfig>("/api/providers", {
      method: "POST",
      body: input,
    });
  },

  updateProvider(
    this: Ton618ApiTransport,
    id: string,
    input: UpdateProviderInput,
  ): Promise<ProviderConfig> {
    return this.request<ProviderConfig>(`/api/providers/${enc(id)}`, {
      method: "PATCH",
      body: input,
    });
  },

  probeProvider(this: Ton618ApiTransport, input: ProbeProviderInput): Promise<ProbeProviderResult> {
    return this.request<ProbeProviderResult>("/api/providers/probe", {
      method: "POST",
      body: input,
    });
  },

  deleteProvider(this: Ton618ApiTransport, id: string): Promise<void> {
    return this.request<void>(`/api/providers/${enc(id)}`, {
      method: "DELETE",
    });
  },

  async discoverProviders(this: Ton618ApiTransport, nodeId?: string): Promise<DiscoveredProvider[]> {
    const data = await this.request<unknown>("/api/providers/discover", {
      method: "POST",
      body: nodeId ? { nodeId } : {},
    });
    return asArray<DiscoveredProvider>(data);
  },

  refreshProvider(
    this: Ton618ApiTransport,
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
  },

  disconnectProvider(this: Ton618ApiTransport, id: string): Promise<DisconnectProviderResult> {
    return this.request<DisconnectProviderResult>(
      `/api/providers/${enc(id)}/disconnect`,
      {
        method: "POST",
        body: {},
      },
    );
  },

  reconnectProvider(this: Ton618ApiTransport, id: string): Promise<ReconnectProviderResult> {
    return this.request<ReconnectProviderResult>(
      `/api/providers/${enc(id)}/reconnect`,
      {
        method: "POST",
        body: {},
      },
    );
  },

  // Models & Quotas
  async listModels(this: Ton618ApiTransport, signal?: AbortSignal): Promise<ModelCatalogEntry[]> {
    const data = await this.request<unknown>("/api/models", { signal });
    return asArray<ModelCatalogEntry>(data);
  },

  async listQuotas(this: Ton618ApiTransport, signal?: AbortSignal): Promise<QuotaStatus[]> {
    const data = await this.request<unknown>("/api/quotas", { signal });
    return asArray<QuotaStatus>(data);
  },

  async probeQuotas(this: Ton618ApiTransport, targetId?: string): Promise<QuotaStatus[]> {
    const data = await this.request<unknown>("/api/quotas/probe", {
      method: "POST",
      body: targetId ? { targetId } : {},
    });
    return asArray<QuotaStatus>(data);
  },

  // Gateway relay
  getGatewayStatus(this: Ton618ApiTransport, signal?: AbortSignal): Promise<GatewayRelayStatus> {
    return this.request<GatewayRelayStatus>("/api/gateway/status", { signal });
  },

  subscriptionComputers(this: Ton618ApiTransport, signal?: AbortSignal) {
    return this.request<SubscriptionComputer[]>("/api/model-connections/computer", { signal });
  },

  computerAction(this: Ton618ApiTransport, input: ComputerAction) {
    return this.request<ComputerSignIn>("/api/model-connections/computer", { method: "POST", body: input });
  },

  computerSignIn(this: Ton618ApiTransport, id: string, signal: AbortSignal) {
    return this.request<ComputerSignIn>(`/api/model-connections/computer/${enc(id)}`, { signal });
  },

  cancelComputerSignIn(this: Ton618ApiTransport, id: string) {
    return this.request<void>(`/api/model-connections/computer/${enc(id)}`, { method: "DELETE" });
  },

  // Model connections: user-level subscriptions signed in on the web.
  async listModelConnections(this: Ton618ApiTransport, signal?: AbortSignal): Promise<ModelConnection[]> {
    const data = await this.request<ModelConnection[] | null>("/api/model-connections", { signal });
    return Array.isArray(data) ? data : [];
  },

  /** Start an OpenAI device-code sign-in for a Codex (ChatGPT) subscription. */
  startCodexDevice(this: Ton618ApiTransport): Promise<CodexDeviceSession> {
    return this.request<CodexDeviceSession>("/api/model-connections/codex/device", {
      method: "POST",
    });
  },

  getCodexDevice(this: Ton618ApiTransport, sessionId: string, signal?: AbortSignal): Promise<CodexDeviceSession> {
    return this.request<CodexDeviceSession>(
      `/api/model-connections/codex/device/${enc(sessionId)}`,
      { signal },
    );
  },

  cancelCodexDevice(this: Ton618ApiTransport, sessionId: string): Promise<void> {
    return this.request<void>(`/api/model-connections/codex/device/${enc(sessionId)}`, {
      method: "DELETE",
    });
  },

  deleteModelConnection(this: Ton618ApiTransport, id: string): Promise<void> {
    return this.request<void>(`/api/model-connections/${enc(id)}`, { method: "DELETE" });
  },

  // Usage analytics
  getUsage(
    this: Ton618ApiTransport,
    query: UsageQuery = {},
    signal?: AbortSignal,
  ): Promise<UsageAnalyticsResponse> {
    const { range, from, to, harness, member, limit } = query;
    return this.request<UsageAnalyticsResponse>("/api/usage", {
      query: {
        range: range === "custom" ? undefined : range,
        from: range === "custom" ? from : undefined,
        to: range === "custom" ? to : undefined,
        harness: harness && harness !== "all" ? harness : undefined,
        member: member || undefined,
        limit,
      },
      signal,
    });
  },
};

export type ProviderClientMethods = StripThis<typeof providerClientMethods>;
