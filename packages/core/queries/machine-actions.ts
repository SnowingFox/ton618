import { useQueryClient, type QueryClient } from "@tanstack/react-query";
import type { UpdateMachineInput } from "../api/client";
import { useApi } from "../platform/context";
import type { CreateMachineInput, MachineCheckpoint, MachineDetail, MachinesConfig } from "../protocol/machines";
import { queryKeys, removeMachineFromCache, writeMachineToCache } from "./keys";
import {
  ingestMachine, isMachineDetail, removeMachineFromList, replaceOptimisticMachine,
  upsertMachineInList, type MachineView,
} from "./machines-cache";
import { useWorkspaceMutation } from "./workspace-mutation";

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
  return useWorkspaceMutation<
    MachineDetail,
    Error,
    CreateMachineInput,
    { placeholderId: string }
  >({
    mutationFn: (input) => api.createMachine(input),
    onMutate: async (input, assertCurrent) => {
      await queryClient.cancelQueries({ queryKey: queryKeys.machines.lists() });
      assertCurrent();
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
  return useWorkspaceMutation<MachineView | undefined, Error, TVars>({
    mutationFn: async (vars, assertCurrent) => {
      const res = await run(vars);
      assertCurrent();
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
  return useWorkspaceMutation<MachineCheckpoint, Error, string>({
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
  return useWorkspaceMutation<void, Error, string>({
    mutationFn: (id) => api.deleteMachine(id),
    onSuccess: (_data, id) => {
      removeMachineFromCache(queryClient, id);
      void queryClient.invalidateQueries({ queryKey: queryKeys.targets.all });
    },
  });
}
