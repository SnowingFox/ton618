import * as React from "react";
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
  BotStackResponse,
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

export function usePrefetchIssue() {
  const api = useApi();
  const queryClient = useQueryClient();
  return React.useCallback(
    (idOrCode: string | null | undefined) => {
      const key = idOrCode?.trim();
      if (!key) return;
      void queryClient.prefetchQuery({
        queryKey: queryKeys.issues.detail(key),
        queryFn: ({ signal }) => api.getIssue(key, signal),
        staleTime: 15_000,
      });
    },
    [api, queryClient],
  );
}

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

export function useCreateIssue() {
  const api = useApi();
  const queryClient = useQueryClient();
  return useMutation<Issue, Error, CreateIssueInput>({
    mutationFn: (input) => api.createIssue(input),
    onSuccess: (created) => {
      for (const [key, prev] of queryClient.getQueriesData<Issue[]>({
        queryKey: ["issues", "list"],
      })) {
        if (!Array.isArray(prev)) continue;
        const params = key[2] as ListIssuesParams | undefined;
        if (!listParamsMatchCreatedIssue(params, created)) continue;
        if (prev.some((item) => item.id === created.id)) continue;
        queryClient.setQueryData<Issue[]>(key, [created, ...prev]);
      }
      void queryClient.invalidateQueries({ queryKey: queryKeys.issues.all });
    },
  });
}

export function useUpdateIssue() {
  const api = useApi();
  const queryClient = useQueryClient();
  return useMutation<Issue, Error, { id: string; patch: UpdateIssueInput }>({
    mutationFn: ({ id, patch }) => api.updateIssue(id, patch),
    onMutate: async ({ id, patch }) => {
      await queryClient.cancelQueries({ queryKey: ["issues", "list"] });
      await queryClient.cancelQueries({ queryKey: ["issues", "detail"] });

      queryClient.setQueriesData<Issue[]>(
        { queryKey: ["issues", "list"] },
        (prev) =>
          Array.isArray(prev)
            ? prev.map((item) =>
                item.id === id || item.code === id
                  ? applyOptimisticIssuePatch(item, patch)
                  : item,
              )
            : prev,
      );
      queryClient.setQueriesData<IssueDetail>(
        { queryKey: ["issues", "detail"] },
        (prev) => {
          if (!prev) return prev;
          const matchesMain = prev.issue.id === id || prev.issue.code === id;
          const hasSub = prev.subIssues.some(
            (sub) => sub.id === id || sub.code === id,
          );
          if (!matchesMain && !hasSub) return prev;
          return {
            ...prev,
            issue: matchesMain
              ? applyOptimisticIssuePatch(prev.issue, patch)
              : prev.issue,
            subIssues: hasSub
              ? prev.subIssues.map((sub) =>
                  sub.id === id || sub.code === id
                    ? applyOptimisticIssuePatch(sub, patch)
                    : sub,
                )
              : prev.subIssues,
          };
        },
      );
    },
    onError: () => {
      // Refetch cleanly instead of restoring whole-cache snapshots that could clobber concurrent mutations.
      void queryClient.invalidateQueries({ queryKey: queryKeys.issues.all });
    },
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
            issue: matchesMain ? { ...prev.issue, ...updated, activeAsk: updated.activeAsk, needsYou: updated.needsYou } : prev.issue,
            subIssues: hasSub
              ? prev.subIssues.map((sub) =>
                  sub.id === updated.id ? { ...sub, ...updated, activeAsk: updated.activeAsk, needsYou: updated.needsYou } : sub,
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
                item.id === updated.id ? { ...item, ...updated, activeAsk: updated.activeAsk, needsYou: updated.needsYou } : item,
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
    { issueId: string; body: string; author?: IssueCommentAuthor },
    {
      optimisticId: string;
      optimisticEventId: string;
      matchedIssueKeys: Set<string>;
    }
  >({
    mutationFn: ({ issueId, body, author }) =>
      api.addIssueComment(issueId, body, author),
    onMutate: async ({ issueId, body, author }) => {
      await queryClient.cancelQueries({ queryKey: ["issues", "detail"] });
      await queryClient.cancelQueries({ queryKey: ["issues", "events"] });
      const optimisticId = `optimistic-comment-${Date.now()}-${Math.random().toString(36).slice(2, 7)}`;
      const optimisticEventId = `optimistic-ev-${optimisticId}`;
      const now = new Date().toISOString();
      const matchedIssueKeys = new Set<string>([issueId]);

      const optimisticComment: IssueComment = {
        id: optimisticId,
        issueId,
        authorKind: author?.kind ?? "user",
        authorId: author?.id,
        authorName: author?.name ?? "You",
        body,
        createdAt: now,
        updatedAt: now,
      };
      const optimisticEvent: IssueEvent = {
        id: optimisticEventId,
        issueId,
        kind: "commented",
        actorKind: (author?.kind as IssueEvent["actorKind"]) ?? "user",
        actorId: author?.id,
        actorName: author?.name ?? "You",
        data: { body },
        commentId: optimisticId,
        createdAt: now,
      };

      queryClient.setQueriesData<IssueDetail>(
        { queryKey: ["issues", "detail"] },
        (prev) => {
          if (!prev) return prev;
          const matches =
            prev.issue.id === issueId || prev.issue.code === issueId;
          if (!matches) return prev;
          matchedIssueKeys.add(prev.issue.id);
          if (prev.issue.code) matchedIssueKeys.add(prev.issue.code);
          return {
            ...prev,
            comments: [...prev.comments, optimisticComment],
            events: prev.events
              ? [...prev.events, optimisticEvent]
              : [optimisticEvent],
          };
        },
      );
      for (const [key, prev] of queryClient.getQueriesData<IssueEvent[]>({
        queryKey: ["issues", "events"],
      })) {
        if (!Array.isArray(prev)) continue;
        const keyIssue = typeof key[2] === "string" ? key[2] : "";
        if (!keyIssue || !matchedIssueKeys.has(keyIssue)) continue;
        queryClient.setQueryData<IssueEvent[]>(key, [...prev, optimisticEvent]);
      }
      return { optimisticId, optimisticEventId, matchedIssueKeys };
    },
    onError: (_err, { issueId }, ctx) => {
      if (!ctx) return;
      queryClient.setQueriesData<IssueDetail>(
        { queryKey: ["issues", "detail"] },
        (prev) => {
          if (!prev) return prev;
          if (
            prev.issue.id !== issueId &&
            prev.issue.code !== issueId &&
            !ctx.matchedIssueKeys.has(prev.issue.id)
          ) {
            return prev;
          }
          return {
            ...prev,
            comments: prev.comments.filter((c) => c.id !== ctx.optimisticId),
            events: prev.events?.filter((e) => e.id !== ctx.optimisticEventId),
          };
        },
      );
      for (const [key, prev] of queryClient.getQueriesData<IssueEvent[]>({
        queryKey: ["issues", "events"],
      })) {
        if (!Array.isArray(prev)) continue;
        const keyIssue = typeof key[2] === "string" ? key[2] : "";
        if (!keyIssue || !ctx.matchedIssueKeys.has(keyIssue)) continue;
        queryClient.setQueryData<IssueEvent[]>(
          key,
          prev.filter((e) => e.id !== ctx.optimisticEventId),
        );
      }
    },
    onSuccess: (comment, { issueId }, ctx) => {
      const targetKeys = new Set<string>(ctx?.matchedIssueKeys ?? [issueId]);
      targetKeys.add(issueId);
      if (comment.issueId) targetKeys.add(comment.issueId);
      const realEvent: IssueEvent = {
        id: `comment-ev-${comment.id}`,
        issueId: comment.issueId,
        kind: "commented",
        actorKind: (comment.authorKind as IssueEvent["actorKind"]) ?? "user",
        actorId: comment.authorId,
        actorName: comment.authorName,
        data: { body: comment.body },
        commentId: comment.id,
        createdAt: comment.createdAt,
      };
      queryClient.setQueriesData<IssueDetail>(
        { queryKey: ["issues", "detail"] },
        (prev) => {
          if (!prev) return prev;
          const matches =
            prev.issue.id === issueId ||
            prev.issue.code === issueId ||
            prev.issue.id === comment.issueId;
          if (!matches) return prev;
          const withoutOptimistic = ctx
            ? prev.comments.filter((c) => c.id !== ctx.optimisticId)
            : prev.comments;
          const nextComments = withoutOptimistic.some(
            (existing) => existing.id === comment.id,
          )
            ? withoutOptimistic
            : [...withoutOptimistic, comment];
          const filteredEvents = ctx && prev.events
            ? prev.events.filter((e) => e.id !== ctx.optimisticEventId)
            : prev.events;
          const nextEvents = filteredEvents
            ? filteredEvents.some((e) => e.commentId === comment.id)
              ? filteredEvents
              : [...filteredEvents, realEvent]
            : filteredEvents;
          return {
            ...prev,
            comments: nextComments,
            events: nextEvents,
          };
        },
      );
      if (ctx) {
        for (const [key, prev] of queryClient.getQueriesData<IssueEvent[]>({
          queryKey: ["issues", "events"],
        })) {
          if (!Array.isArray(prev)) continue;
          const keyIssue = typeof key[2] === "string" ? key[2] : "";
          if (!keyIssue || !targetKeys.has(keyIssue)) continue;
          const stripped = prev.filter((e) => e.id !== ctx.optimisticEventId);
          queryClient.setQueryData<IssueEvent[]>(
            key,
            stripped.some((e) => e.commentId === comment.id)
              ? stripped
              : [...stripped, realEvent],
          );
        }
      }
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

/** Stacked-diff layers of a bot's crew (git metadata on the crew's checkouts). */
export function useBotStack(
  botId: string | null | undefined,
  options?: QueryOptionOverrides<
    BotStackResponse,
    ReturnType<typeof queryKeys.bots.stack>
  >,
) {
  const api = useApi();
  return useQuery({
    staleTime: 15_000,
    refetchInterval: 30_000,
    retry: false,
    refetchOnWindowFocus: false,
    ...options,
    queryKey: queryKeys.bots.stack(botId ?? ""),
    queryFn: ({ signal }) => api.getBotStack(botId!, signal),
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
