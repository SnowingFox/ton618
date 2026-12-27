import type { HelpCommand } from './types';

const AUTOMATIONS_NOTE =
  'An automation is a stored prompt that runs on a schedule (cron in an IANA timezone, at most every 5 minutes, DST-safe) or once at a time, and on demand (Run now). It runs as its owner, with their access and models. A captain automation wakes the captain (one standing thread) or starts a crew thread per run; a project automation starts a project thread per run or reuses one. Runs missed while ton618 was down fold into one run; over --max-per-day a run is recorded as skipped. Every run is a normal thread turn.';

const AUTOMATIONS_AGENT =
  'Captains: when your owner wants something done on a schedule, confirm the name, schedule and instructions with them first, then `ton automations create`. What `ton` or an API key creates or copies is a draft: it stays off until your owner approves it in the web or the desktop app. So does an automation whose instructions, schedule, place or model you change.';

export const AUTOMATIONS_GROUP_COMMAND: HelpCommand = {
  name: 'automations',
  description: `${AUTOMATIONS_NOTE}\n${AUTOMATIONS_AGENT}`,
  usageText: 'ton automations <list|show|create|update|run|test|enable|disable|delete|runs> [...args] [options]',
  subcommands: [
    ['automations list [--captain <id|me>] [--project <id>] [--all] [--mine]', "Automations (inside a captain: that captain's), with schedule, state and next run"],
    ['automations show <id>', 'Settings, instructions and the latest runs'],
    ["automations create --name '...' --instructions '...' [--captain <id|me> | --project <id>] <schedule>", 'Create a draft. It is switched on in the web or the desktop app'],
    ['automations update <id> [same flags]', 'Change it; schedule flags replace its triggers. A changed automation is a draft again, except for its name and description'],
    ['automations run <id>', 'Run now, as its owner (skipped when the daily cap is reached)'],
    ['automations test <id>', 'A test run in a fresh thread, ignoring the daily cap'],
    ['automations enable|disable|restore <id>', 'Turn it off. Turning it on is done in the web or the desktop app'],
    ['automations runs <id> [--limit N]', 'Run history: ran, skipped + reason, failed + reason, folded runs, thread, cost'],
    ['automations approve|reject <id>', "Decide a captain's draft. Only a person can approve it, in the web or the desktop app"],
    ['automations delete <id> [--yes]', 'Delete it and its run history (people only)'],
  ],
  optionGroups: [
    {
      title: 'Schedule (create, update)',
      options: [
        ['--every weekday|day|week|weekend|hour', 'A preset; combine with --at HH:MM (and --on <day> for week)'],
        ["--cron '<min> <hour> <dom> <mon> <dow>'", "Any 5-field cron, e.g. '0 9 * * 1-5'; at most every 5 minutes"],
        ['--once <HH:MM|RFC3339>', 'Run once at that time'],
        ['--tz <IANA>', 'Timezone of the schedule, e.g. Asia/Shanghai (default: yours)'],
        ['--manual-only', 'No schedule: Run now only'],
      ],
    },
    {
      title: 'Where and how it runs',
      options: [
        ['--captain <id|me>', 'Run in a captain (default inside a captain or crew turn: that captain)'],
        ['--project <id>', 'Run in a project instead'],
        ['--mode new|single', 'A new thread each run, or one standing thread that keeps its context'],
        ['--model <key> [--route <id>]', "Pin a model; it never substitutes (a run fails visibly). 'default' clears"],
        ['--max-per-day <n>', 'Cap runs per day (0 = no cap); over the cap a run is recorded as skipped'],
        ["--run-when '<condition>'", "Only run when this holds: the agent checks it first and answers `[skip] <reason>` otherwise"],
        ['--notify-on-failure', 'Tell the captain when a run fails'],
        ["--instructions '<text>' | --instructions-file <path|->", 'What it does each run'],
        ['-y, --yes', 'Skip delete confirmation; required with --ai, --json, or without a TTY'],
      ],
    },
  ],
  exampleGroups: [
    {
      title: 'Create',
      examples: [
        ["ton automations create --name 'Daily PR sweep' --instructions 'Sweep open PRs, nudge stale ones, post a summary' --every weekday --at 09:00 --tz Asia/Shanghai --mode single --max-per-day 2", 'Weekdays at 9:00 in the captain\'s own thread.'],
        ["ton automations create --name 'Weekly dependency audit' --project ton618 --instructions 'Open one issue per risky upgrade' --cron '30 10 * * 1'", 'Mondays 10:30, a new project thread per run.'],
        ["ton automations create --name 'Check the deploy' --instructions 'Verify prod health' --once 18:00", 'Once today at 18:00 (tomorrow if that passed).'],
      ],
    },
    {
      title: 'Operate',
      examples: [
        ['ton automations list', 'What runs when, and what is next.'],
        ['ton automations runs aa98cc70', 'Run history, skipped runs with their reason.'],
        ['ton automations run aa98cc70', 'Run it now.'],
        ['ton automations disable aa98cc70', 'Pause it.'],
      ],
    },
  ],
  options: [],
  notes: [
    'Automations accept a full id, an id prefix, or the exact name.',
    'A run re-checks its owner every time: if they left the workspace or lost access, the run fails and the automation turns itself off with the reason.',
    'Aliases: "automation", "auto".',
  ],
};

export const WAKE_GROUP_COMMAND: HelpCommand = {
  name: 'wake',
  description:
    'When you promise to check back on a deploy, a CI run or a reply, set a reminder up to 7 days ahead and end your turn. To cancel all pending wake-ups for this thread, open the Activity pill above the composer and select Stop under Waiting. When a reminder fires, it wakes the thread with your message and adds a "Reminder you set" row to the transcript.',
  usageText: 'ton wake <in|at|list|cancel> [...args] [options]',
  subcommands: [
    ["wake in <2h|30m|1d|1h30m> --message '...'", 'Wake this thread after a duration'],
    ["wake at <HH:MM|RFC3339> [--tz <IANA>] --message '...'", 'Wake this thread at a time (HH:MM = the next such time)'],
    ['wake list [--thread <id>] [--all]', "This thread's pending wake-ups (--all: every one you can see)"],
    ['wake cancel <id|all>', 'Cancel one wake-up, or all of this thread\'s'],
  ],
  exampleGroups: [
    {
      title: 'Check back later',
      examples: [
        ["ton wake in 2h --message 'Check the TON-163 deploy: health, smoke, error rate'", 'Wake this thread in two hours.'],
        ["ton wake at 09:00 --tz Asia/Shanghai --message 'Post the standup summary'", 'Wake it at the next 9:00 in Shanghai.'],
        ['ton wake list', 'What this thread is waiting for.'],
      ],
    },
  ],
  options: [
    ["--message '<text>'", 'What to do when it wakes (required for in / at)'],
    ['--thread <TH-n|id>', 'Another thread you may change (default: the current thread)'],
    ['--tz <IANA>', 'Timezone of an HH:MM time (default: yours)'],
  ],
  notes: ['Between 1 minute and 7 days out. A thread can have at most 20 pending wake-ups.'],
};

export const AUTOMATIONS_COMMANDS: HelpCommand[] = [
  { name: 'automations list', description: 'List automations with schedule and next run', options: [] },
  { name: 'automations show', description: 'Show an automation and its latest runs', options: [] },
  { name: 'automations create', description: 'Create an automation (from a captain turn: waits for approval)', options: [] },
  { name: 'automations update', description: 'Change an automation', options: [] },
  { name: 'automations run', description: 'Run an automation now (or test it)', options: [] },
  { name: 'automations enable', description: 'Turn an automation on or off', options: [] },
  { name: 'automations runs', description: 'Run history incl. skipped runs and reasons', options: [] },
  { name: 'automations delete', description: 'Delete an automation', options: [] },
  { name: 'wake', description: 'Wake this thread later (in 2h, at 09:00); list and cancel', options: [] },
];
