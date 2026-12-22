import { useQueryClient } from "@tanstack/react-query";
import { Ton618ApiError } from "../api/client-transport";
import { useApi } from "../platform/context";
import type {
  AnswerIssueAskInput,
  AskIssueInput,
  Issue,
  IssueDetail,
} from "../protocol/issues";
import { queryKeys } from "./keys";
import { refreshOutcomesLinkingIssue } from "./outcome-issue-links";
import { useWorkspaceMutation } from "./workspace-mutation";

function mergeUpdatedIssue(prev: Issue, updated: Issue): Issue {
  return {
    ...prev,
    ...updated,
    activeAsk: updated.activeAsk,
    needsYou: updated.needsYou,
  };
}

function syncIssueInCaches(
  queryClient: ReturnType<typeof useQueryClient>,
  updated: Issue,
): void {
  // A short code can refer to different issues. Validate the record even for code-keyed queries.
  const matches = (issue: Issue) => issue.id === updated.id && issue.workspaceId === updated.workspaceId;
  const merge = (issue: Issue) => matches(issue) ? mergeUpdatedIssue(issue, updated) : issue;
  queryClient.setQueriesData<Issue[]>(
    { queryKey: ["issues", "list"] },
    (prev) => Array.isArray(prev) && prev.some(matches) ? prev.map(merge) : prev,
  );
  queryClient.setQueriesData<IssueDetail>(
    { queryKey: ["issues", "detail"] },
    (prev) => {
      if (!prev) return prev;
      if (!matches(prev.issue) && !prev.subIssues.some(matches)) return prev;
      return { ...prev, issue: merge(prev.issue), subIssues: prev.subIssues.map(merge) };
    },
  );
  refreshOutcomesLinkingIssue(queryClient, updated.id, updated);
}

export function useAskIssue() {
  const api = useApi();
  const queryClient = useQueryClient();
  return useWorkspaceMutation<Issue, Error, { idOrCode: string; input: AskIssueInput }>({
    mutationFn: ({ idOrCode, input }) => api.askIssue(idOrCode, input),
    onSuccess: (updated) => {
      syncIssueInCaches(queryClient, updated);
      void queryClient.invalidateQueries({ queryKey: queryKeys.issues.all });
    },
  });
}

export function useAnswerIssueAsk() {
  const api = useApi();
  const queryClient = useQueryClient();
  return useWorkspaceMutation<Issue, Error, { idOrCode: string; input: AnswerIssueAskInput }>({
    mutationFn: ({ idOrCode, input }) => api.answerIssueAsk(idOrCode, input),
    onError: (error) => {
      if (error instanceof Ton618ApiError && error.status === 409) {
        // Refresh the list and every detail alias, without retrying against a replacement.
        void queryClient.invalidateQueries({ queryKey: queryKeys.issues.all });
      }
    },
    onSuccess: (updated) => {
      syncIssueInCaches(queryClient, updated);
      void queryClient.invalidateQueries({ queryKey: queryKeys.issues.all });
    },
  });
}
