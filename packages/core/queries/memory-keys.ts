import type { QueryClient } from "@tanstack/react-query";
import type { ListCaptainMemoryParams } from "../protocol/memory";

import { invalidatePreviewWorkspaceEvent } from "./preview-keys";
import { SHARED_REFS_ROOT } from "./shared-refs-keys";

export const memoryQueryKeys = {
  all: ["memory"] as const,
  captain: (captainId: string) => ["memory", captainId] as const,
  list: (captainId: string, params?: ListCaptainMemoryParams) =>
    ["memory", captainId, "list", params ?? {}] as const,
};

export function invalidateSharedContextWorkspaceEvent(
  queryClient: QueryClient,
  event: { type: "drive.updated" | "memory.updated" | "sandbox_preview.updated"; threadId?: string },
): void {
  if (event.type === "sandbox_preview.updated") {
    invalidatePreviewWorkspaceEvent(queryClient, event);
    return;
  }
  if (event.type === "drive.updated") {
    void queryClient.invalidateQueries({
      queryKey: event.threadId ? (["drive", event.threadId] as const) : (["drive"] as const),
    });
    // Cards of its files hold an id: a moved or renamed file is somewhere else now.
    void queryClient.invalidateQueries({
      queryKey: SHARED_REFS_ROOT,
      predicate: ({ queryKey: [, , source, kind] }) => kind === "drive" && (!event.threadId || source === event.threadId),
    });
    return;
  }
  if (event.threadId) {
    void queryClient.invalidateQueries({ queryKey: memoryQueryKeys.captain(event.threadId) });
    void queryClient.invalidateQueries({ queryKey: ["bots", event.threadId, "memory"] as const });
  } else {
    void queryClient.invalidateQueries({ queryKey: memoryQueryKeys.all });
  }
}
