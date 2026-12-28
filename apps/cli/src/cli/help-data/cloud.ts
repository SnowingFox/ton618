import type { HelpCommand } from './types';

export const CLOUD_GROUP_COMMAND: HelpCommand = {
  name: 'cloud',
  description:
    'Cloud sandboxes: disposable compute for one thread, started by "Run in cloud" or Continue in cloud and ended or paused when idle. Shows availability, every sandbox with its service and request id, its lifecycle timeline and logs; ends or extends one; shows and rebuilds a project\'s snapshots',
  usageText: 'ton cloud [list|show|wake|pause|restart|kill|extend|logs|snapshot|size] [...args] [options]',
  subcommands: [
    ['cloud', 'Availability: provider and service ("E2B · default"), running count and limit, sizes, idle and snapshot policy'],
    ['cloud list [--state running,paused,ended,failed] [--thread TH-n] [--project <p>] [--since 7d]', 'Sandboxes, newest first: state, thread, service, size, time ran, cost, request id'],
    ['cloud show <sbx_id|req_id|TH-n>', 'One sandbox and its lifecycle timeline, with the request id of every call'],
    ['cloud wake|pause|restart <sbx_id|req_id|TH-n>', 'Wake a paused sandbox, pause it, or restart it. A captain can do this with its crew\'s; pause and restart are refused while a turn runs in it'],
    ['cloud kill <sbx_id|req_id|TH-n> [--yes]', 'End a sandbox now, after its work is saved. The thread and anything pushed stay, the next message starts a fresh one. When something can\'t be saved, only a person can end it, in the web or the desktop app'],
    ['cloud extend <sbx_id|req_id|TH-n> [--minutes 60]', 'Restart a running sandbox\'s idle timer (1-240 minutes)'],
    ['cloud logs <sbx_id|req_id|TH-n> [-f] [--level warn]', 'The sandbox\'s logs; -f keeps printing until it ends'],
    ['cloud snapshot [<project>] [--branch <b>]', 'A project\'s snapshots per branch: status, commit, last used, expiry, build log tail'],
    ['cloud snapshot rebuild [<project>] [--branch <b>]', 'Rebuild a branch\'s snapshot (default: the default branch)'],
    ['cloud size [--set <id>]', 'The sizes and the workspace\'s default; owners and admins can change it'],
  ],
  optionGroups: [
    {
      title: 'Listing',
      options: [
        ['--state <states>', 'starting, running, working, paused, ended, failed, unavailable or live; comma-separated'],
        ['--thread <ref>', 'Only one thread\'s sandboxes: TH-12, me, an id or prefix'],
        ['--project <id>', 'Project ID or name (also picks the project for snapshot)'],
        ['--kind <kind>', 'thread or prebuild'],
        ['--since <duration>', 'Requested in the last 30m, 24h, 7d or 2w'],
        ['--limit <n>', 'Rows (list, default 50, max 200), timeline events (show, default 40), log lines (logs, default 200)'],
      ],
    },
    {
      title: 'Actions',
      options: [
        ['--minutes <minutes>', 'Idle timer to restart, 1-240 minutes (extend, default 60)'],
        ['-f, --follow', 'Keep printing new log lines until the sandbox ends (logs)'],
        ['--level <level>', 'Lowest log level: debug, info, warn or error (logs)'],
        ['--branch <branch>', 'Branch whose snapshot log to show or rebuild (snapshot)'],
        ['-y, --yes', 'Skip the confirmation (kill); required with --ai or without a TTY'],
      ],
    },
  ],
  options: [],
  exampleGroups: [
    {
      title: 'Everyday',
      examples: [
        ['ton cloud', 'Is Cloud on here, on which service, and how many sandboxes run.'],
        ['ton cloud list --state running,paused', 'Live sandboxes with their request ids.'],
        ['ton cloud show TH-12', 'The sandbox of thread TH-12 and its timeline.'],
        ['ton cloud show req_4k2p9x7m3q8r1t6v5w0y2z4a', 'Find a sandbox by the request id someone quoted.'],
        ['ton cloud extend me --minutes 90', 'From inside a cloud thread: keep its sandbox up 90 more minutes.'],
        ['ton cloud restart TH-12', 'A captain: restart the sandbox of its crew TH-12 when something in it hangs.'],
        ['ton cloud kill TH-12 --yes --ai', 'End a thread\'s sandbox without a prompt (scripts and agents).'],
      ],
    },
    {
      title: 'Snapshots',
      examples: [
        ['ton cloud snapshot web', 'Snapshot status per branch for project web, with the build log tail.'],
        ['ton cloud snapshot rebuild web --branch main', 'Rebuild the main branch snapshot now.'],
      ],
    },
  ],
  notes: [
    'Aliases: "sandbox", "sandboxes".',
    'A sandbox reference is an id (sbx_…, a unique prefix works), a request id (req_…) or a thread (TH-12, me, id): a thread means its live sandbox, else its latest one. With no reference inside a thread, `me` is used.',
    'Every sandbox has a request id (req_…) sent with each call to its service. Quote it when something goes wrong; `ton cloud show` lists the request id of each step.',
    'Commit and push before a turn ends. A sandbox that was used is paused when it goes idle, and the next message wakes it; `ton cloud show` says how long it is kept at least. Before the pause, uncommitted work is committed as WIP on the thread\'s own branch and pushed. Files that look like secrets (.env, keys, credentials) are left out and named in `ton cloud show`; a branch whose new commits contain one is not pushed.',
    'Members see their own sandboxes; workspace owners and admins see every sandbox in the workspace. Ending and extending need the owner or an admin. An agent can only read its own thread\'s sandbox; a captain can also read, wake, pause and restart those of its crew, never end one.',
    'Errors: out_of_credits (402) → `ton billing account`; limit_reached → end a running sandbox or wait; kept_limit_reached → you or the workspace have too many sandboxes, end one; cloud_full → the service has no room, try again later; cloud_unavailable → the service is down: a thread whose sandbox has work waits for it, another one starts elsewhere; project_device_only → the project is a folder on one computer and has no cloud.',
  ],
};

export const CLOUD_COMMANDS: HelpCommand[] = [
  { name: 'cloud', description: 'Cloud availability: service, running count, limits', options: [] },
  { name: 'cloud list', description: 'Cloud sandboxes with state, service and request id', options: [] },
  { name: 'cloud show', description: 'One sandbox and its lifecycle timeline', options: [] },
];
