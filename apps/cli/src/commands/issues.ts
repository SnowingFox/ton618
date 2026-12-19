import type {
  CreateIssueInput,
  CreateIssueLinkInput,
  Issue,
  IssueComment,
  IssueDetail,
  IssueEvent,
  IssueEventsFilter,
  IssueLink,
  IssuePriority,
  IssueStatus,
  UpdateIssueInput,
} from '@ton618/core/protocol';
import type { CAC } from 'cac';
import pc from 'picocolors';
import { isJsonMode, shouldColorize } from '../cli/ai-mode';
import { writeJson, writeLine } from '../cli/ai-output';
import { oneOf, optInt, optList, optString } from '../cli/args';
import { isFullId, resolveIssueRef, resolveIssueUuid } from '../cli/resolve';
import { SilentError } from '../errors';
import {
  resolveCaptainRef,
  isThreadCode,
  resolveCurrentThreadId,
  resolveProjectId,
  resolveThreadId,
  resolveThreadRef,
  type GlobalCliOptions,
  type TonCommandRuntime,
} from '../runtime';
import {
  formatRelativeTime,
  formatStatus,
  padVisible,
  renderTable,
  shortId,
  truncate,
  visibleLength,
} from '../ui/format';

export type IssuesCommandOptions = GlobalCliOptions & {
  project?: string | number;
  status?: string;
  priority?: string;
  title?: string;
  description?: string;
  parent?: string | number;
  root?: boolean;
  thread?: string | number;
  assign?: string | number;
  assignee?: string | number;
  mentions?: string | number;
  all?: boolean;
  due?: string | number;
  filter?: string;
  labels?: string | string[];
  query?: string;
  limit?: number | string;
  pr?: string;
  repo?: string;
  prNumber?: number | string;
  state?: string;
  numbers?: string | number | Array<string | number>;
};

const USAGE =
  'ton issues <list|show|children|events|create|update|status|assign|delete|link|unlink|comment|import-github> [...args]';

const ISSUE_STATUSES: readonly IssueStatus[] = [
  'needs_you',
  'todo',
  'in_progress',
  'in_review',
  'done',
  'cancelled',
];

const ISSUE_LIST_STATUSES: readonly (IssueStatus | 'open')[] = [
  ...ISSUE_STATUSES,
  'open',
];

const ISSUE_PRIORITIES: readonly IssuePriority[] = [
  'urgent',
  'high',
  'normal',
  'low',
];

const GITHUB_STATES = ['open', 'closed', 'all'] as const;

const EVENT_FILTERS: readonly IssueEventsFilter[] = ['all', 'comments', 'agents'];

/** How many recent events `ton issues show` prints. */
const SHOW_RECENT_EVENTS = 5;

const GH_PR_URL_RE =
  /^https?:\/\/(?:www\.)?github\.com\/([A-Za-z0-9._-]+\/[A-Za-z0-9._-]+)\/pull\/(\d+)/i;
const GL_MR_URL_RE =
  /^https?:\/\/([^/\s]+)\/([A-Za-z0-9._/-]+?)\/(?:-\/)?merge_requests\/(\d+)/i;

export const parseGitHubPRUrl = (
  url: string
): { repo?: string; prNumber?: number } => {
  const trimmed = url.trim();
  const match = GH_PR_URL_RE.exec(trimmed);
  if (match) {
    const repo = match[1];
    const prNumber = Number(match[2]);
    return {
      repo: repo || undefined,
      prNumber: Number.isInteger(prNumber) && prNumber > 0 ? prNumber : undefined,
    };
  }
  const glMatch = GL_MR_URL_RE.exec(trimmed);
  if (glMatch && glMatch[1] && !/^(?:www\.)?github\.com$/i.test(glMatch[1])) {
    const repo = glMatch[2]?.replace(/^\/+|\/+$/g, '');
    const prNumber = Number(glMatch[3]);
    return {
      repo: repo || undefined,
      prNumber: Number.isInteger(prNumber) && prNumber > 0 ? prNumber : undefined,
    };
  }
  return {};
};

const normalizeStatusToken = (raw: string | undefined): string | undefined => {
  if (!raw) return undefined;
  const s = raw.trim().toLowerCase().replace(/[\s-]+/g, '_');
  if (s === 'canceled') return 'cancelled';
  if (s === 'inprogress') return 'in_progress';
  if (s === 'inreview') return 'in_review';
  if (s === 'needsyou' || s === 'blocked') return 'needs_you';
  return s;
};

const normalizePriorityToken = (raw: string | undefined): string | undefined => {
  if (!raw) return undefined;
  const s = raw.trim().toLowerCase();
  // Legacy values fold into the four-level scale (urgent/high/normal/low).
  return s === 'med' || s === 'medium' || s === 'none' ? 'normal' : s;
};

const parseIssueStatus = (raw: unknown): IssueStatus | undefined =>
  oneOf(normalizeStatusToken(optString(raw)), ISSUE_STATUSES, '--status');

const parseListStatus = (raw: unknown): IssueStatus | 'open' | undefined =>
  oneOf(normalizeStatusToken(optString(raw)), ISSUE_LIST_STATUSES, '--status');

const parseIssuePriority = (raw: unknown): IssuePriority | undefined =>
  oneOf(normalizePriorityToken(optString(raw)), ISSUE_PRIORITIES, '--priority');

const parseNumberList = (raw: unknown, flag: string): number[] | undefined => {
  if (raw === undefined || raw === null) return undefined;
  const parts = optList(raw);
  if (parts.length === 0) return undefined;
  return parts.map((part) => {
    const n = Number(part);
    if (!Number.isInteger(n) || n < 1) {
      throw new SilentError(
        `${flag} must be a comma-separated list of positive whole numbers (got "${part}").`
      );
    }
    return n;
  });
};

export const formatIssuePriority = (
  priority: IssuePriority | string | undefined,
  colorize: boolean
): string => {
  const value = (priority ?? 'none').toLowerCase();
  if (!value || value === 'none') return '-';
  if (!colorize) return value;
  switch (value) {
    case 'urgent':
      return pc.bold(pc.red(value));
    case 'high':
      return pc.yellow(value);
    case 'normal':
    case 'medium':
      return pc.cyan(value);
    case 'low':
      return pc.dim(value);
    default:
      return value;
  }
};

/** Issue status with `needs_you` highlighted (the owner has to act). */
const formatIssueStatus = (status: string, colorize: boolean): string =>
  colorize && status === 'needs_you'
    ? pc.bold(pc.magenta(status))
    : formatStatus(status, colorize);

const DATE_ONLY_RE = /^(\d{4})-(\d{2})-(\d{2})$/;
const DAY_MS = 86_400_000;

/**
 * Parse `--due`: `YYYY-MM-DD`, an RFC3339 time, or `none` (returns null, which clears the due
 * date on update). The value is sent as typed; the server stores it.
 */
const parseDue = (raw: unknown): string | null | undefined => {
  if (raw === undefined || raw === null || raw === false) return undefined;
  if (raw === true) {
    throw new SilentError('--due needs a value: YYYY-MM-DD, an RFC3339 time, or "none".');
  }
  const text = String(raw).trim();
  if (text === '' || text.toLowerCase() === 'none') return null;
  const dateOnly = DATE_ONLY_RE.exec(text);
  if (dateOnly) {
    const [, y, m, d] = dateOnly;
    const ts = Date.UTC(Number(y), Number(m) - 1, Number(d));
    if (new Date(ts).toISOString().slice(0, 10) === text) return text;
  } else if (/^\d{4}-\d{2}-\d{2}T/.test(text) && !Number.isNaN(Date.parse(text))) {
    return text;
  }
  throw new SilentError(
    `--due must be YYYY-MM-DD, an RFC3339 time (2026-12-20T17:00:00Z), or "none" (got "${text}").`
  );
};

/** The calendar date of a due time, as the server wrote it (`2026-12-20`). */
const dueDate = (dueAt: string): string => {
  const head = dueAt.slice(0, 10);
  if (DATE_ONLY_RE.test(head)) return head;
  const ts = Date.parse(dueAt);
  return Number.isNaN(ts) ? dueAt : new Date(ts).toISOString().slice(0, 10);
};

/** `2026-12-20 (in 10d)`, `2026-12-10 (today)`, `2026-12-08 (2d overdue)`. */
export const formatIssueDue = (
  dueAt: string | undefined,
  now: Date,
  status?: string
): string => {
  if (!dueAt) return '-';
  const date = dueDate(dueAt);
  const match = DATE_ONLY_RE.exec(date);
  if (!match) return date;
  const dueDay = Date.UTC(Number(match[1]), Number(match[2]) - 1, Number(match[3]));
  const today = Date.UTC(now.getUTCFullYear(), now.getUTCMonth(), now.getUTCDate());
  const days = Math.round((dueDay - today) / DAY_MS);
  if (status === 'done' || status === 'cancelled') return date;
  if (days === 0) return `${date} (today)`;
  return days > 0 ? `${date} (in ${days}d)` : `${date} (${-days}d overdue)`;
};

const formatIssueThreadCell = (issue: Issue): string => {
  const links = issue.links ?? [];
  const threadLinks = links.filter((l) => l.kind === 'thread');
  if (issue.assignedThreadId) {
    const matched = threadLinks.find(
      (l) => l.threadId === issue.assignedThreadId
    );
    return matched?.threadCode || shortId(issue.assignedThreadId);
  }
  const first = threadLinks[0];
  if (first) {
    return first.threadCode || (first.threadId ? shortId(first.threadId) : '-');
  }
  return '-';
};

const formatIssuePRsCell = (issue: Issue): string => {
  const prLinks = (issue.links ?? []).filter((l) => l.kind === 'pr');
  if (prLinks.length === 0) return '-';
  if (prLinks.length > 2) return `${prLinks.length} PRs`;
  const labels = prLinks.map((l) => {
    if (l.prNumber && l.prNumber > 0) return `#${l.prNumber}`;
    if (l.prUrl) {
      const parsed = parseGitHubPRUrl(l.prUrl);
      if (parsed.prNumber) return `#${parsed.prNumber}`;
    }
    return 'PR';
  });
  return labels.join(',');
};

const formatIssueSubsCell = (issue: Issue): string =>
  issue.subIssueCount && issue.subIssueCount > 0
    ? `${issue.subIssueDoneCount ?? 0}/${issue.subIssueCount}`
    : '-';

export const formatIssueListText = (
  issues: Issue[],
  colorize: boolean,
  heading?: string
): string => {
  const bold = (s: string) => (colorize ? pc.bold(s) : s);
  const title = heading ?? `Issues (${issues.length}):`;
  if (issues.length === 0) {
    return `${bold(title)}\n  (no issues found)`;
  }

  // DUE appears only when some issue has a due date, so the common table stays narrow.
  const withDue = issues.some((iss) => Boolean(iss.dueAt));
  const rows = issues.map((iss) => {
    const row = [
      iss.code || shortId(iss.id),
      formatIssueStatus(iss.status, colorize),
      formatIssuePriority(iss.priority, colorize),
      truncate(iss.title, 44),
      formatIssueSubsCell(iss),
      formatIssueThreadCell(iss),
      formatIssuePRsCell(iss),
    ];
    if (withDue) row.push(iss.dueAt ? dueDate(iss.dueAt) : '-');
    return row;
  });
  const headers = ['CODE', 'STATUS', 'PRI', 'TITLE', 'SUBS', 'THREAD', 'PRS'];
  if (withDue) headers.push('DUE');

  return [bold(title), renderTable(headers, rows, colorize)].join('\n');
};

const formatLinkSummary = (link: IssueLink, colorize: boolean): string => {
  const dim = (s: string) => (colorize ? pc.dim(s) : s);
  if (link.kind === 'thread') {
    const ref = link.threadCode
      ? `${link.threadCode} (${shortId(link.threadId ?? '')})`
      : link.threadId
        ? shortId(link.threadId)
        : '-';
    const status = link.threadStatus
      ? ` ${formatStatus(link.threadStatus, colorize)}`
      : '';
    const title = link.threadTitle
      ? ` ${JSON.stringify(truncate(link.threadTitle, 44))}`
      : '';
    return `  [thread] ${ref}${status}${title}  ${dim(`id=${link.id}`)}`;
  }

  const prTag =
    link.repo && link.prNumber
      ? `${link.repo}#${link.prNumber}`
      : link.prNumber
        ? `#${link.prNumber}`
        : link.repo || 'PR';
  const url = link.prUrl ? ` ${link.prUrl}` : '';
  return `  [pr] ${prTag}${url}  ${dim(`id=${link.id}`)}`;
};

const oneLine = (text: string, max: number): string =>
  truncate(text.replace(/\s+/g, ' ').trim(), max);

const dataString = (event: IssueEvent, key: string): string | undefined => {
  const value = event.data?.[key];
  if (typeof value === 'string' && value.trim()) return value.trim();
  if (typeof value === 'number' && Number.isFinite(value)) return String(value);
  return undefined;
};

/** Who made an event: its actor name, else a short id, else the actor kind. */
const eventActor = (event: IssueEvent): string => {
  if (event.actorName?.trim()) return event.actorName.trim();
  if (event.actorKind === 'system') return 'ton618';
  if (event.actorId) return shortId(event.actorId);
  return event.actorKind === 'user' ? 'owner' : event.actorKind || 'someone';
};

/** The thread an assignee/link event points at: its code, else a short id. */
const eventThreadRef = (event: IssueEvent, id: string | undefined): string =>
  dataString(event, 'threadCode') || (id ? shortId(id) : 'a thread');

const eventPRRef = (event: IssueEvent): string | undefined => {
  const repo = dataString(event, 'repo');
  const number = dataString(event, 'prNumber');
  if (repo && number) return `${repo}#${number}`;
  const url = dataString(event, 'prUrl');
  if (url) {
    const parsed = parseGitHubPRUrl(url);
    if (parsed.repo && parsed.prNumber) return `${parsed.repo}#${parsed.prNumber}`;
    return url;
  }
  return number ? `#${number}` : undefined;
};

const change = (from: string | undefined, to: string | undefined): string =>
  `${from || '-'} \u2192 ${to || '-'}`;

/**
 * What an event did, as a verb phrase: `changed status todo → in_progress`,
 * `linked PR owner/repo#42`, `commented: "..."`. `comments` maps comment ids to bodies
 * for events whose data carries no excerpt.
 */
export const describeIssueEvent = (
  event: IssueEvent,
  comments?: ReadonlyMap<string, string>
): string => {
  const { from, to } = event;
  switch (event.kind) {
    case 'created':
      return 'created the issue';
    case 'status_changed':
      return `changed status ${change(from, to)}`;
    case 'priority_changed':
      return `changed priority ${change(from, to)}`;
    case 'assignee_changed':
      return to
        ? `assigned ${eventThreadRef(event, to)}`
        : `unassigned ${eventThreadRef(event, from)}`;
    case 'title_changed':
      return `renamed to ${JSON.stringify(oneLine(to ?? '', 60))}`;
    case 'description_edited':
      return 'edited the description';
    case 'due_changed':
      if (!to) return 'cleared the due date';
      return from
        ? `changed due ${dueDate(from)} \u2192 ${dueDate(to)}`
        : `set due ${dueDate(to)}`;
    case 'labels_changed':
      return from || to ? `changed labels ${change(from, to)}` : 'changed labels';
    case 'parent_set':
      return to ? `set parent ${to}` : `removed parent ${from || ''}`.trimEnd();
    case 'sub_issue_added':
      return `added sub-issue ${dataString(event, 'subIssueCode') || to || ''}`.trimEnd();
    case 'sub_issue_removed':
      return `removed sub-issue ${dataString(event, 'subIssueCode') || from || ''}`.trimEnd();
    case 'linked':
    case 'unlinked': {
      const pr = eventPRRef(event);
      const what = pr
        ? `PR ${pr}`
        : `thread ${eventThreadRef(event, dataString(event, 'threadId') || to || from)}`;
      return `${event.kind} ${what}`;
    }
    case 'commented': {
      const body =
        dataString(event, 'excerpt') ||
        dataString(event, 'body') ||
        (event.commentId ? comments?.get(event.commentId) : undefined);
      return body ? `commented: ${oneLine(body, 80)}` : 'commented';
    }
    default:
      return String(event.kind || 'event').replace(/_/g, ' ');
  }
};

/** Comment bodies by id, for `commented` events. */
const commentBodies = (comments: IssueComment[] | undefined): Map<string, string> =>
  new Map((comments ?? []).map((c) => [c.id, c.body]));

/** One aligned line per event: `<time>  <actor>  <what happened>`. */
export const formatIssueEventLines = (
  events: IssueEvent[],
  colorize: boolean,
  now: Date,
  comments?: ReadonlyMap<string, string>
): string[] => {
  const dim = (s: string) => (colorize ? pc.dim(s) : s);
  const bold = (s: string) => (colorize ? pc.bold(s) : s);
  const rows = events.map((e) => ({
    time: formatRelativeTime(e.createdAt, now),
    actor: truncate(eventActor(e), 24),
    what: describeIssueEvent(e, comments),
  }));
  const timeWidth = Math.max(0, ...rows.map((r) => visibleLength(r.time)));
  const actorWidth = Math.max(0, ...rows.map((r) => visibleLength(r.actor)));
  return rows.map(
    (r) =>
      `  ${dim(padVisible(r.time, timeWidth))}  ${bold(padVisible(r.actor, actorWidth))}  ${r.what}`
  );
};

export const formatIssueEventsText = (
  ref: string,
  events: IssueEvent[],
  colorize: boolean,
  now: Date,
  options: { filter?: IssueEventsFilter; comments?: ReadonlyMap<string, string> } = {}
): string => {
  const bold = (s: string) => (colorize ? pc.bold(s) : s);
  const scope = options.filter && options.filter !== 'all' ? `, ${options.filter}` : '';
  const heading = bold(`Events for ${ref} (${events.length}${scope}):`);
  if (events.length === 0) return `${heading}\n  (no events)`;
  return [heading, ...formatIssueEventLines(events, colorize, now, options.comments)].join('\n');
};

export const formatIssueDetailText = (
  detail: IssueDetail,
  colorize: boolean,
  now: Date
): string => {
  const { issue, links, comments, subIssues } = detail;
  const bold = (s: string) => (colorize ? pc.bold(s) : s);
  const dim = (s: string) => (colorize ? pc.dim(s) : s);
  const label = (name: string) => {
    const padded = `${name}:`.padEnd(11);
    return colorize ? pc.bold(padded) : padded;
  };

  const lines: string[] = [
    `${bold(issue.code || shortId(issue.id))}  ${bold(issue.title)}`,
    `${label('ID')}${issue.id}`,
    `${label('Status')}${formatIssueStatus(issue.status, colorize)}`,
    `${label('Priority')}${formatIssuePriority(issue.priority, colorize)}`,
  ];
  if (issue.needsYou || issue.status === 'needs_you') {
    const why =
      issue.status === 'needs_you'
        ? 'yes'
        : 'yes (its thread is waiting on the owner)';
    lines.push(`${label('Needs you')}${colorize ? pc.bold(pc.magenta(why)) : why}`);
  }
  if (issue.dueAt) {
    lines.push(`${label('Due')}${formatIssueDue(issue.dueAt, now, issue.status)}`);
  }

  if (issue.projectId) lines.push(`${label('Project')}${issue.projectId}`);
  if (issue.captainId) {
    lines.push(`${label('Captain')}${issue.captainId} (${shortId(issue.captainId)})`);
  }
  if (issue.parentIssueId) lines.push(`${label('Parent')}${issue.parentIssueId}`);
  if (issue.assignedThreadId) {
    const matched = links.find(
      (l) => l.kind === 'thread' && l.threadId === issue.assignedThreadId
    );
    const extra = matched?.threadCode ? ` (${matched.threadCode})` : '';
    lines.push(`${label('Assigned')}${issue.assignedThreadId}${extra}`);
  }
  if (issue.labels && issue.labels.length > 0) {
    lines.push(`${label('Labels')}${issue.labels.join(', ')}`);
  }
  if (issue.githubIssueUrl || issue.githubIssueNumber) {
    const gh = [
      issue.githubIssueNumber ? `#${issue.githubIssueNumber}` : '',
      issue.githubIssueUrl || '',
    ]
      .filter(Boolean)
      .join(' ');
    lines.push(`${label('GitHub')}${gh}`);
  }
  lines.push(
    `${label('Created')}${formatRelativeTime(issue.createdAt, now)}  ${dim(`updated ${formatRelativeTime(issue.updatedAt, now)}`)}`
  );

  if (issue.description?.trim()) {
    lines.push('', bold('Description:'), issue.description.trimEnd());
  }

  if (subIssues.length > 0) {
    const done = subIssues.filter((s) => s.status === 'done').length;
    lines.push(
      '',
      bold(`Sub-issues (${done}/${subIssues.length} done):`),
      renderTable(
        ['CODE', 'STATUS', 'PRI', 'TITLE'],
        subIssues.map((sub) => [
          sub.code || shortId(sub.id),
          formatIssueStatus(sub.status, colorize),
          formatIssuePriority(sub.priority, colorize),
          truncate(sub.title, 48),
        ]),
        colorize
      )
    );
  }

  const allLinks = links.length > 0 ? links : (issue.links ?? []);
  if (allLinks.length > 0) {
    lines.push('', bold(`Links (${allLinks.length}):`));
    for (const link of allLinks) {
      lines.push(formatLinkSummary(link, colorize));
    }
  }

  if (comments.length > 0) {
    lines.push('', bold(`Comments (${comments.length}):`));
    for (const c of comments) {
      const who = c.authorName || c.authorKind || 'user';
      lines.push(
        `  ${bold(who)} ${dim(`(${formatRelativeTime(c.createdAt, now)})`)}`
      );
      for (const bodyLine of c.body.trimEnd().split('\n')) {
        lines.push(`    ${bodyLine}`);
      }
    }
  }

  const events = detail.events ?? [];
  if (events.length > 0) {
    const recent = events.slice(-SHOW_RECENT_EVENTS);
    const code = issue.code || shortId(issue.id);
    const heading =
      recent.length < events.length
        ? `Recent activity (last ${recent.length} of ${events.length}; \`ton issues events ${code}\` for all):`
        : `Recent activity (${events.length}):`;
    lines.push(
      '',
      bold(heading),
      ...formatIssueEventLines(recent, colorize, now, commentBodies(comments))
    );
  }

  return lines.join('\n');
};

/**
 * The bot this CLI runs as: `$TON618_BOT_ID`, or `$TON618_CAPTAIN_ID` when it names the
 * calling thread itself. Crew threads (whose `$TON618_CAPTAIN_ID` is their bot) get undefined.
 */
const currentBotId = (runtime: TonCommandRuntime): string | undefined => {
  const botId = runtime.env.TON618_BOT_ID?.trim();
  if (botId) return botId;
  const captainId = runtime.env.TON618_CAPTAIN_ID?.trim();
  const threadId = resolveCurrentThreadId(runtime);
  return captainId && captainId === threadId ? captainId : undefined;
};

const THREAD_CODE_RE = /^[A-Za-z][A-Za-z0-9]*-\d+$/;

/**
 * Resolve a thread filter (`--assignee`, `--mentions`): `me` is the calling thread (a bot's own
 * id inside a bot); full ids pass through; short id prefixes and titles resolve via the thread
 * list. Thread codes (`TH-12`) pass through when the server accepts them (`assignee`), else
 * they resolve to the thread's id (`mentions` takes an id).
 */
const resolveThreadFilter = async (
  client: ReturnType<TonCommandRuntime['createClient']>,
  raw: string,
  runtime: TonCommandRuntime,
  options: IssuesCommandOptions,
  codes: 'pass' | 'resolve'
): Promise<string> => {
  const trimmed = raw.trim();
  if (isFullId(trimmed)) return trimmed;
  if (THREAD_CODE_RE.test(trimmed)) {
    const code = trimmed.toUpperCase();
    if (codes === 'pass') return code;
    const threads = await client.listThreads({ archived: true, limit: 500 });
    return threads.find((t) => t.code?.toUpperCase() === code)?.id ?? code;
  }
  return resolveThreadId(client, trimmed, runtime, options);
};

/** One-line result of an issue write: code, status, priority, assignee, title. */
const formatIssueWriteLine = (verb: string, issue: Issue, colorize: boolean): string => {
  const assignee = issue.assignedThreadId ? formatIssueThreadCell(issue) : undefined;
  return [
    `${verb} issue ${issue.code} (${shortId(issue.id)})`,
    `status=${formatIssueStatus(issue.status, colorize)}`,
    `priority=${issue.priority}`,
    ...(assignee ? [`assignee=${assignee}`] : []),
    ...(issue.dueAt ? [`due=${dueDate(issue.dueAt)}`] : []),
    `title=${JSON.stringify(issue.title)}`,
  ].join('  ');
};

const NONE_VALUES = new Set(['', 'none', 'nobody', '-']);

/** `TON-12`'s sub-issues as a table, with a done count. */
export const formatIssueChildrenText = (
  parentRef: string,
  children: Issue[],
  colorize: boolean
): string => {
  if (children.length === 0) {
    const bold = (s: string) => (colorize ? pc.bold(s) : s);
    return `${bold(`Sub-issues of ${parentRef} (0):`)}\n  (none; add one with \`ton issues create --parent ${parentRef} --title "..."\`)`;
  }
  const done = children.filter((c) => c.status === 'done').length;
  return formatIssueListText(
    children,
    colorize,
    `Sub-issues of ${parentRef} (${done}/${children.length} done):`
  );
};

const PR_NUMBER_RE = /^#?(\d+)$/;

/**
 * Find the link `ton issues unlink` means: a link id (or unique prefix), `--thread <id|TH-n|me>`,
 * or `--pr <url|#n>`. Throws a usage error listing the issue's links when nothing matches.
 */
export const findIssueLink = (
  links: IssueLink[],
  issueRef: string,
  target: { linkId?: string; threadId?: string; threadCode?: string; pr?: string }
): IssueLink => {
  const describe = () =>
    links.length === 0
      ? `Issue ${issueRef} has no links.`
      : `Links on ${issueRef}: ${links
          .map((l) =>
            l.kind === 'thread'
              ? `${l.id} (thread ${l.threadCode || shortId(l.threadId ?? '')})`
              : `${l.id} (PR ${l.prNumber ? `#${l.prNumber}` : l.prUrl})`
          )
          .join(', ')}.`;
  let matches: IssueLink[] = [];
  if (target.linkId) {
    const want = target.linkId.toLowerCase();
    const exact = links.filter((l) => l.id.toLowerCase() === want);
    matches = exact.length > 0 ? exact : links.filter((l) => l.id.toLowerCase().startsWith(want));
  } else if (target.threadId || target.threadCode) {
    matches = links.filter(
      (l) =>
        l.kind === 'thread' &&
        ((target.threadId && l.threadId === target.threadId) ||
          (target.threadCode && l.threadCode?.toUpperCase() === target.threadCode))
    );
  } else if (target.pr) {
    const pr = target.pr.trim();
    const num = PR_NUMBER_RE.exec(pr)?.[1];
    const url = pr.replace(/\/+$/, '').toLowerCase();
    matches = links.filter(
      (l) =>
        l.kind === 'pr' &&
        (num ? l.prNumber === Number(num) : (l.prUrl ?? '').replace(/\/+$/, '').toLowerCase() === url)
    );
  }
  if (matches.length === 1) return matches[0]!;
  if (matches.length > 1) {
    throw new SilentError(`More than one link matches; pass a link id. ${describe()}`);
  }
  throw new SilentError(`No matching link. ${describe()}`);
};

export const runIssuesCommand = async (
  args: string[],
  options: IssuesCommandOptions,
  runtime: TonCommandRuntime
): Promise<number> => {
  const [subcommand, ...rest] = args;
  const client = runtime.createClient(options);
  const colorize = shouldColorize(options, runtime);

  switch (subcommand) {
    case undefined:
    case 'list':
    case 'ls': {
      const status = parseListStatus(options.status);
      const limit = optInt(options.limit, '--limit', 1, 500);

      const projectRaw = optString(options.project);
      const projectId = projectRaw
        ? await resolveProjectId(client, projectRaw)
        : undefined;

      // Inside a bot, list that bot's issues unless the caller scopes it another way.
      const captainRaw = optString(options.captain);
      const defaultBotId =
        !captainRaw && !projectRaw && !options.all ? currentBotId(runtime) : undefined;
      const captainId = captainRaw
        ? await resolveCaptainRef(client, captainRaw, runtime, options)
        : defaultBotId;

      const parentRaw = optString(options.parent);
      const parentIssueId = parentRaw
        ? await resolveIssueUuid(client, parentRaw)
        : undefined;

      const threadRaw = optString(options.thread);
      const threadId = threadRaw
        ? await resolveThreadId(client, threadRaw, runtime, options)
        : undefined;

      const assigneeRaw = optString(options.assignee);
      const assignee = assigneeRaw
        ? await resolveThreadFilter(client, assigneeRaw, runtime, options, 'pass')
        : undefined;

      const mentionsRaw = optString(options.mentions);
      const mentions = mentionsRaw
        ? await resolveThreadFilter(client, mentionsRaw, runtime, options, 'resolve')
        : undefined;

      const issues = await client.listIssues({
        projectId,
        captainId,
        status,
        parentIssueId,
        rootOnly: options.root ? true : undefined,
        threadId,
        assignee,
        mentions,
        q: optString(options.query),
        limit,
      });

      if (isJsonMode(options)) {
        writeJson(runtime, issues);
        return 0;
      }
      const lines = [formatIssueListText(issues, colorize)];
      if (defaultBotId) {
        const note = "(this bot's issues; pass --all for every issue)";
        lines.push(colorize ? pc.dim(note) : note);
      }
      writeLine(runtime, lines.join('\n'));
      return 0;
    }

    case 'show':
    case 'get': {
      const rawRef = optString(rest[0]);
      if (!rawRef) {
        throw new SilentError('Usage: ton issues show <code|id>');
      }
      const ref = await resolveIssueRef(client, rawRef);
      const detail = await client.getIssue(ref);
      if (isJsonMode(options)) {
        writeJson(runtime, detail);
        return 0;
      }
      writeLine(runtime, formatIssueDetailText(detail, colorize, runtime.now()));
      return 0;
    }

    case 'children':
    case 'subs':
    case 'sub-issues': {
      const rawRef = optString(rest[0]);
      if (!rawRef) {
        throw new SilentError('Usage: ton issues children <code|id> [--status <status|open>]');
      }
      const ref = await resolveIssueRef(client, rawRef);
      const children = await client.listIssues({
        parentIssueId: ref,
        status: parseListStatus(options.status),
        limit: optInt(options.limit, '--limit', 1, 500) ?? 500,
      });
      if (isJsonMode(options)) {
        writeJson(runtime, children);
        return 0;
      }
      writeLine(runtime, formatIssueChildrenText(ref, children, colorize));
      return 0;
    }

    case 'status': {
      const rawRef = optString(rest[0]);
      const rawStatus = optString(rest[1]) ?? optString(options.status);
      if (!rawRef || !rawStatus) {
        throw new SilentError(
          'Usage: ton issues status <code|id> <needs_you|todo|in_progress|in_review|done|cancelled>'
        );
      }
      const status = parseIssueStatus(rawStatus);
      const ref = await resolveIssueRef(client, rawRef);
      const updated = await client.updateIssue(ref, { status });
      if (isJsonMode(options)) {
        writeJson(runtime, updated);
        return 0;
      }
      writeLine(runtime, formatIssueWriteLine('Updated', updated, colorize));
      return 0;
    }

    case 'assign': {
      const rawRef = optString(rest[0]);
      const rawThread = optString(rest[1]) ?? optString(options.thread) ?? optString(options.assign);
      if (!rawRef || !rawThread) {
        throw new SilentError('Usage: ton issues assign <code|id> <TH-n|threadId|me|none>');
      }
      const ref = await resolveIssueRef(client, rawRef);
      const assignedThreadId = NONE_VALUES.has(rawThread.toLowerCase())
        ? null
        : await resolveThreadRef(client, rawThread, runtime, options);
      const patch: UpdateIssueInput = { assignedThreadId };
      if (options.status !== undefined) patch.status = parseIssueStatus(options.status);
      const updated = await client.updateIssue(ref, patch);
      if (isJsonMode(options)) {
        writeJson(runtime, updated);
        return 0;
      }
      writeLine(
        runtime,
        formatIssueWriteLine(assignedThreadId === null ? 'Unassigned' : 'Assigned', updated, colorize)
      );
      return 0;
    }

    case 'events':
    case 'activity':
    case 'timeline': {
      const rawRef = optString(rest[0]);
      if (!rawRef) {
        throw new SilentError(
          'Usage: ton issues events <code|id> [--filter all|comments|agents]'
        );
      }
      const filter = oneOf(
        optString(options.filter)?.toLowerCase(),
        EVENT_FILTERS,
        '--filter'
      );
      const ref = await resolveIssueRef(client, rawRef);
      const events = await client.listIssueEvents(ref, filter);
      if (isJsonMode(options)) {
        writeJson(runtime, events);
        return 0;
      }
      // Comment events may carry only a comment id: fetch the bodies once when needed.
      const needsBodies = events.some(
        (e) =>
          e.kind === 'commented' &&
          e.commentId &&
          !(typeof e.data?.excerpt === 'string' || typeof e.data?.body === 'string')
      );
      const comments = needsBodies
        ? commentBodies((await client.getIssue(ref)).comments)
        : undefined;
      writeLine(
        runtime,
        formatIssueEventsText(ref, events, colorize, runtime.now(), { filter, comments })
      );
      return 0;
    }

    case 'create':
    case 'new': {
      const title =
        optString(options.title) ??
        (rest.length > 0 ? rest.join(' ').trim() : undefined);
      if (!title) {
        throw new SilentError(
          'Usage: ton issues create --title "..." [--project <id>] [--captain <id|me>] [--description "..."] [--status <s>] [--priority urgent|high|normal|low] [--parent <code|id>] [--assign <threadId|me>] [--due YYYY-MM-DD] [--labels a,b]'
        );
      }

      const status = parseIssueStatus(options.status);
      const priority = parseIssuePriority(options.priority);
      const dueAt = parseDue(options.due) ?? undefined;

      const explicitProject = optString(options.project);
      const projectId = explicitProject
        ? await resolveProjectId(client, explicitProject)
        : runtime.env.TON618_PROJECT_ID?.trim() || undefined;

      const explicitCaptain = optString(options.captain);
      const captainId = explicitCaptain
        ? await resolveCaptainRef(client, explicitCaptain, runtime, options)
        : runtime.env.TON618_BOT_ID?.trim() ||
          runtime.env.TON618_CAPTAIN_ID?.trim() ||
          runtime.resolveCaptainId(options);

      const parentRaw = optString(options.parent);
      const parentIssueId = parentRaw
        ? await resolveIssueUuid(client, parentRaw)
        : undefined;

      const assignRaw = optString(options.assign);
      const assignedThreadId = assignRaw
        ? await resolveThreadRef(client, assignRaw, runtime, options)
        : undefined;

      const labels =
        options.labels !== undefined ? optList(options.labels) : undefined;

      const input: CreateIssueInput = {
        title,
        projectId,
        captainId,
        description: optString(options.description),
        status,
        priority,
        parentIssueId,
        assignedThreadId,
        labels: labels && labels.length > 0 ? labels : undefined,
        dueAt,
      };

      const created = await client.createIssue(input);
      if (isJsonMode(options)) {
        writeJson(runtime, created);
        return 0;
      }
      writeLine(runtime, formatIssueWriteLine('Created', created, colorize));
      return 0;
    }

    case 'update': {
      const rawRef = optString(rest[0]);
      if (!rawRef) {
        throw new SilentError(
          'Usage: ton issues update <code|id> [--title "..."] [--description "..."] [--status needs_you|todo|in_progress|in_review|done|cancelled] [--priority urgent|high|normal|low] [--parent <code|id|none>] [--assign <threadId|me|none>] [--due <YYYY-MM-DD|none>] [--labels a,b]'
        );
      }
      const ref = await resolveIssueRef(client, rawRef);
      const patch: UpdateIssueInput = {};

      if (options.title !== undefined) {
        const title = optString(options.title);
        if (!title) {
          throw new SilentError('--title cannot be empty.');
        }
        patch.title = title;
      }
      if (options.description !== undefined) {
        patch.description = String(options.description);
      }
      if (options.status !== undefined) {
        patch.status = parseIssueStatus(options.status);
      }
      if (options.priority !== undefined) {
        patch.priority = parseIssuePriority(options.priority);
      }
      if (options.parent !== undefined) {
        const rawParent = String(options.parent).trim();
        patch.parentIssueId =
          rawParent === '' || rawParent.toLowerCase() === 'none'
            ? null
            : await resolveIssueUuid(client, rawParent);
      }
      if (options.assign !== undefined) {
        const rawAssign = String(options.assign).trim();
        patch.assignedThreadId =
          rawAssign === '' || rawAssign.toLowerCase() === 'none'
            ? null
            : await resolveThreadRef(client, rawAssign, runtime, options);
      }
      if (options.captain !== undefined) {
        const rawCaptain = String(options.captain).trim();
        patch.captainId =
          rawCaptain === '' || rawCaptain.toLowerCase() === 'none'
            ? null
            : await resolveCaptainRef(client, rawCaptain, runtime, options);
      }
      if (options.due !== undefined) {
        patch.dueAt = parseDue(options.due) ?? null;
      }
      if (options.labels !== undefined) {
        const rawLabels = Array.isArray(options.labels)
          ? options.labels.join(',')
          : String(options.labels);
        patch.labels =
          rawLabels.trim() === '' || rawLabels.trim().toLowerCase() === 'none'
            ? []
            : optList(options.labels);
      }

      if (Object.keys(patch).length === 0) {
        throw new SilentError(
          'No update fields specified (pass e.g. --title, --description, --status, --priority, --parent, --assign, --due, or --labels).'
        );
      }

      const updated = await client.updateIssue(ref, patch);
      if (isJsonMode(options)) {
        writeJson(runtime, updated);
        return 0;
      }
      writeLine(runtime, formatIssueWriteLine('Updated', updated, colorize));
      return 0;
    }

    case 'delete':
    case 'rm': {
      const rawRef = optString(rest[0]);
      if (!rawRef) {
        throw new SilentError('Usage: ton issues delete <code|id>');
      }
      const ref = await resolveIssueRef(client, rawRef);
      await client.deleteIssue(ref);
      if (isJsonMode(options)) {
        writeJson(runtime, { ok: true, issue: ref, action: 'delete' });
        return 0;
      }
      writeLine(runtime, `Deleted issue ${ref}.`);
      return 0;
    }

    case 'link': {
      const rawRef = optString(rest[0]);
      if (!rawRef) {
        throw new SilentError(
          'Usage: ton issues link <code|id> [--thread <id>] [--pr <url>] [--repo <owner/repo>] [--pr-number <n>]'
        );
      }
      const threadRaw = optString(options.thread);
      const prRaw = optString(options.pr);
      const repoRaw = optString(options.repo);
      const prNumber = optInt(options.prNumber, '--pr-number', 1);
      const hasPR = Boolean(prRaw || repoRaw || prNumber !== undefined);

      if (threadRaw && hasPR) {
        throw new SilentError(
          'Pass either --thread <id> or --pr <url> / --repo + --pr-number, not both.'
        );
      }
      if (!threadRaw && !hasPR) {
        throw new SilentError(
          'Usage: ton issues link <code|id> [--thread <id>] [--pr <url>] [--repo <owner/repo>] [--pr-number <n>]'
        );
      }

      const ref = await resolveIssueRef(client, rawRef);
      let input: CreateIssueLinkInput;

      if (threadRaw) {
        const threadId = await resolveThreadRef(client, threadRaw, runtime, options);
        input = { kind: 'thread', threadId };
      } else {
        const parsed = prRaw ? parseGitHubPRUrl(prRaw) : {};
        const repo = repoRaw ?? parsed.repo;
        const resolvedPrNumber = prNumber ?? parsed.prNumber;
        const prUrl =
          prRaw ??
          (repo && resolvedPrNumber
            ? `https://github.com/${repo}/pull/${resolvedPrNumber}`
            : undefined);
        if (!prUrl) {
          throw new SilentError(
            'PR link requires --pr <url>, or both --repo <owner/repo> and --pr-number <n>.'
          );
        }
        input = {
          kind: 'pr',
          prUrl,
          repo,
          prNumber: resolvedPrNumber,
        };
      }

      const link = await client.addIssueLink(ref, input);
      if (isJsonMode(options)) {
        writeJson(runtime, link);
        return 0;
      }
      const target =
        link.kind === 'thread'
          ? `thread ${link.threadCode || shortId(link.threadId ?? '')}`
          : `PR ${link.prUrl || (link.prNumber ? `#${link.prNumber}` : '')}`;
      writeLine(runtime, `Linked ${target} to issue ${ref} (link ${link.id}).`);
      return 0;
    }

    case 'unlink': {
      const usage =
        'Usage: ton issues unlink <code|id> (<linkId> | --thread <TH-n|id|me> | --pr <url|#n>)';
      const rawRef = optString(rest[0]);
      const linkRaw = optString(rest[1]);
      const threadRaw = optString(options.thread);
      const prRaw = optString(options.pr);
      const given = [linkRaw, threadRaw, prRaw].filter(Boolean).length;
      if (!rawRef || given !== 1) {
        throw new SilentError(usage);
      }
      const ref = await resolveIssueRef(client, rawRef);
      let threadId: string | undefined;
      let threadCode: string | undefined;
      if (threadRaw) {
        if (isThreadCode(threadRaw)) threadCode = threadRaw.toUpperCase();
        else threadId = await resolveThreadId(client, threadRaw, runtime, options);
      }
      const detail = await client.getIssue(ref);
      const links = detail.links.length > 0 ? detail.links : (detail.issue.links ?? []);
      const link = findIssueLink(links, detail.issue.code || ref, {
        linkId: linkRaw,
        threadId,
        threadCode,
        pr: prRaw,
      });
      await client.removeIssueLink(ref, link.id);
      if (isJsonMode(options)) {
        writeJson(runtime, { ok: true, issue: ref, linkId: link.id, kind: link.kind, action: 'unlink' });
        return 0;
      }
      const what =
        link.kind === 'thread'
          ? `thread ${link.threadCode || shortId(link.threadId ?? '')}`
          : `PR ${link.prNumber ? `#${link.prNumber}` : link.prUrl}`;
      const note =
        link.kind === 'thread' && detail.issue.assignedThreadId && link.threadId === detail.issue.assignedThreadId
          ? ` It is still assigned; \`ton issues assign ${ref} none\` clears that.`
          : '';
      writeLine(runtime, `Removed link ${link.id} (${what}) from issue ${ref}.${note}`);
      return 0;
    }

    case 'comment': {
      const rawRef = optString(rest[0]);
      const body = rest.slice(1).join(' ').trim();
      if (!rawRef || !body) {
        throw new SilentError('Usage: ton issues comment <code|id> "<body...>"');
      }
      const ref = await resolveIssueRef(client, rawRef);
      const threadId = resolveCurrentThreadId(runtime);
      const botId =
        runtime.env.TON618_BOT_ID?.trim() || runtime.resolveCaptainId(options);
      const author =
        botId && (!threadId || threadId === botId)
          ? { kind: 'bot', id: botId }
          : threadId
            ? { kind: 'thread', id: threadId }
            : undefined;

      const comment = await client.addIssueComment(ref, body, author);
      if (isJsonMode(options)) {
        writeJson(runtime, comment);
        return 0;
      }
      writeLine(
        runtime,
        `Added comment ${shortId(comment.id)} on issue ${ref}.`
      );
      return 0;
    }

    case 'import-github': {
      const projectRaw =
        optString(options.project) || runtime.env.TON618_PROJECT_ID?.trim();
      if (!projectRaw) {
        throw new SilentError(
          'Usage: ton issues import-github --project <id> [--captain <id|me>] [--state open|closed|all] [--numbers 1,2,3]'
        );
      }
      const state = oneOf(
        optString(options.state)?.toLowerCase(),
        GITHUB_STATES,
        '--state'
      );
      const numbers = parseNumberList(options.numbers, '--numbers');

      const projectId = await resolveProjectId(client, projectRaw);

      const captainRaw = optString(options.captain);
      const captainId = captainRaw
        ? await resolveCaptainRef(client, captainRaw, runtime, options)
        : undefined;

      const imported = await client.importGitHubIssues({
        projectId,
        captainId,
        state,
        numbers,
      });

      if (isJsonMode(options)) {
        writeJson(runtime, imported);
        return 0;
      }
      if (imported.length === 0) {
        writeLine(runtime, 'Imported 0 GitHub issues (none matched or all already imported).');
        return 0;
      }
      writeLine(
        runtime,
        formatIssueListText(
          imported,
          colorize,
          `Imported ${imported.length} GitHub issue${imported.length === 1 ? '' : 's'}:`
        )
      );
      return 0;
    }

    default:
      throw new SilentError(
        `Unknown issues subcommand "${subcommand}". Usage: ${USAGE}`
      );
  }
};

export const registerIssuesCommand = (
  cli: CAC,
  runtime: TonCommandRuntime
): void => {
  cli
    .command(
      'issues [...args]',
      'Your native ton618 work tracker (not GitHub Issues): issues, sub-issues, links, comments, activity'
    )
    .alias('issue')
    .alias('iss')
    .usage(USAGE)
    .option('--project <id>', 'Project ID, slug, or name (default $TON618_PROJECT_ID on create)')
    .option('--status <status>', 'Status: needs_you|todo|in_progress|in_review|done|cancelled (list/children also accept open)')
    .option('--priority <priority>', 'Priority: urgent|high|normal|low (create, update)')
    .option('--title <title>', 'Issue title (create, update)')
    .option('--description <text>', 'Issue description (create, update)')
    .option('--parent <code|id>', 'Parent issue code or ID ("none" clears on update)')
    .option('--root', 'Only root issues without a parent (list)')
    .option('--all', "List every issue, not just the current bot's (list)")
    .option('--thread <id>', 'Filter by thread (list); thread to link/unlink/assign: TH-n, ID/prefix, or "me"')
    .option('--assignee <thread>', 'Filter by assigned thread ID/code/"me" (list)')
    .option('--mentions <thread>', 'Filter to issues that @mention a thread ID/"me" (list)')
    .option('--assign <threadId>', 'Assign thread TH-n, ID/prefix or "me" ("none" clears on update)')
    .option('--due <date>', 'Due date YYYY-MM-DD or RFC3339 ("none" clears on update)')
    .option('--labels <labels>', 'Comma-separated labels ("none" clears on update)')
    .option('--filter <filter>', 'Events to show: all|comments|agents (events)')
    .option('-q, --query <text>', 'Search issues by title or code (list)')
    .option('--limit <n>', 'Max issues to return (list, children)')
    .option('--pr <url>', 'GitHub PR URL to link (link), or URL/#number to unlink (unlink)')
    .option('--repo <owner/repo>', 'GitHub repository owner/repo for PR link (link)')
    .option('--pr-number <n>', 'GitHub PR number for PR link (link)')
    .option('--state <state>', 'GitHub issue state: open|closed|all (import-github)')
    .option('--numbers <list>', 'Comma-separated GitHub issue numbers to import (import-github)')
    .action((args: string[] | undefined, options: IssuesCommandOptions) =>
      runIssuesCommand((args ?? []).map(String), options, runtime)
    );
};
