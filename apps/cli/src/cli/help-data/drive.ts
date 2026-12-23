import type { HelpCommand } from './types';

const DRIVE_NOTE =
  "Captain Drive is the shared context between an owner, a captain (or workstream), and all of its crew: versioned, content-addressed briefs, owner uploads (`owner/YYYY-MM-DD/`), renders, and reports that survive stateless cloud sandbox reclaim and appear in the captain's Overview card and Drive tab.";

const DRIVE_WORKFLOW =
  "Workflow: read briefs and owner inputs with `ton drive ls` / `ton drive get <path>`; upload deliverables with `ton drive put <local> [<path>]` and embed the returned `/api/drive/...` link (`![alt](/api/drive/...)` or `[report](/api/drive/...)`). In cloud sandboxes, `/workspace/.drive` also syncs both ways automatically at turn end and before reclaim.";

export const DRIVE_GROUP_COMMAND: HelpCommand = {
  name: 'drive',
  description: `${DRIVE_NOTE}\n${DRIVE_WORKFLOW}`,
  usageText: 'ton drive <ls|put|get|link|mv|rm|mkdir|history|stat|restore> [...args] [options]',
  subcommands: [
    ['drive ls [<path>] [-r] [-q <text>]', 'List files and folders in Drive with sizes, versions, and quota'],
    ['drive put <local> [<path>] [--note "..."]', 'Upload a local file (creates parent folders and versions overwrites)'],
    ['drive get <path> [-o <local|dir/|->] [--rev <n>]', 'Download a file (or a historical version) to disk or stdout; `--entry <id>` instead of the path for a file handed over with a message'],
    ['drive link <path> [--markdown] [--rev <n>]', 'Print a markdown-ready `/api/drive/...` URL (or full snippet with --markdown)'],
    ['drive mv <from> <to> [--force]', 'Move or rename a file or folder (preserves version history)'],
    ['drive rm <path> [-r] [--yes]', 'Delete a file or folder (pass -r for non-empty folders; -r requires --yes without a TTY)'],
    ['drive mkdir <path>', 'Create a folder (and any missing parents)'],
    ['drive history <path>', 'List version history (sha256, size, author, timestamp, note)'],
    ['drive stat <path>', 'Show full metadata and version history for one path'],
    ['drive restore <path> --rev <n>', 'Restore a historical version as a new latest version'],
  ],
  optionGroups: [
    {
      title: 'Targeting & listing',
      options: [
        ['--captain <id|me>', 'Captain whose Drive to use (default: $TON618_CAPTAIN_ID / $TON618_BOT_ID)'],
        ['--bot <id>', 'Alias for --captain'],
        ['-r, --recursive', 'Recurse into subfolders (ls, rm)'],
        ['-q, --query <text>', 'Filter entries by filename or path (ls)'],
        ['--limit <n>', 'Cap number of entries returned (ls)'],
      ],
    },
    {
      title: 'Uploading, downloading & linking',
      options: [
        ['--note <text>', 'Optional note recorded on this version (put)'],
        ['--mime <type>', 'Override MIME type (put)'],
        ['-o, --output <path>', 'Local output file path, or - for stdout (get)'],
        ['--rev <n>', 'Pin a specific historical version (get, link, restore)'],
        ['-m, --markdown', 'Print `![alt](url)` or `[name](url)` instead of the bare URL (link)'],
        ['--alt <text>', 'Alt/label text when using --markdown (link)'],
        ['-f, --force', 'Overwrite destination file if it exists (mv)'],
        ['-y, --yes', 'Skip recursive delete confirmation (rm -r); required with --ai, --json, or without a TTY'],
      ],
    },
  ],
  exampleGroups: [
    {
      title: 'Share renders and reports that survive sandbox reclaim',
      examples: [
        ['ton drive put ./renders/home-dark.png renders/home-dark.png', 'Upload a screenshot; prints the /api/drive/... URL and Markdown embed.'],
        ['ton drive link renders/home-dark.png --markdown', 'Print `![home-dark.png](/api/drive/<captainId>/files/renders/home-dark.png)`.'],
        ['ton drive ls renders/ -r', 'List everything under renders/.'],
        ['ton drive history renders/home-dark.png', 'Inspect every uploaded revision and who wrote it.'],
        ['ton drive get reports/audit.md -o ./audit.md', 'Download a shared report to your current workspace.'],
      ],
    },
  ],
  options: [],
  notes: [
    'Per-file limit is 100 MiB; workspace storage quotas are enforced on deduplicated content.',
    'Both the captain and its crew threads default to the parent captain Drive without `--captain` (via `$TON618_CAPTAIN_ID` or by looking up `$TON618_THREAD_ID`).',
    'Images and files pasted into a captain or workstream chat are saved automatically under `owner/YYYY-MM-DD/<name>` (toggle in Captain settings).',
    'In cloud sandboxes, `/workspace/.drive` syncs automatically with Captain Drive at turn start, turn end, and before idle reclaim.',
    'Alias: "drv" (e.g. `ton drv ls`).',
  ],
};

export const DRIVE_COMMANDS: HelpCommand[] = [
  { name: 'drive ls', description: 'List files and folders in Captain Drive', options: [] },
  { name: 'drive put', description: 'Upload a local file to Captain Drive', options: [] },
  { name: 'drive get', description: 'Download a file from Captain Drive', options: [] },
  { name: 'drive link', description: 'Print a markdown-ready URL for a Drive file', options: [] },
  { name: 'drive mv', description: 'Move or rename a Drive file or folder', options: [] },
  { name: 'drive rm', description: 'Delete a Drive file or folder', options: [] },
  { name: 'drive mkdir', description: 'Create a folder in Captain Drive', options: [] },
  { name: 'drive history', description: 'List version history for a Drive file', options: [] },
  { name: 'drive stat', description: 'Inspect metadata and versions of a Drive entry', options: [] },
  { name: 'drive restore', description: 'Restore an older version of a Drive file', options: [] },
];
