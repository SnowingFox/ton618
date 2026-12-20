import type {
  IssueEventsFilter,
  IssuePriority,
  IssueStatus,
} from '@ton618/core/protocol';
import { oneOf, optList, optString } from '../cli/args';
import { SilentError } from '../errors';
import type { GlobalCliOptions } from '../runtime';
import type { IssueAskCliOptions } from './issue-ask';

export type IssuesCommandOptions = GlobalCliOptions &
  IssueAskCliOptions & {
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

export const ISSUE_STATUSES: readonly IssueStatus[] = [
  'needs_you',
  'todo',
  'in_progress',
  'in_review',
  'done',
  'cancelled',
];

export const ISSUE_LIST_STATUSES: readonly (IssueStatus | 'open')[] = [
  ...ISSUE_STATUSES,
  'open',
];

export const ISSUE_PRIORITIES: readonly IssuePriority[] = [
  'urgent',
  'high',
  'normal',
  'low',
];

export const GITHUB_STATES = ['open', 'closed', 'all'] as const;

export const EVENT_FILTERS: readonly IssueEventsFilter[] = ['all', 'comments', 'agents'];

export const NONE_VALUES = new Set(['', 'none', 'nobody', '-']);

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

export const parseIssueStatus = (raw: unknown): IssueStatus | undefined =>
  oneOf(normalizeStatusToken(optString(raw)), ISSUE_STATUSES, '--status');

export const parseListStatus = (raw: unknown): IssueStatus | 'open' | undefined =>
  oneOf(normalizeStatusToken(optString(raw)), ISSUE_LIST_STATUSES, '--status');

export const parseIssuePriority = (raw: unknown): IssuePriority | undefined =>
  oneOf(normalizePriorityToken(optString(raw)), ISSUE_PRIORITIES, '--priority');

export const parseNumberList = (raw: unknown, flag: string): number[] | undefined => {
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
