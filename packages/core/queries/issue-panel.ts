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
 * Ordering rule: every response carries the generation it was asked under, and is dropped if a
 * newer one exists. A whole-panel refetch bumps the query's generation; "Show more" bumps only
 * its group's, so two groups expanding at once never cancel each other while a refetch still
 * supersedes every group. Generation state lives on the query object, so it is freed with the
 * query. "Show more" waits while a refetch is in flight, and a refetch re-reads exactly the rows
 * shown. Live changes are never patched by hand: events schedule a refresh that never aborts a
 * read in flight (a dirty flag runs one trailing refresh after it).
 */

/** Panel query kinds under ["issues", kind, query]. */
const PANEL_KINDS = new Set(["counts", "groups", "flat"]);

/** Trailing debounce for coalescing a burst of events into one panel refetch. */
export const PANEL_REFRESH_DEBOUNCE_MS = 400;
/** Longest wait between the first queued event and its refetch, even while events keep coming. */
export const PANEL_REFRESH_MAX_WAIT_MS = 1500;

interface RefreshState {
  debounce?: ReturnType<typeof setTimeout>;
  maxWait?: ReturnType<typeof setTimeout>;
  /** An event arrived while a panel read was in flight: one trailing refresh after it settles. */
  dirty: boolean;
  /** Unsubscribes the cache watcher that runs the trailing refresh. */
  watching?: () => void;
}

const refreshState = new WeakMap<QueryClient, RefreshState>();

function stateOf(client: QueryClient): RefreshState {
  let st = refreshState.get(client);
  if (!st) refreshState.set(client, (st = { dirty: false }));
  return st;
}

function clearTimers(st: RefreshState): void {
  clearTimeout(st.debounce);
  clearTimeout(st.maxWait);
  st.debounce = st.maxWait = undefined;
}

/** True while any panel query is reading, whoever started it (this scheduler, a mutation, a mount). */
function panelReadInFlight(client: QueryClient): boolean {
  return client.isFetching({ queryKey: queryKeys.issues.all, predicate: isPanelIssueQuery }) > 0;
}

/**
 * Run one refresh when the panel reads in flight settle. Watches the query cache, so it also
 * covers reads this scheduler didn't start (a mutation's invalidation, a mount).
 */
function refreshWhenIdle(client: QueryClient, st: RefreshState): void {
  if (st.watching) return;
  const unsubscribe = client.getQueryCache().subscribe(() => {
    if (panelReadInFlight(client)) return;
    st.watching = undefined;
    unsubscribe();
    if (st.dirty) startPanelRefresh(client, st);
  });
  st.watching = unsubscribe;
}

/**
 * Start a panel refresh. It reads the server after every event queued so far, so their pending
 * timers are dropped (a timer firing mid-read would only schedule a redundant read).
 */
function startPanelRefresh(client: QueryClient, st: RefreshState): void {
  clearTimers(st);
  st.dirty = false;
  // Never abort a read in flight (cancelRefetch: false): a slow response always reaches the screen.
  void client
    .invalidateQueries({ queryKey: queryKeys.issues.all, predicate: isPanelIssueQuery }, { cancelRefetch: false })
    .catch(() => undefined);
}

/**
 * Refresh the panel queries now, unless a panel read is already in flight (whoever started it):
 * then mark the panel dirty, and exactly one trailing refresh runs when that read settles, so
 * an event that arrived mid-read is always read.
 */
function flushPanelRefresh(client: QueryClient): void {
  const st = stateOf(client);
  clearTimers(st);
  if (panelReadInFlight(client)) {
    st.dirty = true;
    refreshWhenIdle(client, st);
    return;
  }
  startPanelRefresh(client, st);
}

/**
 * Refetch the panel queries (counts, group windows, flat lists) once events settle: a trailing
 * debounce of PANEL_REFRESH_DEBOUNCE_MS, but never later than PANEL_REFRESH_MAX_WAIT_MS after the
 * first queued event, so a steady stream of events still refreshes the panel.
 */
export function schedulePanelIssueRefresh(client: QueryClient): void {
  const st = stateOf(client);
  clearTimeout(st.debounce);
  st.debounce = setTimeout(() => flushPanelRefresh(client), PANEL_REFRESH_DEBOUNCE_MS);
  st.maxWait ??= setTimeout(() => flushPanelRefresh(client), PANEL_REFRESH_MAX_WAIT_MS);
}

/**
 * Drop a queued panel refresh because the caller is refetching the panel right now (an access
 * reset). Events that arrive afterwards queue a new one.
 */
export function cancelPanelIssueRefresh(client: QueryClient): void {
  const st = stateOf(client);
  clearTimers(st);
  st.dirty = false;
  st.watching?.();
  st.watching = undefined;
}

/** True for panel issue queries (counts, groups, flat), which refresh through the debounce. */
export function isPanelIssueQuery(q: { queryKey: readonly unknown[] }): boolean {
  return q.queryKey[0] === "issues" && PANEL_KINDS.has(String(q.queryKey[1]));
}

/* ------------------------------ generations ------------------------------ */

/** Generation state kept on the query object, so it is freed when the cache drops the query. */
interface PanelGenerations {
  /** Unique per query object: a recreated key gets a new lifetime, so old tickets never match. */
  lifetime: number;
  /** Bumped by every whole-panel refetch; supersedes every group. */
  refetch: number;
  /** Bumped per group by its "Show more". */
  groups: Map<string, number>;
}

const generationsByQuery = new WeakMap<object, PanelGenerations>();
let nextLifetime = 0;

function generationsOf(client: QueryClient, key: readonly unknown[]): PanelGenerations | undefined {
  const query = client.getQueryCache().find({ queryKey: key, exact: true });
  if (!query) return undefined;
  let g = generationsByQuery.get(query);
  if (!g) generationsByQuery.set(query, (g = { lifetime: ++nextLifetime, refetch: 0, groups: new Map() }));
  return g;
}

/**
 * A request's place in the order: the query lifetime it was asked in, the refetch generation
 * and, for "Show more", its group's generation.
 */
export interface PanelTicket {
  lifetime: number;
  refetch: number;
  group?: string;
  groupGen?: number;
}

/** Take the next refetch generation of a panel query (supersedes every group's "Show more"). */
export function nextPanelRefetch(client: QueryClient, key: readonly unknown[]): PanelTicket {
  const g = generationsOf(client, key);
  if (!g) return { lifetime: 0, refetch: 0 };
  g.refetch += 1;
  return { lifetime: g.lifetime, refetch: g.refetch };
}

/** Take the next "Show more" generation of one group (other groups are untouched). */
export function nextPanelGroupPage(client: QueryClient, key: readonly unknown[], group: string): PanelTicket {
  const g = generationsOf(client, key);
  if (!g) return { lifetime: 0, refetch: -1, group, groupGen: -1 };
  const n = (g.groups.get(group) ?? 0) + 1;
  g.groups.set(group, n);
  return { lifetime: g.lifetime, refetch: g.refetch, group, groupGen: n };
}

/**
 * True while the ticket belongs to the query's current lifetime and no newer refetch, or newer
 * "Show more" of the same group, exists.
 */
export function isCurrentPanelTicket(client: QueryClient, key: readonly unknown[], t: PanelTicket): boolean {
  const q = client.getQueryCache().find({ queryKey: key, exact: true });
  const gens = q ? generationsByQuery.get(q) : undefined;
  if (!gens || gens.lifetime !== t.lifetime || gens.refetch !== t.refetch) return false;
  return t.group === undefined || gens.groups.get(t.group) === t.groupGen;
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
  nextPanelRefetch(client, key);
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
  onStart?: (ticket: PanelTicket) => void,
): Promise<ShowMoreResult> {
  const key = queryKeys.issues.groups(query);
  if (client.isFetching({ queryKey: key, exact: true }) > 0) return "busy";
  const after = client.getQueryData<IssueGroups>(key)?.groups.find((g) => g.status === group)?.nextCursor;
  if (!after) return "done";
  const ticket = nextPanelGroupPage(client, key, group);
  onStart?.(ticket);
  try {
    const page = await api.issueGroupPage(query, group, after);
    if (!isCurrentPanelTicket(client, key, ticket)) return "stale";
    client.setQueryData<IssueGroups>(key, (prev) =>
      prev ? { ...prev, groups: prev.groups.map((g) => (g.status === group ? appendTo(g, page.issues, page.nextCursor) : g)) } : prev,
    );
    return "appended";
  } catch (err) {
    if (!isCurrentPanelTicket(client, key, ticket)) return "stale";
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
  nextPanelRefetch(client, key);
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
  onStart?: (ticket: PanelTicket) => void,
): Promise<ShowMoreResult> {
  const key = queryKeys.issues.flat(query);
  if (client.isFetching({ queryKey: key, exact: true }) > 0) return "busy";
  const after = client.getQueryData<IssueFlatList>(key)?.nextCursor;
  if (!after) return "done";
  const ticket = nextPanelGroupPage(client, key, "flat");
  onStart?.(ticket);
  try {
    const page = await api.issueGroupPage(query, undefined, after);
    if (!isCurrentPanelTicket(client, key, ticket)) return "stale";
    client.setQueryData<IssueFlatList>(key, (prev) => (prev ? appendTo(prev, page.issues, page.nextCursor) : prev));
    return "appended";
  } catch (err) {
    if (!isCurrentPanelTicket(client, key, ticket)) return "stale";
    throw err;
  }
}

/* --------------------------------- hooks --------------------------------- */

/** Ignore aborts from a view change; anything else is a real failure. */
function isAbort(err: unknown): boolean {
  return err instanceof Error && (err.name === "AbortError" || err.name === "CancelledError");
}

/** "Show more" state of one group, tied to the query and the ticket it ran under. */
interface MoreState {
  key: string;
  ticket: PanelTicket;
  status: "loading" | "failed";
}

/**
 * Per-group "Show more" loading / failed state. Each group has its own entry, so expanding two
 * groups at once keeps both; an entry whose ticket is no longer current (a refetch, a new search)
 * never shows.
 */
function useMoreState<G extends string>(client: QueryClient, key: readonly unknown[]) {
  const [states, setStates] = React.useState<Partial<Record<G, MoreState>>>({});
  const k = JSON.stringify(key);
  const live = (g: G) => {
    const st = states[g];
    return st && st.key === k && isCurrentPanelTicket(client, key, st.ticket) ? st : undefined;
  };
  const settle = (group: G, ticket: PanelTicket, status: "failed" | null) =>
    setStates((prev) => {
      const cur = prev[group];
      if (!cur || cur.key !== k || cur.ticket !== ticket) return prev;
      const next = { ...prev };
      if (status) next[group] = { ...cur, status };
      else delete next[group];
      return next;
    });
  return {
    isLoading: (g: G) => live(g)?.status === "loading",
    isFailed: (g: G) => live(g)?.status === "failed",
    run: (group: G, start: (onStart: (t: PanelTicket) => void) => Promise<ShowMoreResult>) => {
      let ticket: PanelTicket | undefined;
      start((t) => {
        ticket = t;
        setStates((prev) => ({ ...prev, [group]: { key: k, ticket: t, status: "loading" } }));
      })
        .then(() => ticket && settle(group, ticket, null))
        .catch((err: unknown) => ticket && settle(group, ticket, isAbort(err) ? null : "failed"));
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
  /** Whether this group's next page is loading. */
  isLoadingMore: (group: IssueStatus) => boolean;
  /** Whether this group's last "Show more" failed; showing it again retries. */
  isMoreFailed: (group: IssueStatus) => boolean;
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
    isLoadingMore: more.isLoading,
    isMoreFailed: more.isFailed,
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
    loadingMore: more.isLoading("flat"),
    moreFailed: more.isFailed("flat"),
    showMore: () => more.run("flat", (onStart) => showMoreInFlat(client, api, query, onStart)),
  };
}

export type { IssueCounts, IssueGroupWindow };
