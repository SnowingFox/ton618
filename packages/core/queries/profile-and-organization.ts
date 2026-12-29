import { useMutation, useQueryClient } from "@tanstack/react-query";
import { useApi, useCore } from "../platform/context";
import type { AuthMe } from "../protocol/auth";
import type { User, Workspace } from "../protocol/providers";
import { workspaceKeys } from "./auth";
import { queryKeys } from "./keys";
import { resetClientStateForWorkspaceSwitch } from "./session-isolation";

/** A picture as the new logo, or null to take it away. */
export function useSetWorkspaceLogo() {
  const api = useApi();
  const queryClient = useQueryClient();
  return useMutation<Workspace, Error, { id: string; picture: string | null }>({
    mutationFn: ({ id, picture }) => api.setWorkspaceLogo(id, picture),
    onSuccess: (updated) => {
      queryClient.setQueryData<Workspace[]>(workspaceKeys.all, (prev) =>
        Array.isArray(prev) ? prev.map((w) => (w.id === updated.id ? { ...w, ...updated, logoUrl: updated.logoUrl } : w)) : prev,
      );
      void queryClient.invalidateQueries({ queryKey: workspaceKeys.all });
      void queryClient.invalidateQueries({ queryKey: queryKeys.auth.me() });
      void queryClient.invalidateQueries({ queryKey: queryKeys.bootstrap() });
    },
  });
}

/** Deletes an organization and goes to another one of the person. */
export function useDeleteWorkspace() {
  const api = useApi();
  const { workspaceWs } = useCore();
  const queryClient = useQueryClient();
  return useMutation<void, Error, { id: string; name: string; next: string }>({
    mutationFn: ({ id, name }) => api.deleteWorkspace(id, name),
    onSuccess: (_, { id, next }) => {
      queryClient.setQueryData<Workspace[]>(workspaceKeys.all, (prev) => (Array.isArray(prev) ? prev.filter((w) => w.id !== id) : prev));
      resetClientStateForWorkspaceSwitch({ queryClient, workspaceWs, nextWorkspaceId: next });
    },
  });
}

/** The person's own name or picture; null takes the picture away. */
export function useUpdateOwnProfile() {
  const api = useApi();
  const queryClient = useQueryClient();
  return useMutation<User, Error, { name: string } | { picture: string | null }>({
    mutationFn: (input) => ("name" in input ? api.updateOwnProfile(input) : api.setOwnPicture(input.picture)),
    onSuccess: (user) => {
      queryClient.setQueryData<AuthMe | undefined>(queryKeys.auth.me(), (prev) =>
        prev ? { ...prev, name: user.name, avatarUrl: user.avatarUrl } : prev,
      );
      void queryClient.invalidateQueries({ queryKey: queryKeys.auth.me() });
      void queryClient.invalidateQueries({ queryKey: queryKeys.bootstrap() });
      void queryClient.invalidateQueries({ queryKey: workspaceKeys.all });
    },
  });
}
