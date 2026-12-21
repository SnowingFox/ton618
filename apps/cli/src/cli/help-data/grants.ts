import type { HelpCommand } from './types';

export const GRANTS_GROUP_COMMAND: HelpCommand = {
  name: 'grants',
  description:
    'Permission grants: which machines, threads, projects, users, or keys may use a connector account on a resource',
  usageText: 'ton grants <list|create|delete|check|connectors|discover> [...args] [options]',
  subcommands: [
    ['grants list', 'All grants with principal, resource, actions, and expiry'],
    ['grants create --connector --principal --resource --actions [--expires-days]', 'Grant access'],
    ['grants delete <id> [--yes]', 'Remove a grant'],
    ['grants check --connector --principal --resource --action', 'Would this principal be allowed? (exit 1 when denied)'],
    ['grants connectors', 'Connectors, resource syntax, and connected accounts'],
    ['grants discover <id>', 'Pick up local credentials for a connector (e.g. gh auth)'],
  ],
  options: [
    ['--connector <id>', 'Connector, e.g. github'],
    ['--account <id>', 'Connector account ID (create; default: the workspace account)'],
    ['--principal <ref>', 'machine:<id> | thread:<id> | project:<id> | user:<id> | api_key:<id> | workspace'],
    ['--resource <res>', 'Resource, e.g. repo:owner/name'],
    ['--actions <list>', 'read,write,admin (create)'],
    ['--action <action>', 'read | write | admin (check)'],
    ['--expires-days <n>', 'Expire after N days (create; default never)'],
    ['-y, --yes', 'Skip the delete prompt; required with --ai or without a TTY'],
  ],
  exampleGroups: [
    {
      title: 'Let a machine push to one repo',
      examples: [
        ['ton grants discover github', 'Connect the GitHub account from `gh auth`.'],
        ['ton grants create --connector github --principal machine:3f2a --resource repo:acme/api --actions read,write', 'Grant read/write on acme/api.'],
        ['ton grants check --connector github --principal machine:3f2a --resource repo:acme/api --action write', 'Verify it.'],
      ],
    },
  ],
  notes: [
    'Alias: "grant". In Cloud, the server checks grants before supplying GitHub credentials to git or gh at runtime.',
    'Machine, thread, project, and api_key principals accept id prefixes or names.',
  ],
};

export const GRANTS_COMMANDS: HelpCommand[] = [
  { name: 'grants', description: 'Connector permission grants', options: [] },
];
