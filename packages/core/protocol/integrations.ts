/** Settings → Integrations (GET /api/integrations, /api/integrations/github). */

export type IntegrationId = "github" | "lark" | "mcp" | (string & {});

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
