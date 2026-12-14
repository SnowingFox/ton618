import type { ThreadActivity } from '@ton618/core/protocol';
import pc from 'picocolors';
import { isJsonMode, shouldColorize } from '../../cli/ai-mode';
import { writeJson, writeLine } from '../../cli/ai-output';
import { withApiHints } from '../../cli/api-errors';
import { SilentError } from '../../errors';
import {
  resolveCurrentThreadId,
  resolveThreadId,
  type GlobalCliOptions,
  type TonCommandRuntime,
} from '../../runtime';
import { formatDuration, formatRelativeTime, formatStatus, truncate } from '../../ui/format';

const THREAD_CODE_RE = /^[A-Za-z][A-Za-z0-9]*-\d+$/;

/**
 * Resolve a thread reference for endpoints that accept a thread id or code: codes (`TH-12`)
 * and full ids pass through, `me` is $TON618_THREAD_ID, anything else resolves as an id
 * prefix or title.
 */
export const resolveThreadRef = async (
  client: ReturnType<TonCommandRuntime['createClient']>,
  raw: string,
  runtime: TonCommandRuntime,
  options?: GlobalCliOptions
): Promise<string> => {
  const trimmed = raw.trim();
  if (THREAD_CODE_RE.test(trimmed)) return trimmed.toUpperCase();
  return resolveThreadId(client, trimmed, runtime, options);
};

/** `running`, `idle`, or `needs you (awaiting_approval)`: the word an agent acts on. */
export const describeThreadState = (status: string, needsYou?: boolean): string => {
  if (needsYou || status.startsWith('awaiting_')) {
    return status === 'error' ? 'error' : `needs you (${status})`;
  }
  return status;
};

const TODO_MARK: Record<string, string> = {
  completed: '[x]',
  in_progress: '[~]',
  pending: '[ ]',
};

/**
 * Plain-text `ton threads peek`: a few short lines an agent can read cheaply. Sections with
 * nothing to say are left out.
 */
export const formatThreadActivityText = (
  act: ThreadActivity,
  colorize: boolean,
  now: Date,
  home?: string
): string => {
  const bold = (s: string) => (colorize ? pc.bold(s) : s);
  const dim = (s: string) => (colorize ? pc.dim(s) : s);
  const label = (name: string) => bold(`${name}:`.padEnd(9));
  const lines: string[] = [];

  const code = act.code || act.threadId.slice(0, 8);
  const state = describeThreadState(act.status, act.needsYou);
  const stateText = colorize ? formatStatus(act.status, true).replace(act.status, state) : state;
  const turn = act.turn;
  const live =
    turn && (turn.status === 'running' || turn.status === 'queued')
      ? `, turn ${turn.index ?? act.turnCount} running ${formatDuration(turn.elapsedMs ?? 0)}`
      : turn
        ? `, last turn ${turn.status}${turn.elapsedMs ? ` in ${formatDuration(turn.elapsedMs)}` : ''} ${formatRelativeTime(turn.completedAt || act.lastActivityAt, now)}`
        : ', no turns yet';
  lines.push(`${bold(code)} ${truncate(act.title || 'untitled', 70)}  [${stateText}${live}]`);

  const role =
    act.role === 'crew'
      ? `crew of ${act.captainCode || act.captainId?.slice(0, 8) || 'a bot'}`
      : act.role;
  const where: string[] = [role];
  if (act.branch) where.push(`branch ${act.branch}`);
  const tree = act.worktreePath || act.cwd;
  if (tree) {
    const shown = home && tree.startsWith(`${home}/`) ? `~${tree.slice(home.length)}` : tree;
    where.push(`${act.worktreePath ? 'worktree' : 'cwd'} ${shown}`);
  }
  lines.push(`${label('Where')}${where.join(' | ')}`);

  const bound: string[] = [];
  for (const iss of act.issues ?? []) {
    bound.push(`${iss.code} (${iss.status}${iss.assigned ? '' : ', linked'}) ${truncate(iss.title, 50)}`);
  }
  if (bound.length > 0) lines.push(`${label('Issue')}${bound.join('; ')}`);
  if (act.pr) {
    const pr = act.pr;
    const state = [pr.isDraft ? 'draft' : '', pr.state ?? ''].filter(Boolean).join(' ');
    lines.push(`${label('PR')}${pr.number ? `#${pr.number} ` : ''}${state ? `${state} ` : ''}${pr.url}`);
  }

  if (turn?.prompt) {
    const from = turn.from ? ` ${dim(`(from ${turn.from})`)}` : '';
    lines.push(`${label('Asked')}${truncate(turn.prompt, 200)}${from}`);
  }
  if (turn?.error) lines.push(`${label('Error')}${truncate(turn.error, 160)}`);
  if (act.lastText) lines.push(`${label('Said')}${truncate(act.lastText, 240)}`);

  const steps = act.steps ?? [];
  if (steps.length > 0) {
    lines.push(bold(`Recent steps (${steps.length}):`));
    for (const step of steps) {
      const mark = step.status && step.status !== 'completed' ? ` ${dim(`[${step.status}]`)}` : '';
      lines.push(`  - ${truncate(step.summary, 100)}${mark}`);
    }
  }

  const todos = act.todos ?? [];
  if (todos.length > 0) {
    const done = todos.filter((t) => t.status === 'completed').length;
    lines.push(bold(`Todos (${done}/${todos.length} done):`));
    for (const todo of todos) {
      lines.push(`  ${TODO_MARK[todo.status] ?? '[ ]'} ${truncate(todo.content, 100)}`);
    }
  }

  const tasks = act.tasks ?? [];
  if (tasks.length > 0) {
    lines.push(bold(`Background (${tasks.length}):`));
    for (const task of tasks) {
      lines.push(`  - ${task.kind}: ${truncate(task.title, 60)}${task.activity ? ` (${truncate(task.activity, 50)})` : ''}`);
    }
  }

  const pending = act.pending ?? [];
  if (pending.length > 0) {
    lines.push(bold(`Waiting on the owner (${pending.length}):`));
    for (const p of pending) lines.push(`  - ${p.kind} ${p.id}: ${truncate(p.summary, 120)}`);
  }
  return lines.join('\n');
};

/** `ton threads peek <id|TH-n|me>`: what another thread is doing right now, in a few lines. */
export const runThreadsPeekCommand = async (
  rawId: string | undefined,
  options: GlobalCliOptions,
  runtime: TonCommandRuntime
): Promise<number> => {
  const ref = rawId?.trim() || resolveCurrentThreadId(runtime);
  if (!ref) {
    throw new SilentError('Usage: ton threads peek <threadId|TH-n|me>');
  }
  const client = runtime.createClient(options);
  return withApiHints(
    { feature: 'thread activity', noun: 'thread', ref, listCommand: 'ton threads list' },
    async () => {
      const id = await resolveThreadRef(client, ref, runtime, options);
      const act = await client.getThreadActivity(id);
      if (isJsonMode(options)) {
        writeJson(runtime, act);
        return 0;
      }
      writeLine(
        runtime,
        formatThreadActivityText(act, shouldColorize(options, runtime), runtime.now(), runtime.env.HOME)
      );
      return 0;
    }
  );
};
