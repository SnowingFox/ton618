import {
  useMutation,
  useQuery,
  useQueryClient,
  type QueryKey,
  type UseQueryOptions,
} from "@tanstack/react-query";
import { useApi } from "../platform/context";
import type {
  ConnectGitHubIntegrationInput,
  ConnectGitHubIntegrationResult,
  GitHubIntegration,
  GitHubIntegrationRepo,
  IntegrationSummary,
  SyncGitHubIntegrationResult,
} from "../protocol/integrations";

type Overrides<TData, TQueryKey extends QueryKey = QueryKey> = Omit<
  UseQueryOptions<TData, Error, TData, TQueryKey>,
  "queryKey" | "queryFn"
>;

// Settings → Integrations.
export const integrationKeys = {
  all: ["integrations"] as const,
  list: () => ["integrations", "list"] as const,
  github: () => ["integrations", "github"] as const,
  githubRepos: (q: string, installationId?: number) =>
    ["integrations", "github", "repos", q, installationId ?? 0] as const,
};

/** Every integration with its status (the Integrations list page). */
export function useIntegrations(
  options?: Overrides<IntegrationSummary[], ReturnType<typeof integrationKeys.list>>,
) {
  const api = useApi();
  return useQuery({
    staleTime: 30_000,
    ...options,
    queryKey: integrationKeys.list(),
    queryFn: ({ signal }) => api.listIntegrations(signal),
  });
}

/** The GitHub App, the caller's GitHub account and the workspace's installations. */
export function useGitHubIntegration(
  options?: Overrides<GitHubIntegration, ReturnType<typeof integrationKeys.github>>,
) {
  const api = useApi();
  return useQuery({
    staleTime: 30_000,
    ...options,
    queryKey: integrationKeys.github(),
    queryFn: ({ signal }) => api.getGitHubIntegration(signal),
  });
}

/** Repositories the workspace's installations reach (installation tokens). */
export function useGitHubIntegrationRepos(
  q: string,
  installationId?: number,
  options?: Overrides<GitHubIntegrationRepo[], ReturnType<typeof integrationKeys.githubRepos>>,
) {
  const api = useApi();
  return useQuery({
    staleTime: 60_000,
    retry: false,
    placeholderData: (prev) => prev,
    ...options,
    queryKey: integrationKeys.githubRepos(q, installationId),
    queryFn: ({ signal }) =>
      api.listGitHubIntegrationRepos({ q, installationId, limit: 1000 }, signal),
  });
}

function invalidateGitHub(queryClient: ReturnType<typeof useQueryClient>): void {
  void queryClient.invalidateQueries({ queryKey: integrationKeys.all });
  // The repo picker and status probes read the same installations.
  void queryClient.invalidateQueries({ queryKey: ["github"] });
  void queryClient.invalidateQueries({ queryKey: ["githubApp"] });
}

/** Returns the GitHub page to open (account authorization or the app's install page). */
export function useConnectGitHubIntegration() {
  const api = useApi();
  return useMutation<ConnectGitHubIntegrationResult, Error, ConnectGitHubIntegrationInput | void>({
    mutationFn: (input) => api.connectGitHubIntegration(input ?? {}),
  });
}

export function useSyncGitHubIntegration() {
  const api = useApi();
  const queryClient = useQueryClient();
  return useMutation<SyncGitHubIntegrationResult, Error, void>({
    mutationFn: () => api.syncGitHubIntegration(),
    onSuccess: () => invalidateGitHub(queryClient),
  });
}

export function useUnlinkGitHubInstallation() {
  const api = useApi();
  const queryClient = useQueryClient();
  return useMutation<{ unlinked: boolean; id: number }, Error, number>({
    mutationFn: (id) => api.unlinkGitHubInstallation(id),
    onSuccess: (_res, id) => {
      queryClient.setQueryData<GitHubIntegration>(integrationKeys.github(), (prev) =>
        prev ? { ...prev, installations: prev.installations.filter((i) => i.id !== id) } : prev,
      );
      invalidateGitHub(queryClient);
    },
  });
}

export function useDisconnectGitHubAccount() {
  const api = useApi();
  const queryClient = useQueryClient();
  return useMutation<{ disconnected: boolean }, Error, void>({
    mutationFn: () => api.disconnectGitHubAccount(),
    onSuccess: () => {
      queryClient.setQueryData<GitHubIntegration>(integrationKeys.github(), (prev) =>
        prev ? { ...prev, account: null, needsUserAuth: true } : prev,
      );
      invalidateGitHub(queryClient);
      void queryClient.invalidateQueries({ queryKey: ["auth"] });
    },
  });
}

/** Re-read everything that depends on GitHub (after returning from github.com). */
export function useRefreshGitHubIntegration(): () => void {
  const queryClient = useQueryClient();
  return () => invalidateGitHub(queryClient);
}
