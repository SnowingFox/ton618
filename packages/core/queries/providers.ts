import {
  useMutation,
  useQuery,
  useQueryClient,
} from "@tanstack/react-query";
import type {
  CreateMcpServerInput,
  CreateProviderInput,
  HealthResponse,
  ProbeProviderInput,
  ProbeProviderResult,
  UpdateProviderInput,
} from "../api/client";
import {
  useApi,
} from "../platform/context";
import type {
  BackgroundJob,
  GatewayRelayStatus,
  UsageAnalyticsResponse,
  UsageQuery,
} from "../protocol/fleet";
import type {
  HarnessId,
} from "../protocol/blocks";
import type {
  ModelCatalogEntry,
  QuotaStatus,
} from "../protocol/models";
import type {
  BootstrapResponse,
  DiscoveredProvider,
  MCPServer,
  ProviderConfig,
  UserPreferences,
} from "../protocol/providers";
import type {
  NodeInfo,
} from "../protocol/targets";
import {
  queryKeys,
} from "./keys";
import type {
  QueryOptionOverrides,
} from "./query-options";
import { useWorkspaceMutation } from "./workspace-mutation";

export function useHealth(
  options?: QueryOptionOverrides<
    HealthResponse,
    ReturnType<typeof queryKeys.health>
  >,
) {
  const api = useApi();
  return useQuery({
    ...options,
    queryKey: queryKeys.health(),
    queryFn: ({ signal }) => api.health(signal),
  });
}

export function useRefreshHealth() {
  const api = useApi();
  const queryClient = useQueryClient();
  return () =>
    queryClient.fetchQuery({
      queryKey: queryKeys.health(),
      queryFn: ({ signal }) => api.health(signal),
      staleTime: 0,
    });
}

export function useBootstrap(
  options?: QueryOptionOverrides<
    BootstrapResponse,
    ReturnType<typeof queryKeys.bootstrap>
  >,
) {
  const api = useApi();
  return useQuery({
    ...options,
    queryKey: queryKeys.bootstrap(),
    queryFn: ({ signal }) => api.bootstrap(signal),
  });
}

export function useNodes(
  options?: QueryOptionOverrides<NodeInfo[], typeof queryKeys.nodes.all>,
) {
  const api = useApi();
  return useQuery({
    ...options,
    queryKey: queryKeys.nodes.all,
    queryFn: ({ signal }) => api.listNodes(signal),
  });
}

export function useModels(
  options?: QueryOptionOverrides<
    ModelCatalogEntry[],
    typeof queryKeys.models.all
  >,
) {
  const api = useApi();
  return useQuery({
    ...options,
    queryKey: queryKeys.models.all,
    queryFn: ({ signal }) => api.listModels(signal),
  });
}

export function useQuotas(
  options?: QueryOptionOverrides<QuotaStatus[], typeof queryKeys.quotas.all>,
) {
  const api = useApi();
  return useQuery({
    ...options,
    queryKey: queryKeys.quotas.all,
    queryFn: ({ signal }) => api.listQuotas(signal),
  });
}

export function useProviders(
  options?: QueryOptionOverrides<
    ProviderConfig[],
    typeof queryKeys.providers.all
  >,
) {
  const api = useApi();
  return useQuery({
    ...options,
    queryKey: queryKeys.providers.all,
    queryFn: ({ signal }) => api.listProviders(signal),
  });
}

export function usePreferences(
  options?: QueryOptionOverrides<
    UserPreferences,
    typeof queryKeys.preferences.all
  >,
) {
  const api = useApi();
  return useQuery({
    ...options,
    queryKey: queryKeys.preferences.all,
    queryFn: ({ signal }) => api.getPreferences(signal),
  });
}

export function useMcpServers(
  options?: QueryOptionOverrides<MCPServer[], typeof queryKeys.mcpServers.all>,
) {
  const api = useApi();
  return useQuery({
    ...options,
    queryKey: queryKeys.mcpServers.all,
    queryFn: ({ signal }) => api.listMcpServers(signal),
  });
}

export function useCreateProvider() {
  const api = useApi();
  const queryClient = useQueryClient();
  return useWorkspaceMutation<ProviderConfig, Error, CreateProviderInput>({
    mutationFn: (input) => api.createProvider(input),
    onSuccess: () => {
      void queryClient.invalidateQueries({
        queryKey: queryKeys.providers.all,
      });
      void queryClient.invalidateQueries({ queryKey: queryKeys.models.all });
      void queryClient.invalidateQueries({ queryKey: queryKeys.quotas.all });
      void queryClient.invalidateQueries({ queryKey: queryKeys.bootstrap() });
    },
  });
}

export function useUpdateProvider() {
  const api = useApi();
  const queryClient = useQueryClient();
  return useWorkspaceMutation<
    ProviderConfig,
    Error,
    { id: string; input: UpdateProviderInput }
  >({
    mutationFn: ({ id, input }) => api.updateProvider(id, input),
    onSuccess: () => {
      void queryClient.invalidateQueries({
        queryKey: queryKeys.providers.all,
      });
      void queryClient.invalidateQueries({ queryKey: queryKeys.models.all });
      void queryClient.invalidateQueries({ queryKey: queryKeys.bootstrap() });
    },
  });
}

export function useProbeProvider() {
  const api = useApi();
  return useWorkspaceMutation<ProbeProviderResult, Error, ProbeProviderInput>({
    mutationFn: (input) => api.probeProvider(input),
  });
}

export function useDeleteProvider() {
  const api = useApi();
  const queryClient = useQueryClient();
  return useWorkspaceMutation<void, Error, string>({
    mutationFn: (id) => api.deleteProvider(id),
    onSuccess: () => {
      void queryClient.invalidateQueries({
        queryKey: queryKeys.providers.all,
      });
      void queryClient.invalidateQueries({ queryKey: queryKeys.models.all });
      void queryClient.invalidateQueries({ queryKey: queryKeys.quotas.all });
      void queryClient.invalidateQueries({ queryKey: queryKeys.bootstrap() });
    },
  });
}

export function useDiscoverProviders() {
  const api = useApi();
  const queryClient = useQueryClient();
  return useWorkspaceMutation<DiscoveredProvider[], Error, string | undefined>({
    mutationFn: (nodeId) => api.discoverProviders(nodeId),
    onSuccess: () => {
      void queryClient.invalidateQueries({
        queryKey: queryKeys.providers.all,
      });
      void queryClient.invalidateQueries({ queryKey: queryKeys.models.all });
      void queryClient.invalidateQueries({ queryKey: queryKeys.quotas.all });
      void queryClient.invalidateQueries({ queryKey: queryKeys.bootstrap() });
    },
  });
}

export function useProbeQuotas() {
  const api = useApi();
  const queryClient = useQueryClient();
  return useWorkspaceMutation<QuotaStatus[], Error, string | undefined>({
    mutationFn: (targetId) => api.probeQuotas(targetId),
    onSuccess: (quotas) => {
      if (quotas.length > 0) {
        queryClient.setQueryData<QuotaStatus[]>(queryKeys.quotas.all, quotas);
      }
      void queryClient.invalidateQueries({ queryKey: queryKeys.quotas.all });
      void queryClient.invalidateQueries({ queryKey: queryKeys.bootstrap() });
    },
  });
}

export function useUpdatePreferences() {
  const api = useApi();
  const queryClient = useQueryClient();
  return useWorkspaceMutation<UserPreferences, Error, Partial<UserPreferences>>({
    mutationFn: (patch) => api.updatePreferences(patch),
    // Another save may overlap with this one, and replies come in any order: this one counts only for
    // the settings it changed.
    onSuccess: (updated, patch) => {
      const saved = Object.fromEntries((Object.keys(patch) as (keyof UserPreferences)[]).map((key) => [key, updated[key]]));
      queryClient.setQueryData<UserPreferences>(queryKeys.preferences.all, (known) => known && { ...known, ...saved });
      void queryClient.invalidateQueries({ queryKey: queryKeys.bootstrap() });
    },
    // Also after a failed save: drop a read that is under way and read again, so what the server has after
    // the last save wins. invalidateQueries drops every read but the very first, so that one goes here.
    onSettled: () => {
      if (!queryClient.getQueryData(queryKeys.preferences.all)) void queryClient.cancelQueries({ queryKey: queryKeys.preferences.all });
      void queryClient.invalidateQueries({ queryKey: queryKeys.preferences.all });
    },
  });
}

export function useCreateMcpServer() {
  const api = useApi();
  const queryClient = useQueryClient();
  return useMutation<MCPServer, Error, CreateMcpServerInput>({
    mutationFn: (input) => api.createMcpServer(input),
    onSuccess: () => {
      void queryClient.invalidateQueries({
        queryKey: queryKeys.mcpServers.all,
      });
    },
  });
}

export function useDeleteMcpServer() {
  const api = useApi();
  const queryClient = useQueryClient();
  return useMutation<void, Error, string>({
    mutationFn: (id) => api.deleteMcpServer(id),
    onSuccess: () => {
      void queryClient.invalidateQueries({
        queryKey: queryKeys.mcpServers.all,
      });
    },
  });
}

/** Background jobs (harness installs). Live-updated via /ws/events job.* frames. */
export function useJobs(
  options?: QueryOptionOverrides<BackgroundJob[], typeof queryKeys.jobs.all>,
) {
  const api = useApi();
  return useQuery({
    refetchInterval: (query) =>
      (query.state.data ?? []).some((job) => job.status === "running")
        ? 1500
        : false,
    ...options,
    queryKey: queryKeys.jobs.all,
    queryFn: ({ signal }) => api.listJobs(signal),
  });
}

export function useInstallHarness() {
  const api = useApi();
  const queryClient = useQueryClient();
  return useMutation<
    BackgroundJob,
    Error,
    { targetId: string; harness: HarnessId }
  >({
    mutationFn: ({ targetId, harness }) => api.installHarness(targetId, harness),
    onSuccess: (job) => {
      queryClient.setQueryData<BackgroundJob[]>(queryKeys.jobs.all, (prev) => {
        const list = Array.isArray(prev) ? prev : [];
        return [job, ...list.filter((item) => item.id !== job.id)];
      });
    },
  });
}

export function useGatewayStatus(
  options?: QueryOptionOverrides<
    GatewayRelayStatus,
    ReturnType<typeof queryKeys.gateway.status>
  >,
) {
  const api = useApi();
  return useQuery({
    refetchInterval: 15_000,
    ...options,
    queryKey: queryKeys.gateway.status(),
    queryFn: ({ signal }) => api.getGatewayStatus(signal),
  });
}

export function useUsage(
  query: UsageQuery,
  options?: QueryOptionOverrides<
    UsageAnalyticsResponse,
    ReturnType<typeof queryKeys.usage.query>
  >,
) {
  const api = useApi();
  return useQuery({
    staleTime: 30_000,
    placeholderData: (prev) => prev,
    ...options,
    queryKey: queryKeys.usage.query(query),
    queryFn: ({ signal }) => api.getUsage(query, signal),
  });
}
