import type {
  Issue,
  IssueComment,
  IssueDetail,
  IssueEvent,
  IssueEventsFilter,
  IssueLink,
} from '@ton618/core/protocol';
import pc from 'picocolors';
import {
  formatRelativeTime,
  formatStatus,
  padVisible,
  renderTable,
  shortId,
  truncate,
  visibleLength,
} from '../ui/format';
import { formatIssueAskDetailLines } from './issue-ask';
import {
  dueDate,
  formatIssueDue,
  formatIssuePriority,
  parseGitHubPRUrl,
} from './issue-format';

/** How many recent events `ton issues show` prints. */
const SHOW_RECENT_EVENTS = 5;

/** Issue status with `needs_you` highlighted (the owner has to act). */
const formatIssueStatus = (status: string, colorize: boolean): string =>
  colorize && status === 'needs_you'
    ? pc.bold(pc.magenta(status))
    : formatStatus(status, colorize);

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
    case 'asked': {
      const q = dataString(event, 'question');
      return q ? `asked: ${oneLine(q, 80)}` : 'asked a question';
    }
    case 'answered': {
      const q = dataString(event, 'question');
      const a = dataString(event, 'answer');
      if (q && a) return `answered ${JSON.stringify(oneLine(q, 48))} → ${oneLine(a, 60)}`;
      return a ? `answered: ${oneLine(a, 80)}` : 'answered';
    }
    case 'skipped': {
      const q = dataString(event, 'question');
      return q ? `skipped: ${oneLine(q, 80)}` : 'skipped the question';
    }
    default:
      return String(event.kind || 'event').replace(/_/g, ' ');
  }
};

/** Comment bodies by id, for `commented` events. */
export const commentBodies = (comments: IssueComment[] | undefined): Map<string, string> =>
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
  if (issue.activeAsk) {
    lines.push(...formatIssueAskDetailLines(issue.activeAsk, label, colorize));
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

/** One-line result of an issue write: code, status, priority, assignee, title. */
export const formatIssueWriteLine = (verb: string, issue: Issue, colorize: boolean): string => {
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
