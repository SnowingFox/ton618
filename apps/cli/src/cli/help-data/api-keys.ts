import type { HelpCommand } from './types';

export const API_KEYS_GROUP_COMMAND: HelpCommand = {
  name: 'api-keys',
  description: 'Workspace API keys (ton_sk_…) for the CLI, scripts, and the model gateway',
  usageText: 'galaxia api-keys <list|create|revoke> [...args] [options]',
  subcommands: [
    ['api-keys list', 'Keys with prefix, scopes, state, last use, and expiry'],
    ['api-keys create <name> [--scope ...] [--expires-days N]', 'Create a key; the secret prints once'],
    ['api-keys revoke <id> [--yes]', 'Revoke a key immediately'],
    ['whoami', 'Show the principal, role, and scopes of the current token'],
  ],
  options: [
    ['--scope <scopes>', 'Comma-separated: *, gateway, threads, machines, read, admin (create)'],
    ['--expires-days <n>', 'Expire after N days (create; default never)'],
    ['--service', 'Service key not tied to a user (create)'],
    ['-y, --yes', 'Skip the revoke prompt; required with --ai or without a TTY'],
  ],
  exampleGroups: [
    {
      title: 'Keys for scripts',
      examples: [
        ['galaxia api-keys create ci --scope gateway,threads --expires-days 30', 'A 30-day key for CI.'],
        ['galaxia api-keys create ci --json | jq -r .secret', 'Capture only the secret.'],
        ['GALAXIA_TOKEN=ton_sk_… galaxia whoami', 'Check what a key can do.'],
      ],
    },
  ],
  notes: [
    'Aliases: "api-key", "keys". Ids accept a unique prefix, the key name, or its display prefix.',
    'The secret is shown once at creation and cannot be retrieved later.',
  ],
};

export const WHOAMI_HELP_COMMAND: HelpCommand = {
  name: 'whoami',
  description: 'Show who the server thinks you are: principal kind, workspace, role, API key, scopes',
  usageText: 'galaxia whoami [--json]',
  options: [['--json', 'Print the raw WhoAmI payload']],
  notes: ['Loopback requests without a token are the trusted local owner.'],
};

export const API_KEYS_COMMANDS: HelpCommand[] = [
  { name: 'api-keys', description: 'Create, list, and revoke API keys', options: [] },
  { name: 'whoami', description: 'Show the current principal, role, and scopes', options: [] },
];
