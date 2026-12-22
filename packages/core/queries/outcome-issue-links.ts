import type { QueryClient } from "@tanstack/react-query";
import type { Issue } from "../protocol/issues";
import type { Outcome, OutcomeDetail } from "../protocol/outcomes";

/** Changes within this window share one refetch of the outcomes that link the changed issues. */
const REFRESH_DELAY_MS = 400;

/** Changed issues waiting for the next refetch. */
const pendingByClient = new WeakMap<QueryClient, Set<string>>();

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
 * Refetch the outcomes that link a changed issue, once no outcome read is running: a running read is
 * never cancelled, and a first load says which issues it links only when it settles.
 */
function flush(client: QueryClient, issueIds: Set<string>): void {
  const reading = () => outcomeQueries(client).some((q) => q.state.fetchStatus === "fetching");
  if (reading()) {
    const unsubscribe = client.getQueryCache().subscribe(() => {
      if (reading()) return;
      unsubscribe();
      flush(client, issueIds);
    });
    return;
  }
  pendingByClient.delete(client);
  const stale = new Set(outcomeQueries(client).filter((q) => linksAny(q.state.data, issueIds)));
  void client.invalidateQueries({ queryKey: ["outcomes"], predicate: (q) => stale.has(q) }, { cancelRefetch: false });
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
  setTimeout(() => flush(client, issueIds), REFRESH_DELAY_MS);
}
