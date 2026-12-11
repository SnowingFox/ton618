import type { HelpCommand } from './types';

export const TASKS_GROUP_COMMAND: HelpCommand = {
  name: 'tasks',
  description: 'Inspect and stop background subagent/shell tasks across the fleet',
  usageText: 'ton tasks <list|stop> [...args] [options]',
  subcommands: [
    ['tasks list [--thread <id>] [--all]', 'List active tasks across the fleet (or all tasks for one thread)'],
    ['tasks stop <threadId> <taskId>', 'Stop a running background task on a thread'],
  ],
  options: [
    ['--thread <id>', 'Filter tasks to a single thread (ID or prefix)'],
    ['--all', 'When combined with --thread, include completed/stopped tasks too'],
  ],
  exampleGroups: [
    {
      title: 'Background tasks',
      examples: [
        ['ton tasks list', 'List all active background subagents and shell monitors across the workspace.'],
        ['ton tasks list --thread 6fabdd86 --all', 'Inspect every task (running & finished) on one thread.'],
        ['ton tasks stop 6fabdd86 bbdiq097y', 'Stop a running or stuck background task.'],
      ],
    },
  ],
  notes: ['Alias: "task".'],
};

export const JOBS_HELP_COMMAND: HelpCommand = {
  name: 'jobs',
  description: 'List server background jobs (harness installations, cloud devbox provisioning)',
  usageText: 'ton jobs [list] [options]',
  options: [
    ['--running', 'Show only currently running jobs'],
    ['--logs', 'Include recent job log lines'],
  ],
  exampleGroups: [
    {
      title: 'Inspecting server jobs',
      examples: [
        ['ton jobs', 'List recent background jobs with progress and stage.'],
        ['ton jobs --running --logs', 'Show in-progress jobs and their latest log output.'],
      ],
    },
  ],
  notes: ['Alias: "job".'],
};

export const TASKS_COMMANDS: HelpCommand[] = [
  { name: 'tasks list', description: 'List active background subagent/shell tasks', options: [] },
  { name: 'tasks stop', description: 'Stop a running background task on a thread', options: [] },
  { name: 'jobs', description: 'List server background jobs (installs, devboxes)', options: [] },
];
