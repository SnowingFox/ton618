import type {
  AnswerIssueAskInput,
  AskIssueInput,
  CreateIssueInput,
  CreateIssueLinkInput,
  Issue,
  IssueComment,
  IssueDetail,
  IssueEvent,
  IssueEventsFilter,
  IssueLink,
  IssueListAll,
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
    parentIssueId: params.parentIssueId,
    rootOnly: params.rootOnly,
    ownedWorkstreams: params.ownedWorkstreams,
    threadId: params.threadId,
    assignee: params.assignee,
    mentions: params.mentions,
    q: params.q,
  };
}

/** Rows per request when reading the whole issue list (the server's page maximum). */
export const ISSUE_LIST_PAGE_SIZE = 500;
/** Default ceiling for a whole-list read; `truncated` reports more beyond it. */
export const ISSUE_LIST_MAX = 5000;

interface IssueListPage {
  issues?: Issue[];
  nextOffset?: number;
}

/**
 * Every issue matching `params` (TON-338): reads `paged=true` pages until the server stops
 * returning `nextOffset`, up to `max` rows. `params.limit` is ignored; pages are always full size.
 */
export async function listAllIssuesReq(
  req: IssueRequestFn,
  params: Omit<ListIssuesParams, "limit"> = {},
  { max = ISSUE_LIST_MAX, signal }: { max?: number; signal?: AbortSignal } = {},
): Promise<IssueListAll> {
  const out: Issue[] = [];
  const seen = new Set<string>();
  let offset = 0;
  for (;;) {
    const page = await req<IssueListPage | Issue[]>("/api/issues", {
      query: {
        ...listIssuesQuery(params),
        limit: ISSUE_LIST_PAGE_SIZE,
        offset: offset || undefined,
        paged: true,
      },
      signal,
    });
    // An older server ignores paged=true and returns one bare array: that is all it has.
    const rows = Array.isArray(page) ? page : asArr<Issue>(page?.issues);
    for (const row of rows) {
      if (seen.has(row.id)) continue;
      seen.add(row.id);
      out.push(row);
    }
    const next = Array.isArray(page) ? undefined : page?.nextOffset;
    const more = typeof next === "number" && next > offset;
    if (out.length > max || (out.length === max && more)) return { issues: out.slice(0, max), truncated: true };
    if (!more) return { issues: out, truncated: false };
    offset = next;
  }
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
