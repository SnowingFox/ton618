import type { Issue, IssueStatus, IssuePriority } from "@ton618/core";
import { isIssueClosed, issueNeedsYou } from "../workspace-panel/issue-model";

export const GLOBAL_ISSUE_STATUS_ORDER: readonly IssueStatus[] = [
  "needs_you",
  "in_progress",
  "in_review",
  "todo",
  "done",
  "cancelled",
];

export interface GlobalIssueFilters {
  statuses: Set<IssueStatus>;
  priorities: Set<IssuePriority>;
  labels: Set<string>;
}

export const EMPTY_FILTERS: GlobalIssueFilters = {
  statuses: new Set(),
  priorities: new Set(),
  labels: new Set(),
};

export function toggleIn<T>(set: Set<T>, value: T): Set<T> {
  const next = new Set(set);
  if (next.has(value)) next.delete(value);
  else next.add(value);
  return next;
}

export function activeFilterCount(f: GlobalIssueFilters): number {
  return f.statuses.size + f.priorities.size + f.labels.size;
}

export type GlobalIssuesScope =
  | "for_you"
  | "assigned"
  | "created"
  | "mentioned"
  | "all";

/** Filter global workspace issues by scope pill. */
export function filterIssuesByScope(
  issues: readonly Issue[],
  scope: GlobalIssuesScope,
  ownedWorkstreams: ReadonlySet<string> = new Set(),
  olderTrackers: readonly Issue[] = [],
): Issue[] {
  if (olderTrackers.length && (scope === "assigned" || scope === "created")) {
    const loaded = new Set(issues.map((issue) => issue.id));
    issues = [...issues, ...olderTrackers.filter((issue) => issue.workstreamId && !loaded.has(issue.id))];
  }
  switch (scope) {
    case "for_you":
      return issues.filter(
        (i) =>
          !isIssueClosed(i) &&
          (issueNeedsYou(i) ||
            i.status === "in_progress" ||
            i.status === "in_review"),
      );
    case "assigned":
      return issues.filter((i) => !isIssueClosed(i) && Boolean(i.assignedThreadId) &&
        (!i.workstreamId || ownedWorkstreams.has(i.workstreamId)));
    case "mentioned":
      return issues.filter((i) => {
        const desc = i.description ?? "";
        return /@[A-Za-z0-9_.-]+/.test(desc) || issueNeedsYou(i);
      });
    case "created":
      return issues.filter((i) => !i.workstreamId || ownedWorkstreams.has(i.workstreamId));
    case "all":
    default:
      return [...issues];
  }
}
