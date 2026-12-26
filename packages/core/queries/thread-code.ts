import { useMutation, useQueryClient, type QueryClient } from "@tanstack/react-query";
import { useApi } from "../platform/context";
import type { ThreadCloudChanges } from "../protocol/cloud";
import type { ThreadCheckoutStatus } from "../protocol/targets";
import type { ThreadDetail } from "../protocol/thread-detail";
import { queryKeys } from "./query-key-factory";

/** Get the code of a cloud thread that was started without it: it comes with the next message (TON-545). */
export function useGetThreadCode() {
  const api = useApi();
  const queryClient = useQueryClient();
  return useMutation<{ checkoutStatus?: ThreadCheckoutStatus | null }, Error, string>({
    mutationFn: (threadId) => api.getThreadCode(threadId),
    onSuccess: ({ checkoutStatus }, threadId) => {
      if (!checkoutStatus) return;
      queryClient.setQueryData<ThreadDetail>(queryKeys.threads.detail(threadId), (prev) => (prev ? { ...prev, thread: { ...prev.thread, checkoutStatus } } : prev));
    },
  });
}

/** A thread that stayed in the cloud because it had no code can leave once it has it: ask again. */
export function codeArrived(client: QueryClient, threadId: string, status: ThreadCheckoutStatus | null | undefined): void {
  if (status?.phase !== "ready" || !status.sandbox || status.sandbox.noCode) return;
  const queryKey = queryKeys.cloud.threadChanges(threadId);
  if (client.getQueryData<ThreadCloudChanges>(queryKey)?.mode === "empty") void client.invalidateQueries({ queryKey });
}
