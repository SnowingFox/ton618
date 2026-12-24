import { useQuery, useQueryClient } from "@tanstack/react-query";
import type { SharedWorkUnsaved } from "../api/shared-work-unsaved";
import { queryKeys } from "./query-key-factory";

/**
 * A deletion that was refused because work is only in a shared sandbox (TON-430). It lives in the query cache, so it goes with
 * the account, with the workspace, and when the person loses one of the threads (forgetThread, by their ids). It has no names:
 * those stand in the question before the sandbox ends, which is read when it is asked (useCloudEndQuestion).
 */
export interface SharedWorkRefusal {
  work: SharedWorkUnsaved;
  /** What they wanted to delete. */
  what: "thread" | "captain" | "project";
  /**
   * Deletes again. `save`: the server saves that work first, for this deletion alone, because no other save permits it.
   * Resolves with why it was refused again, or with nothing.
   */
  retry: (save: boolean) => Promise<string | undefined>;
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
    /** The text stays while the dialog closes. */
    close: () => client.setQueryData<SharedWorkRefusal>(queryKey, (prev) => prev && { ...prev, open: false }),
  };
}

/** Shows the refusal of a deletion. */
export function useAskAboutSharedWork() {
  const client = useQueryClient();
  return (refusal: Pick<SharedWorkRefusal, "work" | "what" | "retry">) => {
    client.setQueryData<SharedWorkRefusal>(queryKeys.cloud.sharedWork(), { ...refusal, open: true, at: ++count });
  };
}
