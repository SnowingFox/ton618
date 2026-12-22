import type { CAC } from 'cac';
import pc from 'picocolors';
import { isJsonMode, shouldColorize } from '../cli/ai-mode';
import { writeJson, writeLine } from '../cli/ai-output';
import { oneOf, optInt, optString } from '../cli/args';
import { resolveIssueRef, resolveIssueUuid } from '../cli/resolve';
import { SilentError } from '../errors';
import {
  isThreadCode,
  resolveCaptainRef,
  resolveCurrentThreadId,
  resolveProjectId,
  resolveThreadId,
  resolveThreadRef,
  type TonCommandRuntime,
} from '../runtime';
import { runIssueAskCommand } from './issue-ask';
import {
  findIssueLink,
  formatIssueDue,
  formatIssuePriority,
  parseGitHubPRUrl,
} from './issue-format';
import {
  runIssuesCommentCommand,
  runIssuesImportGitHubCommand,
  runIssuesLinkCommand,
  runIssuesUnlinkCommand,
} from './issues-links';
import {
  EVENT_FILTERS,
  parseListStatus,
  type IssuesCommandOptions,
} from './issues-options';
import {
  commentBodies,
  describeIssueEvent,
  formatIssueChildrenText,
  formatIssueDetailText,
  formatIssueEventLines,
  formatIssueEventsText,
  formatIssueListText,
} from './issues-render';
import {
  runIssuesAssignCommand,
  runIssuesCreateCommand,
  runIssuesDeleteCommand,
  runIssuesStatusCommand,
  runIssuesUpdateCommand,
} from './issues-write';

export {
  describeIssueEvent,
  findIssueLink,
  formatIssueChildrenText,
  formatIssueDetailText,
  formatIssueDue,
  formatIssueEventLines,
  formatIssueEventsText,
  formatIssueListText,
  formatIssuePriority,
  parseGitHubPRUrl,
  type IssuesCommandOptions,
};

const USAGE =
  'ton issues <list|show|children|events|create|update|status|assign|ask|delete|link|unlink|comment|import-github> [...args]';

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
        ? await resolveThreadRef(client, assigneeRaw, runtime, options)
        : undefined;

      const mentionsRaw = optString(options.mentions);
      let mentions: string | undefined;
      if (mentionsRaw) {
        if (mentionsRaw.trim() === 'me') {
          mentions = await resolveThreadId(client, 'me', runtime, options);
        } else {
          try {
            mentions = await resolveThreadId(client, mentionsRaw, runtime, options);
          } catch (error) {
            if (error instanceof SilentError && /not found/i.test(error.message)) {
              // GET /api/issues?mentions= also matches arbitrary @<value> tokens and deleted thread codes.
              mentions = isThreadCode(mentionsRaw) ? mentionsRaw.trim().toUpperCase() : mentionsRaw.trim();
            } else {
              throw error;
            }
          }
        }
      }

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

    case 'status':
      return runIssuesStatusCommand(client, rest, options, runtime, colorize);

    case 'assign':
      return runIssuesAssignCommand(client, rest, options, runtime, colorize);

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
    case 'new':
      return runIssuesCreateCommand(client, rest, options, runtime, colorize);

    case 'update':
      return runIssuesUpdateCommand(client, rest, options, runtime, colorize);

    case 'delete':
    case 'rm':
      return runIssuesDeleteCommand(client, rest, options, runtime);

    case 'link':
      return runIssuesLinkCommand(client, rest, options, runtime);

    case 'unlink':
      return runIssuesUnlinkCommand(client, rest, options, runtime);

    case 'ask':
      return runIssueAskCommand(rest, options, runtime, colorize);

    case 'comment':
      return runIssuesCommentCommand(client, rest, options, runtime);

    case 'import-github':
      return runIssuesImportGitHubCommand(client, options, runtime, colorize);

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
    .option('--question <text>', 'One-sentence question for the owner (ask)')
    .option('--option <choice>', 'Selectable option, repeat up to 4 times (ask)')
    .option('--context <text>', 'Optional short context for the question (ask)')
    .option('--for <who>', 'Who the question is directed at (ask)')
    .option('--confirm', 'Add a single "Done" confirmation option when no --option is passed (ask)')
    .option('--no-other', 'Say that you expect one of the options; people can still answer in their own words (ask)')
    .option('--state <state>', 'GitHub issue state: open|closed|all (import-github)')
    .option('--numbers <list>', 'Comma-separated GitHub issue numbers to import (import-github)')
    .action((args: string[] | undefined, options: IssuesCommandOptions) =>
      runIssuesCommand((args ?? []).map(String), options, runtime)
    );
};
