import type { HelpCommand } from './types';

const MEMORY_NOTE =
  "Per-captain and per-workstream Memory stores durable decisions, conventions, preferences, learnings, and facts in Postgres (surviving Cloud sandbox reclaims, with MEMORY.md kept as a mirror).";

const MEMORY_WORKFLOW =
  "Save durable owner preferences, team conventions, architectural decisions, and reusable lessons with `ton memory add --kind <kind> '<one-line>'`. Never store secrets, tokens, or credentials (writes matching secret patterns are rejected). Pinned entries + the most recent active entries load automatically into every captain turn within a strict budget.";

export const MEMORY_GROUP_COMMAND: HelpCommand = {
  name: 'memory',
  description: `${MEMORY_NOTE}\n${MEMORY_WORKFLOW}`,
  usageText: 'ton memory <ls|add|edit|rm|show> [...args] [options]',
  subcommands: [
    ['memory ls [--kind <k>] [-q <text>] [--archived]', 'List memory entries for a captain or workstream'],
    ['memory add "<text>" [--kind <k>] [--detail "<md>"] [--pin]', 'Add a durable one-line memory entry'],
    ['memory edit <id> [--text "..."] [--kind <k>] [--pin|--unpin] [--archive|--unarchive]', 'Edit, pin, or archive an entry'],
    ['memory rm <id>', 'Permanently delete a memory entry'],
    ['memory show <id>', 'Print full metadata and markdown detail for one entry'],
  ],
  optionGroups: [
    {
      title: 'Targeting & filtering',
      options: [
        ['--captain <id|me>', 'Captain or workstream (default: $TON618_CAPTAIN_ID / parent of $TON618_THREAD_ID)'],
        ['--bot <id>', 'Alias for --captain'],
        ['--kind <kind>', 'decision | convention | preference | learning | fact'],
        ['-q, --query <text>', 'Search across text, detail, and author (ls)'],
        ['--archived', 'Include archived entries in output (ls)'],
        ['--limit <n>', 'Cap number of entries returned (ls)'],
        ['--offset <n>', 'Skip first N entries for pagination (ls)'],
      ],
    },
    {
      title: 'Editing & curation',
      options: [
        ['--text <text>', 'One-line summary (add/edit)'],
        ['--detail <markdown>', 'Optional markdown detail (add/edit)'],
        ['--detail-file <path>', 'Read detail markdown from file ("-" reads stdin)'],
        ['--pin / --unpin', 'Pin so the entry loads first in every turn'],
        ['--archive / --unarchive', 'Archive out of active preambles or restore'],
        ['--dedupe', 'Avoid duplicating an identical active summary (add)'],
      ],
    },
  ],
  exampleGroups: [
    {
      title: 'Save and curate captain memory',
      examples: [
        ['ton memory add "Owner prefers restrained hairline UI cards" --kind preference --pin', 'Save and pin an owner preference.'],
        ['ton memory add "Use make test-go against throwaway ton618_test_* DBs" --kind convention', 'Record a team convention.'],
        ['ton memory ls --kind decision', 'List all active decisions.'],
        ['ton memory edit 4f2a9c10 --archive', 'Archive a stale entry using its short ID prefix.'],
        ['ton memory show 4f2a9c10', 'Read full markdown detail attached to an entry.'],
      ],
    },
  ],
  options: [],
  notes: [
    'Crew threads automatically write to their parent captain or workstream memory without passing `--captain`.',
    'Turn tokens may add entries and edit/delete their own entries, but cannot delete entries authored by people or other threads.',
    'Aliases: `ton mem ...` and `ton bot memory [add "<fact>"]`.',
  ],
};

export const MEMORY_COMMANDS: HelpCommand[] = [
  { name: 'memory ls', description: 'List captain or workstream memory entries', options: [] },
  { name: 'memory add', description: 'Add a durable captain or workstream memory entry', options: [] },
  { name: 'memory edit', description: 'Edit, pin, or archive a memory entry', options: [] },
  { name: 'memory rm', description: 'Delete a memory entry', options: [] },
  { name: 'memory show', description: 'Show full details of one memory entry', options: [] },
];
