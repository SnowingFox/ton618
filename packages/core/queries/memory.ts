import {
  useMutation,
  useQuery,
  useQueryClient,
  type QueryKey,
  type UseQueryOptions,
} from "@tanstack/react-query";
import { useApi } from "../platform/context";
import type {
  CaptainMemoryDeleteResponse,
  CaptainMemoryListResponse,
  CaptainMemoryMutationResponse,
  CreateCaptainMemoryInput,
  DeleteCaptainMemoryInput,
  ListCaptainMemoryParams,
  UpdateCaptainMemoryInput,
} from "../protocol/memory";
import { queryKeys } from "./keys";

type QueryOptionOverrides<TData, TQueryKey extends QueryKey = QueryKey> = Omit<
  UseQueryOptions<TData, Error, TData, TQueryKey>,
  "queryKey" | "queryFn"
>;

export function useCaptainMemory(
  captainId: string | null | undefined,
  params?: ListCaptainMemoryParams,
  options?: QueryOptionOverrides<
    CaptainMemoryListResponse,
    ReturnType<typeof queryKeys.memory.list>
  >,
) {
  const api = useApi();
  const id = captainId?.trim() ?? "";
  return useQuery({
    ...options,
    queryKey: queryKeys.memory.list(id, params),
    queryFn: ({ signal }) => api.listCaptainMemory(id, params, signal),
    enabled: Boolean(id) && (options?.enabled ?? true),
  });
}

export function useCreateCaptainMemory() {
  const api = useApi();
  const queryClient = useQueryClient();
  return useMutation<CaptainMemoryMutationResponse, Error, CreateCaptainMemoryInput>({
    mutationFn: (input) => api.createCaptainMemory(input),
    onSuccess: (_res, input) => {
      void queryClient.invalidateQueries({ queryKey: queryKeys.memory.captain(input.captainId) });
      void queryClient.invalidateQueries({ queryKey: queryKeys.bots.memory(input.captainId) });
    },
  });
}

export function useUpdateCaptainMemory() {
  const api = useApi();
  const queryClient = useQueryClient();
  return useMutation<CaptainMemoryMutationResponse, Error, UpdateCaptainMemoryInput>({
    mutationFn: (input) => api.updateCaptainMemory(input),
    onSuccess: (_res, input) => {
      void queryClient.invalidateQueries({ queryKey: queryKeys.memory.captain(input.captainId) });
      void queryClient.invalidateQueries({ queryKey: queryKeys.bots.memory(input.captainId) });
    },
  });
}

export function useDeleteCaptainMemory() {
  const api = useApi();
  const queryClient = useQueryClient();
  return useMutation<CaptainMemoryDeleteResponse, Error, DeleteCaptainMemoryInput>({
    mutationFn: (input) => api.deleteCaptainMemory(input.captainId, input.entryId),
    onSuccess: (_res, input) => {
      void queryClient.invalidateQueries({ queryKey: queryKeys.memory.captain(input.captainId) });
      void queryClient.invalidateQueries({ queryKey: queryKeys.bots.memory(input.captainId) });
    },
  });
}
