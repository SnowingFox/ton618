import type { QueryClient } from "@tanstack/react-query";
import type { WorkspaceEvent } from "../protocol/events";
import type { Flow, FlowDetail, ListFlowsParams } from "../protocol/flows";
import type { Issue, IssueDetail, IssuePanelQuery, ListIssuesParams } from "../protocol/issues";
import type { Outcome } from "../protocol/outcomes";
import { patchIssueInGroups, removeIssueFromGroups } from "./issue-panel";
import { queryKeys } from "./query-key-factory";

/**
 * Refetch issue queries after an issue event (TON-338). Lists and details refetch as before.
 * Panel queries refetch only when their scope can contain the issue: counts (one cheap SQL
 * statement) always, group windows only when `groups` (a row moved group, or the issue isn't
 * loaded yet). A window refetch is one request sized to the rows the reader revealed.
 */
function invalidateIssueQueries(
  queryClient: QueryClient,
  issue: Issue | undefined,
  { groups = true }: { groups?: boolean } = {},
): void {
  void queryClient.invalidateQueries({
    queryKey: queryKeys.issues.all,
    predicate: (q) => {
      const kind = q.queryKey[1];
      if (kind !== "counts" && kind !== "groups" && kind !== "flat") return true;
      if (kind !== "counts" && !groups) return false;
      return panelScopeMayContain(q.queryKey[2] as IssuePanelQuery | undefined, issue);
    },
  });
}

function panelScopeMayContain(query: IssuePanelQuery | undefined, issue: Issue | undefined): boolean {
  if (!query || !issue) return true;
  if (query.captainId && issue.captainId !== query.captainId) return false;
  if (query.projectId && issue.projectId !== query.projectId) return false;
  return true;
}

function issueMatchesListParams(
  issue: Issue,
  params: ListIssuesParams | undefined,
): boolean {
  if (!params) return true;
  if (params.projectId && issue.projectId !== params.projectId) return false;
  if (params.captainId && issue.captainId !== params.captainId) return false;
  if (params.parentIssueId && issue.parentIssueId !== params.parentIssueId) {
    return false;
  }
  if (params.rootOnly && issue.parentIssueId) return false;
  if (params.status) {
    if (params.status === "open") {
      if (issue.status === "done" || issue.status === "cancelled") {
        return false;
      }
    } else if (issue.status !== params.status) {
      return false;
    }
  }
  if (params.threadId) {
    const linked =
      issue.assignedThreadId === params.threadId ||
      (issue.links ?? []).some((link) => link.threadId === params.threadId);
    if (!linked) return false;
  }
  if (params.q) {
    const needle = params.q.trim().toLowerCase();
    if (needle) {
      const hay = `${issue.code} ${issue.title} ${issue.description ?? ""}`.toLowerCase();
      if (!hay.includes(needle)) return false;
    }
  }
  return true;
}

function flowMatchesListParams(flow: Flow, params: ListFlowsParams | undefined): boolean {
  if (!params) return true;
  if (params.captainId && params.captainId !== flow.captainId) return false;
  switch (params.state) {
    case undefined:
    case "all":
      break;
    case "finished":
      if (flow.state === "active") return false;
      break;
    default:
      if (flow.state !== params.state) return false;
  }
  if (params.threadId && !flow.steps.some((st) => st.thread?.id === params.threadId)) return false;
  return true;
}

/**
 * A linked thread or issue moved: refetch the cached flows that show it, so derived step status
 * (crew running → idle, issue → in review) follows without a dedicated flow event. A thread shows
 * on a step as its crew thread or as its issue's assignee. Skips the refetch when the cached step
 * already shows the same thread status (streaming deltas).
 */
export function invalidateFlowsShowing(
  queryClient: QueryClient,
  ref: { threadId?: string; threadStatus?: string; issueId?: string; issueStatus?: string },
): void {
  let stale = false;
  const check = (flow: Flow) => {
    for (const st of flow.steps) {
      if (ref.threadId) {
        for (const th of [st.thread, st.issue?.assignee]) {
          if (th?.id === ref.threadId && (!ref.threadStatus || th.status !== ref.threadStatus)) stale = true;
        }
      }
      if (ref.issueId && st.issue?.id === ref.issueId) {
        if (!ref.issueStatus || st.issue.status !== ref.issueStatus) stale = true;
      }
    }
  };
  for (const [, data] of queryClient.getQueriesData<Flow[]>({ queryKey: ["flows", "list"] })) {
    if (Array.isArray(data)) data.forEach(check);
  }
  for (const [, data] of queryClient.getQueriesData<FlowDetail>({ queryKey: ["flows", "detail"] })) {
    if (data?.flow) check(data.flow);
  }
  if (stale) void queryClient.invalidateQueries({ queryKey: queryKeys.flows.all });
}

export function applyWorkWorkspaceEvent(
  queryClient: QueryClient,
  event: WorkspaceEvent,
): boolean {
  if ((event.type === "issue.created" || event.type === "issue.updated") &&
      (event.issue?.workstreamId || event.issue?.parentIssueId)) {
    void queryClient.invalidateQueries({ queryKey: queryKeys.workstreams.all });
  }
  switch (event.type) {
    case "issue.created": {
      if (event.issue) {
        const created = event.issue;
        for (const [key] of queryClient.getQueriesData<Issue[]>({
          queryKey: ["issues", "list"],
        })) {
          const params = key[2] as ListIssuesParams | undefined;
          if (!issueMatchesListParams(created, params)) continue;
          queryClient.setQueryData<Issue[]>(key, (prev) => {
            if (!Array.isArray(prev)) return prev;
            if (prev.some((item) => item.id === created.id)) return prev;
            return [created, ...prev];
          });
        }
        if (created.parentIssueId) {
          queryClient.setQueriesData<IssueDetail>(
            { queryKey: ["issues", "detail"] },
            (prev) => {
              if (!prev || prev.issue.id !== created.parentIssueId) return prev;
              if (prev.subIssues.some((sub) => sub.id === created.id)) {
                return prev;
              }
              return {
                ...prev,
                subIssues: [...prev.subIssues, created],
              };
            },
          );
        }
      }
      invalidateIssueQueries(queryClient, event.issue);
      return true;
    }

    case "issue.updated": {
      if (event.issue) {
        const updated = event.issue;
        const targetId = event.issueId ?? updated.id;
        queryClient.setQueriesData<Issue[]>(
          { queryKey: ["issues", "list"] },
          (prev) => {
            if (!Array.isArray(prev)) return prev;
            return prev.map((item) =>
              item.id === targetId ? { ...item, ...updated, activeAsk: updated.activeAsk, needsYou: updated.needsYou } : item,
            );
          },
        );
        queryClient.setQueriesData<IssueDetail>(
          { queryKey: ["issues", "detail"] },
          (prev) => {
            if (!prev) return prev;
            const matchesMain =
              prev.issue.id === targetId ||
              Boolean(updated.code && prev.issue.code === updated.code);
            const hasSub = prev.subIssues.some((sub) => sub.id === targetId);
            if (!matchesMain && !hasSub) return prev;
            return {
              ...prev,
              issue: matchesMain ? { ...prev.issue, ...updated, activeAsk: updated.activeAsk, needsYou: updated.needsYou } : prev.issue,
              subIssues: hasSub
                ? prev.subIssues.map((sub) =>
                    sub.id === targetId ? { ...sub, ...updated, activeAsk: updated.activeAsk, needsYou: updated.needsYou } : sub,
                  )
                : prev.subIssues,
            };
          },
        );
      }
      // Panel windows: patch the row in place; re-read windows only when it moved group or isn't loaded.
      const placed = event.issue ? patchIssueInGroups(queryClient, { ...event.issue, id: event.issueId ?? event.issue.id }) : "absent";
      invalidateIssueQueries(queryClient, event.issue, { groups: placed !== "same" });
      invalidateFlowsShowing(queryClient, { issueId: event.issueId ?? event.issue?.id });
      return true;
    }

    case "issue.deleted": {
      const targetId = event.issueId ?? event.issue?.id;
      const targetCode = event.issue?.code;
      if (targetId) {
        queryClient.removeQueries({
          queryKey: queryKeys.issues.detail(targetId),
        });
      }
      if (targetCode) {
        queryClient.removeQueries({
          queryKey: queryKeys.issues.detail(targetCode),
        });
      }
      if (targetId || targetCode) {
        for (const [key, data] of queryClient.getQueriesData<IssueDetail>({
          queryKey: ["issues", "detail"],
        })) {
          if (!data) continue;
          if (
            (targetId && data.issue.id === targetId) ||
            (targetCode && data.issue.code === targetCode)
          ) {
            queryClient.removeQueries({ queryKey: key, exact: true });
          } else if (
            targetId &&
            data.subIssues.some((sub) => sub.id === targetId)
          ) {
            queryClient.setQueryData<IssueDetail>(key, (prev) =>
              prev
                ? {
                    ...prev,
                    subIssues: prev.subIssues.filter(
                      (sub) => sub.id !== targetId,
                    ),
                  }
                : prev,
            );
          }
        }
        queryClient.setQueriesData<Issue[]>(
          { queryKey: ["issues", "list"] },
          (prev) => {
            if (!Array.isArray(prev)) return prev;
            return prev.filter(
              (item) =>
                (!targetId || item.id !== targetId) &&
                (!targetCode || item.code !== targetCode),
            );
          },
        );
        removeIssueFromGroups(queryClient, targetId, targetCode);
      }
      invalidateIssueQueries(queryClient, event.issue, { groups: false });
      return true;
    }

    case "flow.created":
    case "flow.updated": {
      if (event.flow) {
        const flow = event.flow;
        for (const [key] of queryClient.getQueriesData<Flow[]>({ queryKey: ["flows", "list"] })) {
          const params = key[2] as ListFlowsParams | undefined;
          queryClient.setQueryData<Flow[]>(key, (prev) => {
            if (!Array.isArray(prev)) return prev;
            const matches = flowMatchesListParams(flow, params);
            const idx = prev.findIndex((item) => item.id === flow.id);
            if (idx === -1) return matches ? [flow, ...prev] : prev;
            if (!matches) return prev.filter((item) => item.id !== flow.id);
            const copy = [...prev];
            copy[idx] = flow;
            return copy;
          });
        }
        queryClient.setQueriesData<FlowDetail>({ queryKey: ["flows", "detail"] }, (prev) =>
          prev && prev.flow.id === flow.id ? { ...prev, flow } : prev,
        );
      }
      // Details carry the event timeline, which the event does not include.
      void queryClient.invalidateQueries({ queryKey: ["flows", "detail"] });
      if (!event.flow) void queryClient.invalidateQueries({ queryKey: queryKeys.flows.all });
      return true;
    }

    case "flow.deleted": {
      const id = event.flowId ?? event.flow?.id;
      if (id) {
        queryClient.setQueriesData<Flow[]>({ queryKey: ["flows", "list"] }, (prev) =>
          Array.isArray(prev) ? prev.filter((item) => item.id !== id) : prev,
        );
      }
      void queryClient.invalidateQueries({ queryKey: queryKeys.flows.all });
      return true;
    }

    case "automation.created":
    case "automation.updated":
    case "automation.deleted":
    case "automation.run": {
      // Lists carry usage and the last run, details the run history: refetch both.
      void queryClient.invalidateQueries({ queryKey: queryKeys.automations.all });
      return true;
    }

    case "wakeup.changed": {
      void queryClient.invalidateQueries({ queryKey: queryKeys.wakeups.all });
      return true;
    }

    case "outcome.created":
    case "outcome.updated":
    case "outcome.deleted": {
      // Patch the cards in place (no flash), then refetch: lists filter by status and starter,
      // and details carry readings and the event timeline the event does not include.
      const outcome = event.outcome;
      void queryClient.invalidateQueries({ queryKey: queryKeys.workstreams.all });
      if (outcome && event.type !== "outcome.deleted") {
        queryClient.setQueriesData<Outcome[]>({ queryKey: ["outcomes", "list"] }, (prev) =>
          Array.isArray(prev) ? prev.map((item) => (item.id === outcome.id ? outcome : item)) : prev,
        );
      }
      void queryClient.invalidateQueries({ queryKey: queryKeys.outcomes.all });
      return true;
    }

    default:
      return false;
  }
}
