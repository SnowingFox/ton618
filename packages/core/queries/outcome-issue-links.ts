import type { QueryClient } from "@tanstack/react-query";
import type { Issue } from "../protocol/issues";
import type { Outcome, OutcomeDetail } from "../protocol/outcomes";

function linksIssue(outcome: Outcome | undefined, issueId: string): boolean {
  return Boolean(outcome?.links?.some((link) => link.kind === "issue" && link.id === issueId));
}

/**
 * A linked issue changed: show its new status and title on the cached outcomes that link it, then
 * refetch those (plan progress can follow the issue). An issue change sends no outcome event, so an
 * open outcome would otherwise keep the old status (TON-361).
 */
export function refreshOutcomesLinkingIssue(
  queryClient: QueryClient,
  issueId: string | undefined,
  issue?: Partial<Pick<Issue, "code" | "title" | "status">>,
): void {
  if (!issueId) return;
  const patch = (outcome: Outcome): Outcome =>
    !issue || !linksIssue(outcome, issueId) ? outcome : {
      ...outcome,
      links: outcome.links.map((link) =>
        link.kind === "issue" && link.id === issueId
          ? { ...link, code: issue.code ?? link.code, title: issue.title ?? link.title, status: issue.status ?? link.status }
          : link,
      ),
    };
  for (const [queryKey, list] of queryClient.getQueriesData<Outcome[]>({ queryKey: ["outcomes", "list"] })) {
    if (!Array.isArray(list) || !list.some((outcome) => linksIssue(outcome, issueId))) continue;
    queryClient.setQueryData<Outcome[]>(queryKey, list.map(patch));
    void queryClient.invalidateQueries({ queryKey, exact: true });
  }
  for (const [queryKey, detail] of queryClient.getQueriesData<OutcomeDetail>({ queryKey: ["outcomes", "detail"] })) {
    if (!detail || !linksIssue(detail.outcome, issueId)) continue;
    queryClient.setQueryData<OutcomeDetail>(queryKey, { ...detail, outcome: patch(detail.outcome) });
    void queryClient.invalidateQueries({ queryKey, exact: true });
  }
}
