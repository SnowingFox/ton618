import type { Query, QueryClient } from "@tanstack/react-query";
import type { Issue } from "../protocol/issues";
import type { Outcome, OutcomeDetail } from "../protocol/outcomes";

/** Changes within this window share one refetch of the outcomes that link the changed issues. */
const REFRESH_DELAY_MS = 400;

/** Changed issues waiting for the next refetch. */
const pendingByClient = new WeakMap<QueryClient, Set<string>>();
/** Changed issues a busy query checks when its own read settles. */
const waitingByQuery = new WeakMap<Query, Set<string>>();

/** Cached outcome lists and details, first loads included. */
function outcomeQueries(client: QueryClient) {
  return client.getQueryCache().findAll({
    queryKey: ["outcomes"],
    predicate: (q) => q.queryKey[1] === "list" || q.queryKey[1] === "detail",
  });
}

const linksOf = (outcome: Outcome) => outcome.links ?? [];

function mapOutcomes(data: unknown, map: (outcome: Outcome) => Outcome): unknown {
  if (Array.isArray(data)) return (data as Outcome[]).map(map);
  const detail = data as OutcomeDetail | undefined;
  return detail?.outcome ? { ...detail, outcome: map(detail.outcome) } : data;
}

function linksAny(data: unknown, issueIds: ReadonlySet<string>): boolean {
  let found = false;
  mapOutcomes(data, (outcome) => {
    found ||= linksOf(outcome).some((link) => link.kind === "issue" && issueIds.has(link.id));
    return outcome;
  });
  return found;
}

/**
 * Refetch one outcome query if it links a changed issue. A running read is never cancelled: the query
 * is checked when that read settles (a first load says only then which issues it links), then read
 * at most once more. Other queries don't wait for it.
 */
function refetchIfLinking(client: QueryClient, query: Query, issueIds: ReadonlySet<string>): void {
  if (query.state.fetchStatus !== "fetching") {
    if (linksAny(query.state.data, issueIds)) {
      void client.invalidateQueries({ queryKey: query.queryKey, exact: true }, { cancelRefetch: false });
    }
    return;
  }
  const waiting = waitingByQuery.get(query);
  if (waiting) {
    issueIds.forEach((id) => waiting.add(id));
    return;
  }
  const ids = new Set(issueIds);
  waitingByQuery.set(query, ids);
  const unsubscribe = client.getQueryCache().subscribe((event) => {
    if (event.query !== query) return;
    if (event.type !== "removed" && query.state.fetchStatus === "fetching") return;
    unsubscribe();
    waitingByQuery.delete(query);
    if (event.type !== "removed") refetchIfLinking(client, query, ids);
  });
}

/**
 * A linked issue changed. That sends no outcome event, so show its new status and title on the cached
 * outcomes at once, then refetch those (plan progress can follow the issue) (TON-361).
 */
export function refreshOutcomesLinkingIssue(
  client: QueryClient,
  issueId: string | undefined,
  issue?: Partial<Pick<Issue, "code" | "title" | "status">>,
): void {
  const queries = outcomeQueries(client);
  if (!issueId || queries.length === 0) return;
  const { code, title, status } = issue ?? {};
  for (const q of issue ? queries : []) {
    if (!linksAny(q.state.data, new Set([issueId]))) continue;
    client.setQueryData(q.queryKey, mapOutcomes(q.state.data, (outcome) => ({
      ...outcome,
      links: linksOf(outcome).map((link) => link.kind === "issue" && link.id === issueId
        ? { ...link, code: code ?? link.code, title: title ?? link.title, status: status ?? link.status }
        : link),
    })));
  }
  const waiting = pendingByClient.get(client);
  if (waiting) {
    waiting.add(issueId);
    return;
  }
  const issueIds = new Set([issueId]);
  pendingByClient.set(client, issueIds);
  setTimeout(() => {
    pendingByClient.delete(client);
    for (const query of outcomeQueries(client)) refetchIfLinking(client, query, issueIds);
  }, REFRESH_DELAY_MS);
}
