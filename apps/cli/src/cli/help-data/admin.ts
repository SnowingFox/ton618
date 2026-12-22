import type { HelpCommand } from './types';

export const ADMIN_GROUP_COMMAND: HelpCommand = {
  name: 'admin',
  description: 'Workspace observability: overview, runs, trace waterfalls, events, stability, gateway, audit. Hold new turns for an update',
  usageText: 'ton admin <overview|runs|trace|events|stability|gateway|audit|hold|resume|status> [...args] [options]',
  subcommands: [
    ['admin overview [--range 24h|7d|30d]', 'Machines, runs, cold start and wake latency, checkpoints, gateway, spend'],
    ['admin runs [--status] [--limit]', 'Recent runs with target, duration, wake time, cost'],
    ['admin trace <turnId>', 'Span waterfall for one run (offsets and durations in ms)'],
    ['admin events [--type --machine --thread --severity --limit]', 'Telemetry events'],
    ['admin stability [--range]', 'Lifecycle failures, failure codes, OOM kills, disconnects'],
    ['admin gateway [--limit] [--api-key <id>]', 'Model gateway request log'],
    ['admin audit [--limit] [--action]', 'Audit log'],
    ['admin hold [--minutes <n>]', 'Hold new turns while you install an update (server operator only)'],
    ['admin resume', 'End the hold: what waited starts, a few turns at a time'],
    ['admin status', 'Whether new turns are held, how many turns still run and how many messages wait'],
  ],
  options: [
    ['--range <range>', '24h | 7d | 30d (overview, stability)'],
    ['--status <status>', 'Run status (runs)'],
    ['--limit <n>', 'Max rows (default 50)'],
    ['--type <type>', 'Event type (events)'],
    ['--machine <id>', 'Machine ID or prefix (events)'],
    ['--thread <id>', 'Thread ID or prefix (events)'],
    ['--severity <level>', 'info | warn | error (events)'],
    ['--action <action>', 'Audit action (audit)'],
    ['--api-key <id>', 'API key ID (gateway)'],
    ['--minutes <n>', 'How long new turns are held (hold; default 15, max 60)'],
  ],
  exampleGroups: [
    {
      title: 'Why was that run slow?',
      examples: [
        ['ton admin runs --status failed', 'Find failed runs.'],
        ['ton admin trace 7c1e…', 'See where the time went: wake, restore, setup, harness.'],
        ['ton admin events --machine 3f2a --severity error', 'Errors for one machine.'],
      ],
    },
    {
      title: 'Install an update without cutting a turn',
      examples: [
        ['ton admin hold --minutes 30', 'New turns wait, running ones finish.'],
        ['ton admin status', 'Install the update once no turn runs.'],
        ['ton admin resume', 'Start what waited.'],
      ],
    },
  ],
  notes: [
    'Requires an owner or admin principal. `hold`, `resume` and `status` are for the server operator only.',
    'While new turns are held, running turns finish and still take messages, answers and Stop. New messages, crew updates, automations and timers are saved and run afterwards, in order, each once. A hold ends by itself at its time.',
  ],
};

export const ADMIN_COMMANDS: HelpCommand[] = [
  { name: 'admin', description: 'Observability: overview, runs, traces, events', options: [] },
];
