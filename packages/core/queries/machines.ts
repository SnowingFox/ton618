/**
 * Query hooks for cloud machines, paired devices, project environments / prebuilds and
 * API keys (docs/machines/PLAN.md "TS client and query naming"). Live updates arrive as
 * workspace events (`machine.updated`, `prebuild.updated`, `device.pairing`, see
 * `applyWorkspaceEventToQueryClient`); polling below is only a fallback.
 */
import {
  useQuery,
  useQueryClient,
  type QueryClient,
  type QueryKey,
  type UseQueryOptions,
} from "@tanstack/react-query";
import { useWorkspaceMutation } from "./workspace-mutation";
import type {
  ApprovedPairing,
  ApprovePairingInput,
  DeviceSetupKey,
  DeviceSetupKeyStatus,
  ListMachinesParams,
  StartPrebuildInput,
  UpdateDeviceInput,
} from "../api/client";
import { useApi, useWorkspaceWsStatus } from "../platform/context";
import { useWorkspaceStore } from "../stores/workspace-store";
import type { MachineMetricsSeries, TelemetryEvent } from "../protocol/admin";
import type {
  ApiKey,
  CreateApiKeyInput,
  CreatedApiKey,
  WhoAmI,
} from "../protocol/auth";
import type {
  DevicePairing,
  Environment,
  EnvironmentVersion,
  MachinesConfig,
  PairedDevice,
  DeviceFacts,
  Prebuild,
  SSHHostCreated,
  SSHHostInput,
  SSHHostTest,
  UpdateEnvironmentInput,
} from "../protocol/machines";
import type { NodeInfo } from "../protocol/targets";
import {
  ingestMachine,
  mergePrebuild,
  type MachineView,
} from "./machines-cache";
import {
  queryKeys,
  writePrebuildToCache,
} from "./keys";

export {
  ingestMachine,
  mergeMachine,
  upsertMachineInList,
  upsertPrebuildInList,
  applyPairingToList,
  type MachineView,
} from "./machines-cache";
export {
  writeMachineToCache,
  removeMachineFromCache,
  writePrebuildToCache,
} from "./keys";

type Overrides<TData, TQueryKey extends QueryKey = QueryKey> = Omit<
  UseQueryOptions<TData, Error, TData, TQueryKey>,
  "queryKey" | "queryFn"
>;

/** Fallback poll for machine state when the workspace socket is down. */
export const MACHINES_POLL_MS = 15_000;

/**
 * Live state arrives over the workspace socket; poll only while it is not connected.
 */
function useFallbackPoll(): number | false {
  return useWorkspaceWsStatus() === "connected" ? false : MACHINES_POLL_MS;
}

function enabledWhen<TData, TQueryKey extends QueryKey>(
  required: boolean,
  userEnabled: Overrides<TData, TQueryKey>["enabled"],
): Overrides<TData, TQueryKey>["enabled"] {
  if (!required) return false;
  if (typeof userEnabled === "function") {
    return (query) => required && userEnabled(query);
  }
  return userEnabled ?? true;
}

// ==================== Machines ====================

export function useMachinesConfig(
  options?: Overrides<MachinesConfig, ReturnType<typeof queryKeys.machines.config>>,
) {
  const api = useApi();
  return useQuery({
    staleTime: 60_000,
    ...options,
    queryKey: queryKeys.machines.config(),
    queryFn: ({ signal }) => api.getMachinesConfig(signal),
  });
}

export function useMachines(
  params?: ListMachinesParams,
  options?: Overrides<MachineView[], ReturnType<typeof queryKeys.machines.list>>,
) {
  const api = useApi();
  const queryClient = useQueryClient();
  const poll = useFallbackPoll();
  const key = queryKeys.machines.list(params?.projectId);
  return useQuery({
    refetchInterval: poll,
    ...options,
    queryKey: key,
    queryFn: async ({ signal }) => {
      const rows = await api.listMachines(params, signal);
      const now = Date.now();
      const fresh = rows.map((m) => ingestMachine(m, now));
      // A create still in flight keeps its "Starting" placeholder across a poll.
      const pending = (queryClient.getQueryData<MachineView[]>(key) ?? []).filter(
        (m) => m.optimistic && !fresh.some((f) => f.id === m.id),
      );
      return pending.length > 0 ? [...fresh, ...pending] : fresh;
    },
  });
}

export function useMachine(
  id: string | undefined,
  options?: Overrides<MachineView, ReturnType<typeof queryKeys.machines.detail>>,
) {
  const api = useApi();
  const poll = useFallbackPoll();
  return useQuery({
    refetchInterval: poll,
    ...options,
    queryKey: queryKeys.machines.detail(id ?? ""),
    queryFn: async ({ signal }) => ingestMachine(await api.getMachine(id!, signal)),
    enabled: enabledWhen(Boolean(id), options?.enabled),
  });
}

export function useMachineEvents(
  id: string | undefined,
  limit = 50,
  options?: Overrides<TelemetryEvent[], ReturnType<typeof queryKeys.machines.events>>,
) {
  const api = useApi();
  return useQuery({
    ...options,
    queryKey: queryKeys.machines.events(id ?? "", limit),
    queryFn: ({ signal }) => api.listMachineEvents(id!, limit, signal),
    enabled: enabledWhen(Boolean(id), options?.enabled),
  });
}

export function useMachineMetrics(
  id: string | undefined,
  range = "1h",
  options?: Overrides<MachineMetricsSeries, ReturnType<typeof queryKeys.machines.metrics>>,
) {
  const api = useApi();
  return useQuery({
    refetchInterval: 30_000,
    ...options,
    queryKey: queryKeys.machines.metrics(id ?? "", range),
    queryFn: ({ signal }) => api.getMachineMetrics(id!, range, signal),
    enabled: enabledWhen(Boolean(id), options?.enabled),
  });
}

export * from "./machine-actions";

// ==================== Devices & pairing ====================

export function useDevices(
  options?: Overrides<PairedDevice[], ReturnType<typeof queryKeys.devices.list>>,
) {
  const api = useApi();
  return useQuery({
    ...options,
    queryKey: queryKeys.devices.list(),
    queryFn: ({ signal }) => api.listDevices(signal),
  });
}

/** Whether `facts` still waits for an answer that is on its way (the probe on connect, Magpie). */
export function deviceFactsPending(facts: DeviceFacts | undefined): boolean {
  if (!facts) return true;
  if (!facts.online) return false;
  if (!facts.probed) return true;
  return facts.magpieCheckable !== false && !facts.magpieChecked;
}

/** How long the connected state keeps asking before it shows what it has. */
export const DEVICE_FACTS_POLL_LIMIT = 20;

/**
 * A device's facts for the "connected" state (TON-196). Its CLIs arrive with the probe that runs
 * when the device connects, so while that probe is pending this asks again every 3 s, and stops
 * once it has an answer, the device is offline, or after a minute.
 */
export function useDeviceFacts(
  nodeId: string | null | undefined,
  options?: Overrides<DeviceFacts, ReturnType<typeof queryKeys.devices.facts>>,
) {
  const api = useApi();
  return useQuery({
    refetchInterval: (query) =>
      deviceFactsPending(query.state.data) && query.state.dataUpdateCount < DEVICE_FACTS_POLL_LIMIT ? 3_000 : false,
    ...options,
    enabled: enabledWhen(Boolean(nodeId), options?.enabled),
    queryKey: queryKeys.devices.facts(nodeId ?? ""),
    queryFn: ({ signal }) => api.getDeviceFacts(nodeId!, signal),
  });
}

/** Pending pairing requests; `device.pairing` events keep it live. */
export function useDevicePairings(
  options?: Overrides<DevicePairing[], ReturnType<typeof queryKeys.devices.pairings>>,
) {
  const api = useApi();
  const poll = useFallbackPoll();
  return useQuery({
    refetchInterval: poll,
    ...options,
    queryKey: queryKeys.devices.pairings(),
    queryFn: async ({ signal }) =>
      (await api.listDevicePairings(signal)).filter((p) => p.status === "pending"),
  });
}

function dropPairing(queryClient: QueryClient, id: string) {
  queryClient.setQueryData<DevicePairing[]>(queryKeys.devices.pairings(), (prev) =>
    Array.isArray(prev) ? prev.filter((p) => p.id !== id) : prev,
  );
}

export function useApprovePairing() {
  const api = useApi();
  const queryClient = useQueryClient();
  return useWorkspaceMutation<ApprovedPairing, Error, { id: string; input: ApprovePairingInput }>({
    mutationFn: ({ id, input }) => api.approvePairing(id, input),
    onSuccess: (_pairing, { id }) => {
      dropPairing(queryClient, id);
      void queryClient.invalidateQueries({ queryKey: queryKeys.devices.all });
      void queryClient.invalidateQueries({ queryKey: queryKeys.nodes.all });
    },
  });
}

/** A fresh setup key per call (the dialog mints one when it opens and after each use). */
export function useCreateDeviceSetupKey(memberUserIds?: string[]) {
  const api = useApi();
  return useWorkspaceMutation<DeviceSetupKey, Error, PairedDevice["access"]>({
    mutationFn: (access) => api.createDeviceSetupKey(access, memberUserIds),
  });
}

/** Fallback poll while waiting on a minted setup key (live WS `device.pairing` flips it immediately). */
export const SETUP_KEY_POLL_MS = 3_000;
/** Cap for transient-error polling backoff when WS is unavailable (M6). */
export const SETUP_KEY_ERROR_MAX_BACKOFF_MS = 15_000;

/** Permanent 4xx errors (except 408/429) stop fallback polling; 5xx/network/429 keep retrying. */
export function isTerminalSetupKeyStatusError(error: unknown): boolean {
  if (!error || typeof error !== "object") return false;
  const status = (error as { status?: unknown }).status;
  return (
    typeof status === "number" &&
    status >= 400 &&
    status < 500 &&
    status !== 408 &&
    status !== 429
  );
}

/** Next polling interval for a setup-key status query (bounded backoff on transient failures, M6). */
export function setupKeyPollInterval(query: {
  state: {
    status: string;
    data?: DeviceSetupKeyStatus;
    error?: unknown;
    errorUpdateCount: number;
  };
}): number | false {
  const status = query.state.data?.status;
  if (status && status !== "pending") return false;
  if (query.state.status === "error") {
    if (isTerminalSetupKeyStatusError(query.state.error)) return false;
    const step = Math.max(0, query.state.errorUpdateCount - 1);
    return Math.min(
      SETUP_KEY_ERROR_MAX_BACKOFF_MS,
      SETUP_KEY_POLL_MS * 2 ** Math.min(step, 3),
    );
  }
  return SETUP_KEY_POLL_MS;
}

/**
 * Watches a minted setup key (`GET /api/devices/setup-keys/{id}`) until it resolves to a new
 * or already-paired device, expires, or fails terminally (TON-334, M6).
 */
export function useDeviceSetupKeyStatus(
  id: string | null | undefined,
  options?: Overrides<DeviceSetupKeyStatus, ReturnType<typeof queryKeys.devices.setupKey>>,
) {
  const api = useApi();
  const scopeRevision = useWorkspaceStore((s) => s.scopeRevision);
  return useQuery({
    refetchInterval: setupKeyPollInterval,
    staleTime: 0,
    ...options,
    enabled: enabledWhen(Boolean(id), options?.enabled),
    queryKey: queryKeys.devices.setupKey(id ?? ""),
    queryFn: ({ signal }) => {
      // resetClientStateForWorkspaceSwitch bumps scopeRevision synchronously before React
      // unmounts the old workspace's key watcher; skip polling the old key under the new workspace.
      if (useWorkspaceStore.getState().scopeRevision !== scopeRevision) {
        return Promise.reject(new DOMException("Workspace switched", "AbortError"));
      }
      return api.getDeviceSetupKeyStatus(id!, signal);
    },
  });
}

export function useRejectPairing() {
  const api = useApi();
  const queryClient = useQueryClient();
  return useWorkspaceMutation<void, Error, string>({
    mutationFn: (id) => api.rejectPairing(id),
    onSuccess: (_data, id) => {
      dropPairing(queryClient, id);
      void queryClient.invalidateQueries({ queryKey: queryKeys.devices.pairings() });
    },
  });
}

export function useUpdateDevice() {
  const api = useApi();
  const queryClient = useQueryClient();
  return useWorkspaceMutation<PairedDevice, Error, { nodeId: string; patch: UpdateDeviceInput }>({
    mutationFn: ({ nodeId, patch }) => api.updateDevice(nodeId, patch),
    onSuccess: (device) => {
      // Replace the full row. Omitted invitation fields mean the list was cleared.
      queryClient.setQueryData<PairedDevice[]>(queryKeys.devices.list(), (prev) =>
        prev?.map((d) => (d.nodeId === device.nodeId ? device : d)),
      );
      void queryClient.invalidateQueries({ queryKey: queryKeys.targets.all });
      void queryClient.invalidateQueries({ queryKey: queryKeys.nodes.all });
    },
    onError: () => {
      void queryClient.invalidateQueries({ queryKey: queryKeys.devices.list() });
    },
  });
}

/** Keep a Mac awake while agents work on it (TON-473). */
export function useSetKeepAwake() {
  const api = useApi();
  const queryClient = useQueryClient();
  return useWorkspaceMutation<NodeInfo, Error, { nodeId: string; on: boolean }>({
    mutationFn: ({ nodeId, on }) => api.setKeepAwake(nodeId, on),
    onSuccess: (node) => {
      queryClient.setQueryData<NodeInfo[]>(queryKeys.nodes.all, (prev) =>
        Array.isArray(prev) ? prev.map((n) => (n.id === node.id ? { ...n, keepAwake: node.keepAwake } : n)) : prev,
      );
    },
  });
}

/** "Update now" on a device row (TON-198): the device checks and installs a new daemon. */
export function useUpdateDeviceDaemon() {
  const api = useApi();
  const queryClient = useQueryClient();
  return useWorkspaceMutation<PairedDevice, Error, string>({
    mutationFn: (nodeId) => api.updateDeviceDaemon(nodeId),
    onSuccess: (device) => {
      queryClient.setQueryData<PairedDevice[]>(queryKeys.devices.list(), (prev) =>
        Array.isArray(prev)
          ? prev.map((d) => (d.nodeId === device.nodeId ? { ...d, ...device } : d))
          : prev,
      );
    },
  });
}

export function useRevokeDevice() {
  const api = useApi();
  const queryClient = useQueryClient();
  return useWorkspaceMutation<void, Error, string>({
    mutationFn: (nodeId) => api.revokeDevice(nodeId),
    onSuccess: (_data, nodeId) => {
      queryClient.setQueryData<PairedDevice[]>(queryKeys.devices.list(), (prev) =>
        Array.isArray(prev) ? prev.filter((d) => d.nodeId !== nodeId) : prev,
      );
      void queryClient.invalidateQueries({ queryKey: queryKeys.nodes.all });
      void queryClient.invalidateQueries({ queryKey: queryKeys.targets.all });
    },
  });
}

/** Test an SSH host's connection with its key (TON-160); nothing is stored. */
export function useTestSshHost() {
  const api = useApi();
  return useWorkspaceMutation<SSHHostTest, Error, SSHHostInput>({
    mutationFn: (input) => api.testSshHost(input),
  });
}

/** Add an SSH host: it becomes a row of Your devices and a target threads can run on. */
export function useCreateSshHost() {
  const api = useApi();
  const queryClient = useQueryClient();
  return useWorkspaceMutation<SSHHostCreated, Error, SSHHostInput>({
    mutationFn: (input) => api.createSshHost(input),
    onSuccess: (res) => {
      queryClient.setQueryData<PairedDevice[]>(queryKeys.devices.list(), (prev) =>
        Array.isArray(prev)
          ? [...prev.filter((d) => d.nodeId !== res.device.nodeId), res.device]
          : prev,
      );
      void queryClient.invalidateQueries({ queryKey: queryKeys.devices.all });
      void queryClient.invalidateQueries({ queryKey: queryKeys.targets.all });
      void queryClient.invalidateQueries({ queryKey: queryKeys.nodes.all });
    },
  });
}

/** Add or replace an SSH host's key. */
export function useSetSshHostKey() {
  const api = useApi();
  const queryClient = useQueryClient();
  return useWorkspaceMutation<
    SSHHostCreated,
    Error,
    { nodeId: string; privateKey: string; passphrase?: string; hostKey?: string }
  >({
    mutationFn: ({ nodeId, ...input }) => api.setSshHostKey(nodeId, input),
    onSuccess: (res) => {
      queryClient.setQueryData<PairedDevice[]>(queryKeys.devices.list(), (prev) =>
        Array.isArray(prev)
          ? prev.map((d) => (d.nodeId === res.device.nodeId ? res.device : d))
          : prev,
      );
      void queryClient.invalidateQueries({ queryKey: queryKeys.devices.all });
      void queryClient.invalidateQueries({ queryKey: queryKeys.targets.all });
    },
  });
}

// ==================== Environments & prebuilds ====================

function writeEnvironment(
  queryClient: QueryClient,
  env: Environment,
  projectId?: string,
) {
  if (projectId) {
    queryClient.setQueryData(queryKeys.environments.project(projectId), env);
  }
  queryClient.setQueriesData<Environment>(
    { queryKey: ["environments", "project"] },
    (prev) => (prev && prev.id === env.id ? env : prev),
  );
  void queryClient.invalidateQueries({
    queryKey: queryKeys.environments.versions(env.id),
  });
}

export function useProjectEnvironment(
  projectId: string | undefined,
  options?: Overrides<Environment, ReturnType<typeof queryKeys.environments.project>>,
) {
  const api = useApi();
  return useQuery({
    ...options,
    queryKey: queryKeys.environments.project(projectId ?? ""),
    queryFn: ({ signal }) => api.getProjectEnvironment(projectId!, signal),
    enabled: enabledWhen(Boolean(projectId), options?.enabled),
  });
}

export function useUpdateProjectEnvironment() {
  const api = useApi();
  const queryClient = useQueryClient();
  return useWorkspaceMutation<
    Environment,
    Error,
    { projectId: string; input: UpdateEnvironmentInput }
  >({
    mutationFn: ({ projectId, input }) => api.updateProjectEnvironment(projectId, input),
    onSuccess: (env, { projectId }) => writeEnvironment(queryClient, env, projectId),
  });
}

export function useEnvironmentVersions(
  environmentId: string | undefined,
  options?: Overrides<
    EnvironmentVersion[],
    ReturnType<typeof queryKeys.environments.versions>
  >,
) {
  const api = useApi();
  return useQuery({
    ...options,
    queryKey: queryKeys.environments.versions(environmentId ?? ""),
    queryFn: ({ signal }) => api.listEnvironmentVersions(environmentId!, signal),
    enabled: enabledWhen(Boolean(environmentId), options?.enabled),
  });
}

export function useRollbackEnvironment() {
  const api = useApi();
  const queryClient = useQueryClient();
  return useWorkspaceMutation<Environment, Error, { environmentId: string; version: number }>({
    mutationFn: ({ environmentId, version }) =>
      api.rollbackEnvironment(environmentId, version),
    onSuccess: (env) => writeEnvironment(queryClient, env, env.projectId),
  });
}

export function useSyncEnvironmentRepo() {
  const api = useApi();
  const queryClient = useQueryClient();
  return useWorkspaceMutation<Environment, Error, string>({
    mutationFn: (environmentId) => api.syncEnvironmentRepo(environmentId),
    onSuccess: (env) => writeEnvironment(queryClient, env, env.projectId),
  });
}

function hasLivePrebuild(list: readonly Prebuild[] | undefined): boolean {
  return (list ?? []).some((p) => p.status === "queued" || p.status === "building");
}

export function usePrebuilds(
  environmentId: string | undefined,
  options?: Overrides<Prebuild[], ReturnType<typeof queryKeys.environments.prebuilds>>,
) {
  const api = useApi();
  const poll = useFallbackPoll();
  return useQuery({
    refetchInterval: (query) =>
      poll !== false && hasLivePrebuild(query.state.data) ? poll : false,
    ...options,
    queryKey: queryKeys.environments.prebuilds(environmentId ?? ""),
    queryFn: ({ signal }) => api.listPrebuilds(environmentId!, signal),
    enabled: enabledWhen(Boolean(environmentId), options?.enabled),
  });
}

/** One prebuild with its log; re-reads the log while the build runs. */
export function usePrebuild(
  id: string | undefined,
  options?: Overrides<Prebuild, ReturnType<typeof queryKeys.environments.prebuild>>,
) {
  const api = useApi();
  const queryClient = useQueryClient();
  return useQuery({
    refetchInterval: (query) => {
      const status = query.state.data?.status;
      return status === "queued" || status === "building" ? 3_000 : false;
    },
    ...options,
    queryKey: queryKeys.environments.prebuild(id ?? ""),
    queryFn: async ({ signal }) => {
      const prebuild = await api.getPrebuild(id!, signal);
      signal.throwIfAborted();
      queryClient.setQueryData<Prebuild[]>(
        queryKeys.environments.prebuilds(prebuild.environmentId),
        (prev) =>
          Array.isArray(prev)
            ? prev.map((p) => (p.id === prebuild.id ? mergePrebuild(p, prebuild) : p))
            : prev,
      );
      return prebuild;
    },
    enabled: enabledWhen(Boolean(id), options?.enabled),
  });
}

export function useStartPrebuild() {
  const api = useApi();
  const queryClient = useQueryClient();
  return useWorkspaceMutation<Prebuild, Error, { environmentId: string } & StartPrebuildInput>({
    mutationFn: ({ environmentId, test }) =>
      api.startPrebuild(environmentId, test ? { test: true } : {}),
    onSuccess: (prebuild) => writePrebuildToCache(queryClient, prebuild),
  });
}

// ==================== Auth & API keys ====================

export function useWhoAmI(
  options?: Overrides<WhoAmI, ReturnType<typeof queryKeys.auth.whoami>>,
) {
  const api = useApi();
  return useQuery({
    staleTime: 5 * 60_000,
    ...options,
    queryKey: queryKeys.auth.whoami(),
    queryFn: ({ signal }) => api.whoami(signal),
  });
}

export function useApiKeys(
  options?: Overrides<ApiKey[], typeof queryKeys.apiKeys.all>,
) {
  const api = useApi();
  return useQuery({
    ...options,
    queryKey: queryKeys.apiKeys.all,
    queryFn: ({ signal }) => api.listApiKeys(signal),
  });
}

export function useCreateApiKey() {
  const api = useApi();
  const queryClient = useQueryClient();
  return useWorkspaceMutation<CreatedApiKey, Error, CreateApiKeyInput>({
    mutationFn: (input) => api.createApiKey(input),
    onSuccess: ({ key }) => {
      queryClient.setQueryData<ApiKey[]>(queryKeys.apiKeys.all, (prev) =>
        Array.isArray(prev) ? [...prev.filter((k) => k.id !== key.id), key] : [key],
      );
    },
  });
}

export function useRevokeApiKey() {
  const api = useApi();
  const queryClient = useQueryClient();
  return useWorkspaceMutation<void, Error, string>({
    mutationFn: (id) => api.revokeApiKey(id),
    onSuccess: (_data, id) => {
      queryClient.setQueryData<ApiKey[]>(queryKeys.apiKeys.all, (prev) =>
        Array.isArray(prev) ? prev.filter((k) => k.id !== id) : prev,
      );
      void queryClient.invalidateQueries({ queryKey: queryKeys.apiKeys.all });
    },
  });
}
