import { useQuery, useQueryClient, type QueryClient } from "@tanstack/react-query";
import * as React from "react";
import { ISSUE_GROUP_PAGE_SIZE } from "../api/issues";
import { useApi } from "../platform/context";
import type {
  Issue,
  IssueCounts,
  IssueGroups,
  IssueGroupWindow,
  IssuePanelQuery,
  IssueStatus,
} from "../protocol/issues";
import { queryKeys } from "./query-key-factory";

/**
 * Server-paged panel Issues list (TON-338). The tab shows each status group's count and first
 * page from one GET /api/issues/groups request; "Show more" fetches the next page of that group
 * only and appends it to the cached window, so nothing reads the whole issue list.
 */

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

export interface IssueGroupsState {
  data: IssueGroups | undefined;
  isLoading: boolean;
  /** The group whose next page is loading. */
  loadingMore: IssueStatus | null;
  /** Fetch and append the next page of one group. */
  showMore: (group: IssueStatus) => void;
}

/**
 * Status groups with counts and first pages for a panel query. A refetch (an issue event, a
 * window focus) re-reads each group up to the rows the reader already revealed, in one request.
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
  const showMore = React.useCallback(
    (group: IssueStatus) => {
      const current = client.getQueryData<IssueGroups>(key)?.groups.find((g) => g.status === group);
      if (!current || current.nextOffset === undefined) return;
      setLoadingMore(group);
      void api
        .issueGroupPage(query, group, current.nextOffset)
        .then((page) => appendGroupPage(client, key, group, current.nextOffset!, page.issues, page.nextOffset))
        .finally(() => setLoadingMore((g) => (g === group ? null : g)));
    },
    // key is derived from query; JSON keeps the callback stable across equal queries.
    // eslint-disable-next-line react-hooks/exhaustive-deps
    [api, client, JSON.stringify(query)],
  );
  return { data: result.data, isLoading: result.isLoading, loadingMore, showMore };
}

export interface IssueFlatList {
  issues: Issue[];
  nextOffset?: number;
}

/**
 * The ungrouped panel list: one server-paged list. A refetch re-reads the rows already revealed
 * in one request (up to 500); "Show more" appends the next page.
 */
export function useIssueFlatList(
  query: IssuePanelQuery,
  options: { enabled?: boolean; initialRows?: number } = {},
): { data: IssueFlatList | undefined; isLoading: boolean; loadingMore: boolean; showMore: () => void } {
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
      const page = await api.issueGroupPage(query, undefined, 0, { limit: rows, signal });
      return { issues: page.issues, nextOffset: page.nextOffset };
    },
    enabled: options.enabled ?? true,
    placeholderData: (prev) => prev,
  });
  const [loadingMore, setLoadingMore] = React.useState(false);
  const showMore = React.useCallback(() => {
    const current = client.getQueryData<IssueFlatList>(key);
    if (!current || current.nextOffset === undefined) return;
    const offset = current.nextOffset;
    setLoadingMore(true);
    void api
      .issueGroupPage(query, undefined, offset)
      .then((page) =>
        client.setQueryData<IssueFlatList>(key, (prev) => {
          if (!prev) return prev;
          const head = prev.issues.slice(0, offset);
          const seen = new Set(head.map((i) => i.id));
          return { issues: [...head, ...page.issues.filter((i) => !seen.has(i.id))], nextOffset: page.nextOffset };
        }),
      )
      .finally(() => setLoadingMore(false));
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [api, client, JSON.stringify(query)]);
  return { data: result.data, isLoading: result.isLoading, loadingMore, showMore };
}

/** Append a fetched group page at `offset` (dropping rows already shown there). */
export function appendGroupPage(
  client: QueryClient,
  key: readonly unknown[],
  group: IssueStatus,
  offset: number,
  issues: readonly Issue[],
  nextOffset: number | undefined,
): void {
  client.setQueryData<IssueGroups>(key, (prev) => {
    if (!prev) return prev;
    return {
      ...prev,
      groups: prev.groups.map((g): IssueGroupWindow => {
        if (g.status !== group) return g;
        const head = g.issues.slice(0, offset);
        const seen = new Set(head.map((i) => i.id));
        return { ...g, issues: [...head, ...issues.filter((i) => !seen.has(i.id))], nextOffset };
      }),
    };
  });
}

/**
 * Patch an updated issue in every loaded panel window. "same": found and still in its group (no
 * refetch needed); "moved": its group changed; "absent": not loaded anywhere (may enter a window).
 */
export function patchIssueInGroups(client: QueryClient, updated: Issue): "same" | "moved" | "absent" {
  let moved = false;
  let found = false;
  for (const [key, data] of client.getQueriesData<IssueGroups>({ queryKey: ["issues", "groups"] })) {
    if (!data) continue;
    let touched = false;
    const groups = data.groups.map((g) => {
      const idx = g.issues.findIndex((i) => i.id === updated.id);
      if (idx === -1) return g;
      touched = true;
      found = true;
      const merged = { ...g.issues[idx]!, ...updated, activeAsk: updated.activeAsk, needsYou: updated.needsYou };
      if (groupOf(merged) !== g.status) moved = true;
      const issues = g.issues.slice();
      issues[idx] = merged;
      return { ...g, issues };
    });
    if (touched) client.setQueryData(key, { ...data, groups });
  }
  for (const [key, data] of client.getQueriesData<IssueFlatList>({ queryKey: ["issues", "flat"] })) {
    const idx = data?.issues.findIndex((i) => i.id === updated.id) ?? -1;
    if (!data || idx === -1) continue;
    found = true;
    const merged = { ...data.issues[idx]!, ...updated, activeAsk: updated.activeAsk, needsYou: updated.needsYou };
    const only = (key[2] as IssuePanelQuery | undefined)?.groups;
    if (only && only.length > 0 && !only.includes(groupOf(merged))) moved = true;
    const issues = data.issues.slice();
    issues[idx] = merged;
    client.setQueryData(key, { ...data, issues });
  }
  return moved ? "moved" : found ? "same" : "absent";
}

/** Drop a deleted issue from every loaded panel window and lower its group count. */
export function removeIssueFromGroups(client: QueryClient, id: string | undefined, code: string | undefined): void {
  for (const [key, data] of client.getQueriesData<IssueGroups>({ queryKey: ["issues", "groups"] })) {
    if (!data) continue;
    let removed = 0;
    const groups = data.groups
      .map((g) => {
        const issues = g.issues.filter((i) => (!id || i.id !== id) && (!code || i.code !== code));
        if (issues.length === g.issues.length) return g;
        removed += 1;
        const nextOffset = g.nextOffset === undefined ? undefined : Math.max(0, g.nextOffset - 1);
        return { ...g, issues, count: Math.max(0, g.count - 1), nextOffset };
      })
      .filter((g) => g.count > 0);
    if (removed) client.setQueryData(key, { ...data, groups, total: Math.max(0, data.total - removed) });
  }
  for (const [key, data] of client.getQueriesData<IssueFlatList>({ queryKey: ["issues", "flat"] })) {
    if (!data) continue;
    const issues = data.issues.filter((i) => (!id || i.id !== id) && (!code || i.code !== code));
    if (issues.length === data.issues.length) continue;
    const nextOffset = data.nextOffset === undefined ? undefined : Math.max(0, data.nextOffset - 1);
    client.setQueryData(key, { issues, nextOffset });
  }
}

function groupOf(issue: Pick<Issue, "status" | "needsYou">): IssueStatus {
  const closed = issue.status === "done" || issue.status === "cancelled";
  return !closed && (issue.status === "needs_you" || issue.needsYou) ? "needs_you" : issue.status;
}

export type { IssueCounts };
