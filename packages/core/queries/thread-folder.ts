import { useCallback, useMemo } from "react";
import { useQuery } from "@tanstack/react-query";
import type { ExecutionTarget, Thread } from "../protocol";
import { useApi } from "../platform/context";
import { readThreadFolder, threadFolderKey } from "./thread-folder-refresh";

/** Where a thread works, and whether that is known yet. */
export interface ThreadFolder {
  /** A cloud target can have many sandboxes with the same working directory. */
  threadId?: string;
  /** The folder. Undefined while it is unknown and when the thread has none. */
  cwd?: string;
  /**
   * The server names this folder. Without a `cwd` there is nothing to show or read: never put the
   * thread's stored folder or the device's default folder in its place (TON-367).
   */
  byServer: boolean;
  isLoading: boolean;
  /** Why the server couldn't name the folder. */
  error: Error | null;
  retry: () => void;
}

type FolderThread = Pick<
  Thread,
  "id" | "projectId" | "targetId" | "cwd" | "worktreePath" | "isCaptain" | "runOn"
>;
type FolderTarget = Pick<ExecutionTarget, "kind" | "machineId" | "status">;

/**
 * The folder a thread works in. For a project's thread on a device the server decides, by the rule
 * its turns use: a thread that names the device's default folder works in its project's folder, and
 * one whose project isn't there has none. Nothing stands in until it answers. Every other thread
 * (no project, a captain, the cloud) works in `stored`; a cloud machine that is awake is asked too,
 * with `stored` in the meantime.
 */
export function useThreadFolder(
  thread: FolderThread | undefined,
  target: FolderTarget | undefined,
  stored: string | undefined,
  enabled = true,
): ThreadFolder {
  const api = useApi();
  const inProject =
    Boolean(thread?.projectId && thread.targetId) &&
    !thread?.isCaptain &&
    thread?.runOn !== "cloud" &&
    target?.kind !== "cloud";
  const byServer = inProject && !target?.machineId;
  const { data, error, refetch } = useQuery({
    queryKey: threadFolderKey(thread),
    queryFn: (context) => readThreadFolder(context, (signal) => api.getThreadGit(thread!.id, signal)),
    enabled: enabled && inProject && (byServer || target?.status === "online"),
    staleTime: 60_000,
    retry: false,
    refetchOnWindowFocus: false,
  });
  const retry = useCallback(() => void refetch(), [refetch]);
  const answer = inProject ? data : undefined;
  return useMemo(
    () => ({
      threadId: thread?.id,
      cwd: (answer ? answer.effectiveCwd : byServer ? undefined : stored) || undefined,
      byServer,
      isLoading: byServer && !answer && !error,
      // A refresh that fails keeps the last answer.
      error: byServer && !answer ? error : null,
      retry,
    }),
    [thread?.id, answer, byServer, stored, error, retry],
  );
}

/** `folder` for a view that has its own stored folder: the server's still wins. */
export function withStoredFolder(folder: ThreadFolder, stored: string | undefined): ThreadFolder {
  return folder.byServer ? folder : { ...folder, cwd: stored || undefined };
}

/** The thread has no folder, and that is certain: neither unknown yet nor an error. */
export function hasNoFolder(folder: ThreadFolder): boolean {
  return !folder.cwd && !folder.isLoading && !folder.error;
}

/** The folder for the composer: null when the server hasn't named one, so nothing is asked about it. */
export function composerFolder(folder: ThreadFolder): string | null | undefined {
  return folder.cwd ?? (folder.byServer ? null : undefined);
}
