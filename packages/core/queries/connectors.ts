import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useApi } from "../platform/context";
import type {
  LarkRegistrationInput,
  LarkRegistrationSession,
} from "../protocol/connectors";
import { queryKeys } from "./keys";

// Feishu/Lark bot QR setup (device flow). A session is opened by `useBeginLarkRegistration`,
// polled by `useLarkRegistration` every `interval` seconds while pending, and cancelled with
// `useCancelLarkRegistration`. Success creates a connector, so the connectors list is refreshed.

export const larkRegistrationKeys = {
  session: (sessionId: string) => ["connectors", "lark-register", sessionId] as const,
};

export function useBeginLarkRegistration() {
  const api = useApi();
  const queryClient = useQueryClient();
  return useMutation<LarkRegistrationSession, Error, LarkRegistrationInput>({
    mutationFn: (input) => api.beginLarkRegistration(input),
    onSuccess: (session) => {
      queryClient.setQueryData(larkRegistrationKeys.session(session.sessionId), session);
    },
  });
}

/** Poll a setup session while it is pending; stops on success/error. */
export function useLarkRegistration(sessionId: string | undefined) {
  const api = useApi();
  const queryClient = useQueryClient();
  return useQuery({
    queryKey: larkRegistrationKeys.session(sessionId ?? ""),
    queryFn: async ({ signal }) => {
      const session = await api.getLarkRegistration(sessionId ?? "", signal);
      if (session.status === "success") {
        void queryClient.invalidateQueries({ queryKey: queryKeys.connectors.all });
      }
      return session;
    },
    enabled: Boolean(sessionId),
    // The QR flow is bounded: no focus refetches or retries that would fight the cadence.
    refetchOnWindowFocus: false,
    retry: false,
    staleTime: 0,
    refetchInterval: (query) => {
      const data = query.state.data;
      if (!data || data.status !== "pending") return false;
      return Math.max(2, data.interval || 5) * 1000;
    },
  });
}

export function useCancelLarkRegistration() {
  const api = useApi();
  const queryClient = useQueryClient();
  return useMutation<void, Error, string>({
    mutationFn: (sessionId) => api.cancelLarkRegistration(sessionId),
    onSettled: (_void, _err, sessionId) => {
      queryClient.removeQueries({ queryKey: larkRegistrationKeys.session(sessionId) });
    },
  });
}
