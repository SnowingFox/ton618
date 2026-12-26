import {
  useMutation,
  useQuery,
  useQueryClient,
  type QueryKey,
  type UseQueryOptions,
} from "@tanstack/react-query";
import { useApi } from "../platform/context";
import type {
  SandboxPreview,
  SandboxPreviewListResponse,
  SandboxPreviewStatus,
  SandboxPreviewVisibility,
} from "../protocol/previews";
import { queryKeys } from "./keys";
import { previewQueryKeys } from "./preview-keys";

type QueryOptionOverrides<TData, TQueryKey extends QueryKey = QueryKey> = Omit<
  UseQueryOptions<TData, Error, TData, TQueryKey>,
  "queryKey" | "queryFn"
>;

export function useThreadPreviews(
  threadId: string | null | undefined,
  options?: QueryOptionOverrides<
    SandboxPreviewListResponse,
    ReturnType<typeof previewQueryKeys.byThread>
  >,
) {
  const api = useApi();
  const id = threadId?.trim() ?? "";
  return useQuery({
    ...options,
    queryKey: previewQueryKeys.byThread(id),
    queryFn: ({ signal }) => api.previews.listByThread(id, {}, signal),
    enabled: Boolean(id) && (options?.enabled ?? true),
  });
}

export function useSandboxPreview(
  previewId: string | null | undefined,
  options?: QueryOptionOverrides<SandboxPreview, ReturnType<typeof previewQueryKeys.detail>>,
) {
  const api = useApi();
  const id = previewId?.trim() ?? "";
  return useQuery({
    ...options,
    queryKey: previewQueryKeys.detail(id),
    queryFn: ({ signal }) => api.previews.get(id, signal),
    enabled: Boolean(id) && (options?.enabled ?? true),
  });
}

export function useSandboxPreviewStatus(
  previewId: string | null | undefined,
  options?: QueryOptionOverrides<
    SandboxPreviewStatus,
    readonly ["previews", "standalone-status", string]
  >,
) {
  const api = useApi();
  const id = previewId?.trim() ?? "";
  return useQuery({
    ...options,
    queryKey: ["previews", "standalone-status", id] as const,
    queryFn: ({ signal }) => api.previews.status(id, signal),
    enabled: Boolean(id) && (options?.enabled ?? true),
  });
}

export function useWakePreview() {
  const api = useApi();
  const queryClient = useQueryClient();
  return useMutation<SandboxPreview, Error, { id: string; threadId?: string }>({
    mutationFn: ({ id }) => api.previews.wake(id),
    onSuccess: (preview, vars) => {
      queryClient.setQueryData(previewQueryKeys.detail(preview.id), preview);
      const tid = vars.threadId || preview.threadId;
      if (tid) {
        void queryClient.invalidateQueries({ queryKey: previewQueryKeys.byThread(tid) });
        void queryClient.invalidateQueries({ queryKey: queryKeys.cloud.thread(tid) });
      }
      void queryClient.invalidateQueries({ queryKey: previewQueryKeys.all });
    },
  });
}

/** Changes who can open a port preview. */
export function useSetPreviewVisibility() {
  const api = useApi();
  const queryClient = useQueryClient();
  return useMutation<SandboxPreview, Error, { id: string; visibility: Exclude<SandboxPreviewVisibility, "private"> }>({
    mutationFn: ({ id, visibility }) => api.previews.setVisibility(id, visibility),
    onSuccess: (preview) => {
      queryClient.setQueryData(previewQueryKeys.detail(preview.id), preview);
      void queryClient.invalidateQueries({ queryKey: previewQueryKeys.all });
    },
  });
}

export function useRevokePreview() {
  const api = useApi();
  const queryClient = useQueryClient();
  return useMutation<SandboxPreview, Error, { id: string; threadId?: string }>({
    mutationFn: ({ id }) => api.previews.revoke(id),
    onSuccess: (preview, vars) => {
      queryClient.setQueryData(previewQueryKeys.detail(preview.id), preview);
      const tid = vars.threadId || preview.threadId;
      if (tid) {
        void queryClient.invalidateQueries({ queryKey: previewQueryKeys.byThread(tid) });
      }
      void queryClient.invalidateQueries({ queryKey: previewQueryKeys.all });
    },
  });
}
