import type { BackgroundJob, CaptainCard, GatewayRelayStatus } from "./fleet";
import type { EffortLevel, HarnessId } from "./blocks";
import type {
  FavoriteModelSlot,
  ModelCatalogEntry,
  ModelRouteKind,
  QuotaStatus,
} from "./models";
import type { ExecutionTarget, NodeInfo, Project } from "./targets";

export type ProviderKind =
  | "anthropic"
  | "openai"
  | "openai_compatible"
  | "magpie"
  | "openrouter"
  | "bedrock"
  | "vertex"
  | "google"
  | "deepseek"
  | "xai"
  | "zai"
  | "kimi"
  | "ollama"
  | "custom";

export type ProviderWireApi =
  | "anthropic_messages"
  | "responses"
  | "chat_completions";

export interface ProviderConfig {
  id: string;
  workspaceId?: string;
  ownerUserId?: string;
  scope?: "workspace" | "personal";
  name: string;
  kind: ProviderKind | string;
  routeKind: ModelRouteKind;
  baseUrl?: string;
  wireApi?: ProviderWireApi;
  hasApiKey?: boolean;
  apiKeyHint?: string;
  headers?: Record<string, string>;
  models?: string[];
  enabled: boolean;
  discovered?: boolean;
  createdAt: string;
  updatedAt: string;
}

export interface DiscoveredProvider {
  id: string;
  name: string;
  kind: ProviderKind | string;
  routeKind: ModelRouteKind;
  source: string;
  baseUrl?: string;
  available: boolean;
  configured?: boolean;
  accountLabel?: string;
  planTier?: string;
  balance?: string;
  models?: string[];
  details?: Record<string, unknown>;
}

export type MCPTransport = "stdio" | "http" | "sse" | "streamable_http";

export type MCPServerScope = "workspace" | "project" | "user" | "personal";

export interface MCPServer {
  id: string;
  workspaceId?: string;
  ownerUserId?: string;
  projectId?: string;
  name: string;
  transport: MCPTransport;
  scope: MCPServerScope;
  command?: string;
  args?: string[];
  env?: Record<string, string>;
  url?: string;
  headers?: Record<string, string>;
  enabled: boolean;
  status?: "connected" | "disconnected" | "error" | "unknown";
  lastError?: string;
  createdAt: string;
  updatedAt: string;
}

export type ThemeMode = "light" | "dark" | "system";

export type DiffViewMode = "unified" | "split";

export type DiffColorPalette = "red-green" | "blue-orange";

export type BackgroundEffect = "none" | "grain";

export type ModelGroupingMode = "route" | "provider";

export interface UserPreferences {
  themeMode: ThemeMode;
  colorTheme: string;
  codeFontSize: number;
  diffView: DiffViewMode;
  diffColors: DiffColorPalette;
  bgEffect: BackgroundEffect;
  enterToSend: boolean;
  defaultHarness: HarnessId;
  defaultModelKey?: string;
  defaultRouteId?: string;
  defaultEffort: EffortLevel;
  defaultFastMode: boolean;
  modelGrouping: ModelGroupingMode;
  favorites: FavoriteModelSlot[];
  updatedAt?: string;
}

export interface Workspace {
  id: string;
  name: string;
  slug: string;
  kind?: "personal" | "team";
  defaultThreadVisibility?: "workspace" | "private";
  allowPrivateThreads?: boolean;
  creditsFallback?: "ask_before_credits" | "auto_credits" | "block";
  role?: "owner" | "admin" | "member";
  createdAt: string;
  updatedAt: string;
}

export interface User {
  id: string;
  defaultWorkspaceId?: string;
  name: string;
  email?: string;
  avatarUrl?: string;
  role?: string;
  onboardedAt?: string;
  emailVerifiedAt?: string;
  createdAt?: string;
}

export interface BootstrapResponse {
  version?: string;
  authMode: "local" | "jwt" | string;
  user: User;
  workspace: Workspace;
  nodes: NodeInfo[];
  targets: ExecutionTarget[];
  projects: Project[];
  providers: ProviderConfig[];
  models: ModelCatalogEntry[];
  quotas: QuotaStatus[];
  preferences: UserPreferences;
  captains?: CaptainCard[];
  jobs?: BackgroundJob[];
  gatewayStatus?: GatewayRelayStatus;
}
