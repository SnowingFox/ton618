import type { IssueLink, IssuePriority } from '@ton618/core/protocol';
import pc from 'picocolors';
import { SilentError } from '../errors';
import { shortId } from '../ui/format';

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

const DATE_ONLY_RE = /^(\d{4})-(\d{2})-(\d{2})$/;
const DAY_MS = 86_400_000;

/**
 * Parse `--due`: `YYYY-MM-DD`, an RFC3339 time, or `none` (returns null, which clears the due
 * date on update). The value is sent as typed; the server stores it.
 */
export const parseDue = (raw: unknown): string | null | undefined => {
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
export const dueDate = (dueAt: string): string => {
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
