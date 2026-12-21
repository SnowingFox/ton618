import { useQuery, useQueryClient, type QueryClient } from "@tanstack/react-query";
import * as React from "react";
import { ISSUE_GROUP_PAGE_SIZE } from "../api/issues";
import { useApi } from "../platform/context";
import type { Issue, IssueCounts, IssueGroups, IssueGroupWindow, IssuePanelQuery, IssueStatus } from "../protocol/issues";
import { queryKeys } from "./query-key-factory";

/**
 * Server-paged panel Issues list (TON-338). The tab shows each status group's count and first
 * page from one GET /api/issues/groups request; "Show more" fetches the next page of that group
 * by cursor (the order key of the last row shown), so a live insert or removal never skips or
 * repeats a row. Live changes are not patched by hand: any issue, workstream or sharing event
 * schedules one debounced refetch of the mounted panel queries, which re-read the same number of
 * rows already shown. Requests are cheap (counts ~170 B, a 30-row window ~70 KB), so this stays
 * exact without client-side membership rules.
 */

/** Panel query kinds under ["issues", kind, query]. */
const PANEL_KINDS = new Set(["counts", "groups", "flat"]);

/** Debounce window for coalescing a burst of events into one panel refetch. */
export const PANEL_REFRESH_DEBOUNCE_MS = 400;

const pendingRefresh = new WeakMap<QueryClient, ReturnType<typeof setTimeout>>();

/**
 * Refetch the panel queries (counts, group windows, flat lists) once, after events settle for
 * PANEL_REFRESH_DEBOUNCE_MS. Repeated calls inside the window coalesce into a single refetch.
 */
export function schedulePanelIssueRefresh(client: QueryClient): void {
  const prev = pendingRefresh.get(client);
  if (prev) clearTimeout(prev);
  pendingRefresh.set(
    client,
    setTimeout(() => {
      pendingRefresh.delete(client);
      void client.invalidateQueries({ queryKey: queryKeys.issues.all, predicate: isPanelIssueQuery });
    }, PANEL_REFRESH_DEBOUNCE_MS),
  );
}

/** True for panel issue queries (counts, groups, flat), which refresh through the debounce. */
export function isPanelIssueQuery(q: { queryKey: readonly unknown[] }): boolean {
  return q.queryKey[0] === "issues" && PANEL_KINDS.has(String(q.queryKey[1]));
}

/** Badge and header counts of a panel query: one request, no rows. `labels` adds filter options. */
export function useIssueCounts(query: IssuePanelQuery, options: { enabled?: boolean; labels?: boolean } = {}) {
  const api = useApi();
  const labels = Boolean(options.labels);
  return useQuery({
    queryKey: [...queryKeys.issues.counts(query), labels ? "labels" : "plain"] as const,
    queryFn: ({ signal }) => api.issueCounts(query, signal, { labels }),
    enabled: options.enabled ?? true,
    placeholderData: (prev) => prev,
  });
}

/** Rows per group a reader has revealed, kept across refetches of the same query. */
function windowsOf(data: IssueGroups | undefined): Partial<Record<IssueStatus, number>> {
  const out: Partial<Record<IssueStatus, number>> = {};
  for (const g of data?.groups ?? []) {
    if (g.issues.length > ISSUE_GROUP_PAGE_SIZE) out[g.status] = g.issues.length;
  }
  return out;
}

/** Ignore aborts from a view change; anything else is a real failure. */
function isAbort(err: unknown): boolean {
  return err instanceof Error && (err.name === "AbortError" || err.name === "CancelledError");
}

export interface IssueGroupsState {
  data: IssueGroups | undefined;
  isLoading: boolean;
  /** The first load failed (nothing to show yet). */
  isError: boolean;
  refetch: () => void;
  /** The group whose next page is loading. */
  loadingMore: IssueStatus | null;
  /** The group whose last "Show more" failed; showing it again retries. */
  moreFailed: IssueStatus | null;
  /** Fetch and append the next page of one group. */
  showMore: (group: IssueStatus) => void;
}

/**
 * Status groups with counts and first pages for a panel query. A refetch re-reads each group up
 * to the rows the reader already revealed, in one request.
 */
export function useIssueGroups(
  query: IssuePanelQuery,
  options: { enabled?: boolean; initialWindows?: Partial<Record<IssueStatus, number>> } = {},
): IssueGroupsState {
  const api = useApi();
  const client = useQueryClient();
  const key = queryKeys.issues.groups(query);
  const initialWindows = React.useRef(options.initialWindows);
  const result = useQuery({
    queryKey: key,
    queryFn: ({ signal }) => {
      const cached = client.getQueryData<IssueGroups>(key);
      const windows = cached ? windowsOf(cached) : (initialWindows.current ?? {});
      initialWindows.current = undefined;
      return api.issueGroups(query, { windows, signal });
    },
    enabled: options.enabled ?? true,
    // Typing a search keeps the previous rows on screen until the new ones arrive.
    placeholderData: (prev) => prev,
  });
  const [loadingMore, setLoadingMore] = React.useState<IssueStatus | null>(null);
  const [moreFailed, setMoreFailed] = React.useState<IssueStatus | null>(null);
  const showMore = React.useCallback(
    (group: IssueStatus) => {
      const current = client.getQueryData<IssueGroups>(key)?.groups.find((g) => g.status === group);
      if (!current?.nextCursor) return;
      const after = current.nextCursor;
      setLoadingMore(group);
      setMoreFailed(null);
      api
        .issueGroupPage(query, group, after)
        .then((page) => appendGroupPage(client, key, group, after, page.issues, page.nextCursor))
        .catch((err: unknown) => {
          if (!isAbort(err)) setMoreFailed(group);
        })
        .finally(() => setLoadingMore((g) => (g === group ? null : g)));
    },
    // key is derived from query; JSON keeps the callback stable across equal queries.
    // eslint-disable-next-line react-hooks/exhaustive-deps
    [api, client, JSON.stringify(query)],
  );
  return {
    data: result.data,
    isLoading: result.isLoading,
    isError: result.isError && !result.data,
    refetch: () => void result.refetch(),
    loadingMore,
    moreFailed,
    showMore,
  };
}

/**
 * Append a fetched group page that continued after `after`. If the window changed while the page
 * was loading (a refetch replaced it), the page is dropped: the refetched window already reads
 * through the same depth, and its own cursor is the one to continue from.
 */
export function appendGroupPage(
  client: QueryClient,
  key: readonly unknown[],
  group: IssueStatus,
  after: string,
  issues: readonly Issue[],
  nextCursor: string | undefined,
): void {
  client.setQueryData<IssueGroups>(key, (prev) => {
    if (!prev) return prev;
    return {
      ...prev,
      groups: prev.groups.map((g): IssueGroupWindow => {
        if (g.status !== group || g.nextCursor !== after) return g;
        const seen = new Set(g.issues.map((i) => i.id));
        const next: IssueGroupWindow = { ...g, issues: [...g.issues, ...issues.filter((i) => !seen.has(i.id))] };
        if (nextCursor) next.nextCursor = nextCursor;
        else delete next.nextCursor;
        return next;
      }),
    };
  });
}

export interface IssueFlatList {
  issues: Issue[];
  nextCursor?: string;
}

/**
 * The ungrouped panel list: one server-paged list. A refetch re-reads the rows already revealed
 * in one request (up to 500); "Show more" appends the next page by cursor.
 */
export function useIssueFlatList(
  query: IssuePanelQuery,
  options: { enabled?: boolean; initialRows?: number } = {},
): {
  data: IssueFlatList | undefined;
  isLoading: boolean;
  isError: boolean;
  refetch: () => void;
  loadingMore: boolean;
  moreFailed: boolean;
  showMore: () => void;
} {
  const api = useApi();
  const client = useQueryClient();
  const key = queryKeys.issues.flat(query);
  const initialRows = React.useRef(options.initialRows);
  const result = useQuery({
    queryKey: key,
    queryFn: async ({ signal }) => {
      const cached = client.getQueryData<IssueFlatList>(key);
      const rows = Math.min(500, Math.max(ISSUE_GROUP_PAGE_SIZE, cached?.issues.length ?? initialRows.current ?? 0));
      initialRows.current = undefined;
      const page = await api.issueGroupPage(query, undefined, undefined, { limit: rows, signal });
      return page.nextCursor ? { issues: page.issues, nextCursor: page.nextCursor } : { issues: page.issues };
    },
    enabled: options.enabled ?? true,
    placeholderData: (prev) => prev,
  });
  const [loadingMore, setLoadingMore] = React.useState(false);
  const [moreFailed, setMoreFailed] = React.useState(false);
  const showMore = React.useCallback(() => {
    const after = client.getQueryData<IssueFlatList>(key)?.nextCursor;
    if (!after) return;
    setLoadingMore(true);
    setMoreFailed(false);
    api
      .issueGroupPage(query, undefined, after)
      .then((page) =>
        client.setQueryData<IssueFlatList>(key, (prev) => {
          // Dropped if a refetch replaced the list meanwhile (its cursor is the one to follow).
          if (!prev || prev.nextCursor !== after) return prev;
          const seen = new Set(prev.issues.map((i) => i.id));
          const issues = [...prev.issues, ...page.issues.filter((i) => !seen.has(i.id))];
          return page.nextCursor ? { issues, nextCursor: page.nextCursor } : { issues };
        }),
      )
      .catch((err: unknown) => {
        if (!isAbort(err)) setMoreFailed(true);
      })
      .finally(() => setLoadingMore(false));
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [api, client, JSON.stringify(query)]);
  return {
    data: result.data,
    isLoading: result.isLoading,
    isError: result.isError && !result.data,
    refetch: () => void result.refetch(),
    loadingMore,
    moreFailed,
    showMore,
  };
}

export type { IssueCounts };
