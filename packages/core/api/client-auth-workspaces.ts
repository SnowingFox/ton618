import type {
  DesktopDownloadInfo,
} from "../platform/desktop-download";
import type {
  User,
  Workspace,
} from "../protocol/providers";
import type {
  ApiKey,
  CreateApiKeyInput,
  CreatedApiKey,
  EmailOtpStartResult,
  EmailOtpVerifyResult,
  OnboardingCompleteInput,
  WhoAmI,
  AuthMe,
  AuthProviders,
  AuthSession,
  DevAuthLoginInput,
  DevAuthLoginResult,
  DevPersonasResponse,
  DeletedGitHubApp,
  GitHubAppInfo,
  GitHubAppManifestForm,
  GitHubAppManifestInput,
  GitHubAppStatus,
  GitHubInstallation,
  WorkspaceInvitation,
  WorkspaceInviteLink,
  InviteLinkInfo,
  WorkspaceMember,
  WorkspaceUser,
} from "../protocol/auth";
import type {
  ConnectGitHubIntegrationInput,
  ConnectGitHubIntegrationResult,
  GitHubIntegration,
  GitHubIntegrationRepo,
  IntegrationSummary,
  SyncGitHubIntegrationResult,
} from "../protocol/integrations";
import {
  type Ton618ApiTransport,
  type StripThis,
  enc,
  asArray,
} from "./client-transport";

export interface VerifyEmailOtpInput {
  email: string;
  code: string;
  desktopNonce?: string;
  return?: string;
}

/** POST /api/auth/password/login (TON618_PASSWORD_SIGNIN servers only, testing). */
export interface PasswordLoginInput {
  /** Username or email. */
  username: string;
  password: string;
  desktopNonce?: string;
  return?: string;
}

export interface ChangePasswordInput {
  currentPassword: string;
  newPassword: string;
}

export interface ApproveCliAuthInput {
  state: string;
  callbackUrl: string;
}

export interface CreateWorkspaceInput {
  name: string;
  kind?: "personal" | "team";
  defaultThreadVisibility?: "workspace" | "private";
  allowPrivateThreads?: boolean;
}

export type UpdateWorkspaceInput = Partial<{
  name: string;
  kind: "personal" | "team";
  defaultThreadVisibility: "workspace" | "private";
  allowPrivateThreads: boolean;
  creditsFallback: "ask_before_credits" | "auto_credits" | "block";
  /** "" is the default prefix. */
  issuePrefix: string;
}>;

export interface CreateWorkspaceInvitationInput {
  email: string;
  role?: "admin" | "member";
}

export interface CreateWorkspaceInviteLinkInput {
  role?: "admin" | "member";
  /** 1–30, default 7. */
  expiresInDays?: number;
  /** Unset or 0 = no limit. */
  maxUses?: number;
}

/** A sign-out without an answer by then is reported as failed. */
const LOGOUT_TIMEOUT_MS = 5_000;
/** Longer than Chrome was seen to take (16 s); a request that hangs is given up and tried again. */
const CACHE_CLEAR_TIMEOUT_MS = 60_000;

export const authWorkspaceClientMethods = {
  // Auth & API keys
  whoami(this: Ton618ApiTransport, signal?: AbortSignal): Promise<WhoAmI> {
    return this.request<WhoAmI>("/api/auth/whoami", { signal });
  },

  // GitHub App & sign-in (W14)
  /** The caller with their GitHub link (401 when signed out on a remote server). */
  async authMe(this: Ton618ApiTransport, signal?: AbortSignal): Promise<AuthMe> {
    const me = await this.request<AuthMe>("/api/auth/me", { signal });
    return me?.sessionExpiresInMs ? { ...me, sessionEndsAt: Date.now() + me.sessionExpiresInMs } : me;
  },

  /** Where this server's desktop app and daemon come from (public, TON-190). */
  desktopDownload(this: Ton618ApiTransport, signal?: AbortSignal): Promise<DesktopDownloadInfo> {
    return this.request<DesktopDownloadInfo>("/api/desktop/download", { signal });
  },

  /** Sign-in options (public). */
  getAuthProviders(this: Ton618ApiTransport, signal?: AbortSignal): Promise<AuthProviders> {
    return this.request<AuthProviders>("/api/auth/providers", { signal });
  },

  /** End the caller's session (cookie or session bearer token). `revoked` says one was ended. */
  logout(this: Ton618ApiTransport): Promise<{ ok: boolean; revoked?: boolean }> {
    return this.request<{ ok: boolean; revoked?: boolean }>("/api/auth/logout", { method: "POST", query: { cache: "separate" }, signal: AbortSignal.timeout(LOGOUT_TIMEOUT_MS) });
  },

  /**
   * Empty this browser's HTTP cache for the server after a session ended (TON-93). Nobody may wait
   * for it: Chrome holds the answer until the cache is empty, up to 16 s (TON-383). False when the
   * server didn't do it; `requestCacheClear` remembers that.
   */
  clearBrowserCache(this: Ton618ApiTransport): Promise<boolean> {
    return this.fetchImpl(this.buildUrl("/api/auth/clear-cache"), {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      keepalive: true,
      signal: AbortSignal.timeout(CACHE_CLEAR_TIMEOUT_MS),
    }).then((res) => res.ok, () => false);
  },

  /** Where the caller is signed in (browsers, desktop app, CLI), most recently used first. */
  async listAuthSessions(this: Ton618ApiTransport, signal?: AbortSignal): Promise<AuthSession[]> {
    const data = await this.request<unknown>("/api/auth/sessions", { signal });
    return asArray<AuthSession>(data);
  },

  /** End one of the caller's sessions. */
  revokeAuthSession(this: Ton618ApiTransport, id: string): Promise<void> {
    return this.request<void>(`/api/auth/sessions/${enc(id)}`, { method: "DELETE" });
  },

  /** End every session of the caller except the current one. */
  revokeOtherAuthSessions(this: Ton618ApiTransport): Promise<{ revoked: number }> {
    return this.request<{ revoked: number }>("/api/auth/sessions/revoke-others", {
      method: "POST",
      body: {},
    });
  },

  // Developer mock sign-in (TON618_DEV_AUTH servers only; 404 elsewhere)
  devAuthPersonas(this: Ton618ApiTransport, signal?: AbortSignal): Promise<DevPersonasResponse> {
    return this.request<DevPersonasResponse>("/api/dev/auth/personas", { signal });
  },

  devAuthLogin(this: Ton618ApiTransport, input: DevAuthLoginInput): Promise<DevAuthLoginResult> {
    return this.request<DevAuthLoginResult>("/api/dev/auth/login", {
      method: "POST",
      body: input,
    });
  },

  devAuthResetOnboarding(this: Ton618ApiTransport): Promise<{ ok: boolean; user: User }> {
    return this.request<{ ok: boolean; user: User }>("/api/dev/auth/reset-onboarding", {
      method: "POST",
      body: {},
    });
  },

  devAuthLogoutAllMock(this: Ton618ApiTransport): Promise<{ ok: boolean; revoked: number }> {
    return this.request<{ ok: boolean; revoked: number }>("/api/dev/auth/logout-all-mock", {
      method: "POST",
      body: {},
    });
  },

  devAuthDeleteMockData(this: Ton618ApiTransport): Promise<{ ok: boolean; users: number; workspaces: number }> {
    return this.request<{ ok: boolean; users: number; workspaces: number }>(
      "/api/dev/auth/mock-data",
      { method: "DELETE" },
    );
  },

  /** Where the browser goes to sign in with GitHub (server route, then github.com). */
  githubLoginUrl(this: Ton618ApiTransport, returnTo = "/", desktopNonce?: string): string {
    return this.buildUrl("/api/auth/github/login", {
      return: returnTo,
      desktop_nonce: desktopNonce,
    });
  },

  /** Where the browser goes to sign in with Google (server route, then accounts.google.com). */
  googleLoginUrl(this: Ton618ApiTransport, returnTo = "/", desktopNonce?: string): string {
    return this.buildUrl("/api/auth/google/login", {
      return: returnTo,
      desktop_nonce: desktopNonce,
    });
  },

  /** Where the browser goes to sign in with the server's configured OIDC / OAuth2 SSO provider. */
  ssoLoginUrl(this: Ton618ApiTransport, returnTo = "/", desktopNonce?: string): string {
    return this.buildUrl("/api/auth/sso/login", {
      return: returnTo,
      desktop_nonce: desktopNonce,
    });
  },

  startEmailOtp(this: Ton618ApiTransport, email: string): Promise<EmailOtpStartResult> {
    return this.request<EmailOtpStartResult>("/api/auth/email/start", {
      method: "POST",
      body: { email },
    });
  },

  verifyEmailOtp(this: Ton618ApiTransport, input: VerifyEmailOtpInput): Promise<EmailOtpVerifyResult> {
    return this.request<EmailOtpVerifyResult>("/api/auth/email/verify", {
      method: "POST",
      body: input,
    });
  },

  passwordLogin(this: Ton618ApiTransport, input: PasswordLoginInput): Promise<EmailOtpVerifyResult> {
    return this.request<EmailOtpVerifyResult>("/api/auth/password/login", {
      method: "POST",
      body: input,
    });
  },

  changePassword(this: Ton618ApiTransport, input: ChangePasswordInput): Promise<{ ok: boolean; revokedSessions: number }> {
    return this.request<{ ok: boolean; revokedSessions: number }>("/api/auth/password/change", {
      method: "POST",
      body: input,
    });
  },

  approveCliAuth(this: Ton618ApiTransport, input: ApproveCliAuthInput): Promise<{ redirectUrl: string }> {
    return this.request<{ redirectUrl: string }>("/api/auth/cli/approve", {
      method: "POST",
      body: input,
    });
  },

  completeOnboarding(
    this: Ton618ApiTransport,
    input: OnboardingCompleteInput,
  ): Promise<{ ok: boolean; user: User; workspace: Workspace }> {
    return this.request<{ ok: boolean; user: User; workspace: Workspace }>(
      "/api/auth/onboarding/complete",
      {
        method: "POST",
        body: input,
      },
    );
  },

  // Workspaces, Members & Invitations
  async listWorkspaces(this: Ton618ApiTransport, signal?: AbortSignal): Promise<Workspace[]> {
    const data = await this.request<unknown>("/api/workspaces", { signal });
    return asArray<Workspace>(data);
  },

  createWorkspace(this: Ton618ApiTransport, input: CreateWorkspaceInput): Promise<Workspace> {
    return this.request<Workspace>("/api/workspaces", {
      method: "POST",
      body: input,
    });
  },

  updateWorkspace(this: Ton618ApiTransport, id: string, input: UpdateWorkspaceInput): Promise<Workspace> {
    return this.request<Workspace>(`/api/workspaces/${enc(id)}`, {
      method: "PATCH",
      body: input,
    });
  },

  /** A new logo (a PNG or JPEG in base64), or null to take it away. */
  setWorkspaceLogo(this: Ton618ApiTransport, id: string, picture: string | null): Promise<Workspace> {
    return this.request<Workspace>(`/api/workspaces/${enc(id)}/logo`, picture ? { method: "POST", body: { data: picture } } : { method: "DELETE" });
  },

  /** For everybody and for good; `name` is what the person typed. */
  deleteWorkspace(this: Ton618ApiTransport, id: string, name: string): Promise<void> {
    return this.request<void>(`/api/workspaces/${enc(id)}`, { method: "DELETE", body: { name } });
  },

  /** The caller's own name. It stays when they sign in again. */
  updateOwnProfile(this: Ton618ApiTransport, input: { name: string }): Promise<User> {
    return this.request<User>("/api/auth/me", { method: "PATCH", body: input });
  },

  /** The caller's own picture (a PNG or JPEG in base64), or null to take it away. */
  setOwnPicture(this: Ton618ApiTransport, picture: string | null): Promise<User> {
    return this.request<User>("/api/auth/me/picture", picture ? { method: "POST", body: { data: picture } } : { method: "DELETE" });
  },

  switchWorkspace(this: Ton618ApiTransport, workspaceId: string): Promise<Workspace> {
    return this.request<Workspace>("/api/workspaces/switch", {
      method: "POST",
      body: { workspaceId },
    });
  },

  async listWorkspaceMembers(
    this: Ton618ApiTransport,
    workspaceId: string,
    signal?: AbortSignal,
  ): Promise<WorkspaceMember[]> {
    const data = await this.request<unknown>(
      `/api/workspaces/${enc(workspaceId)}/members`,
      { signal },
    );
    return asArray<WorkspaceMember>(data);
  },

  updateWorkspaceMember(
    this: Ton618ApiTransport,
    workspaceId: string,
    userId: string,
    role: "owner" | "admin" | "member",
  ): Promise<{ userId: string; role: string }> {
    return this.request<{ userId: string; role: string }>(
      `/api/workspaces/${enc(workspaceId)}/members/${enc(userId)}`,
      {
        method: "PATCH",
        body: { role },
      },
    );
  },

  removeWorkspaceMember(this: Ton618ApiTransport, workspaceId: string, userId: string): Promise<void> {
    return this.request<void>(
      `/api/workspaces/${enc(workspaceId)}/members/${enc(userId)}`,
      { method: "DELETE" },
    );
  },

  async listWorkspaceInvitations(
    this: Ton618ApiTransport,
    workspaceId: string,
    signal?: AbortSignal,
  ): Promise<WorkspaceInvitation[]> {
    const data = await this.request<unknown>(
      `/api/workspaces/${enc(workspaceId)}/invitations`,
      { signal },
    );
    return asArray<WorkspaceInvitation>(data);
  },

  createWorkspaceInvitation(
    this: Ton618ApiTransport,
    workspaceId: string,
    input: CreateWorkspaceInvitationInput,
  ): Promise<WorkspaceInvitation> {
    return this.request<WorkspaceInvitation>(
      `/api/workspaces/${enc(workspaceId)}/invitations`,
      {
        method: "POST",
        body: input,
      },
    );
  },

  revokeWorkspaceInvitation(this: Ton618ApiTransport, workspaceId: string, invId: string): Promise<void> {
    return this.request<void>(
      `/api/workspaces/${enc(workspaceId)}/invitations/${enc(invId)}`,
      { method: "DELETE" },
    );
  },

  async listPendingInvitations(
    this: Ton618ApiTransport,
    signal?: AbortSignal,
  ): Promise<WorkspaceInvitation[]> {
    const data = await this.request<unknown>("/api/invitations/pending", {
      signal,
    });
    return asArray<WorkspaceInvitation>(data);
  },

  acceptInvitation(this: Ton618ApiTransport, id: string): Promise<WorkspaceInvitation> {
    return this.request<WorkspaceInvitation>(
      `/api/invitations/${enc(id)}/accept`,
      { method: "POST" },
    );
  },

  declineInvitation(this: Ton618ApiTransport, id: string): Promise<void> {
    return this.request<void>(`/api/invitations/${enc(id)}/decline`, {
      method: "POST",
    });
  },

  // Invite links (TON-197). The token only travels in POST bodies, never in a URL path.
  async listWorkspaceInviteLinks(
    this: Ton618ApiTransport,
    workspaceId: string,
    signal?: AbortSignal,
  ): Promise<WorkspaceInviteLink[]> {
    const data = await this.request<unknown>(
      `/api/workspaces/${enc(workspaceId)}/invite-links`,
      { signal },
    );
    return asArray<WorkspaceInviteLink>(data);
  },

  createWorkspaceInviteLink(
    this: Ton618ApiTransport,
    workspaceId: string,
    input: CreateWorkspaceInviteLinkInput,
  ): Promise<WorkspaceInviteLink> {
    return this.request<WorkspaceInviteLink>(
      `/api/workspaces/${enc(workspaceId)}/invite-links`,
      { method: "POST", body: input },
    );
  },

  revokeWorkspaceInviteLink(this: Ton618ApiTransport, workspaceId: string, linkId: string): Promise<void> {
    return this.request<void>(
      `/api/workspaces/${enc(workspaceId)}/invite-links/${enc(linkId)}`,
      { method: "DELETE" },
    );
  },

  lookupInviteLink(this: Ton618ApiTransport, token: string, signal?: AbortSignal): Promise<InviteLinkInfo> {
    return this.request<InviteLinkInfo>("/api/invite-links/lookup", {
      method: "POST",
      body: { token },
      signal,
    });
  },

  acceptInviteLink(this: Ton618ApiTransport, token: string): Promise<InviteLinkInfo> {
    return this.request<InviteLinkInfo>("/api/invite-links/accept", {
      method: "POST",
      body: { token },
    });
  },

  getGitHubApp(this: Ton618ApiTransport, options: { refresh?: boolean } = {}, signal?: AbortSignal): Promise<GitHubAppStatus> {
    return this.request<GitHubAppStatus>("/api/github-app", {
      query: { refresh: options.refresh ? "1" : undefined },
      signal,
    });
  },

  createGitHubAppManifest(this: Ton618ApiTransport, input: GitHubAppManifestInput = {}): Promise<GitHubAppManifestForm> {
    return this.request<GitHubAppManifestForm>("/api/github-app/manifest", { method: "POST", body: input });
  },

  completeGitHubApp(this: Ton618ApiTransport, input: { code: string; state: string }): Promise<GitHubAppInfo> {
    return this.request<GitHubAppInfo>("/api/github-app/conversions", { method: "POST", body: input });
  },

  deleteGitHubApp(this: Ton618ApiTransport): Promise<DeletedGitHubApp> {
    return this.request<DeletedGitHubApp>("/api/github-app", { method: "DELETE" });
  },

  syncGitHubInstallations(this: Ton618ApiTransport): Promise<GitHubInstallation[]> {
    return this.request<GitHubInstallation[]>("/api/github-app/installations/sync", { method: "POST" });
  },

  /** Installations the signed-in user can see (their GitHub token). */
  async listMyGitHubInstallations(this: Ton618ApiTransport, signal?: AbortSignal): Promise<GitHubInstallation[]> {
    const data = await this.request<unknown>("/api/github/installations", { signal });
    return asArray<GitHubInstallation>(data);
  },

  // Settings → Integrations
  async listIntegrations(this: Ton618ApiTransport, signal?: AbortSignal): Promise<IntegrationSummary[]> {
    const data = await this.request<unknown>("/api/integrations", { signal });
    return asArray<IntegrationSummary>(data);
  },

  getGitHubIntegration(this: Ton618ApiTransport, signal?: AbortSignal): Promise<GitHubIntegration> {
    return this.request<GitHubIntegration>("/api/integrations/github", { signal });
  },

  /** The GitHub page to open next: account authorization, or the app's install page. */
  connectGitHubIntegration(
    this: Ton618ApiTransport,
    input: ConnectGitHubIntegrationInput = {},
  ): Promise<ConnectGitHubIntegrationResult> {
    return this.request<ConnectGitHubIntegrationResult>("/api/integrations/github/connect", {
      method: "POST",
      body: input,
    });
  },

  async listGitHubIntegrationRepos(
    this: Ton618ApiTransport,
    params: { q?: string; installationId?: number; limit?: number } = {},
    signal?: AbortSignal,
  ): Promise<GitHubIntegrationRepo[]> {
    const data = await this.request<unknown>("/api/integrations/github/repos", {
      query: { q: params.q || undefined, installationId: params.installationId, limit: params.limit },
      signal,
    });
    return asArray<GitHubIntegrationRepo>(data);
  },

  syncGitHubIntegration(this: Ton618ApiTransport): Promise<SyncGitHubIntegrationResult> {
    return this.request<SyncGitHubIntegrationResult>("/api/integrations/github/sync", {
      method: "POST",
      body: {},
    });
  },

  disconnectGitHubAccount(this: Ton618ApiTransport): Promise<{ disconnected: boolean }> {
    return this.request<{ disconnected: boolean }>("/api/integrations/github/account", {
      method: "DELETE",
    });
  },

  async listWorkspaceUsers(this: Ton618ApiTransport, signal?: AbortSignal): Promise<WorkspaceUser[]> {
    const data = await this.request<unknown>("/api/admin/users", { signal });
    return asArray<WorkspaceUser>(data);
  },

  setWorkspaceUserRole(this: Ton618ApiTransport, id: string, role: WorkspaceUser["role"]): Promise<WorkspaceUser> {
    return this.request<WorkspaceUser>(`/api/admin/users/${enc(id)}`, { method: "PATCH", body: { role } });
  },

  async listApiKeys(this: Ton618ApiTransport, signal?: AbortSignal): Promise<ApiKey[]> {
    const data = await this.request<unknown>("/api/api-keys", { signal });
    return asArray<ApiKey>(data);
  },

  /** The returned `secret` is shown once and never again. */
  createApiKey(this: Ton618ApiTransport, input: CreateApiKeyInput): Promise<CreatedApiKey> {
    return this.request<CreatedApiKey>("/api/api-keys", {
      method: "POST",
      body: input,
    });
  },

  revokeApiKey(this: Ton618ApiTransport, id: string): Promise<void> {
    return this.request<void>(`/api/api-keys/${enc(id)}`, {
      method: "DELETE",
    });
  },
};

export type AuthWorkspaceClientMethods = StripThis<typeof authWorkspaceClientMethods>;
