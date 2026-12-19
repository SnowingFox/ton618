import type { FleetBackgroundTask } from '@galaxia/core/protocol';
import type { CAC } from 'cac';
import pc from 'picocolors';
import { isJsonMode, shouldColorize } from '../cli/ai-mode';
import { writeJson, writeLine } from '../cli/ai-output';
import { SilentError } from '../errors';
import {
  resolveThreadId,
  type GlobalCliOptions,
  type GalaxiaCommandRuntime,
} from '../runtime';
import {
  formatDurationMs,
  formatRelativeTime,
  formatStatus,
  renderTable,
  shortId,
  truncate,
} from '../ui/format';

export type TasksCommandOptions = GlobalCliOptions & {
  thread?: string;
  all?: boolean;
};

export const formatTaskListText = (
  tasks: FleetBackgroundTask[],
  heading: string,
  colorize: boolean,
  now: Date
): string => {
  const bold = (s: string) => (colorize ? pc.bold(s) : s);
  if (tasks.length === 0) {
    return `${bold(`${heading} (0):`)}\n  (no tasks found)`;
  }

  const rows = tasks.map((task) => [
    task.taskId || task.id || '-',
    task.threadId ? shortId(task.threadId) : '-',
    task.kind,
    formatStatus(task.status, colorize),
    task.durationMs !== undefined
      ? formatDurationMs(task.durationMs)
      : formatRelativeTime(task.startedAt, now),
    truncate(task.title, 40),
    truncate(task.liveActivity || task.error, 34),
  ]);

  return [
    bold(`${heading} (${tasks.length}):`),
    renderTable(
      ['TASK_ID', 'THREAD', 'KIND', 'STATUS', 'TIME', 'TITLE', 'ACTIVITY'],
      rows,
      colorize
    ),
  ].join('\n');
};

export const runTasksCommand = async (
  args: string[],
  options: TasksCommandOptions,
  runtime: GalaxiaCommandRuntime
): Promise<number> => {
  const [subcommand, ...rest] = args;
  const client = runtime.createClient(options);
  const colorize = shouldColorize(options, runtime);

  switch (subcommand) {
    case undefined:
    case 'list':
    case 'ls': {
      if (options.thread) {
        const threadId = await resolveThreadId(
          client,
          options.thread,
          runtime,
          options
        );
        const detail = await client.getThread(threadId, undefined, { includeTasks: true });
        const allTasks: FleetBackgroundTask[] = (
          detail.tasks && detail.tasks.length > 0
            ? detail.tasks
            : detail.blocks
                .filter((b) => b.kind === 'task')
                .map((b) => b.task)
        ).map((t) => ({ ...t, threadId }));

        const tasks = options.all
          ? allTasks
          : allTasks.filter(
              (t) => t.status === 'running' || t.status === 'waiting'
            );

        if (isJsonMode(options)) {
          writeJson(runtime, tasks);
          return 0;
        }
        writeLine(
          runtime,
          formatTaskListText(
            tasks,
            options.all
              ? `All tasks for thread ${shortId(threadId)}`
              : `Active tasks for thread ${shortId(threadId)}`,
            colorize,
            runtime.now()
          )
        );
        return 0;
      }

      const summary = await client.getFleetSummary();
      const tasks = summary.activeTasks ?? [];
      if (isJsonMode(options)) {
        writeJson(runtime, tasks);
        return 0;
      }
      writeLine(
        runtime,
        formatTaskListText(tasks, 'Active fleet tasks', colorize, runtime.now())
      );
      return 0;
    }

    case 'stop': {
      const [rawThreadId, taskId] = rest;
      if (!rawThreadId || !taskId) {
        throw new SilentError('Usage: galaxia tasks stop <threadId> <taskId>');
      }
      const threadId = await resolveThreadId(
        client,
        rawThreadId,
        runtime,
        options
      );
      await client.stopTask(threadId, taskId);
      if (isJsonMode(options)) {
        writeJson(runtime, { ok: true, threadId, taskId, action: 'stop' });
        return 0;
      }
      writeLine(
        runtime,
        `Stopped task ${taskId} on thread ${shortId(threadId)}.`
      );
      return 0;
    }

    default:
      throw new SilentError(
        `Unknown tasks subcommand "${subcommand}". Usage: galaxia tasks <list|stop>`
      );
  }
};

export const registerTasksCommand = (cli: CAC, runtime: GalaxiaCommandRuntime) => {
  cli
    .command(
      'tasks [...args]',
      'Inspect and stop background subagent/shell tasks'
    )
    .alias('task')
    .usage('galaxia tasks <list|stop> [...args]')
    .option('--thread <id>', 'Filter tasks to one thread (list)')
    .option('--all', 'Include completed/stopped tasks when --thread is set (list)')
    .action((args: string[] | undefined, options: TasksCommandOptions) =>
      runTasksCommand(args ?? [], options, runtime)
    );
};
