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
  /** Repositories both the person and the app reach there. */
  repositoryCount: number;
  suspended: boolean;
  suspendedAt?: string;
  /** GitHub page where an account admin changes the installation's repositories. */
  manageUrl: string;
  /** Permissions the app asks for that an owner of the account hasn't accepted yet. */
  pendingPermissions?: string[];
}

/** An organization the person asked to install the app on, waiting for one of its owners. */
export interface GitHubInstallRequest {
  account: string;
  accountType: string;
  accountId: number;
  requestedAt: string;
}

/** GET /api/integrations/github: everything here is what the caller's own account sees (TON-371). */
export interface GitHubIntegration {
  appConfigured: boolean;
  /** env: the deployment's own app; manifest: registered from TON 618 (self-hosting). */
  appSource?: "env" | "manifest" | (string & {});
  appSlug?: string;
  appName?: string;
  installUrl?: string;
  account: GitHubIntegrationAccount | null;
  installations: GitHubIntegrationInstallation[];
  /** The account is connected, but GitHub couldn't be asked where the app is installed. */
  installationsError?: string;
  /** Missing on servers from before TON-371. */
  installRequests?: GitHubInstallRequest[];
  /** The workspace worked through the shared app before: members connect their own account once. */
  workspaceUsedApp?: boolean;
  needsUserAuth: boolean;
  /** Owner/admin: may register a self-host app. */
  canManage: boolean;
  configProblem?: string;
}

export interface ConnectGitHubIntegrationInput {
  /** Site-relative path to come back to (default /settings/account/integrations/github). */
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

/** One file of a pull request. `noPatch` says why there is no `patch`. */
export interface GitHostChangedFile {
  path: string;
  /** The former path of a renamed or copied file. */
  oldPath?: string;
  status: "added" | "modified" | "deleted" | "renamed" | "copied" | (string & {});
  additions: number;
  deletions: number;
  patch?: string;
  /** no_text: a binary file, or only its name or mode is new. too_large: the Git host doesn't give it. left_out: ask for this file. */
  noPatch?: "no_text" | "too_large" | "left_out" | (string & {});
}

export interface GitHostCheck {
  name: string;
  result: "passed" | "failed" | "running" | "queued" | "cancelled" | "skipped" | "neutral" | "unknown" | (string & {});
  url?: string;
}

/** GET /api/git-hosts/pulls/{number} */
export interface ReadGitHostPullResult {
  pullRequest: GitHostChangeRequest;
  repo: string;
  host: string;
  hostKind: GitHostKind;
  files: GitHostChangedFile[];
  /** More than `files` when the Git host doesn't list all of them. */
  fileCount: number;
  checks: GitHostCheck[];
  /** The Git host didn't tell the checks, or not all of them. */
  checksUnknown: boolean;
}

export interface CreateGitHostPullResult {
  pullRequest: GitHostChangeRequest;
  repo: string;
  host: string;
  hostKind: GitHostKind;
  via: string;
}

