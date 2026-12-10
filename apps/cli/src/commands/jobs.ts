import type { BackgroundJob } from '@ton618/core/protocol';
import type { CAC } from 'cac';
import pc from 'picocolors';
import { isJsonMode, shouldColorize } from '../cli/ai-mode';
import { writeJson, writeLine } from '../cli/ai-output';
import type { GlobalCliOptions, TonCommandRuntime } from '../runtime';
import {
  formatRelativeTime,
  formatStatus,
  renderTable,
  shortId,
  truncate,
} from '../ui/format';

export type JobsCommandOptions = GlobalCliOptions & {
  running?: boolean;
  logs?: boolean;
};

export const formatJobsListText = (
  jobs: BackgroundJob[],
  showLogs: boolean,
  colorize: boolean,
  now: Date
): string => {
  const bold = (s: string) => (colorize ? pc.bold(s) : s);
  if (jobs.length === 0) {
    return `${bold('Jobs (0):')}\n  (no background jobs)`;
  }

  const rows = jobs.map((j) => [
    shortId(j.id),
    j.kind,
    formatStatus(j.status, colorize),
    `${j.progress}%`,
    truncate(j.stage, 22),
    formatRelativeTime(j.startedAt, now),
    truncate(j.title + (j.error ? ` [err: ${j.error}]` : ''), 44),
  ]);

  const lines = [
    bold(`Jobs (${jobs.length}):`),
    renderTable(
      ['ID', 'KIND', 'STATUS', 'PROG', 'STAGE', 'STARTED', 'TITLE'],
      rows,
      colorize
    ),
  ];

  if (showLogs) {
    for (const j of jobs) {
      if (j.logs && j.logs.length > 0) {
        lines.push('');
        lines.push(bold(`Logs for ${shortId(j.id)} (${j.title}):`));
        for (const entry of j.logs.slice(-10)) {
          lines.push(`  ${entry}`);
        }
      }
    }
  }

  return lines.join('\n');
};

export const runJobsCommand = async (
  _args: string[],
  options: JobsCommandOptions,
  runtime: TonCommandRuntime
): Promise<number> => {
  const client = runtime.createClient(options);
  let jobs = await client.listJobs();
  if (options.running) {
    jobs = jobs.filter((j) => j.status === 'running');
  }

  if (isJsonMode(options)) {
    writeJson(runtime, jobs);
    return 0;
  }

  writeLine(
    runtime,
    formatJobsListText(
      jobs,
      options.logs === true,
      shouldColorize(options, runtime),
      runtime.now()
    )
  );
  return 0;
};

export const registerJobsCommand = (cli: CAC, runtime: TonCommandRuntime) => {
  cli
    .command(
      'jobs [...args]',
      'List background server jobs (harness installs, cloud devboxes)'
    )
    .alias('job')
    .option('--running', 'Show only currently running jobs')
    .option('--logs', 'Include recent log lines for each job')
    .action((args: string[] | undefined, options: JobsCommandOptions) =>
      runJobsCommand(args ?? [], options, runtime)
    );
};
