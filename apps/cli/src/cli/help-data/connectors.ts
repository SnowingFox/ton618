import type { HelpCommand } from './types';

export const CONNECTORS_GROUP_COMMAND: HelpCommand = {
  name: 'connectors',
  description:
    'List Lark/GitHub connectors and their conversations; reply to an external conversation; fetch files Lark users sent',
  usageText: 'ton connectors <list|reply|file> [...args] [options]',
  subcommands: [
    ['connectors list', 'List connectors (status, last error) and recent external conversations'],
    ['connectors reply <conversationId> "<text>"', 'Reply in a Lark chat or GitHub issue/PR through its connector'],
    ['connectors file <conversationId> <key>', 'Download an image or file a Lark user sent (key from the [file … key=…] line)'],
  ],
  options: [
    ['--file <path>', 'Read the reply text from a file (reply; for long or multi-line replies)'],
    ['--attach <path>', 'Send an image or file with the reply (Lark only; repeatable; images up to 10 MB go inline, files up to 30 MB)'],
    ['--retry <replyId>', 'Send what is missing of a reply that failed half-way, without text or files (reply; the error names the id)'],
    ['-o, --output <path>', 'Where to save the downloaded file (file; default: the file name in the current folder)'],
    ['--message <messageId>', 'The Lark message that carries the file (file; default: the latest one)'],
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
        ['ton connectors reply 3f2a… "Here is the chart." --attach chart.png --attach data.csv', 'Reply with an inline image and a file (Lark).'],
        ['ton connectors file 3f2a… file_v3_00ab -o /tmp/', 'Save a file a Lark user sent.'],
      ],
    },
  ],
  notes: [
    'Aliases: "connector", "conn".',
    'Inbound messages reach a bot as `[via lark|github · conversation <conversationId> · from <sender> · <where>]` followed by the text; answer with `ton connectors reply <conversationId> "..."`.',
    'Lark replies go to the source message (markdown is sent as a card, with attached images inside it); GitHub replies are issue/PR comments.',
    'Lark messages also carry a `[lark ids: chat_id=… message_id=… sender_open_id=…]` line; in groups, recent messages come first as read-only context.',
    'Connectors are added in the app under Captains → Connectors. Each has an agent of its own, a connector agent; captains in the sidebar can\'t be connected. Inbound messages always reach that agent, never its crew.',
    'Crew can still answer: the agent passes the conversation id in the crew task, and `ton connectors reply <conversationId> "..."` works from any thread of the same workspace (the reply goes out through the agent\'s connector and conversation).',
  ],
};

export const CONNECTORS_COMMANDS: HelpCommand[] = [
  { name: 'connectors list', description: 'List connectors and external conversations', options: [] },
  { name: 'connectors reply', description: 'Reply to a Lark chat or GitHub issue/PR', options: [] },
  { name: 'connectors file', description: 'Download an image or file a Lark user sent', options: [] },
];

export const AGENT_CONTEXT_HELP_COMMAND: HelpCommand = {
  name: 'agent-context',
  description:
    'Print every command, alias, flag, subcommand and description as JSON (for agents); inside a thread, also its related threads',
  usageText: 'ton agent-context [--offline]',
  options: [['--offline', 'Skip the related-threads lookup inside a thread']],
  exampleGroups: [
    {
      title: 'Discovering the CLI',
      examples: [
        ['ton agent-context', 'Print the full machine-readable command schema.'],
        ["ton agent-context | jq '.commands[].command'", 'List every command name.'],
        ["ton agent-context | jq -r '.setup'", 'Inside a bot: one line naming the bot, its project and machine.'],
        ["ton agent-context | jq '.related.threads'", 'Inside a thread: its captain, fellow crew and threads on the same issues or branch.'],
      ],
    },
  ],
  notes: [
    'Offline outside a thread. Inside one ($TON618_THREAD_ID) it makes one API call for `related` (same data as `ton threads related`), left out on error, after 3s, or with --offline.',
    'Inside a bot ($TON618_BOT_ID set) the JSON has a `setup` line: bot id, project ($TON618_PROJECT_ID) and cloud machine ($TON618_MACHINE_ID).',
  ],
};

export const AGENT_CONTEXT_COMMANDS: HelpCommand[] = [
  { name: 'agent-context', description: 'Print the full command schema as JSON (for agents)', options: [] },
];
