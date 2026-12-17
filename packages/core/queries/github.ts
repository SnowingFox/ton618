import {
  useMutation,
  useQuery,
  useQueryClient,
  type QueryKey,
  type UseQueryOptions,
} from "@tanstack/react-query";
import { useEffect } from "react";
import { useApi } from "../platform/context";
import type {
  AuthMe,
  AuthProviders,
  AuthSession,
  GitHubAppInfo,
  GitHubAppManifestInput,
  GitHubAppStatus,
  GitHubInstallation,
  WorkspaceUser,
} from "../protocol/auth";
import { useThreadStreamStore } from "../stores/thread-stream-store";
import { useWorkspaceStore } from "../stores/workspace-store";
import { queryKeys } from "./keys";
import { clearThreadSnapshots } from "./thread-snapshots";

type Overrides<TData, TQueryKey extends QueryKey = QueryKey> = Omit<
  UseQueryOptions<TData, Error, TData, TQueryKey>,
  "queryKey" | "queryFn"
>;

// W14: GitHub App, GitHub sign-in and workspace users.
export const githubKeys = {
  app: ["githubApp"] as const,
  myInstallations: ["githubApp", "myInstallations"] as const,
  users: ["workspaceUsers"] as const,
};

function syncAuthMeToWorkspaceStore(me: AuthMe): void {
  const store = useWorkspaceStore.getState();
  if (me.csrfToken && store.csrfToken !== me.csrfToken) {
    store.setCsrfToken(me.csrfToken);
  }
  const hasValidActive =
    Boolean(store.activeWorkspaceId) &&
    (!me.workspaces?.length ||
      me.workspaces.some((w) => w.id === store.activeWorkspaceId));
  if (!hasValidActive) {
    const nextWorkspaceId =
      me.activeWorkspaceId || me.workspaceId || me.workspaces?.[0]?.id || null;
    if (nextWorkspaceId) {
      store.setActiveWorkspaceId(nextWorkspaceId);
    }
  }
}

/**
 * The caller's role in their active workspace: the membership row for that workspace, else the
 * principal's own role (API keys and sessions carry the membership role since TON-105).
 */
export function activeWorkspaceRole(me: AuthMe | undefined | null): string | undefined {
  if (!me) return undefined;
  const wsId = me.activeWorkspaceId || me.workspaceId;
  return me.workspaces?.find((w) => w.id === wsId)?.role ?? me.role;
}

/**
 * Whether the caller may change workspace-wide configuration that runs inside other members'
 * agents (TON-126): shared MCP servers and skills, project environments, instructions, setup
 * scripts, default model and device, shared providers and targets. Owners, admins and the local
 * owner may; members read it and keep their personal config. Unknown (still loading) is false,
 * so a member never sees an enabled control flip to disabled.
 */
export function canChangeWorkspaceConfig(me: AuthMe | undefined | null): boolean {
  if (!me) return false;
  if (me.kind === "local_owner") return true;
  const role = activeWorkspaceRole(me);
  return role === "owner" || role === "admin";
}

/** canChangeWorkspaceConfig for the signed-in caller; `loading` while /auth/me is in flight. */
export function useCanChangeWorkspaceConfig(): { canChange: boolean; loading: boolean } {
  const me = useAuthMe();
  return { canChange: canChangeWorkspaceConfig(me.data), loading: me.isLoading };
}

/** Copy shown next to a workspace setting a member can read but not change (TON-126). */
export const ADMIN_ONLY_HINT = "Only admins can change this";

/** The caller with their GitHub link (401 → signed out on a remote server). */
export function useAuthMe(options?: Overrides<AuthMe, ReturnType<typeof queryKeys.auth.me>>) {
  const api = useApi();
  const query = useQuery({
    staleTime: 60_000,
    retry: false,
    ...options,
    queryKey: queryKeys.auth.me(),
    queryFn: async ({ signal }) => {
      const me = await api.authMe(signal);
      syncAuthMeToWorkspaceStore(me);
      return me;
    },
  });

  useEffect(() => {
    if (query.data) {
      syncAuthMeToWorkspaceStore(query.data);
    }
  }, [query.data]);

  return query;
}

export function useAuthProviders(
  options?: Overrides<AuthProviders, ReturnType<typeof queryKeys.auth.providers>>,
) {
  const api = useApi();
  return useQuery({
    staleTime: 60_000,
    ...options,
    queryKey: queryKeys.auth.providers(),
    queryFn: ({ signal }) => api.getAuthProviders(signal),
  });
}

/** This server's desktop download source (TON-190): every download button reads it. */
export function useDesktopDownloadInfo() {
  const api = useApi();
  return useQuery({
    staleTime: 10 * 60_000,
    retry: 1,
    queryKey: queryKeys.desktopDownload(),
    queryFn: ({ signal }) => api.desktopDownload(signal),
  });
}

/** Where the caller is signed in: browsers, the desktop app, the CLI (TON-118). */
export function useAuthSessions(
  options?: Overrides<AuthSession[], ReturnType<typeof queryKeys.auth.sessions>>,
) {
  const api = useApi();
  return useQuery({
    retry: false,
    ...options,
    queryKey: queryKeys.auth.sessions(),
    queryFn: ({ signal }) => api.listAuthSessions(signal),
  });
}

/** End one of the caller's sessions (the current one signs this client out). */
export function useRevokeAuthSession() {
  const api = useApi();
  const queryClient = useQueryClient();
  return useMutation<void, Error, string>({
    mutationFn: (id) => api.revokeAuthSession(id),
    onSuccess: (_void, id) => {
      queryClient.setQueryData<AuthSession[]>(queryKeys.auth.sessions(), (prev) =>
        Array.isArray(prev) ? prev.filter((s) => s.id !== id) : prev,
      );
      void queryClient.invalidateQueries({ queryKey: queryKeys.auth.sessions() });
    },
  });
}

/** Sign out everywhere else: end every session but the current one. */
export function useRevokeOtherAuthSessions() {
  const api = useApi();
  const queryClient = useQueryClient();
  return useMutation<{ revoked: number }, Error, void>({
    mutationFn: () => api.revokeOtherAuthSessions(),
    onSuccess: () => {
      queryClient.setQueryData<AuthSession[]>(queryKeys.auth.sessions(), (prev) =>
        Array.isArray(prev) ? prev.filter((s) => s.current) : prev,
      );
      void queryClient.invalidateQueries({ queryKey: queryKeys.auth.sessions() });
    },
  });
}

export function useLogout() {
  const api = useApi();
  const queryClient = useQueryClient();
  return useMutation<{ ok: boolean }, Error, void>({
    mutationFn: () => api.logout(),
    onSuccess: () => {
      clearThreadSnapshots();
      useThreadStreamStore.getState().reset();
      useWorkspaceStore.getState().clear();
      void queryClient.invalidateQueries({ queryKey: ["auth"] });
    },
  });
}

export function useGitHubApp(options?: Overrides<GitHubAppStatus, typeof githubKeys.app>) {
  const api = useApi();
  return useQuery({
    ...options,
    queryKey: githubKeys.app,
    queryFn: ({ signal }) => api.getGitHubApp({}, signal),
  });
}

/** Re-list installations from GitHub and update the cached status. */
export function useRefreshGitHubApp() {
  const api = useApi();
  const queryClient = useQueryClient();
  return useMutation<GitHubAppStatus, Error, void>({
    mutationFn: () => api.getGitHubApp({ refresh: true }),
    onSuccess: (status) => {
      queryClient.setQueryData(githubKeys.app, status);
      void queryClient.invalidateQueries({ queryKey: githubKeys.myInstallations });
    },
  });
}

export function useCreateGitHubAppManifest() {
  const api = useApi();
  return useMutation({
    mutationFn: (input: GitHubAppManifestInput) => api.createGitHubAppManifest(input),
  });
}

export function useCompleteGitHubApp() {
  const api = useApi();
  const queryClient = useQueryClient();
  return useMutation<GitHubAppInfo, Error, { code: string; state: string }>({
    mutationFn: (input) => api.completeGitHubApp(input),
    onSuccess: () => {
      void queryClient.invalidateQueries({ queryKey: githubKeys.app });
      void queryClient.invalidateQueries({ queryKey: ["auth"] });
    },
  });
}

export function useDeleteGitHubApp() {
  const api = useApi();
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: () => api.deleteGitHubApp(),
    onSuccess: () => {
      void queryClient.invalidateQueries({ queryKey: githubKeys.app });
      void queryClient.invalidateQueries({ queryKey: ["auth"] });
    },
  });
}

export function useMyGitHubInstallations(
  options?: Overrides<GitHubInstallation[], typeof githubKeys.myInstallations>,
) {
  const api = useApi();
  return useQuery({
    retry: false,
    ...options,
    queryKey: githubKeys.myInstallations,
    queryFn: ({ signal }) => api.listMyGitHubInstallations(signal),
  });
}

export function useWorkspaceUsers(options?: Overrides<WorkspaceUser[], typeof githubKeys.users>) {
  const api = useApi();
  return useQuery({
    ...options,
    queryKey: githubKeys.users,
    queryFn: ({ signal }) => api.listWorkspaceUsers(signal),
  });
}

export function useSetWorkspaceUserRole() {
  const api = useApi();
  const queryClient = useQueryClient();
  return useMutation<WorkspaceUser, Error, { id: string; role: WorkspaceUser["role"] }>({
    mutationFn: ({ id, role }) => api.setWorkspaceUserRole(id, role),
    onSuccess: (user) => {
      queryClient.setQueryData<WorkspaceUser[]>(githubKeys.users, (prev) =>
        Array.isArray(prev) ? prev.map((u) => (u.id === user.id ? user : u)) : prev,
      );
    },
  });
}
