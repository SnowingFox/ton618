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

export interface IssueAskOption {
  label: string;
  description?: string;
}

export type IssueAskStatus = "pending" | "answered" | "superseded" | "dismissed";

export interface IssueAsk {
  id?: string;
  issueId: string;
  question: string;
  context?: string;
  options?: IssueAskOption[];
  allowOther: boolean;
  for?: string;
  status: IssueAskStatus;
  previousStatus?: IssueStatus;
  askedByKind?: IssueActorKind | string;
  askedById?: string;
  askedByName?: string;
  answer?: string;
  answeredById?: string;
  answeredByName?: string;
  answeredAt?: string;
  /** True when synthesized from the latest captain/crew comment on a legacy needs_you issue. */
  legacy?: boolean;
  createdAt: string;
  updatedAt?: string;
}

export interface AskIssueInput {
  question: string;
  context?: string;
  options?: Array<IssueAskOption | string>;
  allowOther?: boolean;
  for?: string;
}

/** An answer, or `skipped` to give up on the question: the asker goes ahead without one. */
export type AnswerIssueAskInput = {
  /** Exact structured ID or legacy revision from the question the person saw. */
  askId: string;
} & ({ answer: string } | { skipped: true });

/** One question of a submission that answers several (TON-387). */
export type IssueAnswerItem = AnswerIssueAskInput & { issueId: string };

/** Every copy of one submission has the same id and gets the first one's result. */
export interface IssueAnswerSubmission {
  id: string;
  items: IssueAnswerItem[];
}

export interface IssueAnswerResult {
  issueId: string;
  askId: string;
  /**
   * sent: this answer or skip counts. taken: closed before, by `by`. changed: the question was
   * replaced or withdrawn. failed: nothing was decided (`error`).
   */
  status: "sent" | "taken" | "changed" | "failed";
  /** The issue as it is now. */
  issue?: Issue;
  by?: string;
  /** taken: it was skipped, not answered. */
  skipped?: boolean;
  code?: string;
  error?: string;
}

export interface Issue {
  id: string;
  workspaceId?: string;
  projectId?: string;
  captainId?: string;
  /** Set only on the primary tracking issue for a Workstream. */
  workstreamId?: string;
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
  /** Pending structured "Needs you" ask (or legacy comment fallback). */
  activeAsk?: IssueAsk;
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
  | "commented"
  | "asked"
  | "answered"
  | "skipped";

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
  /** Whether the authenticated caller may answer a pending ask on this issue. */
  canAnswer?: boolean;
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
  /** Trackers for the viewer's active Workstreams, before issue pagination. */
  ownedWorkstreams?: boolean;
  projectId?: string;
  captainId?: string;
  status?: IssueStatus | "open";
  /** Only open requests the caller may answer; with captainId, its crew's issues too. */
  answerable?: boolean;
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

/**
 * Panel list query (TON-338): a scope (captain, project or thread, optionally mentions) plus
 * server-side search and filters. Counts, group windows and group pages all take it.
 */
export interface IssuePanelQuery {
  projectId?: string;
  captainId?: string;
  threadId?: string;
  /** Thread id or code: issues assigned to it (a captain also matches its unassigned issues). */
  assignee?: string;
  mentions?: string;
  /** Hide sub-issues whose parent shares the scope (a parent elsewhere keeps the row). */
  rootOnly?: boolean;
  /** "open" counts needs-you, todo, in progress and in review. */
  status?: "open";
  /** Code, title, labels and the pending ask's question. */
  search?: string;
  /** Status groups (needs_you includes a derived needs-you). */
  groups?: IssueStatus[];
  priorities?: IssuePriority[];
  labels?: string[];
}

export interface IssueGroupCount {
  status: IssueStatus;
  count: number;
}

/** GET /api/issues/counts: issues per status group, one SQL statement on the server. */
export interface IssueCounts {
  total: number;
  groups: IssueGroupCount[];
  /** Filter options in the scope, when asked for (`facets: "labels"`). */
  labels?: string[];
}

/** One status group of GET /api/issues/groups: its full count and first rows. */
export interface IssueGroupWindow extends IssueGroupCount {
  issues: Issue[];
  /** Set only when the group has rows past these: continue with `after=nextCursor`. */
  nextCursor?: string;
}

export interface IssueGroups {
  total: number;
  groups: IssueGroupWindow[];
  /** Labels in the scope (filter options), before search and filters. */
  labels: string[];
}

/** One page of a status group (GET /api/issues?paged=true&group=…&after=…). */
export interface IssueGroupPage {
  issues: Issue[];
  /** Set only when the server has a further row (keyset continuation). */
  nextCursor?: string;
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
