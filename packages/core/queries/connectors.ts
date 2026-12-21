import { useMutation, useQuery, useQueryClient, type QueryClient } from "@tanstack/react-query";
import { useApi } from "../platform/context";
import type {
  ChatGroup,
  ConnectorIdentity,
  LarkBindInfo,
  LarkBindVerify,
  ConnectorLinkedAccount,
  LarkRegistrationInput,
  LarkRegistrationSession,
} from "../protocol/connectors";
import type {
  PutWorkstreamChatBindingInput,
  WorkstreamChatBinding,
} from "../protocol/workstreams";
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
  groups: (connectorId: string) => ["connectors", "groups", connectorId] as const,
  workstreamBinding: (workstreamId: string) => ["connectors", "workstream-binding", workstreamId] as const,
  bind: (token: string) => ["connectors", "lark-bind", token] as const,
  /** Under "connectors" so connectors.updated refreshes it too. */
  mine: ["connectors", "linked-accounts"] as const,
};

/** External group chats / channels that a connector's bot belongs to. */
export function useConnectorGroups(connectorId: string | undefined, enabled = true) {
  const api = useApi();
  return useQuery<ChatGroup[]>({
    queryKey: connectorIdentityKeys.groups(connectorId ?? ""),
    queryFn: ({ signal }) => api.listConnectorGroups(connectorId ?? "", signal),
    enabled: Boolean(connectorId) && enabled,
    retry: false,
  });
}

/** Single external chat group bound to a Workstream. */
export function useWorkstreamChatBinding(workstreamId: string | undefined, enabled = true) {
  const api = useApi();
  return useQuery<WorkstreamChatBinding>({
    queryKey: connectorIdentityKeys.workstreamBinding(workstreamId ?? ""),
    queryFn: ({ signal }) => api.getWorkstreamChatBinding(workstreamId ?? "", signal),
    enabled: Boolean(workstreamId) && enabled,
    retry: false,
  });
}

export function useBindWorkstreamChat(workstreamId: string) {
  const api = useApi();
  const queryClient = useQueryClient();
  return useMutation<WorkstreamChatBinding, Error, PutWorkstreamChatBindingInput>({
    mutationFn: (input) => api.putWorkstreamChatBinding(workstreamId, input),
    onSuccess: (binding) => {
      queryClient.setQueryData(connectorIdentityKeys.workstreamBinding(workstreamId), binding);
      if (binding.connectorId) {
        void queryClient.invalidateQueries({ queryKey: connectorIdentityKeys.groups(binding.connectorId) });
      }
      void queryClient.invalidateQueries({ queryKey: queryKeys.workstreams.detail(workstreamId) });
      void queryClient.invalidateQueries({ queryKey: queryKeys.workstreams.all });
      void queryClient.invalidateQueries({ queryKey: queryKeys.connectors.all });
    },
  });
}

/** Bind a group from a workspace-level list where the target workstream is selected at call time. */
export function useBindWorkstreamChatFromList() {
  const api = useApi();
  const queryClient = useQueryClient();
  return useMutation<WorkstreamChatBinding, Error, PutWorkstreamChatBindingInput & { workstreamId: string }>({
    mutationFn: ({ workstreamId, ...input }) => api.putWorkstreamChatBinding(workstreamId, input),
    onSuccess: (binding, input) => {
      queryClient.setQueryData(connectorIdentityKeys.workstreamBinding(input.workstreamId), binding);
      const connectorId = binding.connectorId ?? input.connectorId;
      if (connectorId) {
        void queryClient.invalidateQueries({ queryKey: connectorIdentityKeys.groups(connectorId) });
      }
      void queryClient.invalidateQueries({ queryKey: queryKeys.workstreams.detail(input.workstreamId) });
      void queryClient.invalidateQueries({ queryKey: queryKeys.workstreams.all });
      void queryClient.invalidateQueries({ queryKey: queryKeys.connectors.all });
    },
  });
}

export function useUnbindWorkstreamChat(workstreamId: string) {
  const api = useApi();
  const queryClient = useQueryClient();
  return useMutation<void, Error, void>({
    mutationFn: () => api.deleteWorkstreamChatBinding(workstreamId),
    onSettled: () => {
      void queryClient.invalidateQueries({ queryKey: connectorIdentityKeys.workstreamBinding(workstreamId) });
      void queryClient.invalidateQueries({ queryKey: ["connectors", "groups"] });
      void queryClient.invalidateQueries({ queryKey: queryKeys.workstreams.detail(workstreamId) });
      void queryClient.invalidateQueries({ queryKey: queryKeys.workstreams.all });
      void queryClient.invalidateQueries({ queryKey: queryKeys.connectors.all });
    },
  });
}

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

/** Start (or resume) the Feishu/Lark check of a binding link. */
export function useStartLarkBindVerify(token: string) {
  const api = useApi();
  return useMutation<LarkBindVerify, Error, void>({
    mutationFn: () => api.startLarkBindVerify(token),
  });
}

/**
 * Polls an open check every `intervalMs` until it leaves "pending", then stops for good (the
 * server forgets a finished check, so polling it again would read "expired"). The server asks
 * Feishu at most once per interval. Keyed outside "connectors" so connectors.updated (sent when
 * the link lands) doesn't refetch it.
 */
export function useLarkBindVerifyPoll(token: string, check: LarkBindVerify | undefined) {
  const api = useApi();
  const queryClient = useQueryClient();
  const id = check?.status === "pending" ? check.id : undefined;
  // "approved" waits for the member's confirm (useConfirmLarkBindVerify): no polling.
  return useQuery<LarkBindVerify>({
    queryKey: ["lark-bind-verify", token, id ?? ""],
    queryFn: async () => {
      const prev = queryClient.getQueryData<LarkBindVerify>(["lark-bind-verify", token, id ?? ""]);
      if (prev && prev.status !== "pending") return prev;
      const next = await api.pollLarkBindVerify(token, id ?? "");
      if (next.status === "linked") {
        void queryClient.invalidateQueries({ queryKey: connectorIdentityKeys.mine });
      }
      return next;
    },
    enabled: Boolean(token && id),
    refetchInterval: (q) =>
      q.state.data && q.state.data.status !== "pending" ? false : Math.max(check?.intervalMs ?? 5000, 1000),
    refetchIntervalInBackground: true,
    refetchOnWindowFocus: false,
    staleTime: Infinity,
    retry: 2,
  });
}

/** Link the Lark account a check approved to the signed-in user. */
export function useConfirmLarkBindVerify(token: string) {
  const api = useApi();
  const queryClient = useQueryClient();
  return useMutation<LarkBindVerify, Error, string>({
    mutationFn: (id) => api.confirmLarkBindVerify(token, id),
    onSuccess: (v) => {
      if (v.status === "linked") void queryClient.invalidateQueries({ queryKey: connectorIdentityKeys.mine });
    },
  });
}

/** Chat accounts linked to the signed-in user (Settings › Integrations › Lark / Feishu). */
export function useMyLinkedAccounts() {
  const api = useApi();
  return useQuery<ConnectorLinkedAccount[]>({
    queryKey: connectorIdentityKeys.mine,
    queryFn: ({ signal }) => api.listMyLinkedAccounts(signal),
  });
}

export function useUnlinkMyLinkedAccount() {
  const api = useApi();
  const queryClient = useQueryClient();
  return useMutation<void, Error, string>({
    mutationFn: (id) => api.unlinkMyLinkedAccount(id),
    onSettled: () => {
      void queryClient.invalidateQueries({ queryKey: connectorIdentityKeys.mine });
      void queryClient.invalidateQueries({ queryKey: ["connectors", "identities"] });
    },
  });
}
