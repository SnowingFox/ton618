import { useQuery } from "@tanstack/react-query";
import { useApi } from "../platform/context";
import type { Thread } from "../protocol/targets";
import { queryKeys } from "./keys";
import { discardThreadSnapshot } from "./thread-snapshots";

/** What a page needs to know to open the thread under its id. Nothing of its text is kept here. */
export type ThreadAddress = Pick<Thread, "id" | "isCaptain" | "captainKind">;

/**
 * The thread behind a short code (TH-12). Every update and every loss of access names a thread by
 * its id, so nothing may be read, drawn or saved under the code (TON-360).
 */
export function useThreadByCode(code: string | undefined) {
  const api = useApi();
  return useQuery({
    queryKey: queryKeys.threadAddress(code ?? ""),
    queryFn: async ({ signal }): Promise<ThreadAddress> => {
      try {
        const { thread } = await api.getThread(code!, signal, { limitTurns: 1, compactAttachments: true });
        return { id: thread.id, isCaptain: thread.isCaptain, captainKind: thread.captainKind };
      } finally {
        // Older versions saved the chat under its code: that copy goes, also when the thread is refused.
        discardThreadSnapshot(code!);
      }
    },
    enabled: Boolean(code),
  });
}
