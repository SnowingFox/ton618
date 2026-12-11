// ---------------------------------------------------------------------------
// Issues, sub-issues, links & comments — mirrors server/internal/protocol
// ---------------------------------------------------------------------------

export type IssueStatus =
  | "needs_you"
  | "todo"
  | "in_progress"
  | "in_review"
  | "done"
  | "cancelled";

/** Four-level scale. Legacy "none"/"medium" values are folded into "normal" by the server. */
export type IssuePriority = "urgent" | "high" | "normal" | "low";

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
  /** RFC3339 due time; absent when unset. */
  dueAt?: string;
  subIssueCount?: number;
  subIssueDoneCount?: number;
  /** Derived: status is needs_you, or the assigned thread is waiting on the owner. */
  needsYou?: boolean;
  /** Number of pull request links. */
  prCount?: number;
  links?: IssueLink[];
  createdAt: string;
  updatedAt: string;
}

export type IssueEventKind =
  | "created"
  | "status_changed"
  | "priority_changed"
  | "assignee_changed"
  | "title_changed"
  | "description_edited"
  | "due_changed"
  | "labels_changed"
  | "parent_set"
  | "sub_issue_added"
  | "sub_issue_removed"
  | "linked"
  | "unlinked"
  | "commented";

export type IssueActorKind = "user" | "thread" | "bot" | "system";

/** One entry of an issue's activity timeline (mirrors protocol.IssueEvent). */
export interface IssueEvent {
  id: string;
  issueId: string;
  kind: IssueEventKind | string;
  actorKind: IssueActorKind | string;
  actorId?: string;
  actorName?: string;
  /** Old value for field changes (status, priority, title, due, assignee thread id, parent code). */
  from?: string;
  /** New value for field changes. */
  to?: string;
  /** Display context, e.g. { threadCode, threadTitle } or { prUrl, repo, prNumber } or { subIssueCode }. */
  data?: Record<string, unknown>;
  commentId?: string;
  createdAt: string;
}

export type IssueEventsFilter = "all" | "comments" | "agents";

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
  /** Activity timeline, oldest first (newest 200). */
  events?: IssueEvent[];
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
  /** Assigned thread id or code (a bot id matches issues the bot owns with no assignee). */
  assignee?: string;
  /** Thread id whose @mention appears in the description or comments. */
  mentions?: string;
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
  /** RFC3339 or YYYY-MM-DD. */
  dueAt?: string;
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
  /** RFC3339 or YYYY-MM-DD; null clears it. */
  dueAt?: string | null;
}

export interface CreateIssueLinkInput {
  kind: IssueLinkKind;
  threadId?: string;
  repo?: string;
  prNumber?: number;
  prUrl?: string;
}
