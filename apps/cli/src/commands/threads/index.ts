import type { CAC } from 'cac';
import { SilentError } from '../../errors';
import type { TonCommandRuntime } from '../../runtime';
import {
  runThreadsCancelCommand,
  runThreadsCompactCommand,
  runThreadsDeleteCommand,
  runThreadsSendCommand,
  runThreadsSteerCommand,
  runThreadsTellCommand,
  runThreadsUpdateCommand,
} from './control';
import { runCaptainsCommand } from '../captains';
import { runThreadsChatCommand } from './chat';
import { runThreadsCreateCommand } from './create';
import {
  runThreadsAnswerCommand,
  runThreadsApproveCommand,
  runThreadsPlanCommand,
} from './interact';
import { runThreadsListCommand } from './list';
import { runThreadsPeekCommand } from './peek';
import { runThreadsReactCommand } from './react';
import { runThreadsRelatedCommand } from './related';
import { runThreadsForOwnerCommand } from './for-owner';
import { runThreadsGitCommand, runThreadsWhoamiCommand } from './self';
import { runThreadsShowCommand } from './show';
import type { ThreadsCommandOptions } from './types';
import { runThreadsWatchCommand } from './watch';

export const registerThreadsCommand = (
  cli: CAC,
  runtime: TonCommandRuntime
) => {
  cli
    .command(
      'threads [...args]',
      'Inspect, spawn, message, steer, watch, and unblock threads'
    )
    .alias('thread')
    .alias('th')
    .usage('ton threads <list|show|chat|peek|related|whoami|git|create|send|steer|tell|for-owner|react|cancel|compact|update|recruit|release|delete|approve|answer|plan|watch> [...args]')
    .option('--status <status>', 'Filter by status (list)')
    .option('--project <id>', 'Project ID, slug, or name (list, create)')
    .option('--target <id>', 'Execution target ID or name (list, create)')
    .option('--captains-only', 'Show only bot threads (list)')
    .option('--archived', 'Include archived threads (list)')
    .option('-q, --query <text>', 'Search query (list)')
    .option('--limit <n>', 'Max threads to return (list, related)')
    .option('--thread <id>', 'Thread to inspect or react on instead of $TON618_THREAD_ID (whoami, git, related, react)')
    .option('--turn <id>', 'Turn ID to react to (react; default: current/latest turn)')
    .option('--message-key <key>', 'Message bubble key to react to: user | assistant (react; default: user)')
    .option('--toggle', 'Toggle the reaction on/off instead of replacing (react)')
    .option('--clear', 'Clear your reaction on the target message (react)')
    .option('--tail <n>', 'Show last N blocks (show)')
    .option('--full', 'Disable truncation in show output (show)')
    .option('--blocks', 'Include tool calls and thinking blocks (show)')
    .option('--title <title>', 'Thread title (create, update)')
    .option('-m, --message <text>', 'Message text (create, send, steer, tell)')
    .option('--done', 'Your whole job for your captain is finished (tell)')
    .option('--no-reply', 'One-way: never wakes the thread, it reads the message with its next turn (tell)')
    .option('--now', 'Urgent: an idle captain gets it at once (tell)')
    .option('--attach <file>', 'Attach a local file or image; repeatable (create, tell)')
    .option('--drive <path>', "Attach a file of your captain's Drive; repeatable (create, tell)")
    .option('--quote <ref>', 'Hand over a chat message in full, with its images and files; repeatable (create, tell)')
    .option('--from <who>', 'Only messages of person | thread | system | self (chat)')
    .option('--ref <ref>', 'One message in full (chat)')
    .option('--before <turn>', 'Older messages, before this turn number (chat)')
    .option('-o, --output <dir>', 'Save the images and files of --ref there (chat)')
    .option('--crew', 'Assign created thread to the active bot (create)')
    .option('--cwd <path>', 'Working directory (create)')
    .option('--branch <name>', 'Git branch (create)')
    .option('--base <branch>', 'Base git branch for new branch/worktree (create)')
    .option('--worktree', 'Create git worktree for branch (create)')
    .option('--sandbox <new|share|TH-n>', 'Cloud crew: a sandbox of its own (default), any of your crew\'s, or that of one crew thread (create, with --crew)')
    .option('--issue <code|id>', 'Assign an issue (create) or give your crew a new turn for an assigned issue (tell)')
    .option('--flow <FL-n>', "Flow whose step this crew takes (create; with --step <key>, added if new)")
    .option('--step <key>', 'Flow step key the crew takes (create, with --flow)')
    .option('--outcome <OC-n>', "Outcome this crew works for, when it is not on the outcome's plan flow (create; only such crew count toward its budget)")
    .option('--machine <id>', 'Cloud machine ID, prefix, or name to run on (create)')
    .option('--harness <id>', 'Harness: claude-code | codex | opencode')
    .option('--model <key>', 'Model key')
    .option('--route <id>', 'Model route ID')
    .option('--effort <level>', 'Effort: low | medium | high | xhigh | max')
    .option('--fast', 'Enable fast mode')
    .option('--plan-mode', 'Enable read-only plan mode')
    .option('--permission <mode>', 'Permission mode')
    .option('--pin', 'Pin thread (update)')
    .option('--archive', 'Archive thread (update)')
    .option('--answer <k=v>', 'Question answer pair; repeatable (answer)')
    .option('--answers-json <json>', 'JSON answers map (answer)')
    .option('--skip', 'Skip question (answer)')
    .option('--feedback <text>', 'Plan change feedback (plan)')
    .option('--markdown <text>', 'Edited plan markdown (plan)')
    .option('--interval <sec>', 'Poll interval in seconds (watch)')
    .option('--wait-timeout <sec>', 'Watch timeout in seconds (watch)')
    .option('-y, --yes', 'Skip delete confirmation')
    .option('--delete-sandbox', 'Delete the thread also when its cloud sandbox has work (delete)')
    .option('--save-sandbox', 'Save the work in a cloud sandbox that several threads share first (delete)')
    .action((args: string[] | undefined, options: ThreadsCommandOptions) =>
      runThreadsCommand(args ?? [], options, runtime)
    );
};

export const runThreadsCommand = async (
  args: string[],
  options: ThreadsCommandOptions,
  runtime: TonCommandRuntime
): Promise<number> => {
  const [subcommand, ...rest] = args;

  switch (subcommand) {
    case undefined:
    case 'list':
    case 'ls':
      return runThreadsListCommand(options, runtime);
    case 'show':
    case 'get':
    case 'inspect':
      return runThreadsShowCommand(rest[0], options, runtime);
    case 'chat':
      return runThreadsChatCommand(rest[0], options, runtime);
    case 'peek':
    case 'now':
      return runThreadsPeekCommand(rest[0], options, runtime);
    case 'related':
    case 'peers':
      return runThreadsRelatedCommand(rest[0], options, runtime);
    case 'whoami':
    case 'self':
      return runThreadsWhoamiCommand(rest[0], options, runtime);
    case 'git':
      return runThreadsGitCommand(rest[0], options, runtime);
    case 'create':
    case 'new':
    case 'spawn':
      return runThreadsCreateCommand(rest.join(' ') || undefined, options, runtime);
    case 'send':
    case 'msg':
      return runThreadsSendCommand(rest[0], rest.slice(1), options, runtime);
    case 'steer':
      return runThreadsSteerCommand(rest[0], rest.slice(1), options, runtime);
    case 'tell':
      return runThreadsTellCommand(rest[0], rest.slice(1), options, runtime);
    case 'for-owner':
      return runThreadsForOwnerCommand(rest, options, runtime);
    case 'react':
      return runThreadsReactCommand(rest, options, runtime);
    case 'cancel':
    case 'stop':
      return runThreadsCancelCommand(rest[0], options, runtime);
    case 'compact':
      return runThreadsCompactCommand(rest[0], options, runtime);
    case 'update':
      return runThreadsUpdateCommand(rest[0], options, runtime);
    case 'recruit':
    case 'release':
      return runCaptainsCommand(
        args,
        {
          ai: options.ai,
          json: options.json,
          apiUrl: options.apiUrl,
          token: options.token,
          captain: options.captain,
          timeout: options.timeout,
          tree: options.tree,
        },
        runtime
      );
    case 'delete':
    case 'rm':
      return runThreadsDeleteCommand(rest[0], options, runtime);
    case 'approve':
      return runThreadsApproveCommand(rest[0], rest[1], rest[2], options, runtime);
    case 'answer':
      return runThreadsAnswerCommand(rest[0], rest[1], options, runtime);
    case 'plan':
      return runThreadsPlanCommand(rest[0], rest[1], rest[2], options, runtime);
    case 'watch':
    case 'wait':
      return runThreadsWatchCommand(rest[0], options, runtime);
    default:
      throw new SilentError(
        `Unknown threads subcommand "${subcommand}". Usage: ton threads <list|show|chat|peek|related|whoami|git|create|send|steer|tell|for-owner|react|cancel|compact|update|recruit|release|delete|approve|answer|plan|watch>`
      );
  }
};
