import { useQuery } from "@tanstack/react-query";
import type { Thread } from "../protocol";
import { useApi } from "../platform/context";
import { queryKeys } from "./keys";

/**
 * The folder a thread works in. For a project's thread on a device the server decides, by the rule
 * its turns use (TON-367): a thread that names the device's default folder works in its project's
 * folder, and one whose project isn't there has none (undefined). Until it answers, and for every
 * other thread, this is `named`, the folder the thread itself names.
 */
export function useThreadFolder(
  thread: Pick<Thread, "id" | "projectId" | "targetId" | "cwd" | "worktreePath" | "isCaptain"> | undefined,
  named: string | undefined,
  enabled: boolean,
): string | undefined {
  const api = useApi();
  const asks = Boolean(thread?.projectId && thread.targetId) && !thread?.isCaptain;
  const answer = useQuery({
    queryKey: [
      ...queryKeys.threads.git(thread?.id ?? ""),
      "folder",
      thread?.targetId,
      thread?.projectId,
      thread?.cwd,
      thread?.worktreePath,
    ],
    queryFn: ({ signal }) => api.getThreadGit(thread!.id, signal),
    enabled: enabled && asks,
    staleTime: 60_000,
    retry: false,
    refetchOnWindowFocus: false,
  });
  return threadFolder(named, asks ? answer.data : undefined);
}

export function threadFolder(
  named: string | undefined,
  answer: { effectiveCwd: string } | undefined,
): string | undefined {
  return answer ? answer.effectiveCwd || undefined : named;
}
