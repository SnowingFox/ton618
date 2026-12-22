import { useQueryClient } from "@tanstack/react-query";
import { useRef } from "react";
import { Ton618ApiError } from "../api/client-transport";
import { useApi } from "../platform/context";
import { newId } from "../platform/new-id";
import type {
  AnswerIssueAskInput,
  AskIssueInput,
  Issue,
  IssueAnswerItem,
  IssueAnswerResult,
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

const LOST_REPLY_RETRY_MS = 800;

/** Answers or skips several questions in one request. Every item has its own result. */
export function useSubmitIssueAnswers() {
  const api = useApi();
  const queryClient = useQueryClient();
  /** The last submission without a reply: sending the same answers again is still that one. */
  const unanswered = useRef<{ id: string; answers: string } | null>(null);
  return useWorkspaceMutation<IssueAnswerResult[], Error, readonly IssueAnswerItem[]>({
    mutationFn: async (items, assertCurrent) => {
      const answers = JSON.stringify(items);
      const submissionId = unanswered.current?.answers === answers ? unanswered.current.id : newId();
      unanswered.current = { id: submissionId, answers };
      try {
        return await api.submitIssueAnswers(submissionId, items);
      } catch (error) {
        if (error instanceof Ton618ApiError && error.status < 500) throw error;
        // The reply got lost, maybe while the server still works on it. The same submission is safe
        // to repeat: it gets the first one's result.
        await new Promise((resolve) => setTimeout(resolve, LOST_REPLY_RETRY_MS));
        assertCurrent();
        return api.submitIssueAnswers(submissionId, items);
      }
    },
    onSuccess: (results) => {
      unanswered.current = null;
      for (const { issue } of results) if (issue) syncIssueInCaches(queryClient, issue);
      void queryClient.invalidateQueries({ queryKey: queryKeys.issues.all });
    },
    // The answers may have arrived even when the reply did not: show what is still open.
    onError: () => void queryClient.invalidateQueries({ queryKey: queryKeys.issues.all }),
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
