import type { QueryClient } from "@tanstack/react-query";

export const previewQueryKeys = {
  all: ["previews"] as const,
  byThread: (threadId: string) => ["previews", "thread", threadId] as const,
  detail: (id: string) => ["previews", "detail", id] as const,
};

export function invalidatePreviewWorkspaceEvent(
  queryClient: QueryClient,
  event: { threadId?: string },
): void {
  if (event.threadId) {
    void queryClient.invalidateQueries({ queryKey: previewQueryKeys.byThread(event.threadId) });
  }
  void queryClient.invalidateQueries({ queryKey: previewQueryKeys.all });
}
