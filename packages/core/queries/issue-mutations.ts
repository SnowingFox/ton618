import { CancelledError, useQueryClient, type QueryClient } from "@tanstack/react-query";
import { useApi } from "../platform/context";
import type { CreateIssueInput, Issue, IssueDetail, ListIssuesParams, UpdateIssueInput } from "../protocol/issues";
import { getActiveWorkspaceId } from "../stores/workspace-store";
import { queryKeys } from "./keys";
import { refreshOutcomesLinkingIssue } from "./outcome-issue-links";
import { useWorkspaceMutation } from "./workspace-mutation";

function applyOptimisticIssuePatch(
  prev: Issue,
  patch: UpdateIssueInput,
): Issue {
  const next: Issue = { ...prev, updatedAt: new Date().toISOString() };
  if (patch.title !== undefined) next.title = patch.title;
  if (patch.description !== undefined) next.description = patch.description;
  if (patch.status !== undefined) {
    next.status = patch.status;
    next.needsYou = patch.status === "needs_you";
  }
  if (patch.priority !== undefined) next.priority = patch.priority;
  if (patch.parentIssueId !== undefined) {
    next.parentIssueId = patch.parentIssueId ?? undefined;
  }
  if (patch.assignedThreadId !== undefined) {
    next.assignedThreadId = patch.assignedThreadId ?? undefined;
  }
  if (patch.captainId !== undefined) {
    next.captainId = patch.captainId ?? undefined;
  }
  if (patch.labels !== undefined) next.labels = patch.labels;
  if (patch.dueAt !== undefined) next.dueAt = patch.dueAt ?? undefined;
  return next;
}

function listParamsMatchCreatedIssue(
  params: ListIssuesParams | undefined,
  created: Issue,
): boolean {
  if (!params) return true;
  if (params.captainId && created.captainId !== params.captainId) return false;
  if (params.projectId && created.projectId !== params.projectId) return false;
  if (params.parentIssueId && created.parentIssueId !== params.parentIssueId) {
    return false;
  }
  if (params.rootOnly && created.parentIssueId) return false;
  if (params.status && params.status !== "open" && created.status !== params.status) {
    return false;
  }
  if (params.status === "open" && (created.status === "done" || created.status === "cancelled")) {
    return false;
  }
  if (params.threadId && created.assignedThreadId !== params.threadId) return false;
  if (params.assignee && created.assignedThreadId !== params.assignee) return false;
  // These filters require server-side context.
  if (params.ownedWorkstreams || params.mentions || params.q?.trim()) return false;
  return true;
}

function checkResponse(issue: Issue): Issue {
  const workspaceId = getActiveWorkspaceId();
  if (workspaceId && issue.workspaceId !== workspaceId) throw new CancelledError({ silent: true });
  return issue;
}

// Short codes are workspace-local. Details can be cached by either
// code or UUID, and the same issue can also be embedded in a parent's sub-issues.
function patchCachedIssue(
  client: QueryClient,
  id: string,
  workspaceId: string | undefined,
  apply: (prev: Issue) => Issue,
  assertCurrent: () => void,
) {
  const matches = (row: Issue) => row.id === id && row.workspaceId === workspaceId;
  const patch = (row: Issue) => matches(row) ? apply(row) : row;
  for (const [key, rows] of client.getQueriesData<Issue[]>({ queryKey: ["issues", "list"] })) {
    if (!Array.isArray(rows) || !rows.some(matches)) continue;
    assertCurrent();
    client.setQueryData(key, rows.map(patch));
  }
  for (const [key, detail] of client.getQueriesData<IssueDetail>({ queryKey: ["issues", "detail"] })) {
    if (!detail || detail.issue.workspaceId !== workspaceId) continue;
    if (!matches(detail.issue) && !detail.subIssues.some(matches)) continue;
    assertCurrent();
    client.setQueryData(key, { ...detail, issue: patch(detail.issue), subIssues: detail.subIssues.map(patch) });
  }
}

// Pass the same session guard through TanStack's mutation context so even a
// synchronous session switch from a cache subscriber stops the remaining writes.
type AssertCurrent = () => void;

export function useCreateIssue() {
  const api = useApi();
  const client = useQueryClient();
  return useWorkspaceMutation<Issue, Error, CreateIssueInput, AssertCurrent>({
    onMutate: (_, assertCurrent) => assertCurrent,
    mutationFn: async (input) => checkResponse(await api.createIssue(input)),
    onSuccess: (created, _, assertCurrent) => {
      for (const [key, prev] of client.getQueriesData<Issue[]>({ queryKey: ["issues", "list"] })) {
        if (!Array.isArray(prev) || !listParamsMatchCreatedIssue(key[2] as ListIssuesParams | undefined, created)) continue;
        if (prev.some((item) => item.id === created.id || item.workspaceId !== created.workspaceId)) continue;
        assertCurrent();
        client.setQueryData<Issue[]>(key, [created, ...prev]);
      }
      assertCurrent();
      void client.invalidateQueries({ queryKey: queryKeys.issues.all });
    },
  });
}

export function useUpdateIssue() {
  const api = useApi();
  const client = useQueryClient();
  return useWorkspaceMutation<Issue, Error, { id: string; patch: UpdateIssueInput }, AssertCurrent>({
    mutationFn: async ({ id, patch }) => checkResponse(await api.updateIssue(id, patch)),
    onMutate: async ({ id, patch }, assertCurrent) => {
      await client.cancelQueries({ queryKey: ["issues", "list"] });
      assertCurrent();
      await client.cancelQueries({ queryKey: ["issues", "detail"] });
      assertCurrent();
      patchCachedIssue(client, id, getActiveWorkspaceId() ?? undefined, (row) => applyOptimisticIssuePatch(row, patch), assertCurrent);
      return assertCurrent;
    },
    onError: (error) => {
      if (error instanceof CancelledError) return;
      // Refetch instead of restoring snapshots that could clobber concurrent edits.
      void client.invalidateQueries({ queryKey: queryKeys.issues.all });
    },
    onSuccess: (updated, _, assertCurrent) => {
      patchCachedIssue(client, updated.id, updated.workspaceId, (row) => ({
        ...row, ...updated, activeAsk: updated.activeAsk, needsYou: updated.needsYou,
      }), assertCurrent);
      assertCurrent();
      refreshOutcomesLinkingIssue(client, updated.id, updated);
      assertCurrent();
      void client.invalidateQueries({ queryKey: queryKeys.issues.all });
    },
  });
}
