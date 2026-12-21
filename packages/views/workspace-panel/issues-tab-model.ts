import type { IssuePanelQuery, IssuePriority, IssueStatus, Thread } from "@ton618/core";
import type { IssueFilters } from "./issues-filter-popover";

/**
 * Server queries of the panel Issues tab (TON-338). The tab never filters a partial list: the
 * scope (captain, project or thread, plus Assigned / Mentioned) and every search term or filter
 * become one server query, so counts, pages and matches cover every issue the viewer may see.
 */

export type IssuesTabScope = "all" | "assigned" | "mentioned";

/** The base scope of a thread's panel: bots see only their own issues, never the project's. */
export function issueScopeFor(threadId: string, thread: Thread | undefined, isBot: boolean): IssuePanelQuery {
  if (isBot) return { captainId: threadId };
  if (thread?.projectId) return { projectId: thread.projectId };
  return { threadId };
}

export interface IssuesTabQueryInput {
  threadId: string;
  thread: Thread | undefined;
  isBot: boolean;
  scope: IssuesTabScope;
  search: string;
  filters: IssueFilters;
  showSubIssues: boolean;
}

/** The server query for the tab's current view (sorted values keep equal views on one cache key). */
export function issuesTabQuery(input: IssuesTabQueryInput): IssuePanelQuery {
  const base = issueScopeFor(input.threadId, input.thread, input.isBot);
  const q: IssuePanelQuery =
    input.scope === "mentioned"
      ? { mentions: input.threadId }
      : input.scope === "assigned"
        ? { ...base, assignee: input.threadId }
        : { ...base };
  if (!input.showSubIssues) q.rootOnly = true;
  const search = input.search.trim();
  if (search) q.search = search;
  const sorted = <T extends string>(set: ReadonlySet<T>): T[] => [...set].sort();
  if (input.filters.statuses.size > 0) q.groups = sorted(input.filters.statuses as ReadonlySet<IssueStatus>);
  if (input.filters.priorities.size > 0) q.priorities = sorted(input.filters.priorities as ReadonlySet<IssuePriority>);
  if (input.filters.labels.size > 0) q.labels = sorted(input.filters.labels);
  return q;
}

/** Badge query: open issues in the thread's scope (one count request, no rows). */
export function openIssueCountQuery(threadId: string, thread: Thread | undefined, isBot: boolean): IssuePanelQuery {
  return { ...issueScopeFor(threadId, thread, isBot), status: "open" };
}
