import {
  useMutation,
  useQuery,
  useQueryClient,
} from "@tanstack/react-query";
import {
  useApi,
} from "../platform/context";
import type {
  BrowserCommand,
  BrowserHostStatus,
  BrowserTab,
  OpenBrowserTabInput,
} from "../protocol/browser";
import {
  queryKeys,
} from "./keys";
import type {
  QueryOptionOverrides,
} from "./query-options";

/** Desktop browser host status + every tab (filter by thread in the caller). Live via `browser.tabs`. */
export function useBrowserStatus(
  options?: QueryOptionOverrides<
    BrowserHostStatus,
    ReturnType<typeof queryKeys.browser.status>
  >,
) {
  const api = useApi();
  return useQuery({
    staleTime: 30_000,
    ...options,
    queryKey: queryKeys.browser.status(),
    queryFn: ({ signal }) => api.getBrowserStatus(undefined, signal),
  });
}

function upsertBrowserTab(
  queryClient: ReturnType<typeof useQueryClient>,
  tab: BrowserTab,
) {
  queryClient.setQueryData<BrowserHostStatus>(
    queryKeys.browser.status(),
    (prev) => {
      const tabs = prev?.tabs ?? [];
      const idx = tabs.findIndex((t) => t.tabId === tab.tabId);
      const next =
        idx === -1
          ? [...tabs, tab]
          : tabs.map((t) => (t.tabId === tab.tabId ? { ...t, ...tab } : t));
      return { connected: true, ...prev, tabs: next };
    },
  );
}

export function useOpenBrowserTab() {
  const api = useApi();
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: (input: OpenBrowserTabInput) => api.openBrowserTab(input),
    onSuccess: (tab) => {
      if (tab?.tabId) upsertBrowserTab(queryClient, tab);
    },
  });
}

export function useBrowserTabCommand() {
  const api = useApi();
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: (input: {
      tabId: string;
      command: BrowserCommand;
      args?: Record<string, unknown>;
    }) => api.execBrowserCommand<unknown>(input.tabId, input.command, input.args),
    onSuccess: (result) => {
      if (
        result &&
        typeof result === "object" &&
        "tabId" in result &&
        "url" in result &&
        "createdAt" in result
      ) {
        upsertBrowserTab(queryClient, result as BrowserTab);
      }
    },
  });
}

export function useCloseBrowserTab() {
  const api = useApi();
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: (tabId: string) => api.closeBrowserTab(tabId),
    onMutate: (tabId) => {
      queryClient.setQueryData<BrowserHostStatus>(
        queryKeys.browser.status(),
        (prev) =>
          prev ? { ...prev, tabs: prev.tabs.filter((t) => t.tabId !== tabId) } : prev,
      );
    },
  });
}
