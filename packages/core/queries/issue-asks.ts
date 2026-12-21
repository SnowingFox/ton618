import { useMutation, useQueryClient } from "@tanstack/react-query";
import { Ton618ApiError } from "../api/client-transport";
import { useApi } from "../platform/context";
import type {
  AnswerIssueAskInput,
  AskIssueInput,
  Issue,
  IssueDetail,
} from "../protocol/issues";
import { queryKeys } from "./keys";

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
  idOrCode: string,
): void {
  queryClient.setQueriesData<Issue[]>(
    { queryKey: ["issues", "list"] },
    (prev) =>
      Array.isArray(prev)
        ? prev.map((item) =>
            item.id === updated.id || item.id === idOrCode || item.code === idOrCode
              ? mergeUpdatedIssue(item, updated)
              : item,
          )
        : prev,
  );
  queryClient.setQueriesData<IssueDetail>(
    { queryKey: ["issues", "detail"] },
    (prev) => {
      if (!prev) return prev;
      const matchesMain =
        prev.issue.id === updated.id ||
        prev.issue.id === idOrCode ||
        prev.issue.code === updated.code ||
        prev.issue.code === idOrCode;
      const hasSub = prev.subIssues.some((sub) => sub.id === updated.id);
      if (!matchesMain && !hasSub) return prev;
      return {
        ...prev,
        issue: matchesMain ? mergeUpdatedIssue(prev.issue, updated) : prev.issue,
        subIssues: hasSub
          ? prev.subIssues.map((sub) =>
              sub.id === updated.id ? mergeUpdatedIssue(sub, updated) : sub,
            )
          : prev.subIssues,
      };
    },
  );
}

export function useAskIssue() {
  const api = useApi();
  const queryClient = useQueryClient();
  return useMutation<Issue, Error, { idOrCode: string; input: AskIssueInput }>({
    mutationFn: ({ idOrCode, input }) => api.askIssue(idOrCode, input),
    onSuccess: (updated, { idOrCode }) => {
      syncIssueInCaches(queryClient, updated, idOrCode);
      void queryClient.invalidateQueries({ queryKey: queryKeys.issues.all });
    },
  });
}

export function useAnswerIssueAsk() {
  const api = useApi();
  const queryClient = useQueryClient();
  return useMutation<Issue, Error, { idOrCode: string; input: AnswerIssueAskInput }>({
    mutationFn: ({ idOrCode, input }) => api.answerIssueAsk(idOrCode, input),
    onError: (error) => {
      if (error instanceof Ton618ApiError && error.status === 409) {
        // Refresh the list and every detail alias, without retrying against a replacement.
        void queryClient.invalidateQueries({ queryKey: queryKeys.issues.all });
      }
    },
    onSuccess: (updated, { idOrCode }) => {
      syncIssueInCaches(queryClient, updated, idOrCode);
      void queryClient.invalidateQueries({ queryKey: queryKeys.issues.all });
    },
  });
}
