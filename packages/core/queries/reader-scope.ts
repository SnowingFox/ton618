import { useWorkspaceStore } from "../stores/workspace-store";

let losses = 0;

/** The person can no longer read a thread (forgetThread). */
export function noteLostThread(): void {
  losses++;
}

/** Whether the person and the workspace are still those of now, for an answer that comes later. */
export function sameScope(): () => boolean {
  const { scopeRevision } = useWorkspaceStore.getState();
  return () => useWorkspaceStore.getState().scopeRevision === scopeRevision;
}

/**
 * Whether the person has lost no thread since now. An answer that the server made before such a loss can name that thread, so
 * it is not shown: what the page needs is read again.
 */
export function sameThreads(): () => boolean {
  const before = losses;
  return () => losses === before;
}
