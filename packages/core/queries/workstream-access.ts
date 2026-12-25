import type { QueryClient } from "@tanstack/react-query";
import type { Issue, IssueDetail, IssueGroups } from "../protocol/issues";
import { cancelPanelIssueRefresh, schedulePanelIssueRefresh } from "./issue-panel";
import type { WorkstreamCard } from "../protocol/workstreams";
import { queryKeys } from "./query-key-factory";
import { resetSharedRefs } from "./shared-refs";
import { markThreadAccessUncertain } from "./thread-access-change";
import { forgetThread } from "./thread-access-loss";

// An id-only sharing notification may mean the viewer was removed. A normal
// invalidation would leave stale details visible after the refetch returns 404.
// Reset affected queries immediately, including events keyed by code or UUID.
export function resetThreadIssueAccess(client: QueryClient, id: string): void {
  // What a message shows from this thread is access-scoped too (TON-428): read it again. An id-only
  // notice can't say more, so it never waits on a compare, and the thread's next snapshot reads it
  // again too, in case access was given back.
  markThreadAccessUncertain(client, id);
  resetSharedRefs(client, id);
  const streams = client.getQueryData<WorkstreamCard[]>(queryKeys.workstreams.all);
  const room = streams?.find((item) => item.id === id) ??
    client.getQueryData<WorkstreamCard>(queryKeys.workstreams.detail(id));
  const matches = (i: Issue) => i.workstreamId === id || i.captainId === id ||
    i.assignedThreadId === id || i.links?.some((l) => l.threadId === id);
  const linked = room ||
    client.getQueriesData<Issue[]>({ queryKey: ["issues", "list"] })
      .some(([, list]) => list?.some(matches)) ||
    client.getQueriesData<IssueGroups>({ queryKey: ["issues", "groups"] })
      .some(([, data]) => data?.groups?.some((g) => g.issues.some(matches))) ||
    client.getQueriesData<{ issues: Issue[] }>({ queryKey: ["issues", "flat"] })
      .some(([, data]) => data?.issues?.some(matches)) ||
    client.getQueriesData<IssueDetail>({ queryKey: ["issues", "detail"] })
      .some(([, detail]) => detail && (matches(detail.issue) || detail.subIssues?.some(matches)));
  // The thread itself goes whether or not an issue links it (TON-360). After the look above: the
  // workstream's card can be the only thing here that says which issue it tracks.
  forgetThread(client, id);
  if (!linked) {
    // Panel counts, partial windows and label options can depend on a thread no loaded row
    // names (TON-338): refresh them through the same debounced refetch as any issue event.
    schedulePanelIssueRefresh(client);
    return;
  }
  // Public parents can embed private children, counts and activity. Reset
  // issue caches together so a parent never retains a revoked reference. The reset refetches
  // the mounted panel now, so a queued panel refresh would only read it twice.
  cancelPanelIssueRefresh(client);
  void client.resetQueries({ queryKey: queryKeys.issues.all });
  void client.resetQueries({ queryKey: queryKeys.workstreams.all });
  void client.resetQueries({ queryKey: queryKeys.captains.all });
}
