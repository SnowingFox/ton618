import { useMutation, useQuery, useQueryClient, type QueryClient } from "@tanstack/react-query";
import { useApi } from "../platform/context";
import type {
  CodexDeviceSession,
  ConnectClaudeInput,
  ModelConnection,
} from "../protocol/models";
import { queryKeys } from "./keys";

// Web sign-in for subscriptions (Settings → Models). A connection is user-level: every thread,
// bot and subagent of the user runs on it. Codex signs in with an OpenAI device code (started by
// `useStartCodexDevice`, polled by `useCodexDeviceSession`); Claude saves a `claude setup-token`
// token. Any change refreshes the model catalog, providers and the connection list.

function invalidateModelState(queryClient: QueryClient) {
  void queryClient.invalidateQueries({ queryKey: queryKeys.modelConnections.all });
  void queryClient.invalidateQueries({ queryKey: queryKeys.models.all });
  void queryClient.invalidateQueries({ queryKey: queryKeys.providers.all });
}

export function useModelConnections() {
  const api = useApi();
  return useQuery<ModelConnection[]>({
    queryKey: queryKeys.modelConnections.all,
    queryFn: ({ signal }) => api.listModelConnections(signal),
  });
}

export function useStartCodexDevice() {
  const api = useApi();
  const queryClient = useQueryClient();
  return useMutation<CodexDeviceSession, Error, void>({
    mutationFn: () => api.startCodexDevice(),
    onSuccess: (session) => {
      queryClient.setQueryData(queryKeys.modelConnections.codexDevice(session.sessionId), session);
    },
  });
}

/** Poll a device sign-in every `interval` seconds while it is pending; stops when it settles. */
export function useCodexDeviceSession(sessionId: string | undefined) {
  const api = useApi();
  const queryClient = useQueryClient();
  return useQuery<CodexDeviceSession>({
    queryKey: queryKeys.modelConnections.codexDevice(sessionId ?? ""),
    queryFn: async ({ signal }) => {
      const session = await api.getCodexDevice(sessionId ?? "", signal);
      if (session.status === "connected") invalidateModelState(queryClient);
      return session;
    },
    enabled: Boolean(sessionId),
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

export function useCancelCodexDevice() {
  const api = useApi();
  const queryClient = useQueryClient();
  return useMutation<void, Error, string>({
    mutationFn: (sessionId) => api.cancelCodexDevice(sessionId),
    onSettled: (_void, _err, sessionId) => {
      queryClient.removeQueries({ queryKey: queryKeys.modelConnections.codexDevice(sessionId) });
    },
  });
}

export function useConnectClaude() {
  const api = useApi();
  const queryClient = useQueryClient();
  return useMutation<ModelConnection, Error, ConnectClaudeInput>({
    mutationFn: (input) => api.connectClaude(input),
    onSuccess: () => invalidateModelState(queryClient),
  });
}

export function useDeleteModelConnection() {
  const api = useApi();
  const queryClient = useQueryClient();
  return useMutation<void, Error, string>({
    mutationFn: (id) => api.deleteModelConnection(id),
    onSuccess: () => invalidateModelState(queryClient),
  });
}
