import { useQuery, useQueryClient, type QueryClient } from "@tanstack/react-query";
import * as React from "react";
import { ISSUE_GROUP_PAGE_SIZE } from "../api/issues";
import type { Ton618ApiClient } from "../api/client";
import { useApi } from "../platform/context";
import type { Issue, IssueCounts, IssueGroups, IssueGroupWindow, IssuePanelQuery, IssueStatus } from "../protocol/issues";
import { queryKeys } from "./query-key-factory";

/**
 * Server-paged panel Issues list (TON-338). The tab shows each status group's count and first
 * page from one GET /api/issues/groups request; "Show more" fetches the next page by cursor.
 *
 * One mechanism keeps it consistent: a generation counter per panel query. Every refetch and
 * every "Show more" takes the next generation; a response (or error) whose generation is no
 * longer the latest is dropped. "Show more" waits while a refetch is in flight, and a refetch
 * re-reads exactly the rows currently shown, so a page never disappears and a stale page never
 * lands. Live changes are never patched by hand: events schedule one debounced refetch.
 */

/** Panel query kinds under ["issues", kind, query]. */
const PANEL_KINDS = new Set(["counts", "groups", "flat"]);

/** Trailing debounce for coalescing a burst of events into one panel refetch. */
export const PANEL_REFRESH_DEBOUNCE_MS = 400;
/** Longest wait between the first queued event and its refetch, even while events keep coming. */
export const PANEL_REFRESH_MAX_WAIT_MS = 1500;

interface PendingRefresh {
  debounce?: ReturnType<typeof setTimeout>;
  maxWait?: ReturnType<typeof setTimeout>;
}

const pendingRefresh = new WeakMap<QueryClient, PendingRefresh>();

function clearPending(client: QueryClient): boolean {
  const p = pendingRefresh.get(client);
  if (!p) return false;
  clearTimeout(p.debounce);
  clearTimeout(p.maxWait);
  pendingRefresh.delete(client);
  return true;
}

function flushPanelRefresh(client: QueryClient): void {
  clearPending(client);
  void client.invalidateQueries({ queryKey: queryKeys.issues.all, predicate: isPanelIssueQuery });
}

/**
 * Refetch the panel queries (counts, group windows, flat lists) once events settle: a trailing
 * debounce of PANEL_REFRESH_DEBOUNCE_MS, but never later than PANEL_REFRESH_MAX_WAIT_MS after the
 * first queued event, so a steady stream of events still refreshes the panel.
 */
export function schedulePanelIssueRefresh(client: QueryClient): void {
  const p = pendingRefresh.get(client) ?? {};
  clearTimeout(p.debounce);
  p.debounce = setTimeout(() => flushPanelRefresh(client), PANEL_REFRESH_DEBOUNCE_MS);
  p.maxWait ??= setTimeout(() => flushPanelRefresh(client), PANEL_REFRESH_MAX_WAIT_MS);
  pendingRefresh.set(client, p);
}

/**
 * Drop a queued panel refresh because the caller is refetching the panel right now (an access
 * reset). Events that arrive afterwards queue a new one.
 */
export function cancelPanelIssueRefresh(client: QueryClient): void {
  clearPending(client);
}

/** True for panel issue queries (counts, groups, flat), which refresh through the debounce. */
export function isPanelIssueQuery(q: { queryKey: readonly unknown[] }): boolean {
  return q.queryKey[0] === "issues" && PANEL_KINDS.has(String(q.queryKey[1]));
}

/* ------------------------------ generations ------------------------------ */

const generations = new WeakMap<QueryClient, Map<string, number>>();

function genKey(key: readonly unknown[]): string {
  return JSON.stringify(key);
}

/** Take the next generation of a panel query (every refetch and every "Show more" does). */
export function nextPanelGeneration(client: QueryClient, key: readonly unknown[]): number {
  let map = generations.get(client);
  if (!map) generations.set(client, (map = new Map()));
  const n = (map.get(genKey(key)) ?? 0) + 1;
  map.set(genKey(key), n);
  return n;
}

/** True while `gen` is still the latest generation of the query. */
export function isCurrentPanelGeneration(client: QueryClient, key: readonly unknown[], gen: number): boolean {
  return generations.get(client)?.get(genKey(key)) === gen;
}

/* --------------------------------- counts -------------------------------- */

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

/* ------------------------------ loaders (pure) ---------------------------- */

type PanelApi = Pick<Ton618ApiClient, "issueGroups" | "issueGroupPage">;

/** Rows per group currently shown; a refetch re-reads exactly these (never fewer). */
function windowsOf(data: IssueGroups | undefined): Partial<Record<IssueStatus, number>> {
  const out: Partial<Record<IssueStatus, number>> = {};
  for (const g of data?.groups ?? []) {
    if (g.issues.length > ISSUE_GROUP_PAGE_SIZE) out[g.status] = g.issues.length;
  }
  return out;
}

/** The group windows' query function: a new generation, re-reading the rows shown. */
export function fetchGroupWindows(
  client: QueryClient,
  api: PanelApi,
  query: IssuePanelQuery,
  opts: { initialWindows?: Partial<Record<IssueStatus, number>>; signal?: AbortSignal } = {},
): Promise<IssueGroups> {
  const key = queryKeys.issues.groups(query);
  nextPanelGeneration(client, key);
  const cached = client.getQueryData<IssueGroups>(key);
  return api.issueGroups(query, { windows: cached ? windowsOf(cached) : (opts.initialWindows ?? {}), signal: opts.signal });
}

export type ShowMoreResult = "appended" | "stale" | "busy" | "done";

/**
 * Load and append the next page of one group. "busy" while the windows refetch (the caller keeps
 * the button disabled), "stale" when a newer refetch or "Show more" superseded this one (the
 * response, or its error, is dropped). Errors of the current generation are rethrown.
 */
export async function showMoreInGroup(
  client: QueryClient,
  api: PanelApi,
  query: IssuePanelQuery,
  group: IssueStatus,
  onStart?: (gen: number) => void,
): Promise<ShowMoreResult> {
  const key = queryKeys.issues.groups(query);
  if (client.isFetching({ queryKey: key, exact: true }) > 0) return "busy";
  const after = client.getQueryData<IssueGroups>(key)?.groups.find((g) => g.status === group)?.nextCursor;
  if (!after) return "done";
  const gen = nextPanelGeneration(client, key);
  onStart?.(gen);
  try {
    const page = await api.issueGroupPage(query, group, after);
    if (!isCurrentPanelGeneration(client, key, gen)) return "stale";
    client.setQueryData<IssueGroups>(key, (prev) =>
      prev ? { ...prev, groups: prev.groups.map((g) => (g.status === group ? appendTo(g, page.issues, page.nextCursor) : g)) } : prev,
    );
    return "appended";
  } catch (err) {
    if (!isCurrentPanelGeneration(client, key, gen)) return "stale";
    throw err;
  }
}

function appendTo<T extends { issues: Issue[]; nextCursor?: string }>(list: T, rows: readonly Issue[], nextCursor: string | undefined): T {
  const seen = new Set(list.issues.map((i) => i.id));
  const next = { ...list, issues: [...list.issues, ...rows.filter((i) => !seen.has(i.id))] };
  if (nextCursor) next.nextCursor = nextCursor;
  else delete next.nextCursor;
  return next;
}

export interface IssueFlatList {
  issues: Issue[];
  nextCursor?: string;
}

/** The flat list's query function: a new generation, re-reading the rows shown (up to 500). */
export async function fetchFlatList(
  client: QueryClient,
  api: PanelApi,
  query: IssuePanelQuery,
  opts: { initialRows?: number; signal?: AbortSignal } = {},
): Promise<IssueFlatList> {
  const key = queryKeys.issues.flat(query);
  nextPanelGeneration(client, key);
  const shown = client.getQueryData<IssueFlatList>(key)?.issues.length ?? opts.initialRows ?? 0;
  const page = await api.issueGroupPage(query, undefined, undefined, {
    limit: Math.min(500, Math.max(ISSUE_GROUP_PAGE_SIZE, shown)),
    signal: opts.signal,
  });
  return page.nextCursor ? { issues: page.issues, nextCursor: page.nextCursor } : { issues: page.issues };
}

/** "Show more" for the flat list, with the same generation rules as showMoreInGroup. */
export async function showMoreInFlat(
  client: QueryClient,
  api: PanelApi,
  query: IssuePanelQuery,
  onStart?: (gen: number) => void,
): Promise<ShowMoreResult> {
  const key = queryKeys.issues.flat(query);
  if (client.isFetching({ queryKey: key, exact: true }) > 0) return "busy";
  const after = client.getQueryData<IssueFlatList>(key)?.nextCursor;
  if (!after) return "done";
  const gen = nextPanelGeneration(client, key);
  onStart?.(gen);
  try {
    const page = await api.issueGroupPage(query, undefined, after);
    if (!isCurrentPanelGeneration(client, key, gen)) return "stale";
    client.setQueryData<IssueFlatList>(key, (prev) => (prev ? appendTo(prev, page.issues, page.nextCursor) : prev));
    return "appended";
  } catch (err) {
    if (!isCurrentPanelGeneration(client, key, gen)) return "stale";
    throw err;
  }
}

/* --------------------------------- hooks --------------------------------- */

/** Ignore aborts from a view change; anything else is a real failure. */
function isAbort(err: unknown): boolean {
  return err instanceof Error && (err.name === "AbortError" || err.name === "CancelledError");
}

/** "Show more" state, tied to the query and generation it belongs to. */
interface MoreState<G> {
  key: string;
  gen: number;
  group: G;
  status: "loading" | "failed";
}

/** The loading / failed group of the current query and generation (an old search's never shows). */
function useMoreState<G>(client: QueryClient, key: readonly unknown[]) {
  const [state, setState] = React.useState<MoreState<G> | null>(null);
  const live =
    state && state.key === genKey(key) && isCurrentPanelGeneration(client, key, state.gen) ? state : null;
  return {
    loading: live?.status === "loading" ? live.group : null,
    failed: live?.status === "failed" ? live.group : null,
    run: (group: G, start: (onStart: (gen: number) => void) => Promise<ShowMoreResult>) => {
      const k = genKey(key);
      let gen = 0;
      start((g) => {
        gen = g;
        setState({ key: k, gen: g, group, status: "loading" });
      })
        .then(() => setState((s) => (s && s.key === k && s.gen === gen ? null : s)))
        .catch((err: unknown) => {
          if (isAbort(err)) return setState((s) => (s && s.key === k && s.gen === gen ? null : s));
          setState((s) => (s && s.key === k && s.gen === gen ? { ...s, status: "failed" } : s));
        });
    },
  };
}

export interface IssueGroupsState {
  data: IssueGroups | undefined;
  isLoading: boolean;
  /** The windows are refetching; "Show more" waits (its button is disabled). */
  refreshing: boolean;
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

/** Status groups with counts and first pages for a panel query. */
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
      const windows = initialWindows.current;
      initialWindows.current = undefined;
      return fetchGroupWindows(client, api, query, { initialWindows: windows, signal });
    },
    enabled: options.enabled ?? true,
    // Typing a search keeps the previous rows on screen until the new ones arrive.
    placeholderData: (prev) => prev,
  });
  const more = useMoreState<IssueStatus>(client, key);
  return {
    data: result.data,
    isLoading: result.isLoading,
    refreshing: result.isFetching,
    isError: result.isError && !result.data,
    refetch: () => void result.refetch(),
    loadingMore: more.loading,
    moreFailed: more.failed,
    showMore: (group) => more.run(group, (onStart) => showMoreInGroup(client, api, query, group, onStart)),
  };
}

/** The ungrouped panel list: one server-paged list, same rules as the groups. */
export function useIssueFlatList(
  query: IssuePanelQuery,
  options: { enabled?: boolean; initialRows?: number } = {},
): {
  data: IssueFlatList | undefined;
  isLoading: boolean;
  refreshing: boolean;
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
    queryFn: ({ signal }) => {
      const rows = initialRows.current;
      initialRows.current = undefined;
      return fetchFlatList(client, api, query, { initialRows: rows, signal });
    },
    enabled: options.enabled ?? true,
    placeholderData: (prev) => prev,
  });
  const more = useMoreState<"flat">(client, key);
  return {
    data: result.data,
    isLoading: result.isLoading,
    refreshing: result.isFetching,
    isError: result.isError && !result.data,
    refetch: () => void result.refetch(),
    loadingMore: more.loading === "flat",
    moreFailed: more.failed === "flat",
    showMore: () => more.run("flat", (onStart) => showMoreInFlat(client, api, query, onStart)),
  };
}

export type { IssueCounts, IssueGroupWindow };
