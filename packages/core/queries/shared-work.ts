import { useQuery, useQueryClient } from "@tanstack/react-query";
import type { SharedWorkUnsaved } from "../api/shared-work-unsaved";
import { queryKeys } from "./query-key-factory";

/** What the person agreed to when they confirmed a deletion. A later question about it closes when that is no longer so. */
export interface AgreedDeletion {
  id: string;
  /** What goes and what stays with it, as the first question said it. */
  terms: string;
  /** It was in this person's lists then. Only so does its absence say that it is gone. */
  listed: boolean;
}

/**
 * A deletion that was refused because work is only in a shared sandbox (TON-430). It lives in the query cache, so it goes with
 * the account, with the workspace, and when the person loses one of the threads (forgetThread, by their ids). It names no
 * thread: those stand in the question before the sandbox ends, which is read when it is asked (useCloudEndQuestion).
 */
export interface SharedWorkRefusal {
  work: SharedWorkUnsaved;
  /** What they wanted to delete. */
  what: "thread" | "captain" | "project";
  /** Its title, when the caller knew it. It goes with everything else here. */
  name?: string;
  agreed?: AgreedDeletion;
  /** Why saving it didn't work, after a try. It can name files, so it goes with everything else here. */
  problem?: string;
  /**
   * Deletes again. `save`: the server saves that work first, for this deletion alone, because no other save permits it.
   * Another refusal takes the place of this one, also when it is about another sandbox. `at`: this refusal.
   */
  retry: (save: boolean, at: number) => Promise<void>;
  open: boolean;
  /** Tells one refusal from the next. */
  at: number;
}

let count = 0;

export function useSharedWorkRefusal() {
  const client = useQueryClient();
  const queryKey = queryKeys.cloud.sharedWork();
  const { data } = useQuery<SharedWorkRefusal>({ queryKey, queryFn: () => Promise.reject(new Error("only written")), enabled: false, retry: false, gcTime: 0, structuralSharing: false });
  return {
    refusal: data ?? null,
    /** Closes refusal `at`, not one that came after it. The text stays while the dialog closes. */
    close: (at: number) => client.setQueryData<SharedWorkRefusal>(queryKey, (prev) => (prev?.at === at ? { ...prev, open: false } : prev)),
  };
}

/**
 * Shows the refusal of a deletion, and says whether it did. An answer can be late: it takes the place of `instead`, the refusal
 * that the person acted on, and of nothing else. Once that one is closed, gone with its reader or replaced, or when a question
 * about another deletion is open, nothing changes. Otherwise the same button would delete something else.
 */
export function useAskAboutSharedWork() {
  const client = useQueryClient();
  return (refusal: Pick<SharedWorkRefusal, "work" | "what" | "name" | "agreed" | "retry" | "problem">, instead?: number): boolean => {
    const at = ++count;
    const now = client.setQueryData<SharedWorkRefusal>(queryKeys.cloud.sharedWork(), (prev) =>
      (prev?.open ? prev.at : undefined) === instead ? { ...refusal, open: true, at } : prev,
    );
    return now?.at === at;
  };
}
