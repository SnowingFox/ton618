import type { HelpCommand } from './types';

export const CAPTAINS_GROUP_COMMAND: HelpCommand = {
  name: 'captains',
  description: 'Manage Captain supervisor threads and their recruited crew',
  usageText: 'ton captains <list|create|update|crew|recruit|release> [...args] [options]',
  subcommands: [
    ['captains list', 'List all captains with crew counts and needs-you flags'],
    ['captains create --name <name> [options]', 'Create a new captain thread'],
    ['captains update <id> [options]', 'Update captain title, description, model, pin, or archive'],
    ['captains crew [captainId]', 'List crew threads assigned to a captain (defaults to $TON618_CAPTAIN_ID)'],
    ['captains recruit <threadId> [--captain <id>]', 'Assign an existing thread to a captain'],
    ['captains release <threadId> [--captain <id>]', 'Unassign a crew thread from a captain'],
  ],
  options: [
    ['--name <name>', 'Captain display name (create, update)'],
    ['--description <text>', 'Captain role description (create, update)'],
    ['--project <id>', 'Default project ID or name (create)'],
    ['--target <id>', 'Execution target ID or name (create)'],
    ['--cwd <path>', 'Working directory (create)'],
    ['--harness <id>', 'Harness: claude-code | codex | opencode'],
    ['--model <key>', 'Model key'],
    ['--effort <level>', 'Effort level'],
    ['-m, --message <text>', 'Initial message to kick off captain immediately (create)'],
    ['--archived', 'Include archived crew threads (crew)'],
    ['--pin / --no-pin', 'Pin or unpin captain'],
  ],
  exampleGroups: [
    {
      title: 'Managing captains & crew',
      examples: [
        ['ton captains list', 'List all captains and crew telemetry.'],
        ['ton captains crew', 'List crew threads assigned to $TON618_CAPTAIN_ID.'],
        ['ton captains recruit 2e12067d', 'Recruit thread 2e12067d into your crew.'],
        ['ton captains release 2e12067d', 'Release thread 2e12067d from your crew.'],
        ['ton captains create --name "Ops" --description "Watches deploys and CI"', 'Create a new captain.'],
      ],
    },
  ],
  notes: [
    'Aliases: "captain", "cap".',
    'When captainId is omitted in `crew`, `recruit`, or `release`, `--captain` or $TON618_CAPTAIN_ID is used.',
  ],
};

export const CAPTAINS_COMMANDS: HelpCommand[] = [
  { name: 'captains list', description: 'List captains with crew telemetry', options: [] },
  { name: 'captains crew', description: 'List crew threads for a captain', options: [] },
  { name: 'captains recruit', description: 'Recruit a thread into a captain crew', options: [] },
  { name: 'captains release', description: 'Release a thread from a captain crew', options: [] },
];
