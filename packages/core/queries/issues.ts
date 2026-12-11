import {
  useMutation,
  useQuery,
  useQueryClient,
  type QueryKey,
  type UseQueryOptions,
} from "@tanstack/react-query";
import type {
  ImportGitHubIssuesInput,
  IssueCommentAuthor,
} from "../api/client";
import { useApi } from "../platform/context";
import type {
  BotFileContent,
  BotFilesResponse,
  BotPullRequestsResponse,
} from "../protocol/fleet";
import type {
  CreateIssueInput,
  CreateIssueLinkInput,
  GitHubIssueSummary,
  Issue,
  IssueComment,
  IssueDetail,
  IssueEvent,
  IssueEventsFilter,
  IssueLink,
  ListIssuesParams,
  UpdateIssueInput,
} from "../protocol/issues";
import { useThreadStreamStore } from "../stores/thread-stream-store";
import { queryKeys } from "./keys";

type QueryOptionOverrides<
  TData,
  TQueryKey extends QueryKey = QueryKey,
> = Omit<
  UseQueryOptions<TData, Error, TData, TQueryKey>,
  "queryKey" | "queryFn"
>;

function combineEnabled<TData, TQueryKey extends QueryKey>(
  required: boolean,
  userEnabled: QueryOptionOverrides<TData, TQueryKey>["enabled"],
): QueryOptionOverrides<TData, TQueryKey>["enabled"] {
  if (!required) {
    return false;
  }
  if (typeof userEnabled === "function") {
    return (query) => required && userEnabled(query);
  }
  return userEnabled ?? true;
}

// ==================== Issues ====================

export function useIssues(
  params?: ListIssuesParams,
  options?: QueryOptionOverrides<
    Issue[],
    ReturnType<typeof queryKeys.issues.list>
  >,
) {
  const api = useApi();
  return useQuery({
    ...options,
    queryKey: queryKeys.issues.list(params),
    queryFn: ({ signal }) => api.listIssues(params, signal),
  });
}

export function useIssue(
  idOrCode: string | null | undefined,
  options?: QueryOptionOverrides<
    IssueDetail,
    ReturnType<typeof queryKeys.issues.detail>
  >,
) {
  const api = useApi();
  return useQuery({
    ...options,
    queryKey: queryKeys.issues.detail(idOrCode ?? ""),
    queryFn: ({ signal }) => api.getIssue(idOrCode!, signal),
    enabled: combineEnabled(Boolean(idOrCode), options?.enabled),
  });
}

export function useIssueEvents(
  idOrCode: string | null | undefined,
  filter: IssueEventsFilter = "all",
  options?: QueryOptionOverrides<
    IssueEvent[],
    ReturnType<typeof queryKeys.issues.events>
  >,
) {
  const api = useApi();
  return useQuery({
    ...options,
    queryKey: queryKeys.issues.events(idOrCode ?? "", filter),
    queryFn: ({ signal }) => api.listIssueEvents(idOrCode!, filter, signal),
    enabled: combineEnabled(Boolean(idOrCode), options?.enabled),
  });
}

export function useCreateIssue() {
  const api = useApi();
  const queryClient = useQueryClient();
  return useMutation<Issue, Error, CreateIssueInput>({
    mutationFn: (input) => api.createIssue(input),
    onSuccess: () => {
      void queryClient.invalidateQueries({ queryKey: queryKeys.issues.all });
    },
  });
}

export function useUpdateIssue() {
  const api = useApi();
  const queryClient = useQueryClient();
  return useMutation<Issue, Error, { id: string; patch: UpdateIssueInput }>({
    mutationFn: ({ id, patch }) => api.updateIssue(id, patch),
    onSuccess: (updated, { id }) => {
      queryClient.setQueriesData<IssueDetail>(
        { queryKey: ["issues", "detail"] },
        (prev) => {
          if (!prev) return prev;
          const matchesMain =
            prev.issue.id === updated.id ||
            prev.issue.id === id ||
            prev.issue.code === updated.code ||
            prev.issue.code === id;
          const hasSub = prev.subIssues.some((sub) => sub.id === updated.id);
          if (!matchesMain && !hasSub) return prev;
          return {
            ...prev,
            issue: matchesMain ? { ...prev.issue, ...updated } : prev.issue,
            subIssues: hasSub
              ? prev.subIssues.map((sub) =>
                  sub.id === updated.id ? { ...sub, ...updated } : sub,
                )
              : prev.subIssues,
          };
        },
      );
      queryClient.setQueriesData<Issue[]>(
        { queryKey: ["issues", "list"] },
        (prev) =>
          Array.isArray(prev)
            ? prev.map((item) =>
                item.id === updated.id ? { ...item, ...updated } : item,
              )
            : prev,
      );
      void queryClient.invalidateQueries({ queryKey: queryKeys.issues.all });
    },
  });
}

export function useDeleteIssue() {
  const api = useApi();
  const queryClient = useQueryClient();
  return useMutation<void, Error, string>({
    mutationFn: (idOrCode) => api.deleteIssue(idOrCode),
    onSuccess: (_data, idOrCode) => {
      queryClient.removeQueries({
        queryKey: queryKeys.issues.detail(idOrCode),
      });
      for (const [key, data] of queryClient.getQueriesData<IssueDetail>({
        queryKey: ["issues", "detail"],
      })) {
        if (!data) continue;
        if (data.issue.id === idOrCode || data.issue.code === idOrCode) {
          queryClient.removeQueries({ queryKey: key, exact: true });
        } else if (
          data.subIssues.some(
            (sub) => sub.id === idOrCode || sub.code === idOrCode,
          )
        ) {
          queryClient.setQueryData<IssueDetail>(key, (prev) =>
            prev
              ? {
                  ...prev,
                  subIssues: prev.subIssues.filter(
                    (sub) => sub.id !== idOrCode && sub.code !== idOrCode,
                  ),
                }
              : prev,
          );
        }
      }
      queryClient.setQueriesData<Issue[]>(
        { queryKey: ["issues", "list"] },
        (prev) =>
          Array.isArray(prev)
            ? prev.filter(
                (item) => item.id !== idOrCode && item.code !== idOrCode,
              )
            : prev,
      );
      void queryClient.invalidateQueries({ queryKey: queryKeys.issues.all });
    },
  });
}

export function useAddIssueLink() {
  const api = useApi();
  const queryClient = useQueryClient();
  return useMutation<
    IssueLink,
    Error,
    { issueId: string; input: CreateIssueLinkInput }
  >({
    mutationFn: ({ issueId, input }) => api.addIssueLink(issueId, input),
    onSuccess: (link, { issueId }) => {
      queryClient.setQueriesData<IssueDetail>(
        { queryKey: ["issues", "detail"] },
        (prev) => {
          if (!prev) return prev;
          const matches =
            prev.issue.id === issueId ||
            prev.issue.code === issueId ||
            prev.issue.id === link.issueId;
          if (!matches) return prev;
          if (prev.links.some((existing) => existing.id === link.id)) {
            return prev;
          }
          return {
            ...prev,
            links: [...prev.links, link],
          };
        },
      );
      void queryClient.invalidateQueries({ queryKey: queryKeys.issues.all });
    },
  });
}

export function useRemoveIssueLink() {
  const api = useApi();
  const queryClient = useQueryClient();
  return useMutation<void, Error, { issueId: string; linkId: string }>({
    mutationFn: ({ issueId, linkId }) => api.removeIssueLink(issueId, linkId),
    onSuccess: (_data, { issueId, linkId }) => {
      queryClient.setQueriesData<IssueDetail>(
        { queryKey: ["issues", "detail"] },
        (prev) => {
          if (!prev) return prev;
          const matches =
            prev.issue.id === issueId ||
            prev.issue.code === issueId ||
            prev.links.some((existing) => existing.id === linkId);
          if (!matches) return prev;
          return {
            ...prev,
            links: prev.links.filter((existing) => existing.id !== linkId),
          };
        },
      );
      void queryClient.invalidateQueries({ queryKey: queryKeys.issues.all });
    },
  });
}

export function useAddIssueComment() {
  const api = useApi();
  const queryClient = useQueryClient();
  return useMutation<
    IssueComment,
    Error,
    { issueId: string; body: string; author?: IssueCommentAuthor }
  >({
    mutationFn: ({ issueId, body, author }) =>
      api.addIssueComment(issueId, body, author),
    onSuccess: (comment, { issueId }) => {
      queryClient.setQueriesData<IssueDetail>(
        { queryKey: ["issues", "detail"] },
        (prev) => {
          if (!prev) return prev;
          const matches =
            prev.issue.id === issueId ||
            prev.issue.code === issueId ||
            prev.issue.id === comment.issueId;
          if (!matches) return prev;
          if (prev.comments.some((existing) => existing.id === comment.id)) {
            return prev;
          }
          return {
            ...prev,
            comments: [...prev.comments, comment],
          };
        },
      );
      void queryClient.invalidateQueries({ queryKey: queryKeys.issues.all });
    },
  });
}

export function useProjectGitHubIssues(
  projectId: string | null | undefined,
  state?: string,
  options?: QueryOptionOverrides<
    GitHubIssueSummary[],
    ReturnType<typeof queryKeys.projects.githubIssues>
  >,
) {
  const api = useApi();
  return useQuery({
    staleTime: 60_000,
    retry: false,
    refetchOnWindowFocus: false,
    ...options,
    queryKey: queryKeys.projects.githubIssues(projectId ?? "", state),
    queryFn: ({ signal }) =>
      api.listProjectGitHubIssues(projectId!, state, signal),
    enabled: combineEnabled(Boolean(projectId), options?.enabled),
  });
}

export function useImportGitHubIssues() {
  const api = useApi();
  const queryClient = useQueryClient();
  return useMutation<Issue[], Error, ImportGitHubIssuesInput>({
    mutationFn: (input) => api.importGitHubIssues(input),
    onSuccess: () => {
      void queryClient.invalidateQueries({ queryKey: queryKeys.issues.all });
    },
  });
}

// ==================== Bot PRs, Files & Deletion ====================

export function useBotPRs(
  botId: string | null | undefined,
  options?: QueryOptionOverrides<
    BotPullRequestsResponse,
    ReturnType<typeof queryKeys.bots.prs>
  >,
) {
  const api = useApi();
  return useQuery({
    staleTime: 60_000,
    retry: false,
    refetchOnWindowFocus: false,
    ...options,
    queryKey: queryKeys.bots.prs(botId ?? ""),
    queryFn: ({ signal }) => api.getBotPRs(botId!, false, signal),
    enabled: combineEnabled(Boolean(botId), options?.enabled),
  });
}

export function useBotFiles(
  botId: string | null | undefined,
  options?: QueryOptionOverrides<
    BotFilesResponse,
    ReturnType<typeof queryKeys.bots.files>
  >,
) {
  const api = useApi();
  return useQuery({
    staleTime: 10_000,
    retry: false,
    ...options,
    queryKey: queryKeys.bots.files(botId ?? ""),
    queryFn: ({ signal }) => api.listBotFiles(botId!, signal),
    enabled: combineEnabled(Boolean(botId), options?.enabled),
  });
}

export function useBotFile(
  botId: string | null | undefined,
  path: string | null | undefined,
  options?: QueryOptionOverrides<
    BotFileContent,
    ReturnType<typeof queryKeys.bots.file>
  >,
) {
  const api = useApi();
  return useQuery({
    staleTime: 10_000,
    retry: false,
    ...options,
    queryKey: queryKeys.bots.file(botId ?? "", path ?? ""),
    queryFn: ({ signal }) => api.getBotFile(botId!, path!, signal),
    enabled: combineEnabled(Boolean(botId && path), options?.enabled),
  });
}

export function useSaveBotFile() {
  const api = useApi();
  const queryClient = useQueryClient();
  return useMutation<
    BotFileContent,
    Error,
    { botId: string; path: string; content: string; by?: string }
  >({
    mutationFn: ({ botId, path, content, by }) =>
      api.saveBotFile(botId, path, content, by),
    onSuccess: (data, { botId, path }) => {
      queryClient.setQueryData(queryKeys.bots.file(botId, path), data);
      void queryClient.invalidateQueries({
        queryKey: queryKeys.bots.files(botId),
      });
      if (path === "SOUL.md") {
        void queryClient.invalidateQueries({
          queryKey: queryKeys.bots.soul(botId),
        });
      } else if (path === "MEMORY.md" || path.startsWith("memory/")) {
        void queryClient.invalidateQueries({
          queryKey: queryKeys.bots.memory(botId),
        });
      }
    },
  });
}

export function useDeleteBot() {
  const api = useApi();
  const queryClient = useQueryClient();
  return useMutation<void, Error, string>({
    mutationFn: (botId) => api.deleteBot(botId),
    onSuccess: (_data, botId) => {
      useThreadStreamStore.getState().clearThread(botId);
      queryClient.removeQueries({ queryKey: queryKeys.threads.detail(botId) });
      queryClient.removeQueries({ queryKey: ["bots", botId] });
      void queryClient.invalidateQueries({ queryKey: queryKeys.captains.all });
      void queryClient.invalidateQueries({
        queryKey: queryKeys.fleet.summary(),
      });
      void queryClient.invalidateQueries({ queryKey: queryKeys.threads.all });
      void queryClient.invalidateQueries({ queryKey: queryKeys.issues.all });
    },
  });
}
