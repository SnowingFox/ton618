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
