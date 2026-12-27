import type { HelpCommand } from './types';

const OUTCOMES_NOTE =
  "An outcome is one measurable goal a captain owns: a metric with a baseline and a target, readings the captain records on its own cadence, a USD budget (the estimated cost of turns in the threads working for it) and a task plan (a flow). It is one-time (reach the target, then complete it: at the target a completion card waits for the captain's report) or ongoing (reach the target, then hold it: checks continue and the captain acts when it drifts). A captain or workstream can run multiple open outcomes at once, each with its own budget and plan. The captain researches first, fixes one measuring method, and proposes goal, 3 budget tiers, machine, models and proof in one call; the owner approves on one card in chat. Nothing is spent before that click.";

const OUTCOMES_WORKFLOW =
  "Workflow: the owner states a measurable goal -> the captain researches it, fixes the measuring method (window, sample, same/comparable method) and measures the baseline -> `ton outcomes propose --metric ... --baseline N --target N --kind one-time|ongoing --budget-tiers '15:Pilot,45:Full:suggested,120:Extended' --machine cloud:medium|local --proof '...'` (one Approve goal card) -> owner approves -> `ton outcomes set-tasks` + crew per task with `ton threads create --crew --flow <FL-n> --step <key>` -> `ton outcomes measure` on every check -> `ton outcomes complete --report ...` (the owner confirms).";

export const OUTCOMES_GROUP_COMMAND: HelpCommand = {
  name: 'outcomes',
  description: `${OUTCOMES_NOTE}\n${OUTCOMES_WORKFLOW}`,
  usageText: 'ton outcomes <list|show|propose|approve|measure|set-goal|set-tasks|request-budget|complete|readings|link|update> [...args] [options]',
  subcommands: [
    ['outcomes list [--captain <id|me>] [--status <s>] [--mine|--others]', 'Outcomes with value, weekly change, status and budget left'],
    ['outcomes show <OC-n> [--range 7d|30d|90d|all]', 'Metric history (sparkline), budget, machines, proof, plan, work and activity'],
    ["outcomes propose --metric '<name>' --unit <u> --direction lower|higher --baseline N --target N [--kind one-time|ongoing] [--cadence daily] --budget-tiers '15:Pilot,45:Full:suggested,120:Extended' --machine cloud:medium|local [--models '...'] --proof '<method, window, sample>'", 'Captain: one Approve goal / Dismiss card (nothing is spent until the owner approves)'],
    ["outcomes approve <OC-n> [--amount N | --tier 1|2|3] [--machine <spec>] [--note '...']", 'Approve goal + budget. Only a person can, on the card in the web or the desktop app'],
    ["outcomes measure <OC-n> <value> [--note '...'] [--at <time>]", 'Record a reading using the fixed measuring method'],
    ['outcomes set-goal <OC-n> --target N', 'Set or move the target'],
    ["outcomes set-tasks <OC-n> --task 'key:Title:effect:cost' ... [--after key=dep,dep]", 'The task plan, kept as a flow (crew join with --flow --step); mark tasks that wait on others'],
    ["outcomes request-budget <OC-n> --amount N --reason '...'", 'Captain: ask for more budget once running or paused on budget'],
    ["outcomes complete <OC-n> --report '...' [--evidence <url|path> ...]", 'Captain: the acceptance report (fills the completion card of a one-time goal at its target; the owner confirms)'],
    ['outcomes readings <OC-n> [--edit <id> <value>] [--delete <id> [--yes]]', 'List, edit or delete readings'],
    ['outcomes link|unlink <OC-n> --thread <TH-n> | --issue <code>', 'Attach work done for it outside the plan. Only a person can unlink, on the outcome\'s page in the web or the desktop app'],
    ['outcomes update <OC-n> [--title] [--unit] [--kind] [--cadence] [--target] [--proof] [--machine] [--models]', 'Adjust the goal or measuring method (once the goal is approved, a new --proof waits for the owner in the app)'],
    ['outcomes dismiss|pause|resume|stop <OC-n>', 'Owner decisions (the cards do the same); stop keeps the history. Only a person can resume, in the web or the desktop app'],
    ['outcomes events <OC-n>', 'Activity: readings, budget, plan, decisions'],
  ],
  optionGroups: [
    {
      title: 'Proposing (one card)',
      options: [
        ["--metric '<name>'", 'What is measured ("PR required-CI p90")'],
        ['--unit <u>', 'min, ms, %, $, or a count noun (tests, bugs); empty for plain counts'],
        ['--direction lower|higher', 'Which way is better'],
        ['--kind one-time|ongoing', 'One-time: reach it, then complete ("cut it in half"; default). Ongoing: reach it, then hold it ("keep it under 2%")'],
        ['--baseline N / --target N', 'The value you measured now / where it should be'],
        ['--cadence hourly|daily|weekly', 'How often to check (a scheduled wake-up)'],
        ["--summary '<text>'", 'One plain sentence of what approving starts, with no implementation or billing jargon'],
        ["--budget-tiers '<spec>'", "3 AI-proposed budget limit tiers: '15:Pilot wave,45:Full sweep:suggested,120:Sweep plus follow-up' (or JSON array; Custom is always option 4)"],
        ["--tier '<spec>'", "Repeatable single tier on propose ('45:Full sweep:suggested'), or 1|2|3 on approve"],
        ['--machine <spec>', 'AI-proposed execution machine: cloud:large, cloud:xlarge, or local'],
        ["--models '<text>'", "Models label shown on the card (e.g. 'Opus 5.5, Sonnet 5.5' or 'Recommended')"],
        ["--proof '<method>'", 'Fixed measuring method, window and sample size used for baseline and every future check'],
        ['--budget 240+8/mo', 'Shorthand suggested budget (auto-builds 3 tiers around it)'],
      ],
    },
    {
      title: 'Plan and top-up budget',
      options: [
        ["--task 'key:Title:effect:cost'", "One plan task: 'cache-deps:Cache dependencies:-1.5 min:60'; 'shard-e2e<cache-deps:Shard e2e:-1 min:90' waits on cache-deps"],
        ['--after <key>=<dep>[,<dep>]', 'The same dependency as a flag. Only real dependencies; tasks without one are independent'],
        ['--amount N / --one-time N / --recurring N --period monthly|weekly', 'Budget top-up amounts (USD)'],
        ["--reason '<why>'", 'One line the owner reads on the card'],
      ],
    },
  ],
  exampleGroups: [
    {
      title: 'Research, fix method, propose in one call',
      examples: [
        ["ton outcomes propose --title 'Keep required CI under 5 minutes' --metric 'PR required-CI p90' --unit min --direction lower --baseline 7.9 --target 5 --kind ongoing --cadence daily --summary 'Cache dependencies and drop redundant checks across 2 parallel crew threads.' --budget-tiers '20:Pilot cache,60:Full CI pass:suggested,150:Full + e2e sharding' --machine cloud:medium --models 'Opus 5.5, Sonnet 5.5' --proof 'p90 of required MR CI push->green over last 14 days (n>=30)'", 'One Approve goal card with 3 budget tiers + Custom, machine, models and proof.'],
        ["ton outcomes set-tasks OC-1 --task 'cache-deps:Cache dependencies:-1.5 min:30' --task 'drop-checks:Drop redundant required checks:-0.8 min:20'", 'The plan (a flow).'],
      ],
    },
    {
      title: 'Run it',
      examples: [
        ['ton threads create --crew --flow FL-12 --step cache-deps --worktree --message "Cache CI deps"', 'Crew on a plan task (only after the owner approves).'],
        ["ton outcomes measure OC-1 6.4 --note 'p90 over last 14 days, n=42 required runs'", 'Record a reading on every check using the fixed proof method.'],
        ["ton outcomes complete OC-1 --report 'p90 4.8 min over last 14 days (n=46)' --evidence https://ci.example/run/123", 'The acceptance report; the owner confirms.'],
      ],
    },
  ],
  options: [],
  notes: [
    'Outcomes accept OC-n, their id, or a bare number.',
    'Goal and budget are approved together on one card: the AI proposes 3 budget tiers, machine, models and proof; the owner only approves the budget (and can switch tier/custom or machine). Write `--summary` as one plain sentence of what approving starts, with no implementation or billing jargon. Nothing is spent before approval.',
    'Spend is the estimated cost of the turns in the threads working for it (subscription turns at their estimated list price). At 100% it pauses and asks for more; at 80% a quiet heads-up.',
    'Aliases: "outcome", "oc" (e.g. `ton oc show 1`).',
  ],
};

export const OUTCOMES_COMMANDS: HelpCommand[] = [
  { name: 'outcomes list', description: 'List outcomes', options: [] },
  { name: 'outcomes show', description: "Show an outcome's numbers, proof, machine, plan and activity", options: [] },
  { name: 'outcomes propose', description: 'Propose an outcome with budget tiers, machine and proof (one Approve goal card)', options: [] },
  { name: 'outcomes approve', description: 'Approve a proposed outcome and its budget', options: [] },
  { name: 'outcomes measure', description: 'Record a reading', options: [] },
  { name: 'outcomes set-goal', description: 'Set the target', options: [] },
  { name: 'outcomes set-tasks', description: 'Set the task plan', options: [] },
  { name: 'outcomes request-budget', description: 'Ask the owner for additional budget', options: [] },
  { name: 'outcomes complete', description: 'Propose completing with a report', options: [] },
  { name: 'outcomes readings', description: 'List or edit readings', options: [] },
  { name: 'outcomes link', description: 'Link a thread or issue', options: [] },
];
