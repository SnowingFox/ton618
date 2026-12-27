import {
  useMutation,
  useQuery,
  useQueryClient,
  type QueryKey,
  type UseQueryOptions,
} from "@tanstack/react-query";
import { Ton618ApiError } from "../api/client-transport";
import { useApi } from "../platform/context";
import type {
  ApproveOutcomeInput,
  CompleteOutcomeInput,
  CreateOutcomeInput,
  DecideOutcomeBudgetInput,
  DecideOutcomeProofInput,
  LinkOutcomeInput,
  ListOutcomesParams,
  Outcome,
  OutcomeDetail,
  OutcomeRequestDetail,
  RecordOutcomeReadingInput,
  RequestOutcomeBudgetInput,
  UpdateOutcomeInput,
} from "../protocol/outcomes";
import { queryKeys } from "./keys";

type QueryOptionOverrides<TData, TQueryKey extends QueryKey = QueryKey> = Omit<
  UseQueryOptions<TData, Error, TData, TQueryKey>,
  "queryKey" | "queryFn"
>;

// ==================== Outcomes ====================

export function useOutcomes(
  params?: ListOutcomesParams,
  options?: QueryOptionOverrides<Outcome[], ReturnType<typeof queryKeys.outcomes.list>>,
) {
  const api = useApi();
  return useQuery({
    ...options,
    queryKey: queryKeys.outcomes.list(params),
    queryFn: ({ signal }) => api.listOutcomes(params, signal),
  });
}

export function useOutcome(
  idOrCode: string | null | undefined,
  options?: QueryOptionOverrides<OutcomeDetail, ReturnType<typeof queryKeys.outcomes.detail>>,
) {
  const api = useApi();
  const key = idOrCode?.trim() ?? "";
  return useQuery({
    ...options,
    queryKey: queryKeys.outcomes.detail(key),
    queryFn: ({ signal }) => api.getOutcome(key, signal),
    enabled: Boolean(key) && (options?.enabled ?? true),
  });
}

/** One decision card's state (refetched with every outcome event). */
export function useOutcomeRequest(
  idOrCode: string | null | undefined,
  requestId: string | null | undefined,
  options?: QueryOptionOverrides<OutcomeRequestDetail, ReturnType<typeof queryKeys.outcomes.request>>,
) {
  const api = useApi();
  const id = idOrCode?.trim() ?? "";
  const rid = requestId?.trim() ?? "";
  return useQuery({
    ...options,
    queryKey: queryKeys.outcomes.request(id, rid),
    queryFn: ({ signal }) => api.getOutcomeRequest(id, rid, signal),
    enabled: Boolean(id && rid) && (options?.enabled ?? true),
  });
}

/** Replace an outcome everywhere it is cached (lists and detail) with the server's copy. */
function writeOutcome(queryClient: ReturnType<typeof useQueryClient>, outcome: Outcome) {
  queryClient.setQueriesData<Outcome[]>({ queryKey: ["outcomes", "list"] }, (prev) =>
    Array.isArray(prev) ? prev.map((item) => (item.id === outcome.id ? outcome : item)) : prev,
  );
  queryClient.setQueriesData<OutcomeDetail>({ queryKey: ["outcomes", "detail"] }, (prev) =>
    prev && prev.outcome.id === outcome.id ? { ...prev, outcome } : prev,
  );
}

function useOutcomeMutation<TVars>(fn: (vars: TVars) => Promise<Outcome>) {
  const queryClient = useQueryClient();
  return useMutation<Outcome, Error, TVars>({
    mutationFn: fn,
    onSuccess: (outcome) => {
      writeOutcome(queryClient, outcome);
      void queryClient.invalidateQueries({ queryKey: queryKeys.outcomes.all });
    },
    onError: (error) => {
      // Someone else decided first (409): refetch so the page shows the real state (TON-341 M3).
      if (error instanceof Ton618ApiError && error.status === 409) {
        void queryClient.invalidateQueries({ queryKey: queryKeys.outcomes.all });
      }
    },
  });
}

export function useCreateOutcome() {
  const api = useApi();
  return useOutcomeMutation((input: CreateOutcomeInput) => api.createOutcome(input));
}

export function useUpdateOutcome() {
  const api = useApi();
  return useOutcomeMutation(({ id, patch }: { id: string; patch: UpdateOutcomeInput }) =>
    api.updateOutcome(id, patch),
  );
}

export type OutcomeAction =
  | "track"
  | "dismiss"
  | "pause"
  | "resume"
  | "stop"
  | "approve-plan"
  | "reject-plan";

export function useOutcomeAction() {
  const api = useApi();
  return useOutcomeMutation(
    ({ id, action, reason }: { id: string; action: OutcomeAction; reason?: string }) =>
      api.outcomeAction(id, action, reason ? { reason } : undefined),
  );
}

export function useApproveOutcome() {
  const api = useApi();
  return useOutcomeMutation(({ id, input }: { id: string; input: ApproveOutcomeInput }) =>
    api.approveOutcome(id, input),
  );
}

export function useCompleteOutcome() {
  const api = useApi();
  return useOutcomeMutation(({ id, input }: { id: string; input: CompleteOutcomeInput }) =>
    api.completeOutcome(id, input),
  );
}

export function useRequestOutcomeBudget() {
  const api = useApi();
  return useOutcomeMutation(({ id, input }: { id: string; input: RequestOutcomeBudgetInput }) =>
    api.requestOutcomeBudget(id, input),
  );
}

export function useDecideOutcomeBudget() {
  const api = useApi();
  return useOutcomeMutation(({ id, input }: { id: string; input: DecideOutcomeBudgetInput }) =>
    api.decideOutcomeBudget(id, input),
  );
}

export function useDecideOutcomeProof() {
  const api = useApi();
  return useOutcomeMutation(({ id, input }: { id: string; input: DecideOutcomeProofInput }) =>
    api.decideOutcomeProof(id, input),
  );
}

export function useLinkOutcome() {
  const api = useApi();
  return useOutcomeMutation(({ id, input }: { id: string; input: LinkOutcomeInput }) =>
    api.linkOutcome(id, input),
  );
}

export function useRecordOutcomeReading() {
  const api = useApi();
  const queryClient = useQueryClient();
  return useMutation<unknown, Error, { id: string; input: RecordOutcomeReadingInput }>({
    mutationFn: ({ id, input }) => api.recordOutcomeReading(id, input),
    onSuccess: () => void queryClient.invalidateQueries({ queryKey: queryKeys.outcomes.all }),
  });
}

export function useDeleteOutcome() {
  const api = useApi();
  const queryClient = useQueryClient();
  return useMutation<void, Error, { id: string }>({
    mutationFn: ({ id }) => api.deleteOutcome(id),
    onSuccess: (_void, { id }) => {
      queryClient.setQueriesData<Outcome[]>({ queryKey: ["outcomes", "list"] }, (prev) =>
        Array.isArray(prev) ? prev.filter((item) => item.id !== id && item.code !== id) : prev,
      );
      void queryClient.invalidateQueries({ queryKey: queryKeys.outcomes.all });
    },
  });
}
