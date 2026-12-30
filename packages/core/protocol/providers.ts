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

/** Prefix of a masked secret value in API responses ("••••wxyz"). */
export const SECRET_MASK_PREFIX = "••••";

/** Whether a value from the API is a masked secret (the real value stays on the server). */
export function isMaskedSecret(value: string | undefined | null): boolean {
  return typeof value === "string" && value.startsWith(SECRET_MASK_PREFIX);
}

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
  /**
   * Custom headers. Values are write-only: responses carry masked values
   * ("••••wxyz", see SECRET_MASK_PREFIX); send a masked value back unchanged to keep it.
   */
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
  /** Write-only values: responses carry masked values (SECRET_MASK_PREFIX). */
  env?: Record<string, string>;
  url?: string;
  /** Write-only values: responses carry masked values (SECRET_MASK_PREFIX). */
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
  /** Sidebar cards this person closed (TON-196): "finish-setup", "magpie-guide", "connect-github". */
  dismissedCards?: DismissibleCard[];
  /** Ads may stand under this person's answers, where the site has ads. Missing on an older server. */
  answerAds?: boolean;
  updatedAt?: string;
}

/** Sidebar cards a person may close; the server keeps only these ids. */
export type DismissibleCard = "finish-setup" | "magpie-guide" | "connect-github";

export interface Workspace {
  id: string;
  name: string;
  slug: string;
  kind?: "personal" | "team";
  defaultThreadVisibility?: "workspace" | "private";
  allowPrivateThreads?: boolean;
  /** Its picture, or "" / left out (TON-622). */
  logoUrl?: string;
  /** Before the numbers of issues without a project; left out: the default, ISS. */
  issuePrefix?: string;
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
  /** Where this server takes repositories from. null: nowhere, a project is a folder on a computer. Missing: a server from before this, so GitHub. */
  codeProvider?: ServerCodeProvider | null;
  /** What Settings > Billing shows. Missing: a server from before the field, or it isn't known. */
  billing?: BillingMode;
}

/** "limits": plans, credits and limits hold. "use": no limit holds, only what was used. "none": nor was anything used. */
export type BillingMode = "limits" | "use" | "none";

export interface ServerCodeProvider {
  /** Also its id in GET /api/integrations and in the lists of the pages. */
  id: string;
  name: string;
  connect: { label: string; page: string };
}
