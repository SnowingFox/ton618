import { useWorkspaceStore } from "../stores/workspace-store";

/** Whether the person and the workspace are still those of now, for an answer that comes later. */
export function sameScope(): () => boolean {
  const { scopeRevision } = useWorkspaceStore.getState();
  return () => useWorkspaceStore.getState().scopeRevision === scopeRevision;
}
