import { useQuery, useQueryClient } from "@tanstack/react-query";
import type { SharedWorkUnsaved } from "../api/shared-work-unsaved";
import { queryKeys } from "./query-key-factory";

/**
 * A deletion that was refused because work is only in a shared sandbox (TON-430). It lives in the query cache, so it goes with
 * the account, with the workspace, and when the person loses one of the threads (forgetThread, by their ids). It names no
 * thread: those stand in the question before the sandbox ends, which is read when it is asked (useCloudEndQuestion).
 */
export interface SharedWorkRefusal {
  work: SharedWorkUnsaved;
  /** What they wanted to delete. */
  what: "thread" | "captain" | "project";
  /** Why saving it didn't work, after a try. It can name files, so it goes with everything else here. */
  problem?: string;
  /**
   * Deletes again. `save`: the server saves that work first, for this deletion alone, because no other save permits it.
   * Another refusal takes the place of this one, also when it is about another sandbox.
   */
  retry: (save: boolean) => Promise<void>;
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

/** Shows the refusal of a deletion. */
export function useAskAboutSharedWork() {
  const client = useQueryClient();
  return (refusal: Pick<SharedWorkRefusal, "work" | "what" | "retry" | "problem">) => {
    client.setQueryData<SharedWorkRefusal>(queryKeys.cloud.sharedWork(), { ...refusal, open: true, at: ++count });
  };
}
