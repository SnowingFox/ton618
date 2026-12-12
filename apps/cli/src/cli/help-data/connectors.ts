import type { HelpCommand } from './types';

export const CONNECTORS_GROUP_COMMAND: HelpCommand = {
  name: 'connectors',
  description:
    'List Lark/GitHub connectors and their conversations; reply to an external conversation',
  usageText: 'ton connectors <list|reply> [...args] [options]',
  subcommands: [
    ['connectors list', 'List connectors (status, last error) and recent external conversations'],
    ['connectors reply <conversationId> "<text>"', 'Reply in a Lark chat or GitHub issue/PR through its connector'],
  ],
  options: [
    ['--file <path>', 'Read the reply text from a file (reply; for long or multi-line replies)'],
    ['--bot <id>', 'Only conversations routed to this bot (list)'],
    ['--connector <id>', 'Only conversations of this connector (list)'],
    ['--limit <n>', 'Max conversations to list (default 20)'],
    ['--json', 'Print machine-readable JSON'],
  ],
  exampleGroups: [
    {
      title: 'Answering external messages',
      examples: [
        ['ton connectors list', 'Show connectors and the latest conversations with their ids.'],
        ['ton connectors reply 3f2a… "Deployed, all checks green."', 'Reply where the message came from.'],
        ['ton connectors reply 3f2a… --file /tmp/answer.md', 'Send a long markdown reply from a file.'],
      ],
    },
  ],
  notes: [
    'Aliases: "connector", "conn".',
    'Inbound messages reach a bot as `[via lark|github · conversation <conversationId> · from <sender> · <where>]` followed by the text; answer with `ton connectors reply <conversationId> "..."`.',
    'Lark replies go to the source message (markdown is sent as a rich post); GitHub replies are issue/PR comments.',
    'Connectors are configured in Settings → Connectors.',
  ],
};

export const CONNECTORS_COMMANDS: HelpCommand[] = [
  { name: 'connectors list', description: 'List connectors and external conversations', options: [] },
  { name: 'connectors reply', description: 'Reply to a Lark chat or GitHub issue/PR', options: [] },
];

export const AGENT_CONTEXT_HELP_COMMAND: HelpCommand = {
  name: 'agent-context',
  description: 'Print every command, alias, flag, subcommand and description as JSON (for agents)',
  usageText: 'ton agent-context',
  options: [],
  exampleGroups: [
    {
      title: 'Discovering the CLI',
      examples: [
        ['ton agent-context', 'Print the full machine-readable command schema.'],
        ["ton agent-context | jq '.commands[].command'", 'List every command name.'],
        ["ton agent-context | jq -r '.setup'", 'Inside a bot: one line naming the bot, its project and machine.'],
      ],
    },
  ],
  notes: [
    'Runs offline: it never contacts the ton618 server.',
    'Inside a bot ($TON618_BOT_ID set) the JSON has a `setup` line: bot id, project ($TON618_PROJECT_ID) and cloud machine ($TON618_MACHINE_ID).',
  ],
};

export const AGENT_CONTEXT_COMMANDS: HelpCommand[] = [
  { name: 'agent-context', description: 'Print the full command schema as JSON (for agents)', options: [] },
];
