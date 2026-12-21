import {
  useAuthMe, useBootstrap, useWorkspaces, useWorkspaceStore, type AuthMe, type Workspace,
} from "@ton618/core";

/**
 * Use the same id as the API transport. The list and bootstrap can still describe
 * the previous workspace during a switch, especially just after creation.
 */
export function settingsWorkspace(
  activeId: string | null,
  me: AuthMe | undefined,
  memberships: Workspace[] | undefined,
  bootstrap: Workspace | undefined,
) {
  const list = memberships ?? me?.workspaces ?? [];
  const id = activeId || me?.activeWorkspaceId || me?.workspaceId || bootstrap?.id || list[0]?.id;
  const current = list.find((ws) => ws.id === id)
    ?? (bootstrap?.id === id ? bootstrap : undefined);
  const workspaces = current && !list.includes(current) ? [current, ...list] : list;
  return { id, current, workspaces };
}

export function useSettingsWorkspace() {
  const activeId = useWorkspaceStore((s) => s.activeWorkspaceId);
  const me = useAuthMe();
  const memberships = useWorkspaces();
  const bootstrap = useBootstrap();
  const workspace = settingsWorkspace(activeId, me.data, memberships.data, bootstrap.data?.workspace);
  return {
    ...workspace,
    me: me.data,
    loading: !workspace.current && (memberships.isFetching || bootstrap.isFetching || me.isFetching),
  };
}
