/** Auth, API keys, connectors & grants — mirrors server/internal/{auth,grants}. */

export type ApiKeyScope =
  | "*"
  | "gateway"
  | "threads"
  | "machines"
  | "read"
  | "admin";

export interface ApiKey {
  id: string;
  workspaceId: string;
  userId?: string;
  name: string;
  /** Display prefix, e.g. "ton_sk_ab12cd". */
  prefix: string;
  scopes: ApiKeyScope[];
  kind: "user" | "service";
  rateLimitRpm: number;
  lastUsedAt?: string;
  expiresAt?: string;
  revokedAt?: string;
  createdAt: string;
}

export interface CreateApiKeyInput {
  name: string;
  scopes?: ApiKeyScope[];
  kind?: "user" | "service";
  expiresInDays?: number;
}

/** Returned once on creation; `secret` is never shown again. */
export interface CreatedApiKey {
  key: ApiKey;
  secret: string;
}

export interface WhoAmI {
  kind: "local_owner" | "user" | "node" | "turn" | "anonymous";
  workspaceId: string;
  userId?: string;
  role?: "owner" | "admin" | "member";
  apiKeyId?: string;
  scopes?: ApiKeyScope[];
  nodeId?: string;
  machineId?: string;
}

export type ConnectorId = "github" | "lark" | (string & {});

export interface ConnectorAccount {
  id: string;
  workspaceId: string;
  connector: ConnectorId;
  accountLabel: string;
  source: string;
  status: "connected" | "needs_reconnect" | "disabled";
  scopes: string[];
  lastCheckedAt?: string;
  createdAt: string;
}

export type GrantAction = "read" | "write" | "admin";

export interface PermissionGrant {
  id: string;
  workspaceId: string;
  connector: ConnectorId;
  accountId?: string;
  principalType: "workspace" | "user" | "project" | "machine" | "thread" | "api_key";
  principalId: string;
  resource: string;
  actions: GrantAction[];
  expiresAt?: string;
  createdBy?: string;
  createdAt: string;
}

export interface CreateGrantInput {
  connector: ConnectorId;
  accountId?: string;
  principalType: PermissionGrant["principalType"];
  principalId?: string;
  resource?: string;
  actions: GrantAction[];
  expiresInDays?: number;
}

export interface ConnectorInfo {
  id: ConnectorId;
  name: string;
  /** Resource syntax hint, e.g. "repo:owner/name". */
  resourceHint: string;
  accounts: ConnectorAccount[];
}

// ==================== GitHub App & sign-in (W14) ====================

/** The platform GitHub App (GET /api/github-app); never carries secrets. */
export interface GitHubAppInfo {
  appId: number;
  slug: string;
  name: string;
  owner: string;
  ownerType?: string;
  htmlUrl: string;
  clientId: string;
  installUrl: string;
  settingsUrl: string;
  permissions: Record<string, string>;
  createdAt: string;
}

export interface GitHubInstallation {
  id: number;
  account: string;
  accountId: number;
  accountType: string;
  repositorySelection: "all" | "selected" | (string & {});
  repositories: string[];
  suspendedAt?: string;
  htmlUrl?: string;
}

export interface GitHubAppStatus {
  configured: boolean;
  app?: GitHubAppInfo;
  installations: GitHubInstallation[];
  installationsError?: string;
}

export interface GitHubAppManifestInput {
  org?: string;
  name?: string;
  baseUrl?: string;
}

/** POST /api/github-app/manifest: what a browser POSTs to GitHub. */
export interface GitHubAppManifestForm {
  postUrl: string;
  manifest: string;
  state: string;
  baseUrl: string;
}

export interface DeletedGitHubApp {
  deleted: boolean;
  slug: string;
  settingsUrl: string;
  message: string;
}

/** GET /api/auth/providers (public). */
export interface AuthProviders {
  github: boolean;
  appSlug?: string;
  installUrl?: string;
  localMode: boolean;
}

/** GET /api/auth/me: the caller with their GitHub link. */
export interface AuthMe extends WhoAmI {
  name?: string;
  email?: string;
  avatarUrl?: string;
  githubLogin?: string;
  githubId?: number;
  signedIn: boolean;
}

export interface WorkspaceUser {
  id: string;
  name: string;
  email: string;
  role: "owner" | "admin" | "member";
  avatarUrl?: string;
  githubLogin?: string;
  githubId?: number;
  createdAt: string;
}
