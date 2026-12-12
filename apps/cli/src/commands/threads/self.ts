import type { Thread, ThreadGitInfo } from '@ton618/core/protocol';
import pc from 'picocolors';
import { isJsonMode, shouldColorize } from '../../cli/ai-mode';
import { writeJson, writeLine } from '../../cli/ai-output';
import { optString } from '../../cli/args';
import { SilentError } from '../../errors';
import {
  resolveCurrentThreadId,
  resolveThreadId,
  type TonCommandRuntime,
} from '../../runtime';
import { formatStatus } from '../../ui/format';
import { formatThreadGitText } from '../../ui/git';
import type { ThreadsGitOptions } from './types';

const NOT_IN_THREAD =
  'Not inside a ton618 thread: $TON618_THREAD_ID is unset. Pass --thread <id> to inspect another thread.';

/** Text for `ton threads whoami`: identity, role, and where the thread works. */
export const formatWhoamiText = (
  thread: Thread,
  git: ThreadGitInfo | undefined,
  captainId: string | undefined,
  colorize: boolean
): string => {
  const label = (name: string) => {
    const padded = `${name}:`.padEnd(15);
    return colorize ? pc.bold(padded) : padded;
  };
  const role = thread.isCaptain
    ? 'bot'
    : thread.captainId
      ? 'crew'
      : 'standalone';
  const branch = git?.head?.branch || thread.branch || git?.branch;
  const lines = [
    `${label('Thread')}${thread.id}`,
    `${label('Title')}${thread.title || 'untitled'}`,
    `${label('Status')}${formatStatus(thread.status, colorize)}`,
    `${label('Role')}${role}`,
    `${label('Harness')}${thread.harness}${thread.modelKey ? ` (${thread.modelKey})` : ''}`,
    `${label('Target')}${thread.targetId || git?.targetId || '-'}`,
    `${label('Project')}${thread.projectId || git?.projectId || '-'}`,
    `${label('Cwd')}${thread.cwd || '-'}`,
    `${label('Branch')}${branch || (git?.head?.detached ? '(detached)' : '-')}`,
    `${label('Worktree')}${thread.worktreePath || git?.worktreePath || '-'}`,
    `${label('Effective cwd')}${git?.effectiveCwd || thread.worktreePath || thread.cwd || '-'}`,
    `${label('Captain')}${captainId || '-'}`,
  ];
  return lines.join('\n');
};

/**
 * `ton threads whoami`: who the calling agent is ($TON618_THREAD_ID or --thread)
 * and where it works (cwd, branch, worktree).
 */
export const runThreadsWhoamiCommand = async (
  rawId: string | undefined,
  options: ThreadsGitOptions,
  runtime: TonCommandRuntime
): Promise<number> => {
  const ref = optString(rawId) || optString(options.thread);
  const client = runtime.createClient(options);
  let threadId: string;
  if (ref) {
    threadId = await resolveThreadId(client, ref, runtime, options);
  } else {
    const envId = resolveCurrentThreadId(runtime);
    if (!envId) {
      throw new SilentError(NOT_IN_THREAD);
    }
    threadId = envId;
  }

  const [detail, git] = await Promise.all([
    client.getThread(threadId),
    client.getThreadGit(threadId).catch(() => undefined),
  ]);
  const thread = detail.thread;
  const captainId = thread.isCaptain
    ? thread.id
    : thread.captainId ||
      (threadId === resolveCurrentThreadId(runtime)
        ? runtime.env.TON618_CAPTAIN_ID?.trim() || undefined
        : undefined);

  if (isJsonMode(options)) {
    writeJson(runtime, { thread, git: git ?? null, captainId: captainId ?? null });
    return 0;
  }
  writeLine(
    runtime,
    formatWhoamiText(thread, git, captainId, shouldColorize(options, runtime))
  );
  return 0;
};

/** `ton threads git <id|me>`: branch, effective cwd, worktree, and dirty state of a thread. */
export const runThreadsGitCommand = async (
  rawId: string | undefined,
  options: ThreadsGitOptions,
  runtime: TonCommandRuntime
): Promise<number> => {
  const ref = optString(rawId) || optString(options.thread);
  const client = runtime.createClient(options);
  let threadId: string | undefined;
  if (ref) {
    threadId = await resolveThreadId(client, ref, runtime, options);
  } else {
    threadId = resolveCurrentThreadId(runtime);
  }
  if (!threadId) {
    throw new SilentError('Usage: ton threads git <threadId|me>');
  }

  const git = await client.getThreadGit(threadId);
  if (isJsonMode(options)) {
    writeJson(runtime, git);
    return 0;
  }
  writeLine(
    runtime,
    formatThreadGitText(git, shouldColorize(options, runtime), runtime.env.HOME)
  );
  return 0;
};
