// Developer mock sign-in (TON618_DEV_AUTH servers only): personas and the dev auth actions.

import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useApi, useCore } from "../platform/context";
import type { DevAuthLoginInput, DevAuthLoginResult, DevPersonasResponse } from "../protocol/auth";
import { resetClientStateForAuthChange } from "./session-isolation";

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
 * and all user/workspace stores are cleared before the new CSRF token / workspace become active.
 */
export function useDevAuthLogin() {
  const api = useApi();
  const { workspaceWs } = useCore();
  const queryClient = useQueryClient();
  return useMutation<DevAuthLoginResult, Error, DevAuthLoginInput>({
    mutationFn: (input) => api.devAuthLogin(input),
    onSuccess: (res) => {
      resetClientStateForAuthChange({
        queryClient,
        workspaceWs,
        nextSession: {
          csrfToken: res.csrfToken,
          workspaceId: res.workspaceId,
          userId: res.user?.id,
        },
        preserveDevAuth: true,
      });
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
  const { workspaceWs } = useCore();
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: () => api.devAuthDeleteMockData(),
    onSuccess: () => {
      resetClientStateForAuthChange({
        queryClient,
        workspaceWs,
        preserveDevAuth: true,
      });
    },
  });
}

export function useDevAuthLogoutAllMock() {
  const api = useApi();
  const { workspaceWs } = useCore();
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: () => api.devAuthLogoutAllMock(),
    onSuccess: () => {
      resetClientStateForAuthChange({
        queryClient,
        workspaceWs,
        preserveDevAuth: true,
      });
    },
  });
}
