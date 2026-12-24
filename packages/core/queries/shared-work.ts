import { useQuery, useQueryClient } from "@tanstack/react-query";
import type { SharedWorkUnsaved } from "../api/shared-work-unsaved";
import { useWorkspaceStore } from "../stores/workspace-store";
import { queryKeys } from "./query-key-factory";

/**
 * A deletion that was refused because work is only in a shared sandbox (TON-430). It names threads, so it lives in the query
 * cache: it goes with the account, with the workspace, and when the person loses one of these threads (forgetThread).
 */
export interface SharedWorkRefusal {
  work: SharedWorkUnsaved;
  /** What they wanted to delete. */
  what: "thread" | "captain" | "project";
  /** Deletes again. */
  retry: () => void;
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

/** Whether the person and the workspace are still those of now, for an answer that comes later. */
export function sameScope(): () => boolean {
  const { scopeRevision } = useWorkspaceStore.getState();
  return () => useWorkspaceStore.getState().scopeRevision === scopeRevision;
}
