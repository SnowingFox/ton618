import { useMutation, useQuery, useQueryClient, type QueryKey, type UseQueryOptions } from "@tanstack/react-query";
import { useApi } from "../platform/context";
import type {
  Automation,
  AutomationDetail,
  AutomationRun,
  CreateAutomationInput,
  CreateThreadWakeupInput,
  ListAutomationsParams,
  ThreadWakeup,
  UpdateAutomationInput,
} from "../protocol/automations";
import { queryKeys } from "./keys";

type QueryOptionOverrides<TData, TQueryKey extends QueryKey = QueryKey> = Omit<
  UseQueryOptions<TData, Error, TData, TQueryKey>,
  "queryKey" | "queryFn"
>;

// ==================== Automations (TON-168) ====================

export function useAutomations(
  params?: ListAutomationsParams,
  options?: QueryOptionOverrides<Automation[], ReturnType<typeof queryKeys.automations.list>>,
) {
  const api = useApi();
  return useQuery({
    ...options,
    queryKey: queryKeys.automations.list(params),
    queryFn: ({ signal }) => api.listAutomations(params, signal),
  });
}

export function useAutomation(
  id: string | null | undefined,
  options?: QueryOptionOverrides<AutomationDetail, ReturnType<typeof queryKeys.automations.detail>>,
) {
  const api = useApi();
  const key = id?.trim() ?? "";
  return useQuery({
    ...options,
    queryKey: queryKeys.automations.detail(key),
    queryFn: ({ signal }) => api.getAutomation(key, signal),
    enabled: Boolean(key) && (options?.enabled ?? true),
  });
}

/** Write an automation into every cached list and its detail. */
function writeAutomation(queryClient: ReturnType<typeof useQueryClient>, a: Automation) {
  queryClient.setQueriesData<Automation[]>({ queryKey: ["automations", "list"] }, (prev) =>
    Array.isArray(prev) ? prev.map((item) => (item.id === a.id ? a : item)) : prev,
  );
  queryClient.setQueriesData<AutomationDetail>({ queryKey: ["automations", "detail"] }, (prev) =>
    prev && prev.automation.id === a.id ? { ...prev, automation: a } : prev,
  );
}

export function useCreateAutomation() {
  const api = useApi();
  const queryClient = useQueryClient();
  return useMutation<Automation, Error, { input: CreateAutomationInput; requestId?: string }>({
    mutationFn: ({ input, requestId }) => api.createAutomation(input, requestId),
    onSuccess: () => void queryClient.invalidateQueries({ queryKey: queryKeys.automations.all }),
  });
}

export function useUpdateAutomation() {
  const api = useApi();
  const queryClient = useQueryClient();
  return useMutation<Automation, Error, { id: string; patch: UpdateAutomationInput }>({
    mutationFn: ({ id, patch }) => api.updateAutomation(id, patch),
    onSuccess: (a) => {
      writeAutomation(queryClient, a);
      void queryClient.invalidateQueries({ queryKey: queryKeys.automations.all });
    },
  });
}

export function useDeleteAutomation() {
  const api = useApi();
  const queryClient = useQueryClient();
  return useMutation<void, Error, string>({
    mutationFn: (id) => api.deleteAutomation(id),
    onSuccess: (_v, id) => {
      queryClient.setQueriesData<Automation[]>({ queryKey: ["automations", "list"] }, (prev) =>
        Array.isArray(prev) ? prev.filter((item) => item.id !== id) : prev,
      );
      void queryClient.invalidateQueries({ queryKey: queryKeys.automations.all });
    },
  });
}

export function useRunAutomation() {
  const api = useApi();
  const queryClient = useQueryClient();
  return useMutation<AutomationRun, Error, { id: string; test?: boolean }>({
    mutationFn: ({ id, test }) => api.runAutomation(id, test),
    onSettled: () => void queryClient.invalidateQueries({ queryKey: queryKeys.automations.all }),
  });
}

export function useDecideAutomation() {
  const api = useApi();
  const queryClient = useQueryClient();
  return useMutation<Automation, Error, { id: string; approve: boolean }>({
    mutationFn: ({ id, approve }) => api.decideAutomation(id, approve),
    onSuccess: (a) => {
      writeAutomation(queryClient, a);
      void queryClient.invalidateQueries({ queryKey: queryKeys.automations.all });
    },
  });
}

export function useDuplicateAutomation() {
  const api = useApi();
  const queryClient = useQueryClient();
  return useMutation<Automation, Error, { id: string; captainId?: string; projectId?: string; name?: string }>({
    mutationFn: ({ id, ...to }) => api.duplicateAutomation(id, to),
    onSuccess: () => void queryClient.invalidateQueries({ queryKey: queryKeys.automations.all }),
  });
}

// ==================== Wake-ups ====================

export function useThreadWakeups(
  threadId: string | null | undefined,
  options?: QueryOptionOverrides<ThreadWakeup[], ReturnType<typeof queryKeys.wakeups.thread>>,
) {
  const api = useApi();
  const key = threadId?.trim() ?? "";
  return useQuery({
    ...options,
    queryKey: queryKeys.wakeups.thread(key),
    queryFn: ({ signal }) => api.listThreadWakeups(key, signal),
    enabled: Boolean(key) && (options?.enabled ?? true),
  });
}

export function useCreateThreadWakeup() {
  const api = useApi();
  const queryClient = useQueryClient();
  return useMutation<ThreadWakeup, Error, { threadId: string; input: CreateThreadWakeupInput }>({
    mutationFn: ({ threadId, input }) => api.createThreadWakeup(threadId, input),
    onSuccess: () => void queryClient.invalidateQueries({ queryKey: queryKeys.wakeups.all }),
  });
}

/** Stop every pending wake-up of a thread (the Waiting line's Stop). */
export function useStopThreadWakeups() {
  const api = useApi();
  const queryClient = useQueryClient();
  return useMutation<{ cancelled: number }, Error, string>({
    mutationFn: (threadId) => api.stopThreadWakeups(threadId),
    onSuccess: () => {
      void queryClient.invalidateQueries({ queryKey: queryKeys.wakeups.all });
      void queryClient.invalidateQueries({ queryKey: ["threads"] });
    },
  });
}

export function useCancelWakeup() {
  const api = useApi();
  const queryClient = useQueryClient();
  return useMutation<void, Error, string>({
    mutationFn: (id) => api.cancelWakeup(id),
    onSuccess: () => {
      void queryClient.invalidateQueries({ queryKey: queryKeys.wakeups.all });
      void queryClient.invalidateQueries({ queryKey: ["threads"] });
    },
  });
}
