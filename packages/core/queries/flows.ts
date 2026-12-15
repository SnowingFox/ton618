import {
  useMutation,
  useQuery,
  useQueryClient,
  type QueryKey,
  type UseQueryOptions,
} from "@tanstack/react-query";
import { useApi } from "../platform/context";
import type {
  AddFlowStepInput,
  CreateFlowProposalInput,
  Flow,
  FlowDetail,
  ListFlowsParams,
  UpdateFlowInput,
  UpdateFlowStepInput,
} from "../protocol/flows";
import { queryKeys } from "./keys";

type QueryOptionOverrides<TData, TQueryKey extends QueryKey = QueryKey> = Omit<
  UseQueryOptions<TData, Error, TData, TQueryKey>,
  "queryKey" | "queryFn"
>;

// ==================== Flows ====================

export function useFlows(
  params?: ListFlowsParams,
  options?: QueryOptionOverrides<Flow[], ReturnType<typeof queryKeys.flows.list>>,
) {
  const api = useApi();
  return useQuery({
    ...options,
    queryKey: queryKeys.flows.list(params),
    queryFn: ({ signal }) => api.listFlows(params, signal),
  });
}

export function useFlow(
  idOrCode: string | null | undefined,
  options?: QueryOptionOverrides<FlowDetail, ReturnType<typeof queryKeys.flows.detail>>,
) {
  const api = useApi();
  const key = idOrCode?.trim() ?? "";
  return useQuery({
    ...options,
    queryKey: queryKeys.flows.detail(key),
    queryFn: ({ signal }) => api.getFlow(key, signal),
    enabled: Boolean(key) && (options?.enabled ?? true),
  });
}

/** Replace a flow everywhere it is cached (lists and detail) with the server's copy. */
function writeFlow(queryClient: ReturnType<typeof useQueryClient>, flow: Flow) {
  queryClient.setQueriesData<Flow[]>({ queryKey: ["flows", "list"] }, (prev) =>
    Array.isArray(prev) ? prev.map((item) => (item.id === flow.id ? flow : item)) : prev,
  );
  queryClient.setQueriesData<FlowDetail>({ queryKey: ["flows", "detail"] }, (prev) =>
    prev && prev.flow.id === flow.id ? { ...prev, flow } : prev,
  );
}

export function useUpdateFlow() {
  const api = useApi();
  const queryClient = useQueryClient();
  return useMutation<Flow, Error, { id: string; patch: UpdateFlowInput }>({
    mutationFn: ({ id, patch }) => api.updateFlow(id, patch),
    onSuccess: (flow) => {
      writeFlow(queryClient, flow);
      void queryClient.invalidateQueries({ queryKey: queryKeys.flows.all });
    },
  });
}

export function useUpdateFlowStep() {
  const api = useApi();
  const queryClient = useQueryClient();
  return useMutation<Flow, Error, { id: string; key: string; patch: UpdateFlowStepInput }>({
    mutationFn: ({ id, key, patch }) => api.updateFlowStep(id, key, patch),
    onSuccess: (flow) => {
      writeFlow(queryClient, flow);
      void queryClient.invalidateQueries({ queryKey: ["flows", "detail"] });
    },
  });
}

export function useAddFlowStep() {
  const api = useApi();
  const queryClient = useQueryClient();
  return useMutation<Flow, Error, { id: string; step: AddFlowStepInput }>({
    mutationFn: ({ id, step }) => api.addFlowStep(id, step),
    onSuccess: (flow) => {
      writeFlow(queryClient, flow);
      void queryClient.invalidateQueries({ queryKey: ["flows", "detail"] });
    },
  });
}

export function useDeleteFlow() {
  const api = useApi();
  const queryClient = useQueryClient();
  return useMutation<void, Error, { id: string }>({
    mutationFn: ({ id }) => api.deleteFlow(id),
    onSuccess: (_void, { id }) => {
      queryClient.setQueriesData<Flow[]>({ queryKey: ["flows", "list"] }, (prev) =>
        Array.isArray(prev) ? prev.filter((item) => item.id !== id && item.code !== id) : prev,
      );
      void queryClient.invalidateQueries({ queryKey: queryKeys.flows.all });
    },
  });
}

export function useProposeFlowChange() {
  const api = useApi();
  const queryClient = useQueryClient();
  return useMutation<unknown, Error, { id: string; input: CreateFlowProposalInput }>({
    mutationFn: ({ id, input }) => api.proposeFlowChange(id, input),
    onSuccess: () => void queryClient.invalidateQueries({ queryKey: queryKeys.flows.all }),
  });
}

export function useDecideFlowProposal() {
  const api = useApi();
  const queryClient = useQueryClient();
  return useMutation<unknown, Error, { id: string; proposalId: string; accept: boolean }>({
    mutationFn: ({ id, proposalId, accept }) => api.decideFlowProposal(id, proposalId, accept),
    onSuccess: () => void queryClient.invalidateQueries({ queryKey: queryKeys.flows.all }),
  });
}
