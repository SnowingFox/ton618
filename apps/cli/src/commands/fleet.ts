import type { FleetSummary, FleetThreadStatus } from '@ton618/core/protocol';
import type { CAC } from 'cac';
import pc from 'picocolors';
import { isJsonMode, shouldColorize } from '../cli/ai-mode';
import { writeJson, writeLine } from '../cli/ai-output';
import { optString } from '../cli/args';
import type { GlobalCliOptions, TonCommandRuntime } from '../runtime';
import {
  formatCost,
  formatRelativeTime,
  formatStatus,
  renderTable,
  shortId,
  truncate,
} from '../ui/format';
import { formatWhere } from '../ui/git';

export type FleetCommandOptions = GlobalCliOptions & {
  attention?: boolean;
  working?: boolean;
  stale?: boolean;
  tasksOnly?: boolean;
};

export const isStaleRunningThread = (t: FleetThreadStatus): boolean =>
  t.status === 'running' && t.liveActive === false;

export const filterFleetSummary = (
  summary: FleetSummary,
  options: FleetCommandOptions,
  activeCaptainId?: string
): FleetSummary => {
  let threads = summary.threads;
  let captainFilter: string | undefined;

  const captainOpt = optString(options.captain);
  if (captainOpt) {
    captainFilter = captainOpt === 'me' ? activeCaptainId : captainOpt;
  }

  if (captainFilter) {
    const lower = captainFilter.toLowerCase();
    threads = threads.filter(
      (t) =>
        t.captainId?.toLowerCase().startsWith(lower) ||
        t.threadId.toLowerCase().startsWith(lower)
    );
  }
  if (options.attention) {
    threads = threads.filter((t) => t.needsAttention);
  }
  if (options.working) {
    threads = threads.filter(
      (t) =>
        t.status === 'running' ||
        t.status === 'awaiting_approval' ||
        t.status === 'awaiting_question' ||
        t.status === 'awaiting_plan'
    );
  }
  if (options.stale) {
    threads = threads.filter(isStaleRunningThread);
  }

  const threadIds = new Set(threads.map((t) => t.threadId));
  const activeTasks =
    options.attention || options.working || options.stale || captainFilter
      ? summary.activeTasks.filter(
          (task) => !task.threadId || threadIds.has(task.threadId)
        )
      : summary.activeTasks;

  return {
    ...summary,
    threads,
    activeTasks,
  };
};

export const formatFleetSummaryText = (
  summary: FleetSummary,
  options: FleetCommandOptions,
  colorize: boolean,
  now: Date,
  activeCaptainId?: string,
  home?: string
): string => {
  const lines: string[] = [];
  const bold = (s: string) => (colorize ? pc.bold(s) : s);
  const dim = (s: string) => (colorize ? pc.dim(s) : s);

  const staleCount = summary.threads.filter(isStaleRunningThread).length;
  const headerParts = [
    `${summary.totalThreads} threads`,
    `${summary.workingCount} working`,
    `${summary.waitingCount} waiting`,
    `${summary.needsAttentionCount} needs-attention`,
    `${summary.idleCount} idle`,
    `${summary.activeTasks.length} active tasks`,
  ];
  if (staleCount > 0) {
    headerParts.push(
      colorize ? pc.yellow(`${staleCount} stale`) : `${staleCount} stale`
    );
  }
  lines.push(`${bold('Fleet:')} ${headerParts.join(' | ')}`);

  if (!options.tasksOnly) {
    if (summary.captains.length > 0) {
      lines.push('');
      lines.push(bold(`Bots (${summary.captains.length}):`));
      const captainRows = summary.captains.map((c) => {
        const isSelf = activeCaptainId && c.id === activeCaptainId;
        const name = isSelf ? `${c.title} (you)` : c.title;
        return [
          shortId(c.id),
          name,
          formatStatus(c.status, colorize),
          `${c.openCrewCount}/${c.crewCount} crew`,
          c.needsYou
            ? colorize
              ? pc.yellow('NEEDS_YOU')
              : 'NEEDS_YOU'
            : dim('ok'),
          truncate(c.preview || c.captainDescription, 50),
        ];
      });
      lines.push(
        renderTable(
          ['ID', 'BOT', 'STATUS', 'CREW', 'ATTN', 'PREVIEW'],
          captainRows,
          colorize
        )
      );
    }

    lines.push('');
    lines.push(bold(`Threads (${summary.threads.length}):`));
    if (summary.threads.length === 0) {
      lines.push('  (no matching threads)');
    } else {
      const threadRows = summary.threads.map((t) => {
        const staleTag = isStaleRunningThread(t)
          ? colorize
            ? ` ${pc.yellow('[stale]')}`
            : ' [stale]'
          : '';
        const liveTag =
          t.status === 'running' && t.liveActive === true
            ? colorize
              ? ` ${pc.green('[live]')}`
              : ' [live]'
            : '';
        const statusCell = `${formatStatus(t.status, colorize)}${liveTag}${staleTag}`;

        const metaParts: string[] = [t.harness];
        if (t.activeTasksCount > 0) metaParts.push(`tasks:${t.activeTasksCount}`);
        if (activeCaptainId && t.captainId === activeCaptainId) {
          metaParts.push('crew:yours');
        } else if (t.captainId) {
          metaParts.push(`bot:${shortId(t.captainId, 6)}`);
        }

        return [
          shortId(t.threadId),
          statusCell,
          truncate(t.title || 'untitled', 32),
          formatWhere(t, home, 32),
          metaParts.join(' '),
          formatCost(t.totalCostUsd),
          formatRelativeTime(t.lastActivityAt, now),
          truncate(t.lastPreview, 44),
        ];
      });
      lines.push(
        renderTable(
          ['ID', 'STATUS', 'TITLE', 'WHERE', 'INFO', 'COST', 'ACTIVE', 'PREVIEW'],
          threadRows,
          colorize
        )
      );
    }
  }

  if (summary.activeTasks.length > 0 || options.tasksOnly) {
    lines.push('');
    lines.push(bold(`Active tasks (${summary.activeTasks.length}):`));
    if (summary.activeTasks.length === 0) {
      lines.push('  (no active tasks)');
    } else {
      const taskRows = summary.activeTasks.map((task) => [
        task.taskId || task.id || '-',
        task.threadId ? shortId(task.threadId) : '-',
        task.kind,
        formatStatus(task.status, colorize),
        formatRelativeTime(task.startedAt, now),
        truncate(task.title, 40),
        truncate(task.liveActivity, 28),
      ]);
      lines.push(
        renderTable(
          ['TASK_ID', 'THREAD', 'KIND', 'STATUS', 'STARTED', 'TITLE', 'ACTIVITY'],
          taskRows,
          colorize
        )
      );
    }
  }

  return lines.join('\n');
};

export const runFleetCommand = async (
  options: FleetCommandOptions,
  runtime: TonCommandRuntime
): Promise<number> => {
  const client = runtime.createClient(options);
  const rawSummary = await client.getFleetSummary();
  const activeCaptainId = runtime.resolveCaptainId(options);
  const filtered = filterFleetSummary(rawSummary, options, activeCaptainId);

  if (isJsonMode(options)) {
    writeJson(runtime, filtered);
    return 0;
  }

  writeLine(
    runtime,
    formatFleetSummaryText(
      filtered,
      options,
      shouldColorize(options, runtime),
      runtime.now(),
      activeCaptainId,
      runtime.env.HOME
    )
  );
  return 0;
};

export const registerFleetCommand = (cli: CAC, runtime: TonCommandRuntime) => {
  cli
    .command(
      'fleet',
      'Inspect live fleet status across threads, bots, and active tasks'
    )
    .option('--attention', 'Show only threads needing attention')
    .option('--working', 'Show only running or waiting threads')
    .option('--stale', 'Show only running threads without a live coordinator turn')
    .option('--tasks-only', 'Show only active background tasks')
    .action((options: FleetCommandOptions) => runFleetCommand(options, runtime));
};
