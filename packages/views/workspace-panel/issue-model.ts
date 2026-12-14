import type {
  Issue,
  IssueComment,
  IssueEvent,
  IssueEventsFilter,
  IssueLink,
  IssuePriority,
  IssueStatus,
  Thread,
  ThreadStatus,
} from "@ton618/core";

/* -------------------------------------------------------------------------- */
/* Status & priority                                                          */
/* -------------------------------------------------------------------------- */

/** Group order in the Issues tab and the bot Overview. */
export const ISSUE_STATUS_ORDER: readonly IssueStatus[] = [
  "needs_you",
  "in_progress",
  "todo",
  "in_review",
  "done",
  "cancelled",
];

/** Order inside the status picker (workflow order). */
export const ISSUE_STATUS_PICKER_ORDER: readonly IssueStatus[] = [
  "todo",
  "in_progress",
  "in_review",
  "needs_you",
  "done",
  "cancelled",
];

export const ISSUE_STATUS_LABEL: Record<IssueStatus, string> = {
  needs_you: "Needs you",
  todo: "Todo",
  in_progress: "In progress",
  in_review: "In review",
  done: "Done",
  cancelled: "Canceled",
};

export const ISSUE_PRIORITY_ORDER: readonly IssuePriority[] = [
  "urgent",
  "high",
  "normal",
  "low",
];

export const ISSUE_PRIORITY_LABEL: Record<IssuePriority, string> = {
  urgent: "Urgent",
  high: "High",
  normal: "Normal",
  low: "Low",
};

export function normalizeIssueStatus(status: string | undefined | null): IssueStatus {
  switch (status) {
    case "needs_you":
    case "todo":
    case "in_progress":
    case "in_review":
    case "done":
    case "cancelled":
      return status;
    case "canceled":
      return "cancelled";
    default:
      return "todo";
  }
}

/** Legacy "none"/"medium" (and anything unknown) read as "normal". */
export function normalizeIssuePriority(priority: string | undefined | null): IssuePriority {
  switch (priority) {
    case "urgent":
    case "high":
    case "low":
      return priority;
    default:
      return "normal";
  }
}

/** Filled bars (of 4) for the ascending priority glyph. */
export function priorityBarCount(priority: string | undefined | null): number {
  switch (normalizeIssuePriority(priority)) {
    case "urgent":
      return 4;
    case "high":
      return 3;
    case "low":
      return 1;
    default:
      return 2;
  }
}

export function isIssueClosed(issue: Pick<Issue, "status">): boolean {
  return issue.status === "done" || issue.status === "cancelled";
}

/** Needs the owner: explicit needs_you status or the server-derived flag (open issues only). */
export function issueNeedsYou(issue: Pick<Issue, "status" | "needsYou">): boolean {
  if (isIssueClosed(issue)) return false;
  return issue.status === "needs_you" || issue.needsYou === true;
}

/** Status group an issue is listed under: a derived needs-you lifts it into "Needs you". */
export function issueGroupStatus(issue: Pick<Issue, "status" | "needsYou">): IssueStatus {
  if (issueNeedsYou(issue)) return "needs_you";
  return normalizeIssueStatus(issue.status);
}

/** Canceled starts collapsed; every other group starts open. */
export function isStatusCollapsedByDefault(status: IssueStatus): boolean {
  return status === "cancelled";
}

export interface IssueGroup {
  status: IssueStatus;
  issues: Issue[];
}

/**
 * Bucket issues into status groups in `opts.order ?? ISSUE_STATUS_ORDER`, keeping the input order
 * inside each group (stable: rows never jump because another issue changed).
 */
export function groupIssues(
  issues: readonly Issue[],
  opts: { includeEmpty?: boolean; order?: readonly IssueStatus[] } = {},
): IssueGroup[] {
  const order = opts.order ?? ISSUE_STATUS_ORDER;
  const buckets = new Map<IssueStatus, Issue[]>();
  for (const st of order) buckets.set(st, []);
  for (const issue of issues) {
    const st = issueGroupStatus(issue);
    const list = buckets.get(st);
    if (list) list.push(issue);
    else buckets.set(st, [issue]);
  }
  const groups: IssueGroup[] = [];
  for (const st of order) {
    const list = buckets.get(st) ?? [];
    if (list.length > 0 || opts.includeEmpty) groups.push({ status: st, issues: list });
  }
  return groups;
}

/** Split a flat list into roots (no parent in the list) and children keyed by parent id. */
export function splitIssueTree(issues: readonly Issue[]): {
  roots: Issue[];
  childrenByParent: Map<string, Issue[]>;
} {
  const ids = new Set(issues.map((i) => i.id));
  const roots: Issue[] = [];
  const childrenByParent = new Map<string, Issue[]>();
  for (const issue of issues) {
    if (issue.parentIssueId && ids.has(issue.parentIssueId)) {
      const list = childrenByParent.get(issue.parentIssueId) ?? [];
      list.push(issue);
      childrenByParent.set(issue.parentIssueId, list);
    } else {
      roots.push(issue);
    }
  }
  return { roots, childrenByParent };
}

/** Sub-issue progress, preferring server counts and falling back to loaded children. */
export function subIssueProgress(
  issue: Pick<Issue, "subIssueCount" | "subIssueDoneCount">,
  children: readonly Issue[] = [],
): { done: number; total: number } {
  const total = Math.max(issue.subIssueCount ?? 0, children.length);
  const done =
    children.length > 0 && children.length >= (issue.subIssueCount ?? 0)
      ? children.filter((c) => c.status === "done").length
      : (issue.subIssueDoneCount ?? 0);
  return { done: Math.min(done, total), total };
}

export function issuePrCount(issue: Pick<Issue, "prCount" | "links">): number {
  if (typeof issue.prCount === "number") return issue.prCount;
  return (issue.links ?? []).filter((l) => l.kind === "pr").length;
}

/* -------------------------------------------------------------------------- */
/* Ownership                                                                  */
/* -------------------------------------------------------------------------- */

export type CrewLookup = ReadonlyMap<string, Pick<Thread, "id" | "code" | "title">>;

export type IssueOwnerLine =
  | {
      kind: "crew";
      threadId: string;
      threadCode?: string;
      threadTitle: string;
    }
  | { kind: "bot"; botId?: string; botName: string };

function threadLinkFor(issue: Pick<Issue, "links">, threadId: string): IssueLink | undefined {
  return (issue.links ?? []).find((l) => l.kind === "thread" && l.threadId === threadId);
}

/** Issue is assigned to the bot itself: owned by it and unassigned or assigned to the bot thread. */
export function isIssueAssignedToBot(
  issue: Pick<Issue, "captainId" | "assignedThreadId">,
  botId: string,
): boolean {
  if (!botId || issue.captainId !== botId) return false;
  return !issue.assignedThreadId || issue.assignedThreadId === botId;
}

/** True when the issue is assigned to a crew thread (not the owning bot). */
export function isIssueAssignedToCrew(
  issue: Pick<Issue, "captainId" | "assignedThreadId">,
): boolean {
  return Boolean(issue.assignedThreadId && issue.assignedThreadId !== issue.captainId);
}

/**
 * Second line of an issue row: "with <thread>" when a crew thread works on it,
 * otherwise "with <bot>" (the bot itself owns it or nobody is assigned yet).
 */
export function issueOwnerLine(
  issue: Pick<Issue, "captainId" | "assignedThreadId" | "links">,
  ctx: { botId?: string; botName: string; crew?: CrewLookup },
): IssueOwnerLine {
  const assigned = issue.assignedThreadId;
  const ownerBotId = issue.captainId ?? ctx.botId;
  if (assigned && assigned !== ownerBotId && assigned !== ctx.botId) {
    const member = ctx.crew?.get(assigned);
    const link = threadLinkFor(issue, assigned);
    return {
      kind: "crew",
      threadId: assigned,
      threadCode: member?.code ?? link?.threadCode,
      threadTitle: member?.title || link?.threadTitle || "Crew thread",
    };
  }
  return { kind: "bot", botId: ownerBotId, botName: ctx.botName };
}

/** Initials for a thread chip: the code prefix ("TH-12" → "TH") or the title's first letters. */
export function threadInitials(code: string | undefined, title?: string): string {
  const prefix = code?.match(/^[A-Za-z]+/)?.[0];
  if (prefix) return prefix.slice(0, 2).toUpperCase();
  const words = (title ?? "").trim().split(/\s+/).filter(Boolean);
  if (words.length >= 2) return `${words[0]![0]}${words[1]![0]}`.toUpperCase();
  return (words[0]?.slice(0, 2) || "TH").toUpperCase();
}

/* -------------------------------------------------------------------------- */
/* Bot overview                                                               */
/* -------------------------------------------------------------------------- */

const AWAITING_STATUSES: ReadonlySet<ThreadStatus> = new Set([
  "awaiting_approval",
  "awaiting_question",
  "awaiting_plan",
]);

export function isThreadAwaitingOwner(status: ThreadStatus): boolean {
  return AWAITING_STATUSES.has(status);
}

/** True when a thread is currently running or awaiting user input. */
export function isThreadActiveInOverview(status: ThreadStatus): boolean {
  return status === "running" || isThreadAwaitingOwner(status);
}

/**
 * Partition crew threads into active (needs-you first, then running, most recent first)
 * and completed/ended (most recent first) so live work always leads in Overview.
 */
export function partitionOverviewThreads(threads: readonly Thread[]): {
  active: Thread[];
  completed: Thread[];
  ordered: Thread[];
} {
  const active: Thread[] = [];
  const completed: Thread[] = [];
  for (const t of threads) {
    if (isThreadActiveInOverview(t.status)) active.push(t);
    else completed.push(t);
  }
  const byRecency = (a: Thread, b: Thread) =>
    timeMs(b.lastActivityAt || b.updatedAt) - timeMs(a.lastActivityAt || a.updatedAt);
  active.sort((a, b) => {
    const rankA = isThreadAwaitingOwner(a.status) ? 0 : 1;
    const rankB = isThreadAwaitingOwner(b.status) ? 0 : 1;
    if (rankA !== rankB) return rankA - rankB;
    return byRecency(a, b);
  });
  completed.sort(byRecency);
  return { active, completed, ordered: [...active, ...completed] };
}

/**
 * Partition subagent entries so active/running subagents lead (newest first)
 * and completed/stopped subagents follow (most recently updated first).
 */
export function partitionOverviewSubagents<T>(
  items: readonly T[],
  getMeta: (item: T) => { active: boolean; timestampMs: number },
): {
  active: T[];
  completed: T[];
  ordered: T[];
} {
  const activeWrapped: Array<{ item: T; ts: number; idx: number }> = [];
  const completedWrapped: Array<{ item: T; ts: number; idx: number }> = [];
  items.forEach((item, idx) => {
    const meta = getMeta(item);
    const bucket = meta.active ? activeWrapped : completedWrapped;
    bucket.push({ item, ts: meta.timestampMs, idx });
  });
  const cmp = (
    a: { ts: number; idx: number },
    b: { ts: number; idx: number },
  ) => (b.ts !== a.ts ? b.ts - a.ts : a.idx - b.idx);
  activeWrapped.sort(cmp);
  completedWrapped.sort(cmp);
  const active = activeWrapped.map((w) => w.item);
  const completed = completedWrapped.map((w) => w.item);
  return { active, completed, ordered: [...active, ...completed] };
}

/** Infer a monochrome ProviderLogo id from a thread's modelKey (e.g. `ttadk-llmbox/deepseek-v4.1-flash`). */
export function guessModelBrandLogo(modelKey: string | undefined): string {
  if (!modelKey) return "custom";
  const m = modelKey.toLowerCase();
  const tail = m.split("/").pop() ?? m;
  if (
    tail.includes("claude") ||
    tail.includes("opus") ||
    tail.includes("sonnet") ||
    tail.includes("haiku") ||
    m.includes("anthropic")
  ) {
    return "anthropic";
  }
  if (
    tail.includes("gpt") ||
    tail.includes("codex") ||
    /(?:^|[-_/])o[1-9](?:$|[-_.])/.test(tail) ||
    m.includes("openai")
  ) {
    return "openai";
  }
  if (tail.includes("deepseek") || m.includes("deepseek")) return "deepseek";
  if (tail.includes("gemini") || m.includes("google")) return "google";
  if (tail.includes("glm") || m.includes("zai") || m.includes("zhipu")) return "zai";
  if (tail.includes("qwen") || m.includes("qwen")) return "qwen";
  if (tail.includes("kimi") || m.includes("moonshot")) return "kimi";
  if (tail.includes("grok") || m.includes("xai") || m.includes("x-ai")) return "xai";
  if (tail.includes("minimax")) return "minimax";
  if (tail.includes("mistral")) return "mistral";
  if (tail.includes("composer") || tail.includes("muse") || m.startsWith("cursor/")) {
    return "cursor";
  }
  return "custom";
}

/** Clean short model slug for compact thread rows (`claude-sonnet-5-5` → `sonnet-5-5`). */
export function shortModelLabel(
  modelKey: string | undefined,
  maxLength = 26,
): string {
  if (!modelKey) return "";
  const tail = modelKey.split("/").pop() ?? modelKey;
  const clean = tail.replace(/^claude-/, "").replace(/-\d{8}$/, "");
  return clean.length > maxLength ? `${clean.slice(0, maxLength - 1)}…` : clean;
}

export interface BotOverviewSections {
  needsYouIssues: Issue[];
  /** Crew threads waiting on the owner that no issue tracks. */
  needsYouThreads: Thread[];
  inProgress: Issue[];
}

export function botOverviewSections(
  issues: readonly Issue[],
  crew: readonly Thread[],
): BotOverviewSections {
  const needsYouIssues = issues.filter(issueNeedsYou);
  const needsYouIds = new Set(needsYouIssues.map((i) => i.id));
  const trackedThreads = new Set<string>();
  for (const issue of issues) {
    if (isIssueClosed(issue)) continue;
    if (issue.assignedThreadId) trackedThreads.add(issue.assignedThreadId);
    for (const link of issue.links ?? []) {
      if (link.kind === "thread" && link.threadId) trackedThreads.add(link.threadId);
    }
  }
  const needsYouThreads = crew.filter(
    (t) => isThreadAwaitingOwner(t.status) && !trackedThreads.has(t.id),
  );
  const inProgress = issues.filter(
    (i) =>
      !needsYouIds.has(i.id) && (i.status === "in_progress" || i.status === "in_review"),
  );
  return { needsYouIssues, needsYouThreads, inProgress };
}

/* -------------------------------------------------------------------------- */
/* Activity                                                                   */
/* -------------------------------------------------------------------------- */

export const ACTIVITY_GROUP_WINDOW_MS = 10 * 60 * 1000;

export interface ActivityActor {
  kind: string;
  id?: string;
  name?: string;
}

export type ActivityEntry =
  | {
      kind: "comment";
      id: string;
      actor: ActivityActor;
      createdAt: string;
      body: string;
    }
  | {
      kind: "events";
      id: string;
      actor: ActivityActor;
      /** Time of the newest event in the group. */
      createdAt: string;
      events: IssueEvent[];
    };

function timeMs(iso: string | undefined): number {
  if (!iso) return 0;
  const ms = Date.parse(iso);
  return Number.isNaN(ms) ? 0 : ms;
}

function sameActor(a: ActivityActor, b: ActivityActor): boolean {
  if (a.kind !== b.kind) return false;
  if (a.id || b.id) return a.id === b.id;
  return (a.name ?? "") === (b.name ?? "");
}

function actorOfEvent(ev: IssueEvent): ActivityActor {
  return { kind: ev.actorKind || "system", id: ev.actorId, name: ev.actorName };
}

function actorOfComment(c: IssueComment): ActivityActor {
  return { kind: c.authorKind || "user", id: c.authorId, name: c.authorName };
}

export function isAgentActor(kind: string | undefined): boolean {
  return kind === "thread" || kind === "bot";
}

/**
 * Timeline entries, oldest first. Consecutive non-comment events by the same actor
 * within 10 minutes of the group's first event collapse into one entry; comments
 * always stand alone and break a group. Comments with no "commented" event (older
 * data) are merged in by time. Without events, the issue's creation is synthesized.
 */
export function groupActivity(input: {
  events?: readonly IssueEvent[] | null;
  comments?: readonly IssueComment[] | null;
  issue?: Pick<Issue, "id" | "createdAt"> | null;
  filter?: IssueEventsFilter;
  windowMs?: number;
}): ActivityEntry[] {
  const windowMs = input.windowMs ?? ACTIVITY_GROUP_WINDOW_MS;
  const filter = input.filter ?? "all";
  const comments = input.comments ?? [];
  const commentsById = new Map(comments.map((c) => [c.id, c]));
  const events = [...(input.events ?? [])];

  if (events.length === 0 && input.issue) {
    events.push({
      id: `created:${input.issue.id}`,
      issueId: input.issue.id,
      kind: "created",
      actorKind: "system",
      createdAt: input.issue.createdAt,
    });
  }

  type Item =
    | { type: "event"; at: number; ev: IssueEvent }
    | { type: "comment"; at: number; comment: IssueComment };
  const items: Item[] = [];
  const referenced = new Set<string>();
  for (const ev of events) {
    if (ev.kind === "commented") {
      const comment = ev.commentId ? commentsById.get(ev.commentId) : undefined;
      if (comment) {
        referenced.add(comment.id);
        items.push({ type: "comment", at: timeMs(ev.createdAt), comment });
        continue;
      }
    }
    items.push({ type: "event", at: timeMs(ev.createdAt), ev });
  }
  for (const comment of comments) {
    if (referenced.has(comment.id)) continue;
    items.push({ type: "comment", at: timeMs(comment.createdAt), comment });
  }
  // Stable sort keeps server order for equal timestamps.
  items.sort((a, b) => a.at - b.at);

  const entries: ActivityEntry[] = [];
  let open: { entry: Extract<ActivityEntry, { kind: "events" }>; startAt: number } | null =
    null;

  for (const item of items) {
    if (item.type === "comment") {
      open = null;
      const actor = actorOfComment(item.comment);
      if (filter === "agents" && !isAgentActor(actor.kind)) continue;
      entries.push({
        kind: "comment",
        id: `comment:${item.comment.id}`,
        actor,
        createdAt: item.comment.createdAt,
        body: item.comment.body,
      });
      continue;
    }
    if (filter === "comments") continue;
    const actor = actorOfEvent(item.ev);
    if (filter === "agents" && !isAgentActor(actor.kind)) {
      open = null;
      continue;
    }
    if (open && sameActor(open.entry.actor, actor) && item.at - open.startAt <= windowMs) {
      open.entry.events.push(item.ev);
      open.entry.createdAt = item.ev.createdAt;
      continue;
    }
    const entry: Extract<ActivityEntry, { kind: "events" }> = {
      kind: "events",
      id: `events:${item.ev.id}`,
      actor,
      createdAt: item.ev.createdAt,
      events: [item.ev],
    };
    entries.push(entry);
    open = { entry, startAt: item.at };
  }
  return entries;
}

function dataString(data: Record<string, unknown> | undefined, key: string): string {
  const v = data?.[key];
  if (typeof v === "string") return v;
  if (typeof v === "number") return String(v);
  return "";
}

function dataList(data: Record<string, unknown> | undefined, key: string): string[] {
  const v = data?.[key];
  return Array.isArray(v) ? v.filter((x): x is string => typeof x === "string") : [];
}

function statusLabel(value: string | undefined): string {
  if (!value) return "None";
  return ISSUE_STATUS_LABEL[normalizeIssueStatus(value)] ?? value;
}

function priorityLabel(value: string | undefined): string {
  return ISSUE_PRIORITY_LABEL[normalizeIssuePriority(value)];
}

/** "YYYY-MM-DD" (local calendar date) from a due value, or "". */
export function dueDateValue(dueAt: string | undefined | null): string {
  if (!dueAt) return "";
  const m = /^(\d{4})-(\d{2})-(\d{2})/.exec(dueAt);
  return m ? `${m[1]}-${m[2]}-${m[3]}` : "";
}

const MONTHS = ["Jan", "Feb", "Mar", "Apr", "May", "Jun", "Jul", "Aug", "Sep", "Oct", "Nov", "Dec"];

/** "Dec 14" (or "Dec 14, 2027" outside the current year) from a due value. */
export function formatDueDate(
  dueAt: string | undefined | null,
  now: Date = new Date(),
): string {
  const value = dueDateValue(dueAt);
  if (!value) return "";
  const [y, m, d] = value.split("-").map(Number) as [number, number, number];
  const label = `${MONTHS[m - 1] ?? ""} ${d}`;
  return y === now.getFullYear() ? label : `${label}, ${y}`;
}

function threadRef(data: Record<string, unknown> | undefined, fallbackId?: string): string {
  const code = dataString(data, "threadCode");
  const title = dataString(data, "threadTitle");
  if (code && title) return `${code} ${title}`;
  return code || title || (fallbackId ? "a thread" : "");
}

function prRef(data: Record<string, unknown> | undefined): string {
  const repo = dataString(data, "repo");
  const num = dataString(data, "prNumber");
  if (num) return repo ? `${repo}#${num}` : `#${num}`;
  return dataString(data, "prUrl") || "a pull request";
}

/** Thread target referenced by an issue event (assignee, linked/unlinked thread). */
export interface IssueEventThreadRef {
  id?: string;
  code?: string;
  title?: string;
}

/** One styled fragment of a human-readable issue event description. */
export interface IssueEventPart {
  text: string;
  /** Entity or value text renders at normal weight (action words stay muted). */
  emphasis?: boolean;
  /** When this fragment names a thread, callers can render a clickable/hoverable thread chip. */
  threadRef?: IssueEventThreadRef;
}

function threadRefMeta(
  data: Record<string, unknown> | undefined,
  fallbackId?: string,
): IssueEventThreadRef | undefined {
  const id = dataString(data, "threadId") || fallbackId || undefined;
  const code = dataString(data, "threadCode") || undefined;
  const title = dataString(data, "threadTitle") || undefined;
  if (!id && !code && !title) return undefined;
  return { id, code, title };
}

/** Structured human description for an event so callers can style action vs entity text. */
export function describeIssueEventParts(ev: IssueEvent): IssueEventPart[] {
  const data = ev.data;
  switch (ev.kind) {
    case "created":
      return [{ text: "created the issue" }];
    case "status_changed":
      return ev.from
        ? [
            { text: "changed status from " },
            { text: statusLabel(ev.from), emphasis: true },
            { text: " to " },
            { text: statusLabel(ev.to), emphasis: true },
          ]
        : [
            { text: "set status to " },
            { text: statusLabel(ev.to), emphasis: true },
          ];
    case "priority_changed":
      return ev.from
        ? [
            { text: "changed priority from " },
            { text: priorityLabel(ev.from), emphasis: true },
            { text: " to " },
            { text: priorityLabel(ev.to), emphasis: true },
          ]
        : [
            { text: "set priority to " },
            { text: priorityLabel(ev.to), emphasis: true },
          ];
    case "assignee_changed": {
      if (!ev.to) return [{ text: "removed the assignee" }];
      const who = threadRef(data, ev.to);
      return who
        ? [
            { text: "assigned " },
            { text: who, emphasis: true, threadRef: threadRefMeta(data, ev.to) },
          ]
        : [{ text: "changed the assignee" }];
    }
    case "title_changed":
      return ev.to
        ? [{ text: "renamed the issue to " }, { text: `“${ev.to}”`, emphasis: true }]
        : [{ text: "changed the title" }];
    case "description_edited":
      return [{ text: "edited the description" }];
    case "due_changed":
      return ev.to
        ? [{ text: "set the due date to " }, { text: formatDueDate(ev.to), emphasis: true }]
        : [{ text: "cleared the due date" }];
    case "labels_changed": {
      const added = dataList(data, "added");
      const removed = dataList(data, "removed");
      const out: IssueEventPart[] = [];
      if (added.length) {
        out.push({ text: "added " }, { text: added.join(", "), emphasis: true });
      }
      if (removed.length) {
        if (out.length) out.push({ text: " and " });
        out.push({ text: "removed " }, { text: removed.join(", "), emphasis: true });
      }
      if (out.length) {
        out.push({ text: ` label${added.length + removed.length === 1 ? "" : "s"}` });
        return out;
      }
      return [{ text: "updated the labels" }];
    }
    case "parent_set": {
      const parent = ev.to || dataString(data, "parentCode");
      return parent
        ? [{ text: "set the parent to " }, { text: parent, emphasis: true }]
        : [{ text: "removed the parent" }];
    }
    case "sub_issue_added": {
      const code = dataString(data, "subIssueCode") || ev.to;
      return code
        ? [{ text: "added sub-issue " }, { text: code, emphasis: true }]
        : [{ text: "added a sub-issue" }];
    }
    case "sub_issue_removed": {
      const code = dataString(data, "subIssueCode") || ev.from;
      return code
        ? [{ text: "removed sub-issue " }, { text: code, emphasis: true }]
        : [{ text: "removed a sub-issue" }];
    }
    case "linked":
      if (dataString(data, "prNumber") || dataString(data, "prUrl")) {
        return [{ text: "linked PR " }, { text: prRef(data), emphasis: true }];
      }
      {
        const ref = threadRef(data);
        return ref
          ? [
              { text: "linked " },
              { text: ref, emphasis: true, threadRef: threadRefMeta(data, ev.to) },
            ]
          : [{ text: "linked a thread" }];
      }
    case "unlinked":
      if (dataString(data, "prNumber") || dataString(data, "prUrl")) {
        return [{ text: "unlinked PR " }, { text: prRef(data), emphasis: true }];
      }
      {
        const ref = threadRef(data);
        return ref
          ? [
              { text: "unlinked " },
              { text: ref, emphasis: true, threadRef: threadRefMeta(data, ev.from) },
            ]
          : [{ text: "unlinked a thread" }];
      }
    case "commented":
      return [{ text: "commented" }];
    default:
      return [{ text: String(ev.kind).replace(/_/g, " ") }];
  }
}

/** One human line per event ("changed status from Todo to In progress"). */
export function describeIssueEvent(ev: IssueEvent): string {
  return describeIssueEventParts(ev)
    .map((p) => p.text)
    .join("");
}

/**
 * Index of the first unread activity entry where the "New" divider belongs, or null.
 * - When `lastReadAt` is known: first non-user entry newer than `lastReadAt`.
 * - On first visit (no `lastReadAt`): only when the issue needs the owner (`needsYou`),
 *   place the divider above the first non-user entry after the last user entry.
 */
export function findUnreadActivityIndex(
  entries: readonly ActivityEntry[],
  opts: { lastReadAt?: string | null; needsYou?: boolean } = {},
): number | null {
  if (entries.length === 0) return null;
  const lastReadMs = opts.lastReadAt ? timeMs(opts.lastReadAt) : 0;
  if (lastReadMs > 0) {
    for (let i = 0; i < entries.length; i++) {
      const entry = entries[i]!;
      if (entry.actor.kind === "user") continue;
      if (timeMs(entry.createdAt) > lastReadMs) return i;
    }
    return null;
  }
  if (!opts.needsYou) return null;
  let lastUserIdx = -1;
  for (let i = 0; i < entries.length; i++) {
    if (entries[i]!.actor.kind === "user") lastUserIdx = i;
  }
  for (let i = lastUserIdx + 1; i < entries.length; i++) {
    if (entries[i]!.actor.kind !== "user") return i;
  }
  return null;
}

export const ISSUE_ACTIVITY_SEEN_KEY = "ton618.issue-activity-seen";
const ISSUE_ACTIVITY_SEEN_MAX = 500;

function getActivitySeenStorage(): Storage | null {
  try {
    if (typeof window === "undefined" || !window.localStorage) return null;
    return window.localStorage;
  } catch {
    return null;
  }
}

function readSeenMap(storage: Storage): Record<string, string> {
  try {
    const raw = storage.getItem(ISSUE_ACTIVITY_SEEN_KEY);
    if (!raw) return {};
    const parsed = JSON.parse(raw);
    if (!parsed || typeof parsed !== "object" || Array.isArray(parsed)) return {};
    const out: Record<string, string> = {};
    for (const [k, v] of Object.entries(parsed as Record<string, unknown>)) {
      if (typeof v === "string") out[k] = v;
    }
    return out;
  } catch {
    return {};
  }
}

/** Last ISO timestamp the owner saw activity for `issueId` in this browser, or null. */
export function readIssueActivitySeen(issueId: string): string | null {
  if (!issueId) return null;
  const storage = getActivitySeenStorage();
  if (!storage) return null;
  return readSeenMap(storage)[issueId] ?? null;
}

/** Persist the latest seen activity timestamp for `issueId` (monotonic, LRU-capped). */
export function writeIssueActivitySeen(issueId: string, iso: string): void {
  if (!issueId || !iso) return;
  const nextMs = timeMs(iso);
  if (nextMs <= 0) return;
  const storage = getActivitySeenStorage();
  if (!storage) return;
  try {
    const map = readSeenMap(storage);
    const prevMs = timeMs(map[issueId]);
    if (prevMs >= nextMs) return;
    map[issueId] = iso;
    const keys = Object.keys(map);
    if (keys.length > ISSUE_ACTIVITY_SEEN_MAX) {
      keys.sort((a, b) => timeMs(map[b]) - timeMs(map[a]));
      const trimmed: Record<string, string> = {};
      for (const k of keys.slice(0, ISSUE_ACTIVITY_SEEN_MAX)) {
        trimmed[k] = map[k]!;
      }
      storage.setItem(ISSUE_ACTIVITY_SEEN_KEY, JSON.stringify(trimmed));
    } else {
      storage.setItem(ISSUE_ACTIVITY_SEEN_KEY, JSON.stringify(map));
    }
  } catch {
    // Storage quota or private mode; ignore silently.
  }
}

/** "TON-1 · Fix login" style label for a thread reference used in pickers. */
export function threadOptionLabel(t: Pick<Thread, "code" | "title">): string {
  return t.code ? `${t.code} ${t.title || "Untitled thread"}` : t.title || "Untitled thread";
}

/** Parse a GitHub PR URL into a link input; null when the text is not a PR URL. */
export function parsePullRequestUrl(
  text: string,
): { repo: string; prNumber: number; prUrl: string } | null {
  const m = /github\.com\/([^/\s]+)\/([^/\s]+)\/pull\/(\d+)/i.exec(text.trim());
  if (!m) return null;
  return {
    repo: `${m[1]}/${m[2]}`,
    prNumber: Number(m[3]),
    prUrl: `https://github.com/${m[1]}/${m[2]}/pull/${m[3]}`,
  };
}
