import type { HelpCommand } from './types';

export const STATUS_HELP_COMMAND: HelpCommand = {
  name: 'status',
  description: 'Show workspace status (server health, gateway, nodes, cloud machines, fleet, active jobs)',
  usageText: 'galaxia status [options]',
  options: [
    ['--json', 'Print full combined status payload as JSON'],
  ],
  exampleGroups: [
    {
      title: 'Quick diagnostics',
      examples: [
        ['galaxia status', 'Print high-level health, gateway, node, and fleet overview.'],
        ['galaxia status --json', 'Emit structured JSON for scripts and bots.'],
        ['galaxia health', 'Check only galaxia-server liveness and version.'],
      ],
    },
  ],
  notes: [
    'Defaults to $GALAXIA_API_URL or http://127.0.0.1:8618.',
    'Highlights stale running threads where DB status is running without an active coordinator turn.',
    'The Machines line counts cloud machines by status; it is omitted when the server has no machines API.',
  ],
};

export const FLEET_HELP_COMMAND: HelpCommand = {
  name: 'fleet',
  description: 'Show live fleet status across threads, bots, and active tasks',
  usageText: 'galaxia fleet [options]',
  options: [
    ['--attention', 'Show only threads needing attention (approvals, questions, plans, errors)'],
    ['--working', 'Show only running or waiting threads'],
    ['--stale', 'Show only threads marked running without a live active turn'],
    ['--captain <id>', 'Filter threads belonging to a bot (or "me" for $GALAXIA_BOT_ID / $GALAXIA_CAPTAIN_ID)'],
    ['--tasks-only', 'Show only active background tasks'],
    ['--json', 'Print raw FleetSummary JSON'],
  ],
  exampleGroups: [
    {
      title: 'Inspecting the fleet',
      examples: [
        ['galaxia fleet', 'Show totals, bots, threads, and active background tasks.'],
        ['galaxia fleet --attention', 'List threads currently blocked waiting on user or bot input.'],
        ['galaxia fleet --stale', 'Find threads whose status is running but have no live turn in coordinator.'],
        ['galaxia fleet --json', 'Print the complete FleetSummary payload as JSON.'],
      ],
    },
  ],
};

export const OVERVIEW_COMMANDS: HelpCommand[] = [
  { name: 'status', description: 'Show server, gateway, nodes, machines, fleet, and jobs overview', options: [] },
  { name: 'health', description: 'Check galaxia-server health and version', options: [] },
  { name: 'fleet', description: 'Inspect live fleet status, bots, threads, and tasks', options: [] },
  { name: 'update', description: 'Check for newer Galaxia releases', options: [] },
];
