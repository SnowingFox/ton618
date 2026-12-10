import type { HelpCommand } from './types';

export const STATUS_HELP_COMMAND: HelpCommand = {
  name: 'status',
  description: 'Show workspace status (server health, gateway, nodes, cloud machines, fleet, active jobs)',
  usageText: 'ton status [options]',
  options: [
    ['--json', 'Print full combined status payload as JSON'],
  ],
  exampleGroups: [
    {
      title: 'Quick diagnostics',
      examples: [
        ['ton status', 'Print high-level health, gateway, node, and fleet overview.'],
        ['ton status --json', 'Emit structured JSON for scripts and Captains.'],
        ['ton health', 'Check only ton618-server liveness and version.'],
      ],
    },
  ],
  notes: [
    'Defaults to $TON618_API_URL or http://127.0.0.1:8618.',
    'Highlights stale running threads where DB status is running without an active coordinator turn.',
    'The Machines line counts cloud machines by status; it is omitted when the server has no machines API.',
  ],
};

export const FLEET_HELP_COMMAND: HelpCommand = {
  name: 'fleet',
  description: 'Show live fleet status across threads, captains, and active tasks',
  usageText: 'ton fleet [options]',
  options: [
    ['--attention', 'Show only threads needing attention (approvals, questions, plans, errors)'],
    ['--working', 'Show only running or waiting threads'],
    ['--stale', 'Show only threads marked running without a live active turn'],
    ['--captain <id>', 'Filter threads belonging to a captain (or "me" for $TON618_CAPTAIN_ID)'],
    ['--tasks-only', 'Show only active background tasks'],
    ['--json', 'Print raw FleetSummary JSON'],
  ],
  exampleGroups: [
    {
      title: 'Inspecting the fleet',
      examples: [
        ['ton fleet', 'Show totals, captains, threads, and active background tasks.'],
        ['ton fleet --attention', 'List threads currently blocked waiting on user or Captain input.'],
        ['ton fleet --stale', 'Find threads whose status is running but have no live turn in coordinator.'],
        ['ton fleet --json', 'Print the complete FleetSummary payload as JSON.'],
      ],
    },
  ],
};

export const OVERVIEW_COMMANDS: HelpCommand[] = [
  { name: 'status', description: 'Show server, gateway, nodes, machines, fleet, and jobs overview', options: [] },
  { name: 'health', description: 'Check ton618-server health and version', options: [] },
  { name: 'fleet', description: 'Inspect live fleet status, captains, threads, and tasks', options: [] },
  { name: 'update', description: 'Check for newer TON 618 releases', options: [] },
];
