/**
 * Query hooks for cloud machines, paired devices, project environments / prebuilds and
 * API keys (docs/machines/PLAN.md "TS client and query naming"). Live updates arrive as
 * workspace events (`machine.updated`, `prebuild.updated`, `device.pairing`, see
 * `applyWorkspaceEventToQueryClient`); polling below is only a fallback.
 */
import {
  useMutation,
  useQuery,
  useQueryClient,
  type QueryClient,
  type QueryKey,
  type UseQueryOptions,
} from "@tanstack/react-query";
import type {
  ApprovedPairing,
  ApprovePairingInput,
  DeviceSetupKey,
  ListMachinesParams,
  StartPrebuildInput,
  UpdateDeviceInput,
  UpdateMachineInput,
} from "../api/client";
import { useApi, useWorkspaceWsStatus } from "../platform/context";
import type { MachineMetricsSeries, TelemetryEvent } from "../protocol/admin";
import type {
  ApiKey,
  CreateApiKeyInput,
  CreatedApiKey,
  WhoAmI,
} from "../protocol/auth";
import type {
  CreateMachineInput,
  DevicePairing,
  Environment,
  EnvironmentVersion,
  MachineCheckpoint,
  MachineDetail,
  MachinesConfig,
  PairedDevice,
  DeviceFacts,
  Prebuild,
  SSHHostCreated,
  SSHHostInput,
  SSHHostTest,
  UpdateEnvironmentInput,
} from "../protocol/machines";
import {
  ingestMachine,
  isMachineDetail,
  mergePrebuild,
  removeMachineFromList,
  replaceOptimisticMachine,
  upsertMachineInList,
  type MachineView,
} from "./machines-cache";
import {
  queryKeys,
  removeMachineFromCache,
  writeMachineToCache,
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

let optimisticSeq = 0;

/** Placeholder card shown in "Starting" while POST /machines is in flight. */
export function buildOptimisticMachine(
  input: CreateMachineInput,
  defaults: { provider: MachineDetail["provider"]; size: string },
  nowIso: string = new Date().toISOString(),
): MachineView {
  optimisticSeq += 1;
  return {
    id: `optimistic-machine-${optimisticSeq}`,
    workspaceId: "",
    projectId: input.projectId,
    environmentId: input.environmentId,
    nodeId: "",
    name: input.name?.trim() || "New machine",
    provider: input.provider ?? defaults.provider,
    size: input.size ?? defaults.size,
    state: "provisioning",
    stateVersion: 0,
    generation: 0,
    desiredState: "ready",
    lastActiveAt: nowIso,
    createdAt: nowIso,
    updatedAt: nowIso,
    displayStatus: "starting",
    activeLeases: [],
    sleepsAtMs: null,
    optimistic: true,
  };
}

function machineListKeys(queryClient: QueryClient) {
  return queryClient
    .getQueriesData<MachineView[]>({ queryKey: queryKeys.machines.lists() })
    .map(([key]) => key);
}

export function useCreateMachine() {
  const api = useApi();
  const queryClient = useQueryClient();
  return useMutation<
    MachineDetail,
    Error,
    CreateMachineInput,
    { placeholderId: string }
  >({
    mutationFn: (input) => api.createMachine(input),
    onMutate: async (input) => {
      await queryClient.cancelQueries({ queryKey: queryKeys.machines.lists() });
      const config = queryClient.getQueryData<MachinesConfig>(
        queryKeys.machines.config(),
      );
      const placeholder = buildOptimisticMachine(input, {
        provider: config?.defaultProvider ?? "docker",
        size: "large",
      });
      for (const key of machineListKeys(queryClient)) {
        const scope = typeof key[2] === "string" && key[2] ? key[2] : undefined;
        queryClient.setQueryData<MachineView[]>(key, (prev) =>
          upsertMachineInList(prev, placeholder, scope),
        );
      }
      if (!queryClient.getQueryData(queryKeys.machines.list())) {
        queryClient.setQueryData<MachineView[]>(queryKeys.machines.list(), [placeholder]);
      }
      return { placeholderId: placeholder.id };
    },
    onSuccess: (machine, _input, context) => {
      const view = ingestMachine(machine);
      for (const key of machineListKeys(queryClient)) {
        const scope = typeof key[2] === "string" && key[2] ? key[2] : undefined;
        queryClient.setQueryData<MachineView[]>(key, (prev) =>
          replaceOptimisticMachine(
            prev,
            context?.placeholderId ?? "",
            !scope || view.projectId === scope ? view : null,
          ),
        );
      }
      queryClient.setQueryData(queryKeys.machines.detail(machine.id), view);
      void queryClient.invalidateQueries({ queryKey: queryKeys.targets.all });
    },
    onError: (_err, _input, context) => {
      if (!context) return;
      queryClient.setQueriesData<MachineView[]>(
        { queryKey: queryKeys.machines.lists() },
        (prev) => removeMachineFromList(prev, context.placeholderId),
      );
    },
  });
}

/** Machine actions answer with the new detail; an empty answer just refetches. */
function useMachineAction<TVars>(
  run: (vars: TVars) => Promise<MachineDetail | void>,
  machineIdOf: (vars: TVars) => string,
) {
  const queryClient = useQueryClient();
  return useMutation<MachineView | undefined, Error, TVars>({
    mutationFn: async (vars) => {
      const res = await run(vars);
      return isMachineDetail(res) ? writeMachineToCache(queryClient, res) : undefined;
    },
    onSuccess: (view, vars) => {
      const id = machineIdOf(vars);
      if (!view) {
        void queryClient.invalidateQueries({ queryKey: queryKeys.machines.lists() });
        void queryClient.invalidateQueries({ queryKey: queryKeys.machines.detail(id) });
      }
      void queryClient.invalidateQueries({ queryKey: ["machines", "events", id] });
    },
  });
}

export function useUpdateMachine() {
  const api = useApi();
  return useMachineAction<{ id: string; patch: UpdateMachineInput }>(
    ({ id, patch }) => api.updateMachine(id, patch),
    ({ id }) => id,
  );
}

export function useWakeMachine() {
  const api = useApi();
  return useMachineAction<string>((id) => api.wakeMachine(id), (id) => id);
}

export function useSleepMachine() {
  const api = useApi();
  return useMachineAction<string>((id) => api.sleepMachine(id), (id) => id);
}

export function useKeepMachineAwake() {
  const api = useApi();
  return useMachineAction<{ id: string; hours?: number }>(
    ({ id, hours }) => api.keepMachineAwake(id, hours),
    ({ id }) => id,
  );
}

export function useCancelKeepAwake() {
  const api = useApi();
  return useMachineAction<string>((id) => api.cancelKeepAwake(id), (id) => id);
}

export function useRestoreMachine() {
  const api = useApi();
  return useMachineAction<{ id: string; checkpointId: string }>(
    ({ id, checkpointId }) => api.restoreMachine(id, checkpointId),
    ({ id }) => id,
  );
}

export function useCheckpointMachine() {
  const api = useApi();
  const queryClient = useQueryClient();
  return useMutation<MachineCheckpoint, Error, string>({
    mutationFn: (id) => api.checkpointMachine(id),
    onSuccess: (checkpoint, id) => {
      queryClient.setQueryData<MachineView>(queryKeys.machines.detail(id), (prev) =>
        prev
          ? {
              ...prev,
              checkpoints: [
                checkpoint,
                ...(prev.checkpoints ?? []).filter((c) => c.id !== checkpoint.id),
              ],
            }
          : prev,
      );
      void queryClient.invalidateQueries({ queryKey: queryKeys.machines.detail(id) });
      void queryClient.invalidateQueries({ queryKey: ["machines", "events", id] });
    },
  });
}

export function useDeleteMachine() {
  const api = useApi();
  const queryClient = useQueryClient();
  return useMutation<void, Error, string>({
    mutationFn: (id) => api.deleteMachine(id),
    onSuccess: (_data, id) => {
      removeMachineFromCache(queryClient, id);
      void queryClient.invalidateQueries({ queryKey: queryKeys.targets.all });
    },
  });
}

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
  return useMutation<ApprovedPairing, Error, { id: string; input: ApprovePairingInput }>({
    mutationFn: ({ id, input }) => api.approvePairing(id, input),
    onSuccess: (_pairing, { id }) => {
      dropPairing(queryClient, id);
      void queryClient.invalidateQueries({ queryKey: queryKeys.devices.all });
      void queryClient.invalidateQueries({ queryKey: queryKeys.nodes.all });
    },
  });
}

/** A fresh setup key per call (the dialog mints one when it opens and after each use). */
export function useCreateDeviceSetupKey() {
  const api = useApi();
  return useMutation<DeviceSetupKey, Error, PairedDevice["access"]>({
    mutationFn: (access) => api.createDeviceSetupKey(access),
  });
}

export function useRejectPairing() {
  const api = useApi();
  const queryClient = useQueryClient();
  return useMutation<void, Error, string>({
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
  return useMutation<PairedDevice, Error, { nodeId: string; patch: UpdateDeviceInput }>({
    mutationFn: ({ nodeId, patch }) => api.updateDevice(nodeId, patch),
    onMutate: ({ nodeId, patch }) => {
      queryClient.setQueryData<PairedDevice[]>(queryKeys.devices.list(), (prev) =>
        Array.isArray(prev)
          ? prev.map((d) =>
              d.nodeId === nodeId
                ? {
                    ...d,
                    ...(patch.name !== undefined ? { name: patch.name } : {}),
                    ...(patch.access !== undefined ? { access: patch.access } : {}),
                  }
                : d,
            )
          : prev,
      );
    },
    onSuccess: (device) => {
      queryClient.setQueryData<PairedDevice[]>(queryKeys.devices.list(), (prev) =>
        Array.isArray(prev)
          ? prev.map((d) => (d.nodeId === device.nodeId ? { ...d, ...device } : d))
          : prev,
      );
    },
    onError: () => {
      void queryClient.invalidateQueries({ queryKey: queryKeys.devices.list() });
    },
  });
}

/** "Update now" on a device row (TON-198): the device checks and installs a new daemon. */
export function useUpdateDeviceDaemon() {
  const api = useApi();
  const queryClient = useQueryClient();
  return useMutation<PairedDevice, Error, string>({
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
  return useMutation<void, Error, string>({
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
  return useMutation<SSHHostTest, Error, SSHHostInput>({
    mutationFn: (input) => api.testSshHost(input),
  });
}

/** Add an SSH host: it becomes a row of Your devices and a target threads can run on. */
export function useCreateSshHost() {
  const api = useApi();
  const queryClient = useQueryClient();
  return useMutation<SSHHostCreated, Error, SSHHostInput>({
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
  return useMutation<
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
  return useMutation<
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
  return useMutation<Environment, Error, { environmentId: string; version: number }>({
    mutationFn: ({ environmentId, version }) =>
      api.rollbackEnvironment(environmentId, version),
    onSuccess: (env) => writeEnvironment(queryClient, env, env.projectId),
  });
}

export function useSyncEnvironmentRepo() {
  const api = useApi();
  const queryClient = useQueryClient();
  return useMutation<Environment, Error, string>({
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
  return useMutation<Prebuild, Error, { environmentId: string } & StartPrebuildInput>({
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
  return useMutation<CreatedApiKey, Error, CreateApiKeyInput>({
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
  return useMutation<void, Error, string>({
    mutationFn: (id) => api.revokeApiKey(id),
    onSuccess: (_data, id) => {
      queryClient.setQueryData<ApiKey[]>(queryKeys.apiKeys.all, (prev) =>
        Array.isArray(prev) ? prev.filter((k) => k.id !== id) : prev,
      );
      void queryClient.invalidateQueries({ queryKey: queryKeys.apiKeys.all });
    },
  });
}
