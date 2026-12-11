import {
  useMutation,
  useQuery,
  useQueryClient,
  type QueryKey,
  type UseQueryOptions,
} from "@tanstack/react-query";
import { useApi } from "../platform/context";
import type {
  AuthMe,
  AuthProviders,
  GitHubAppInfo,
  GitHubAppManifestInput,
  GitHubAppStatus,
  GitHubInstallation,
  WorkspaceUser,
} from "../protocol/auth";
import { queryKeys } from "./keys";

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

/** The caller with their GitHub link (401 → signed out on a remote server). */
export function useAuthMe(options?: Overrides<AuthMe, ReturnType<typeof queryKeys.auth.me>>) {
  const api = useApi();
  return useQuery({
    staleTime: 60_000,
    retry: false,
    ...options,
    queryKey: queryKeys.auth.me(),
    queryFn: ({ signal }) => api.authMe(signal),
  });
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

export function useLogout() {
  const api = useApi();
  const queryClient = useQueryClient();
  return useMutation<{ ok: boolean }, Error, void>({
    mutationFn: () => api.logout(),
    onSuccess: () => {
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
