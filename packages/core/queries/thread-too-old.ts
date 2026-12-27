import { useQueryClient } from "@tanstack/react-query";
import { useEffect } from "react";
import type { ThreadDetail } from "../protocol/targets";
import { threadReadGuard, useThreadStreamStore } from "../stores/thread-stream-store";
import { queryKeys } from "./keys";
import { isThreadRefusal } from "./thread-access-loss";
import { scheduleThreadSnapshot } from "./thread-snapshots";

/** How long after a failed read a chat that can't catch up is asked for again. No socket is open to tell. */
const RELOAD_AGAIN_MS = 5_000;

/**
 * A page was away for longer than the server keeps every event (TON-562): it reads the thread again instead of catching up,
 * and what it shows stays until then. True while that is so; no socket opens meanwhile.
 *
 * It waits for the end of its own read and not for new data in the cache: an answer that says the same as the old one leaves
 * the cached object as it is, and nobody would notice that it came.
 */
export function useReloadWhenTooOld(threadId: string | undefined): boolean {
  const queryClient = useQueryClient();
  const tooOld = useThreadStreamStore((state) => (threadId ? Boolean(state.threads[threadId]?.tooOldToCatchUp) : false));
  useEffect(() => {
    if (!threadId || !tooOld) return;
    const queryKey = queryKeys.threads.detail(threadId);
    const stillTheirs = threadReadGuard(threadId);
    let gone = false;
    let timer: ReturnType<typeof setTimeout> | undefined;
    const reload = async () => {
      const answers = queryClient.getQueryState(queryKey)?.dataUpdateCount ?? 0;
      // A read that already runs may have started before the server said so: it is cancelled, and this one starts after it.
      const answered = await queryClient.refetchQueries({ queryKey, exact: true }, { throwOnError: true }).then(() => true, () => false);
      if (gone || !stillTheirs()) return;
      const query = queryClient.getQueryState<ThreadDetail>(queryKey);
      if (answered && query?.data && query.status === "success" && query.fetchStatus === "idle" && query.dataUpdateCount > answers) {
        useThreadStreamStore.getState().hydrate(threadId, query.data);
        scheduleThreadSnapshot(threadId);
      } else if (!isThreadRefusal(query?.error)) {
        timer = setTimeout(() => void reload(), RELOAD_AGAIN_MS);
      }
    };
    void reload();
    return () => {
      gone = true;
      clearTimeout(timer);
    };
  }, [threadId, tooOld, queryClient]);
  return tooOld;
}
