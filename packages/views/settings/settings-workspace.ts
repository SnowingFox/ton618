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

/** What the person may do in the open organization. */
export function settingsRole({ me, current, id }: Pick<ReturnType<typeof useSettingsWorkspace>, "me" | "current" | "id">) {
  const role = current?.role ?? (me?.workspaceId === id ? me?.role : undefined);
  const local = me?.kind === "local_owner";
  return { isOwner: local || role === "owner", canAdmin: local || role === "owner" || role === "admin" };
}
