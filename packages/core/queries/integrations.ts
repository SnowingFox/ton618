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
  GitHostDetectResult,
  GitHostToken,
  GitHubIntegration,
  GitHubIntegrationRepo,
  IntegrationSummary,
  SaveGitHostTokenInput,
  SaveGitHostTokenResult,
  SyncGitHubIntegrationResult,
  TestGitHostTokenResult,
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
  gitHostTokens: () => ["integrations", "git-hosts", "tokens"] as const,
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

/** The GitHub App, the caller's GitHub account and where the app is installed for them. */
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

/** Repositories the caller's own GitHub account and the app both reach. */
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

export function useDisconnectGitHubAccount() {
  const api = useApi();
  const queryClient = useQueryClient();
  return useMutation<{ disconnected: boolean }, Error, void>({
    mutationFn: () => api.disconnectGitHubAccount(),
    onSuccess: () => {
      queryClient.setQueryData<GitHubIntegration>(integrationKeys.github(), (prev) =>
        prev ? { ...prev, account: null, installations: [], installRequests: [], needsUserAuth: true } : prev,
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

/** Sealed per-user tokens for GitLab.com and self-hosted GitLab-compatible hosts (TON-230). */
export function useGitHostTokens(
  options?: Overrides<GitHostToken[], ReturnType<typeof integrationKeys.gitHostTokens>>,
) {
  const api = useApi();
  return useQuery({
    staleTime: 30_000,
    ...options,
    queryKey: integrationKeys.gitHostTokens(),
    queryFn: ({ signal }) => api.gitHosts.listTokens(signal),
  });
}

export function useSaveGitHostToken() {
  const api = useApi();
  const queryClient = useQueryClient();
  return useMutation<SaveGitHostTokenResult, Error, SaveGitHostTokenInput>({
    mutationFn: (input) => api.gitHosts.saveToken(input),
    onSuccess: () => {
      void queryClient.invalidateQueries({ queryKey: integrationKeys.gitHostTokens() });
      void queryClient.invalidateQueries({ queryKey: integrationKeys.list() });
    },
  });
}

export function useDeleteGitHostToken() {
  const api = useApi();
  const queryClient = useQueryClient();
  return useMutation<void, Error, string>({
    mutationFn: (id) => api.gitHosts.deleteToken(id),
    onSuccess: () => {
      void queryClient.invalidateQueries({ queryKey: integrationKeys.gitHostTokens() });
      void queryClient.invalidateQueries({ queryKey: integrationKeys.list() });
    },
  });
}

/** Where the saved token may be used: the cloud and shared computers, or only the person's own. */
export function useUpdateGitHostToken() {
  const api = useApi();
  const queryClient = useQueryClient();
  return useMutation<GitHostToken, Error, { id: string; allowSandbox: boolean }>({
    mutationFn: ({ id, allowSandbox }) => api.gitHosts.updateToken(id, { allowSandbox }),
    onSuccess: (token) => {
      queryClient.setQueryData<GitHostToken[]>(integrationKeys.gitHostTokens(), (prev) =>
        prev?.map((t) => (t.id === token.id ? token : t)),
      );
    },
  });
}

export function useTestGitHostToken() {
  const api = useApi();
  const queryClient = useQueryClient();
  return useMutation<TestGitHostTokenResult, Error, string>({
    mutationFn: (id) => api.gitHosts.testToken(id),
    onSuccess: () => {
      void queryClient.invalidateQueries({ queryKey: integrationKeys.gitHostTokens() });
    },
  });
}

export function useDetectGitHost() {
  const api = useApi();
  return useMutation<GitHostDetectResult, Error, { repoUrl: string; probe?: boolean }>({
    mutationFn: (input) => api.gitHosts.detect(input),
  });
}

