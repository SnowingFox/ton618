/** Settings → Integrations (GET /api/integrations, /api/integrations/github). */

export type IntegrationId = "github" | "git_hosts" | "lark" | "mcp" | (string & {});

export type IntegrationStatus =
  | "connected"
  | "not_connected"
  | "needs_reconnect"
  | "unavailable";

export interface IntegrationSummary {
  id: IntegrationId;
  status: IntegrationStatus;
  /** Short detail such as "@octocat · 2 accounts" or "3 servers". */
  summary?: string;
}

export interface GitHubIntegrationAccount {
  login: string;
  avatarUrl?: string;
  /** False when the stored token expired and the user must reconnect. */
  connected: boolean;
}

export interface GitHubIntegrationInstallation {
  id: number;
  account: string;
  accountType: "User" | "Organization" | (string & {});
  avatarUrl?: string;
  repositorySelection: "all" | "selected" | (string & {});
  /** Selected repositories (0 when the installation covers all repositories). */
  repositoryCount: number;
  suspended: boolean;
  suspendedAt?: string;
  /** GitHub page where an account admin changes the installation's repositories. */
  manageUrl: string;
  linked: boolean;
  updatedAt: string;
}

export interface GitHubIntegration {
  appConfigured: boolean;
  /** env: the deployment's own app; manifest: registered from TON 618 (self-hosting). */
  appSource?: "env" | "manifest" | (string & {});
  appSlug?: string;
  appName?: string;
  installUrl?: string;
  account: GitHubIntegrationAccount | null;
  installations: GitHubIntegrationInstallation[];
  needsUserAuth: boolean;
  /** Owner/admin: may unlink installations and register a self-host app. */
  canManage: boolean;
  configProblem?: string;
}

export interface ConnectGitHubIntegrationInput {
  /** Site-relative path to come back to (default /settings/integrations/github). */
  returnTo?: string;
  /** "connect" forces the account authorization (Reconnect); default picks install when connected. */
  intent?: "connect" | "install";
}

export interface ConnectGitHubIntegrationResult {
  url: string;
  intent: "connect" | "install";
}

export interface GitHubIntegrationRepo {
  nameWithOwner: string;
  fullName: string;
  name: string;
  owner: string;
  description?: string;
  defaultBranch: string;
  isPrivate: boolean;
  private: boolean;
  url: string;
  cloneUrl?: string;
  htmlUrl?: string;
  sshUrl?: string;
  updatedAt?: string;
  installationId: number;
}

export interface SyncGitHubIntegrationResult {
  installations: GitHubIntegrationInstallation[];
  needsUserAuth: boolean;
}

/** Per-user sealed credentials for GitLab.com and self-hosted GitLab-compatible git hosts (TON-230). */
export type GitHostKind = "github" | "gitlab" | "git";
export type GitHostTokenKind = "pat" | "oauth";

export interface GitHostToken {
  id: string;
  host: string;
  hostKind: "gitlab" | "git" | (string & {});
  tokenKind: GitHostTokenKind | (string & {});
  accountLogin?: string;
  accountEmail?: string;
  gitUsername?: string;
  tokenHint?: string;
  scopes: string[];
  allowSandbox?: boolean;
  expiresAt?: string;
  lastVerifiedAt?: string;
  createdAt: string;
  updatedAt: string;
}

export interface SaveGitHostTokenInput {
  host: string;
  hostKind?: "gitlab" | "git";
  tokenKind?: GitHostTokenKind;
  token: string;
  refreshToken?: string;
  gitUsername?: string;
  allowSandbox?: boolean;
  verify?: boolean;
  /** Optional HTTPS repository URL on the same host to verify generic HTTPS Git tokens before saving. */
  probeRepoUrl?: string;
}

export interface SaveGitHostTokenResult {
  token: GitHostToken;
  version?: string;
}

export interface TestGitHostTokenResult {
  ok: boolean;
  token: GitHostToken;
  version?: string;
  message?: string;
}

export interface GitHostRepoRef {
  hostKind: GitHostKind;
  host: string;
  repoPath: string;
  owner: string;
  name: string;
  httpsUrl: string;
  webUrl: string;
  apiBaseUrl?: string;
  scheme?: string;
}

export interface GitHostProbeResult {
  host: string;
  hostKind: GitHostKind;
  detected: boolean;
  apiBaseUrl?: string;
  version?: string;
  authRequired?: boolean;
}

export interface GitHostDetectResult {
  ref: GitHostRepoRef;
  hasToken: boolean;
  tokenHost?: string;
  accountLogin?: string;
  cloudReady: boolean;
  probe?: GitHostProbeResult;
}

export interface CreateGitHostPullInput {
  repoUrl?: string;
  repo?: string;
  threadId?: string;
  projectId?: string;
  head: string;
  base: string;
  title: string;
  body?: string;
  draft?: boolean;
}

export interface GitHostChangeRequest {
  number: number;
  hostKind: GitHostKind;
  host: string;
  kind: "pr" | "mr" | (string & {});
  repoPath: string;
  repoName: string;
  title: string;
  htmlUrl: string;
  state: string;
  draft: boolean;
  merged: boolean;
  headRef: string;
  headSha?: string;
  baseRef: string;
  updatedAt?: string;
  checksState?: string;
  author?: string;
  mergedAt?: string;
  closedAt?: string;
}

export interface CreateGitHostPullResult {
  pullRequest: GitHostChangeRequest;
  repo: string;
  host: string;
  hostKind: GitHostKind;
  via: string;
}

