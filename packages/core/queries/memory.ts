import {
  useInfiniteQuery,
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
import { memoryQueryKeys } from "./memory-keys";

type QueryOptionOverrides<TData, TQueryKey extends QueryKey = QueryKey> = Omit<
  UseQueryOptions<TData, Error, TData, TQueryKey>,
  "queryKey" | "queryFn"
>;

export function useCaptainMemory(
  captainId: string | null | undefined,
  params?: ListCaptainMemoryParams,
  options?: QueryOptionOverrides<
    CaptainMemoryListResponse,
    ReturnType<typeof memoryQueryKeys.list>
  >,
) {
  const api = useApi();
  const id = captainId?.trim() ?? "";
  return useQuery({
    ...options,
    queryKey: memoryQueryKeys.list(id, params),
    queryFn: ({ signal }) => api.memory.list(id, params, signal),
    enabled: Boolean(id) && (options?.enabled ?? true),
  });
}

export function useCaptainMemoryPages(
  captainId: string | null | undefined,
  params?: Omit<ListCaptainMemoryParams, "offset">,
) {
  const api = useApi();
  const id = captainId?.trim() ?? "";
  const limit = params?.limit ?? 100;
  return useInfiniteQuery({
    queryKey: ["memory", id, "pages", { ...params, limit }] as const,
    initialPageParam: 0,
    queryFn: ({ pageParam, signal }) =>
      api.memory.list(id, { ...params, limit, offset: pageParam }, signal),
    getNextPageParam: (lastPage) =>
      lastPage.hasMore && lastPage.nextOffset ? lastPage.nextOffset : undefined,
    enabled: Boolean(id),
  });
}

export function useCreateCaptainMemory() {
  const api = useApi();
  const queryClient = useQueryClient();
  return useMutation<CaptainMemoryMutationResponse, Error, CreateCaptainMemoryInput>({
    mutationFn: (input) => api.memory.create(input),
    onSuccess: (_res, input) => {
      void queryClient.invalidateQueries({ queryKey: memoryQueryKeys.captain(input.captainId) });
      void queryClient.invalidateQueries({ queryKey: queryKeys.bots.memory(input.captainId) });
    },
  });
}

export function useUpdateCaptainMemory() {
  const api = useApi();
  const queryClient = useQueryClient();
  return useMutation<CaptainMemoryMutationResponse, Error, UpdateCaptainMemoryInput>({
    mutationFn: (input) => api.memory.update(input),
    onSuccess: (_res, input) => {
      void queryClient.invalidateQueries({ queryKey: memoryQueryKeys.captain(input.captainId) });
      void queryClient.invalidateQueries({ queryKey: queryKeys.bots.memory(input.captainId) });
    },
  });
}

export function useDeleteCaptainMemory() {
  const api = useApi();
  const queryClient = useQueryClient();
  return useMutation<CaptainMemoryDeleteResponse, Error, DeleteCaptainMemoryInput>({
    mutationFn: (input) => api.memory.delete(input.captainId, input.entryId),
    onSuccess: (_res, input) => {
      void queryClient.invalidateQueries({ queryKey: memoryQueryKeys.captain(input.captainId) });
      void queryClient.invalidateQueries({ queryKey: queryKeys.bots.memory(input.captainId) });
    },
  });
}
