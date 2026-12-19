// Developer mock sign-in (GALAXIA_DEV_AUTH servers only): personas and the dev auth actions.

import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useApi } from "../platform/context";
import type { DevAuthLoginInput, DevAuthLoginResult, DevPersonasResponse } from "../protocol/auth";
import { useThreadStreamStore } from "../stores/thread-stream-store";
import { useWorkspaceStore } from "../stores/workspace-store";
import { clearThreadSnapshots } from "./thread-snapshots";

export const devAuthKeys = {
  personas: ["devAuth", "personas"] as const,
};

/** Preset personas; only fetched when `enabled` (the server reports devAuth). */
export function useDevPersonas(enabled: boolean) {
  const api = useApi();
  return useQuery<DevPersonasResponse>({
    queryKey: devAuthKeys.personas,
    queryFn: ({ signal }) => api.devAuthPersonas(signal),
    enabled,
    staleTime: 5 * 60_000,
    retry: false,
  });
}

/**
 * Signs in as a mock user. Every cached query belongs to the previous identity, so the cache
 * is cleared and the new CSRF token / workspace become active before anything refetches.
 */
export function useDevAuthLogin() {
  const api = useApi();
  const queryClient = useQueryClient();
  return useMutation<DevAuthLoginResult, Error, DevAuthLoginInput>({
    mutationFn: (input) => api.devAuthLogin(input),
    onSuccess: (res) => {
      const store = useWorkspaceStore.getState();
      store.setCsrfToken(res.csrfToken);
      store.setActiveWorkspaceId(res.workspaceId);
      queryClient.removeQueries({ predicate: (q) => q.queryKey[0] !== "devAuth" });
    },
  });
}

export function useDevAuthResetOnboarding() {
  const api = useApi();
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: () => api.devAuthResetOnboarding(),
    onSuccess: () => {
      void queryClient.invalidateQueries({ queryKey: ["auth"] });
    },
  });
}

export function useDevAuthDeleteMockData() {
  const api = useApi();
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: () => api.devAuthDeleteMockData(),
    onSuccess: () => {
      clearThreadSnapshots();
      useThreadStreamStore.getState().reset();
      useWorkspaceStore.getState().clear();
      queryClient.removeQueries({ predicate: (q) => q.queryKey[0] !== "devAuth" });
    },
  });
}

export function useDevAuthLogoutAllMock() {
  const api = useApi();
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: () => api.devAuthLogoutAllMock(),
    onSuccess: () => {
      clearThreadSnapshots();
      useThreadStreamStore.getState().reset();
      useWorkspaceStore.getState().clear();
      queryClient.removeQueries({ predicate: (q) => q.queryKey[0] !== "devAuth" });
    },
  });
}
