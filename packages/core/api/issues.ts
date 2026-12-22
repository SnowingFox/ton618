import type {
  AnswerIssueAskInput,
  IssueAnswerItem,
  IssueAnswerResult,
  AskIssueInput,
  CreateIssueInput,
  CreateIssueLinkInput,
  Issue,
  IssueComment,
  IssueDetail,
  IssueEvent,
  IssueEventsFilter,
  IssueCounts,
  IssueGroupPage,
  IssueGroups,
  IssueLink,
  IssuePanelQuery,
  IssueStatus,
  ListIssuesParams,
  UpdateIssueInput,
} from "../protocol/issues";

export type IssueRequestFn = <T>(
  path: string,
  options?: {
    method?: "GET" | "HEAD" | "POST" | "PUT" | "PATCH" | "DELETE";
    body?: unknown;
    query?: Record<string, string | number | boolean | undefined>;
    signal?: AbortSignal;
  },
) => Promise<T>;

export interface IssueCommentAuthorInput {
  kind?: string;
  id?: string;
  name?: string;
}

const enc = (segment: string): string => encodeURIComponent(segment);
const asArr = <T>(data: unknown): T[] => (Array.isArray(data) ? (data as T[]) : []);

export async function listIssuesReq(
  req: IssueRequestFn,
  params?: ListIssuesParams,
  signal?: AbortSignal,
): Promise<Issue[]> {
  const data = await req<unknown>("/api/issues", {
    query: params ? { ...listIssuesQuery(params), limit: params.limit } : undefined,
    signal,
  });
  return asArr<Issue>(data);
}

function listIssuesQuery(params: Omit<ListIssuesParams, "limit">) {
  return {
    projectId: params.projectId,
    captainId: params.captainId,
    status: params.status,
    answerable: params.answerable,
    parentIssueId: params.parentIssueId,
    rootOnly: params.rootOnly,
    ownedWorkstreams: params.ownedWorkstreams,
    threadId: params.threadId,
    assignee: params.assignee,
    mentions: params.mentions,
    q: params.q,
  };
}

/** Rows per status group the panel shows first and adds per "Show more" (TON-338). */
export const ISSUE_GROUP_PAGE_SIZE = 30;

function panelQuery(q: IssuePanelQuery) {
  const csv = (list?: readonly string[]) => (list && list.length > 0 ? list.join(",") : undefined);
  return {
    projectId: q.projectId,
    captainId: q.captainId,
    threadId: q.threadId,
    assignee: q.assignee,
    mentions: q.mentions,
    roots: q.rootOnly || undefined,
    status: q.status,
    search: q.search?.trim() || undefined,
    groups: csv(q.groups),
    priorities: csv(q.priorities),
    labels: csv(q.labels),
  };
}

/** Issues per status group for a panel query (one request, one SQL statement per answer). */
export async function issueCountsReq(
  req: IssueRequestFn,
  q: IssuePanelQuery,
  signal?: AbortSignal,
  opts: { labels?: boolean } = {},
): Promise<IssueCounts> {
  const data = await req<IssueCounts>("/api/issues/counts", {
    query: { ...panelQuery(q), facets: opts.labels ? "labels" : undefined },
    signal,
  });
  return { total: data?.total ?? 0, groups: asArr(data?.groups), ...(opts.labels ? { labels: asArr<string>(data?.labels) } : {}) };
}

/**
 * The panel Issues tab in one request: each status group's count and first rows. `windows`
 * overrides the row count per group (a group the reader expanded keeps its rows on refresh).
 */
export async function issueGroupsReq(
  req: IssueRequestFn,
  q: IssuePanelQuery,
  opts: { limit?: number; windows?: Partial<Record<IssueStatus, number>>; signal?: AbortSignal } = {},
): Promise<IssueGroups> {
  const windows = Object.entries(opts.windows ?? {})
    .filter(([, n]) => typeof n === "number")
    .map(([st, n]) => `${st}:${n}`)
    .join(",");
  const data = await req<IssueGroups>("/api/issues/groups", {
    query: { ...panelQuery(q), limit: opts.limit ?? ISSUE_GROUP_PAGE_SIZE, windows: windows || undefined },
    signal: opts.signal,
  });
  return { total: data?.total ?? 0, groups: asArr(data?.groups), labels: asArr(data?.labels) };
}

/**
 * A page of one status group, or of the whole (ungrouped) list. `after` is the cursor of the last
 * row already shown ("Show N more"); without it the page starts at the top.
 */
export async function issueGroupPageReq(
  req: IssueRequestFn,
  q: IssuePanelQuery,
  group: IssueStatus | undefined,
  after: string | undefined,
  { limit = ISSUE_GROUP_PAGE_SIZE, signal }: { limit?: number; signal?: AbortSignal } = {},
): Promise<IssueGroupPage> {
  const data = await req<IssueGroupPage | Issue[]>("/api/issues", {
    query: { ...panelQuery(q), group, limit, after: after || undefined, paged: true },
    signal,
  });
  if (Array.isArray(data)) return { issues: data };
  return { issues: asArr(data?.issues), ...(data?.nextCursor ? { nextCursor: data.nextCursor } : {}) };
}

export async function listIssueEventsReq(
  req: IssueRequestFn,
  idOrCode: string,
  filter?: IssueEventsFilter,
  signal?: AbortSignal,
): Promise<IssueEvent[]> {
  const data = await req<unknown>(`/api/issues/${enc(idOrCode)}/events`, {
    query: filter && filter !== "all" ? { filter } : undefined,
    signal,
  });
  return asArr<IssueEvent>(data);
}

export const getIssueReq = (req: IssueRequestFn, idOrCode: string, signal?: AbortSignal): Promise<IssueDetail> =>
  req<IssueDetail>(`/api/issues/${enc(idOrCode)}`, { signal });

export const createIssueReq = (req: IssueRequestFn, input: CreateIssueInput): Promise<Issue> =>
  req<Issue>("/api/issues", { method: "POST", body: input });

export const updateIssueReq = (req: IssueRequestFn, idOrCode: string, patch: UpdateIssueInput): Promise<Issue> =>
  req<Issue>(`/api/issues/${enc(idOrCode)}`, { method: "PATCH", body: patch });

export const deleteIssueReq = (req: IssueRequestFn, idOrCode: string): Promise<void> =>
  req<void>(`/api/issues/${enc(idOrCode)}`, { method: "DELETE" });

export const addIssueLinkReq = (req: IssueRequestFn, idOrCode: string, input: CreateIssueLinkInput): Promise<IssueLink> =>
  req<IssueLink>(`/api/issues/${enc(idOrCode)}/links`, { method: "POST", body: input });

export const removeIssueLinkReq = (req: IssueRequestFn, idOrCode: string, linkId: string): Promise<void> =>
  req<void>(`/api/issues/${enc(idOrCode)}/links/${enc(linkId)}`, { method: "DELETE" });

export const addIssueCommentReq = (
  req: IssueRequestFn,
  idOrCode: string,
  body: string,
  author?: IssueCommentAuthorInput,
): Promise<IssueComment> =>
  req<IssueComment>(`/api/issues/${enc(idOrCode)}/comments`, {
    method: "POST",
    body: { body, authorKind: author?.kind, authorId: author?.id, authorName: author?.name },
  });

export const askIssueReq = (req: IssueRequestFn, idOrCode: string, input: AskIssueInput): Promise<Issue> =>
  req<Issue>(`/api/issues/${enc(idOrCode)}/ask`, { method: "POST", body: input });

export const answerIssueAskReq = (
  req: IssueRequestFn,
  idOrCode: string,
  input: AnswerIssueAskInput,
): Promise<Issue> =>
  req<Issue>(`/api/issues/${enc(idOrCode)}/answer`, { method: "POST", body: input });

/** `submissionId` names this submission: every copy of it gets the first one's result. */
export async function submitIssueAnswersReq(req: IssueRequestFn, submissionId: string, items: readonly IssueAnswerItem[]): Promise<IssueAnswerResult[]> {
  const data = await req<{ results?: IssueAnswerResult[] }>("/api/issues/answers", { method: "POST", body: { submissionId, items } });
  return asArr<IssueAnswerResult>(data?.results);
}
