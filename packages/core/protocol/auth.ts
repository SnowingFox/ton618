/** Auth, API keys, connectors & grants — mirrors server/internal/{auth,grants}. */
import type { User, Workspace } from "./providers";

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
  /** True for the server operator (or local owner in local mode). */
  operator?: boolean;
  /** Active workspace kind: "personal" | "team". */
  workspaceKind?: "personal" | "team" | (string & {});
  /** Member count in the active workspace. */
  workspaceMemberCount?: number;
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
  google?: boolean;
  sso?: boolean;
  ssoName?: string;
  email?: boolean;
  emailProvider?: string;
  /** This server sends email, so an email invitation reaches the person (TON-197). */
  inviteEmails?: boolean;
  /** Username + password sign-in (TON618_PASSWORD_SIGNIN, a testing convenience; off by default). */
  password?: boolean;
  stripeEnabled?: boolean;
  /** Self-serve checkout on this server (see BillingAccount.checkout). */
  billingCheckout?: "stripe" | "instant" | "unavailable";
  appSlug?: string;
  installUrl?: string;
  localMode: boolean;
  /** Developer mock sign-in (/api/dev/auth/*) is enabled (TON618_DEV_AUTH servers only). */
  devAuth?: boolean;
}

export type WorkspaceSummary = Workspace;

/** GET /api/auth/me: the caller with their profile, workspaces, CSRF token & invitations. */
export interface AuthMe extends WhoAmI {
  name?: string;
  email?: string;
  avatarUrl?: string;
  githubLogin?: string;
  githubId?: number;
  signedIn: boolean;
  onboardedAt?: string;
  csrfToken?: string;
  /** How long the session still lasts; `sessionEndsAt` is that on this device's clock. */
  sessionExpiresInMs?: number;
  sessionEndsAt?: number;
  activeWorkspaceId?: string;
  workspaces?: Workspace[];
  pendingInvitationsCount?: number;
  identities?: string[];
  /** The caller is a developer mock sign-in user (never on a real deployment). */
  isMock?: boolean;
}

/** GET /api/auth/sessions: one place the caller is signed in (TON-118). */
export interface AuthSession {
  id: string;
  /** web (a browser), desktop (the desktop app) or cli (`ton login`). */
  clientKind: "web" | "desktop" | "cli";
  userAgent?: string;
  createdAt: string;
  lastSeenAt: string;
  expiresAt: string;
  /** The session making this request. */
  current: boolean;
}

/** Provider a developer mock user pretends to sign in with. */
export type DevMockProvider = "github" | "google" | "email";

/** GET /api/dev/auth/personas: one preset mock user. */
export interface DevPersona {
  id: string;
  label: string;
  description: string;
  provider: DevMockProvider;
  name: string;
  login?: string;
  email: string;
  onboarded: boolean;
  teamRole?: "admin" | "member";
  invited?: boolean;
  planId: string;
  balanceMicros: number;
}

export interface DevPersonasResponse {
  personas: DevPersona[];
  emailDomain: string;
  providers: DevMockProvider[];
}

/** POST /api/dev/auth/login. */
export interface DevAuthLoginInput {
  persona?: string;
  provider?: DevMockProvider;
  email?: string;
  name?: string;
  login?: string;
  onboarded?: boolean;
  fresh?: boolean;
  return?: string;
}

export interface DevAuthLoginResult {
  ok: boolean;
  isMock: true;
  persona?: string;
  provider: string;
  user: User;
  workspaceId: string;
  csrfToken: string;
  return?: string;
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

export interface WorkspaceMember {
  userId: string;
  name: string;
  email: string;
  role: "owner" | "admin" | "member";
  avatarUrl?: string;
  githubLogin?: string;
  joinedAt: string;
}

export interface WorkspaceInvitation {
  id: string;
  workspaceId: string;
  workspaceName: string;
  workspaceSlug: string;
  email: string;
  role: "admin" | "member";
  invitedByName?: string;
  expiresAt: string;
  createdAt: string;
}

/** An admin's invite link for a workspace (TON-197). Admins only. */
export interface WorkspaceInviteLink {
  id: string;
  workspaceId: string;
  role: "admin" | "member";
  /** The link to share (/invite#<token>). Missing when this server can't show it again. */
  url?: string;
  expiresAt: string;
  /** Unset = no limit. */
  maxUses?: number;
  useCount: number;
  createdByName?: string;
  createdAt: string;
}

/** What someone who opened an invite link sees (POST /api/invite-links/lookup|accept). */
export interface InviteLinkInfo {
  workspaceId: string;
  workspaceName: string;
  workspaceSlug: string;
  role: "admin" | "member";
  invitedByName?: string;
  invitedByAvatarUrl?: string;
  expiresAt: string;
  memberCount: number;
  /** The caller is already in this workspace. */
  alreadyMember: boolean;
  /** accept only: this call added the caller. */
  joined?: boolean;
}

export interface OnboardingCompleteInput {
  workspaceKind?: "personal" | "team";
  workspaceName?: string;
  defaultThreadVisibility?: "workspace" | "private";
  allowPrivateThreads?: boolean;
  displayName?: string;
  avatarUrl?: string;
  themeMode?: string;
  bgEffect?: string;
  inviteEmails?: string[];
}

export interface EmailOtpStartResult {
  ok: boolean;
  cooldownSeconds: number;
  provider?: string;
}

export interface EmailOtpVerifyResult {
  ok: boolean;
  desktopUrl?: string;
  user?: unknown;
  workspaceId?: string;
  csrfToken?: string;
  return?: string;
}

export interface WorkspaceSkill {
  id: string;
  workspaceId?: string;
  ownerUserId?: string;
  scope: "workspace" | "personal";
  name: string;
  description?: string;
  source?: string;
  content: string;
  files?: Record<string, string>;
  enabled: boolean;
  createdAt: string;
  updatedAt: string;
}

export interface LocalSkillCandidate {
  name: string;
  description?: string;
  source: "claude-code" | "codex" | "agents" | (string & {});
  path?: string;
  content: string;
  files?: Record<string, string>;
}

export interface LocalMCPCandidate {
  name: string;
  source: string;
  transport: string;
  command?: string;
  args?: string[];
  url?: string;
  env?: Record<string, string>;
  headers?: Record<string, string>;
}

export interface LocalDiscoveryResult {
  desktopRequired: boolean;
  skills: LocalSkillCandidate[];
  mcpServers: LocalMCPCandidate[];
}

export interface DesktopEnrollInput {
  name?: string;
  hostname: string;
  os: string;
  arch: string;
  fingerprint: string;
}

export interface DesktopEnrollResult {
  nodeId: string;
  nodeToken: string;
  wsUrl: string;
  workspaceId: string;
}

export interface LocalAuthProbeResult {
  magpie: {
    reachable: boolean;
    url?: string;
    modelCount?: number;
  };
  claudeCode: {
    login: "subscription" | "api-key" | "signed-out" | "missing" | "unknown";
    plan?: string | null;
  };
  codex: {
    login: "subscription" | "api-key" | "signed-out" | "missing" | "unknown";
    plan?: string | null;
  };
}
