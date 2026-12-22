import type { QueryClient } from "@tanstack/react-query";
import type { Thread } from "../protocol/targets";
import { queryKeys } from "./query-key-factory";

/** The folder the server names for a thread. It is another question once the thread's own folder changes. */
export function threadFolderKey(
  thread: Pick<Thread, "id" | "targetId" | "projectId" | "cwd" | "worktreePath"> | undefined,
) {
  return [
    ...queryKeys.threads.git(thread?.id ?? ""),
    "folder",
    thread?.targetId,
    thread?.projectId,
    thread?.cwd,
    thread?.worktreePath,
  ] as const;
}

/**
 * Ask again where threads work (TON-367): after "the device is offline" or "not on this device" the
 * open views show no folder, so the event that changes the answer has to bring it. Only mounted
 * queries run. `targetId` limits it to one device.
 */
export function refreshThreadFolders(queryClient: QueryClient, targetId?: string): void {
  void queryClient.invalidateQueries({
    predicate: ({ queryKey: key }) =>
      key[0] === "threads" &&
      key[1] === "git" &&
      key[3] === "folder" &&
      (!targetId || key[4] === targetId),
  });
}
