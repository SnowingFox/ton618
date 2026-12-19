import type { HelpCommand } from './types';

export const ADMIN_GROUP_COMMAND: HelpCommand = {
  name: 'admin',
  description: 'Workspace observability: overview, runs, trace waterfalls, events, stability, gateway, audit',
  usageText: 'galaxia admin <overview|runs|trace|events|stability|gateway|audit> [...args] [options]',
  subcommands: [
    ['admin overview [--range 24h|7d|30d]', 'Machines, runs, cold start and wake latency, checkpoints, gateway, spend'],
    ['admin runs [--status] [--limit]', 'Recent runs with target, duration, wake time, cost'],
    ['admin trace <turnId>', 'Span waterfall for one run (offsets and durations in ms)'],
    ['admin events [--type --machine --thread --severity --limit]', 'Telemetry events'],
    ['admin stability [--range]', 'Lifecycle failures, failure codes, OOM kills, disconnects'],
    ['admin gateway [--limit] [--api-key <id>]', 'Model gateway request log'],
    ['admin audit [--limit] [--action]', 'Audit log'],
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
  ],
  exampleGroups: [
    {
      title: 'Why was that run slow?',
      examples: [
        ['galaxia admin runs --status failed', 'Find failed runs.'],
        ['galaxia admin trace 7c1e…', 'See where the time went: wake, restore, setup, harness.'],
        ['galaxia admin events --machine 3f2a --severity error', 'Errors for one machine.'],
      ],
    },
  ],
  notes: ['Requires an owner or admin principal.'],
};

export const ADMIN_COMMANDS: HelpCommand[] = [
  { name: 'admin', description: 'Observability: overview, runs, traces, events', options: [] },
];
