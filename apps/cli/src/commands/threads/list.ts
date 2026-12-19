import type { Thread } from '@galaxia/core/protocol';
import pc from 'picocolors';
import { isJsonMode, shouldColorize } from '../../cli/ai-mode';
import { writeJson, writeLine } from '../../cli/ai-output';
import {
  resolveCaptainRef,
  resolveProjectId,
  resolveTargetId,
  type GalaxiaCommandRuntime,
} from '../../runtime';
import {
  formatCost,
  formatRelativeTime,
  formatStatus,
  renderTable,
  shortId,
  truncate,
} from '../../ui/format';
import { pathBasename } from '../../ui/git';
import type { ThreadsListOptions } from './types';

export const formatThreadListText = (
  threads: Thread[],
  colorize: boolean,
  now: Date
): string => {
  const bold = (s: string) => (colorize ? pc.bold(s) : s);
  if (threads.length === 0) {
    return `${bold('Threads (0):')}\n  (no threads found)`;
  }

  const rows = threads.map((t) => {
    const role = t.isCaptain
      ? colorize
        ? pc.magenta('bot')
        : 'bot'
      : t.captainId
        ? `crew:${shortId(t.captainId, 6)}`
        : '-';
    return [
      shortId(t.id),
      formatStatus(t.status, colorize),
      truncate(t.title || 'untitled', 32),
      t.harness,
      t.modelKey ? truncate(t.modelKey, 20) : '-',
      t.branch ? truncate(t.branch, 24) : '-',
      t.worktreePath ? truncate(pathBasename(t.worktreePath), 20) : '-',
      role,
      formatCost(t.totalCostUsd),
      formatRelativeTime(t.lastActivityAt, now),
    ];
  });

  return [
    bold(`Threads (${threads.length}):`),
    renderTable(
      [
        'ID',
        'STATUS',
        'TITLE',
        'HARNESS',
        'MODEL',
        'BRANCH',
        'WORKTREE',
        'ROLE',
        'COST',
        'ACTIVE',
      ],
      rows,
      colorize
    ),
  ].join('\n');
};

export const runThreadsListCommand = async (
  options: ThreadsListOptions,
  runtime: GalaxiaCommandRuntime
): Promise<number> => {
  const client = runtime.createClient(options);

  let captainId: string | undefined;
  if (options.captain) {
    captainId = await resolveCaptainRef(
      client,
      options.captain,
      runtime,
      options
    );
  }

  let projectId: string | undefined;
  if (options.project) {
    projectId = await resolveProjectId(client, options.project);
  }

  let targetId: string | undefined;
  if (options.target) {
    targetId = await resolveTargetId(client, options.target);
  }

  const threads = await client.listThreads({
    status: options.status,
    projectId,
    targetId,
    captainId,
    isCaptain: options.captainsOnly ? true : undefined,
    archived: options.archived ? true : undefined,
    q: options.query,
    limit: options.limit ?? 50,
  });

  if (isJsonMode(options)) {
    writeJson(runtime, threads);
    return 0;
  }

  writeLine(
    runtime,
    formatThreadListText(threads, shouldColorize(options, runtime), runtime.now())
  );
  return 0;
};
