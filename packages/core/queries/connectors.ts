import { useMutation, useQuery, useQueryClient, type QueryClient } from "@tanstack/react-query";
import { useApi } from "../platform/context";
import type {
  ConnectorIdentity,
  LarkBindInfo,
  LarkBindResult,
  LarkRegistrationInput,
  LarkRegistrationSession,
} from "../protocol/connectors";
import { queryKeys } from "./keys";

// Feishu/Lark bot QR setup (device flow). A session is opened by `useBeginLarkRegistration`,
// polled by `useLarkRegistration` every second while pending, and cancelled with
// `useCancelLarkRegistration`. Success creates a connector, so the connectors list is refreshed.
//
// The session key must NOT start with "connectors": success invalidates ["connectors"], and an
// invalidation that matches the query doing it cancels that very fetch, so the success response
// was dropped and the dialog sat on "Waiting for you to authorize" forever (TON-72).

export const larkRegistrationKeys = queryKeys.larkRegistration;

/**
 * Poll cadence of a pending session. The server polls Feishu itself and keeps the session in
 * memory, so reading it is cheap; a 1 s cadence shows completion within a second or two.
 */
export const LARK_REGISTRATION_POLL_MS = 1000;

export function larkRegistrationRefetchInterval(
  session: Pick<LarkRegistrationSession, "status"> | undefined,
): number | false {
  return session?.status === "pending" ? LARK_REGISTRATION_POLL_MS : false;
}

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

/** Query options of a setup session (exported for tests; use `useLarkRegistration`). */
export function larkRegistrationQueryOptions(
  api: Pick<ReturnType<typeof useApi>, "getLarkRegistration">,
  queryClient: QueryClient,
  sessionId: string | undefined,
) {
  return {
    queryKey: larkRegistrationKeys.session(sessionId ?? ""),
    queryFn: async ({ signal }: { signal?: AbortSignal }): Promise<LarkRegistrationSession> => {
      const session = await api.getLarkRegistration(sessionId ?? "", signal);
      if (session.status === "success") {
        void queryClient.invalidateQueries({ queryKey: queryKeys.connectors.all });
      }
      return session;
    },
    enabled: Boolean(sessionId),
    // The QR flow is bounded: no focus refetches or retries that would fight the cadence. The
    // tab is often in the background while the phone scans, so keep polling there too.
    refetchOnWindowFocus: false,
    refetchIntervalInBackground: true,
    retry: false,
    staleTime: 0,
    refetchInterval: (query: { state: { data?: LarkRegistrationSession } }) =>
      larkRegistrationRefetchInterval(query.state.data),
  } as const;
}

/** Poll a setup session while it is pending; stops on success/error. */
export function useLarkRegistration(sessionId: string | undefined) {
  const api = useApi();
  const queryClient = useQueryClient();
  return useQuery(larkRegistrationQueryOptions(api, queryClient, sessionId));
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

// Account binding: Lark users linked to ton618 accounts per connector, and the /lark/bind page.

export const connectorIdentityKeys = {
  list: (connectorId: string) => ["connectors", "identities", connectorId] as const,
  bind: (token: string) => ["connectors", "lark-bind", token] as const,
};

/** Lark users linked to ton618 accounts on a connector. */
export function useConnectorIdentities(connectorId: string | undefined) {
  const api = useApi();
  return useQuery<ConnectorIdentity[]>({
    queryKey: connectorIdentityKeys.list(connectorId ?? ""),
    queryFn: ({ signal }) => api.listConnectorIdentities(connectorId ?? "", signal),
    enabled: Boolean(connectorId),
  });
}

export function useUnlinkConnectorIdentity(connectorId: string) {
  const api = useApi();
  const queryClient = useQueryClient();
  return useMutation<void, Error, string>({
    mutationFn: (identityId) => api.unlinkConnectorIdentity(connectorId, identityId),
    onSettled: () => {
      void queryClient.invalidateQueries({ queryKey: connectorIdentityKeys.list(connectorId) });
    },
  });
}

/** The binding link a Lark user opened (`/lark/bind?token=…`). */
export function useLarkBind(token: string | undefined) {
  const api = useApi();
  return useQuery<LarkBindInfo>({
    queryKey: connectorIdentityKeys.bind(token ?? ""),
    queryFn: ({ signal }) => api.getLarkBind(token ?? "", signal),
    enabled: Boolean(token),
    retry: false,
    refetchOnWindowFocus: false,
  });
}

export function useConfirmLarkBind(token: string) {
  const api = useApi();
  const queryClient = useQueryClient();
  return useMutation<LarkBindResult, Error, void>({
    mutationFn: () => api.confirmLarkBind(token),
    onSettled: () => {
      void queryClient.invalidateQueries({ queryKey: connectorIdentityKeys.bind(token) });
    },
  });
}
