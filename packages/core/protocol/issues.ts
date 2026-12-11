// ---------------------------------------------------------------------------
// Issues, sub-issues, links & comments — mirrors server/internal/protocol
// ---------------------------------------------------------------------------

export type IssueStatus =
  | "todo"
  | "in_progress"
  | "in_review"
  | "done"
  | "cancelled";

export type IssuePriority = "none" | "low" | "medium" | "high" | "urgent";

export type IssueLinkKind = "thread" | "pr";

export interface IssueLink {
  id: string;
  issueId: string;
  kind: IssueLinkKind;
  threadId?: string;
  threadCode?: string;
  threadTitle?: string;
  threadStatus?: string;
  repo?: string;
  prNumber?: number;
  prUrl?: string;
  createdAt: string;
}

export interface Issue {
  id: string;
  workspaceId?: string;
  projectId?: string;
  captainId?: string;
  code: string;
  number: number;
  title: string;
  description?: string;
  status: IssueStatus;
  priority: IssuePriority;
  parentIssueId?: string;
  assignedThreadId?: string;
  labels?: string[];
  githubIssueUrl?: string;
  githubIssueNumber?: number;
  subIssueCount?: number;
  subIssueDoneCount?: number;
  links?: IssueLink[];
  createdAt: string;
  updatedAt: string;
}

export interface IssueComment {
  id: string;
  issueId: string;
  authorKind: "user" | "thread" | "bot" | string;
  authorId?: string;
  authorName?: string;
  body: string;
  createdAt: string;
  updatedAt: string;
}

export interface IssueDetail {
  issue: Issue;
  links: IssueLink[];
  comments: IssueComment[];
  subIssues: Issue[];
}

export interface GitHubIssueSummary {
  number: number;
  title: string;
  url: string;
  state: string;
  labels?: string[];
  body?: string;
  updatedAt?: string;
}

export interface ListIssuesParams {
  projectId?: string;
  captainId?: string;
  status?: IssueStatus | "open";
  parentIssueId?: string;
  rootOnly?: boolean;
  threadId?: string;
  q?: string;
  limit?: number;
}

export interface CreateIssueInput {
  projectId?: string;
  captainId?: string;
  title: string;
  description?: string;
  status?: IssueStatus;
  priority?: IssuePriority;
  parentIssueId?: string;
  assignedThreadId?: string;
  labels?: string[];
  githubIssueUrl?: string;
  githubIssueNumber?: number;
}

export interface UpdateIssueInput {
  title?: string;
  description?: string;
  status?: IssueStatus;
  priority?: IssuePriority;
  parentIssueId?: string | null;
  assignedThreadId?: string | null;
  captainId?: string | null;
  labels?: string[];
}

export interface CreateIssueLinkInput {
  kind: IssueLinkKind;
  threadId?: string;
  repo?: string;
  prNumber?: number;
  prUrl?: string;
}
