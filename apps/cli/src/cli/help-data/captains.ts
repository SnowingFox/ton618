import type { HelpCommand } from './types';

export const CAPTAINS_GROUP_COMMAND: HelpCommand = {
  name: 'bots',
  description:
    'Manage bots: persistent coordinators with a home folder, SOUL.md and MEMORY.md, and the crew threads they hand code to',
  usageText: 'galaxia bots <list|show|create|update|crew|recruit|release> [...args] [options]',
  subcommands: [
    ['bots list', 'List all bots with crew counts and needs-you flags'],
    ['bots show [botId]', 'Show a bot: role, runtime, home folder, crew'],
    ['bots create --name <name> [options]', 'Create a bot (its home is made on its runtime)'],
    ['bots update <id> [options]', 'Update a bot\'s name, description, model, pin, or archive'],
    ['bots crew [botId]', 'List a bot\'s crew threads: id, status, title, harness, branch or worktree, stacked layer (parent, +ahead/-behind, RESTACK), last activity (default: $GALAXIA_BOT_ID)'],
    ['bots recruit <threadId> [botId]', 'Assign an existing thread to a bot'],
    ['bots release <threadId> [botId]', 'Unassign a crew thread from a bot'],
    ['bot soul [--set-file <path>]', 'Print the bot\'s SOUL.md, or replace it from a file'],
    ['bot memory', 'Print MEMORY.md and list memory/*.md notes'],
    ['bot memory add "<fact>"', 'Add one dated fact to MEMORY.md (newest first)'],
    ['bot crew-rules [--set-file <path>]', 'Print the bot\'s CREW.md crew rules, or replace from a file'],
    ['bot notes [--set-file <path>]', 'Print the bot\'s NOTES.md scratchpad, or replace from a file'],
    ['bot files', 'List files in the bot\'s workspace home folder'],
  ],
  options: [
    ['--name <name>', 'Bot display name (create, update)'],
    ['--description <text>', 'What the bot is for (create, update); seeds SOUL.md'],
    ['--soul-file <path>', 'Seed SOUL.md from a local file instead (create)'],
    ['--project <id>', 'Default project ID or name (create)'],
    ['--target <id>', 'Runtime: execution target ID or name (create)'],
    ['--cwd <path>', 'Working directory (create; default: the bot\'s home)'],
    ['--harness <id>', 'Harness: claude-code | codex | opencode'],
    ['--model <key>', 'Model key'],
    ['--effort <level>', 'Effort level'],
    ['-m, --message <text>', 'Initial message to kick the bot off immediately (create)'],
    ['--archived', 'Include archived crew threads (crew)'],
    ['--pin / --no-pin', 'Pin or unpin the bot'],
    ['--bot <id>', 'Which bot `galaxia bot soul|memory|crew-rules|notes|files` is about (default: $GALAXIA_BOT_ID)'],
    ['--set-file <path>', 'Replace SOUL.md, CREW.md, or NOTES.md from this file ("-" reads stdin)'],
  ],
  exampleGroups: [
    {
      title: 'Managing bots & crew',
      examples: [
        ['galaxia bots list', 'List all bots and crew telemetry.'],
        ['galaxia bots create --name "Ops" --description "Watches deploys and CI"', 'Create a bot; SOUL.md starts from the description.'],
        ['galaxia bots crew', 'Inside a bot: list your own crew threads ($GALAXIA_BOT_ID).'],
        ['galaxia bots crew --archived --json', 'All crew threads, archived included, as JSON.'],
        ['galaxia bots recruit 2e12067d', 'Recruit thread 2e12067d into your crew.'],
        ['galaxia bots release 2e12067d', 'Release thread 2e12067d from your crew.'],
      ],
    },
    {
      title: 'Workspace files (inside a bot, the id comes from $GALAXIA_BOT_ID)',
      examples: [
        ['galaxia bot soul', 'Print SOUL.md.'],
        ['galaxia bot soul --set-file /tmp/soul.md', 'Replace SOUL.md.'],
        ['galaxia bot memory', 'Print MEMORY.md and list memory/ notes.'],
        ['galaxia bot memory add "Owner wants one-line status updates"', 'Add a dated fact.'],
        ['galaxia bot crew-rules --set-file ./CREW.md', 'Replace CREW.md crew guidelines.'],
        ['galaxia bot notes', 'Print NOTES.md.'],
        ['galaxia bot files', 'List all workspace files in the bot\'s home.'],
      ],
    },
  ],
  notes: [
    'Aliases: "captains", "captain", "cap" (bots used to be called Captains).',
    'A bot coordinates rather than codes: its home holds notes (SOUL.md, MEMORY.md, CREW.md, NOTES.md, memory/), and code work goes to crew threads in worktrees (`galaxia threads create --crew --issue <code> --worktree --message "..."`).',
    'When the bot id is omitted, `--captain`, $GALAXIA_CAPTAIN_ID or $GALAXIA_BOT_ID is used.',
  ],
};

export const CAPTAINS_COMMANDS: HelpCommand[] = [
  { name: 'bots list', description: 'List bots with crew telemetry', options: [] },
  { name: 'bots show', description: 'Show a bot and its home folder', options: [] },
  { name: 'bots crew', description: 'List crew threads for a bot', options: [] },
  { name: 'bots recruit', description: 'Recruit a thread into a bot\'s crew', options: [] },
  { name: 'bots release', description: 'Release a thread from a bot\'s crew', options: [] },
  { name: 'bot soul', description: 'Print or replace a bot\'s SOUL.md', options: [] },
  { name: 'bot memory', description: 'Print a bot\'s MEMORY.md or add a fact', options: [] },
  { name: 'bot crew-rules', description: 'Print or replace a bot\'s CREW.md', options: [] },
  { name: 'bot notes', description: 'Print or replace a bot\'s NOTES.md', options: [] },
  { name: 'bot files', description: 'List files in a bot\'s workspace', options: [] },
];
