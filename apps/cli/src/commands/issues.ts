import type {
  CreateIssueInput,
  CreateIssueLinkInput,
  Issue,
  IssueDetail,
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
import { resolveIssueRef, resolveIssueUuid } from '../cli/resolve';
import { SilentError } from '../errors';
import {
  resolveCaptainRef,
  resolveCurrentThreadId,
  resolveProjectId,
  resolveThreadId,
  type GlobalCliOptions,
  type TonCommandRuntime,
} from '../runtime';
import {
  formatRelativeTime,
  formatStatus,
  renderTable,
  shortId,
  truncate,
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
  'ton issues <list|show|create|update|delete|link|unlink|comment|import-github> [...args]';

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

const GH_PR_URL_RE =
  /^https?:\/\/github\.com\/([A-Za-z0-9._-]+\/[A-Za-z0-9._-]+)\/pull\/(\d+)/i;

export const parseGitHubPRUrl = (
  url: string
): { repo?: string; prNumber?: number } => {
  const match = GH_PR_URL_RE.exec(url.trim());
  if (!match) return {};
  const repo = match[1];
  const prNumber = Number(match[2]);
  return {
    repo: repo || undefined,
    prNumber: Number.isInteger(prNumber) && prNumber > 0 ? prNumber : undefined,
  };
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
    case 'medium':
      return pc.cyan(value);
    case 'low':
      return pc.dim(value);
    default:
      return value;
  }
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

  const rows = issues.map((iss) => [
    iss.code || shortId(iss.id),
    formatStatus(iss.status, colorize),
    formatIssuePriority(iss.priority, colorize),
    truncate(iss.title, 44),
    formatIssueSubsCell(iss),
    formatIssueThreadCell(iss),
    formatIssuePRsCell(iss),
  ]);

  return [
    bold(title),
    renderTable(
      ['CODE', 'STATUS', 'PRI', 'TITLE', 'SUBS', 'THREAD', 'PRS'],
      rows,
      colorize
    ),
  ].join('\n');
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
    `${label('Status')}${formatStatus(issue.status, colorize)}`,
    `${label('Priority')}${formatIssuePriority(issue.priority, colorize)}`,
  ];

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
          formatStatus(sub.status, colorize),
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

  return lines.join('\n');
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

      const captainRaw = optString(options.captain);
      const captainId = captainRaw
        ? await resolveCaptainRef(client, captainRaw, runtime, options)
        : undefined;

      const parentRaw = optString(options.parent);
      const parentIssueId = parentRaw
        ? await resolveIssueUuid(client, parentRaw)
        : undefined;

      const threadRaw = optString(options.thread);
      const threadId = threadRaw
        ? await resolveThreadId(client, threadRaw, runtime, options)
        : undefined;

      const issues = await client.listIssues({
        projectId,
        captainId,
        status,
        parentIssueId,
        rootOnly: options.root ? true : undefined,
        threadId,
        q: optString(options.query),
        limit,
      });

      if (isJsonMode(options)) {
        writeJson(runtime, issues);
        return 0;
      }
      writeLine(runtime, formatIssueListText(issues, colorize));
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

    case 'create':
    case 'new': {
      const title =
        optString(options.title) ??
        (rest.length > 0 ? rest.join(' ').trim() : undefined);
      if (!title) {
        throw new SilentError(
          'Usage: ton issues create --title "..." [--project <id>] [--captain <id|me>] [--description "..."] [--status <s>] [--priority <p>] [--parent <code|id>] [--assign <threadId>] [--labels a,b]'
        );
      }

      const status = parseIssueStatus(options.status);
      const priority = parseIssuePriority(options.priority);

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
        ? await resolveThreadId(client, assignRaw, runtime, options)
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
      };

      const created = await client.createIssue(input);
      if (isJsonMode(options)) {
        writeJson(runtime, created);
        return 0;
      }
      writeLine(
        runtime,
        [
          `Created issue ${created.code} (${shortId(created.id)})`,
          `status=${formatStatus(created.status, colorize)}`,
          `priority=${created.priority}`,
          `title=${JSON.stringify(created.title)}`,
        ].join('  ')
      );
      return 0;
    }

    case 'update': {
      const rawRef = optString(rest[0]);
      if (!rawRef) {
        throw new SilentError(
          'Usage: ton issues update <code|id> [--title "..."] [--description "..."] [--status <s>] [--priority <p>] [--parent <code|id|none>] [--assign <threadId|none>] [--labels a,b]'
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
            : await resolveThreadId(client, rawAssign, runtime, options);
      }
      if (options.captain !== undefined) {
        const rawCaptain = String(options.captain).trim();
        patch.captainId =
          rawCaptain === '' || rawCaptain.toLowerCase() === 'none'
            ? null
            : await resolveCaptainRef(client, rawCaptain, runtime, options);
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
          'No update fields specified (pass e.g. --title, --description, --status, --priority, --parent, --assign, or --labels).'
        );
      }

      const updated = await client.updateIssue(ref, patch);
      if (isJsonMode(options)) {
        writeJson(runtime, updated);
        return 0;
      }
      writeLine(
        runtime,
        [
          `Updated issue ${updated.code} (${shortId(updated.id)})`,
          `status=${formatStatus(updated.status, colorize)}`,
          `priority=${updated.priority}`,
          `title=${JSON.stringify(updated.title)}`,
        ].join('  ')
      );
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
        const threadId = await resolveThreadId(client, threadRaw, runtime, options);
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
      const rawRef = optString(rest[0]);
      const linkId = optString(rest[1]);
      if (!rawRef || !linkId) {
        throw new SilentError('Usage: ton issues unlink <code|id> <linkId>');
      }
      const ref = await resolveIssueRef(client, rawRef);
      await client.removeIssueLink(ref, linkId);
      if (isJsonMode(options)) {
        writeJson(runtime, { ok: true, issue: ref, linkId, action: 'unlink' });
        return 0;
      }
      writeLine(runtime, `Removed link ${linkId} from issue ${ref}.`);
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
      'Track issues, sub-issues, thread/PR links, comments, and GitHub imports'
    )
    .alias('issue')
    .alias('iss')
    .usage(USAGE)
    .option('--project <id>', 'Project ID, slug, or name (default $TON618_PROJECT_ID on create)')
    .option('--status <status>', 'Status: todo|in_progress|in_review|done|cancelled (list also accepts open)')
    .option('--priority <priority>', 'Priority: none|low|medium|high|urgent (create, update)')
    .option('--title <title>', 'Issue title (create, update)')
    .option('--description <text>', 'Issue description (create, update)')
    .option('--parent <code|id>', 'Parent issue code or ID ("none" clears on update)')
    .option('--root', 'Only root issues without a parent (list)')
    .option('--thread <id>', 'Filter by thread ID/prefix/"me" (list) or link a thread (link)')
    .option('--assign <threadId>', 'Assign thread ID/prefix/"me" ("none" clears on update)')
    .option('--labels <labels>', 'Comma-separated labels ("none" clears on update)')
    .option('-q, --query <text>', 'Search issues by title or code (list)')
    .option('--limit <n>', 'Max issues to return (list)')
    .option('--pr <url>', 'GitHub PR URL to link (link)')
    .option('--repo <owner/repo>', 'GitHub repository owner/repo for PR link (link)')
    .option('--pr-number <n>', 'GitHub PR number for PR link (link)')
    .option('--state <state>', 'GitHub issue state: open|closed|all (import-github)')
    .option('--numbers <list>', 'Comma-separated GitHub issue numbers to import (import-github)')
    .action((args: string[] | undefined, options: IssuesCommandOptions) =>
      runIssuesCommand((args ?? []).map(String), options, runtime)
    );
};
