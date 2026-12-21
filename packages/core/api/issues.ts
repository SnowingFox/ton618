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
    query: params
      ? {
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
          limit: params.limit,
        }
      : undefined,
    signal,
  });
  return asArr<Issue>(data);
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
