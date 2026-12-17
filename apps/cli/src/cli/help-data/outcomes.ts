import type { HelpCommand } from './types';

const OUTCOMES_NOTE =
  "An outcome is one measurable goal a captain owns: a metric with a baseline and a target, readings the captain records on its own cadence, a USD budget (the estimated cost of turns in the threads working for it) and a task plan (a flow). It is one-time (reach the target, then complete it: at the target a completion card waits for the captain's report) or ongoing (reach the target, then hold it: checks continue and the captain acts when it drifts). A captain has one open outcome at a time. The owner decides on cards in the captain's chat; nothing is tracked or spent before those clicks.";

const OUTCOMES_MEASURE =
  "How it's measured (its definition): the statistic, the window, the population and the data source, stated when the captain proposes and approved with Track goal. Every reading records its window and sample size and is checked against it: a window outside ±10% of the defined one, a sample below the minimum, or another definition version makes it OFF-DEFINITION. It is kept and shown in Activity, but stays off the chart and the weekly change and never moves the status. Measure exactly as the definition says; if you can't, say so instead of recording a number. Changing the definition is a card the owner approves: the version bumps, the chart marks the change, and the captain re-measures the baseline under the new definition.";

const OUTCOMES_WORKFLOW =
  "Workflow: the owner states a measurable goal -> the captain measures the current value -> `ton outcomes propose --kind one-time|ongoing` (Track goal / Dismiss card) -> owner clicks Track goal -> `ton outcomes set-goal`, `ton outcomes set-tasks`, `ton outcomes propose-budget` (Goal and budget card) -> owner approves -> crew per task with `ton threads create --crew --flow <FL-n> --step <key>` -> `ton outcomes measure` on every check -> `ton outcomes complete --report ...` (the owner confirms).";

export const OUTCOMES_GROUP_COMMAND: HelpCommand = {
  name: 'outcomes',
  description: `${OUTCOMES_NOTE}\n${OUTCOMES_MEASURE}\n${OUTCOMES_WORKFLOW}`,
  usageText: 'ton outcomes <list|show|propose|measure|set-goal|set-tasks|propose-budget|complete|readings|link|update|decide-definition> [...args] [options]',
  subcommands: [
    ['outcomes list [--captain <id|me>] [--status <s>] [--mine|--others]', 'Outcomes with value, weekly change, status and budget left'],
    ['outcomes show <OC-n> [--range 7d|30d|90d|all]', 'Metric history (sparkline), budget, plan, work and activity'],
    ["outcomes propose --metric '<name>' --unit <u> --direction lower|higher --stat <s> --window <w> --population '...' --source '...' [--command '...'] [--min-n N] [--baseline N --days N --n N] [--target N] [--kind one-time|ongoing] [--cadence daily] [--budget 240+8/mo]", "Captain: a Track goal / Dismiss card with how it's measured (nothing exists until the owner clicks)"],
    ["outcomes measure <OC-n> <value> --days N | --window-start <t> --window-end <t> --n <sample> [--note '...'] [--at <time>]", 'Record a reading with its window and sample; one measured differently is kept but off-definition'],
    ['outcomes set-goal <OC-n> --target N', 'Set or move the target'],
    ["outcomes set-tasks <OC-n> --task 'key:Title:effect:cost' ... [--after key=dep,dep]", 'The task plan, kept as a flow (crew join with --flow --step); mark tasks that wait on others'],
    ["outcomes propose-budget <OC-n> --one-time N [--recurring N --period monthly|weekly] [--reason '...']", 'Captain: a Goal and budget card for the owner'],
    ["outcomes request-budget <OC-n> --amount N --reason '...'", 'Captain: ask for more (paused or running low)'],
    ["outcomes complete <OC-n> --report '...' [--evidence <url|path> ...]", 'Captain: the acceptance report (fills the completion card of a one-time goal at its target; the owner confirms)'],
    ['outcomes readings <OC-n> [--edit <id> <value>] [--delete <id>]', 'List, edit or delete readings'],
    ['outcomes link|unlink <OC-n> --thread <TH-n> | --issue <code>', 'Attach work done for it outside the plan'],
    ['outcomes update <OC-n> [--title] [--unit] [--kind] [--cadence] [--target]', 'Adjust the goal'],
    ["outcomes update <OC-n> --stat <s> --window <w> [--population '...'] [--source '...'] --reason '...'", "Captain: propose a new definition (a card the owner approves; then re-measure the baseline)"],
    ['outcomes decide-definition <OC-n> --approve | --decline [--note ...]', 'Owner: approve or decline a definition change (the card does the same)'],
    ['outcomes track|dismiss|pause|resume|stop <OC-n>', 'Owner decisions (the cards do the same); stop keeps the history'],
    ['outcomes events <OC-n>', 'Activity: readings, budget, plan, decisions'],
  ],
  optionGroups: [
    {
      title: 'Proposing',
      options: [
        ["--metric '<name>'", 'What is measured ("PR required-CI p90")'],
        ['--unit <u>', 'min, ms, %, $, or a count noun (tests, bugs); empty for plain counts'],
        ['--direction lower|higher', 'Which way is better'],
        ['--kind one-time|ongoing', 'One-time: reach it, then complete ("cut it in half"; default). Ongoing: reach it, then hold it ("keep it under 2%")'],
        ['--baseline N / --target N', 'The value you measured now / where it should be'],
        ['--cadence hourly|daily|weekly', 'How often to check (a scheduled wake-up)'],
        ['--budget 240+8/mo', 'Suggested budget: one-time + optional recurring (/mo or /wk)'],
      ],
    },
    {
      title: "How it's measured (the definition)",
      options: [
        ['--stat p50|p90|p95|p99|mean|count|sum|rate|value', 'The statistic'],
        ['--window 14d | week | month | point', 'A rolling window of N days, a calendar period, or a point-in-time value'],
        ["--population '<what is counted>'", 'In plain words: "merged MRs that ran Frontend typecheck, main"'],
        ["--source '<where from>' / --command '<cmd>'", 'The data source (CI system, query, script) and a reproducible command'],
        ['--min-n N', 'The smallest sample a reading may use'],
      ],
    },
    {
      title: 'Readings',
      options: [
        ['--days N', 'The value covers the last N days (ending at --at, default now)'],
        ['--window-start <t> --window-end <t>', 'Or the exact period (RFC3339 or YYYY-MM-DD)'],
        ['--n N', 'The sample size behind the value'],
        ["--note '<how>'", 'How you measured it'],
      ],
    },
    {
      title: 'Plan and budget',
      options: [
        ["--task 'key:Title:effect:cost'", "One plan task: 'cache-deps:Cache dependencies:-1.5 min:60'; 'shard-e2e<cache-deps:Shard e2e:-1 min:90' waits on cache-deps"],
        ['--after <key>=<dep>[,<dep>]', 'The same dependency as a flag. Only real dependencies; tasks without one are independent'],
        ['--one-time N / --recurring N --period monthly|weekly', 'Budget request amounts (USD)'],
        ["--reason '<why>'", 'One line the owner reads on the card'],
      ],
    },
  ],
  exampleGroups: [
    {
      title: 'Propose, plan, ask for budget',
      examples: [
        ["ton outcomes propose --metric 'PR required-CI p90' --unit min --direction lower --stat p90 --window 14d --population 'merged PRs, required checks, main' --source 'gh run list' --min-n 100 --baseline 7.9 --days 14 --n 240 --target 5 --kind ongoing --cadence daily --budget 240+8/mo", 'Card with Track goal / Dismiss and how it is measured ("keep it under 5 minutes" is ongoing).'],
        ["ton outcomes set-tasks OC-1 --task 'cache-deps:Cache dependencies:-1.5 min:60' --task 'drop-checks:Drop redundant required checks:-0.8 min:40'", 'The plan (a flow).'],
        ["ton outcomes propose-budget OC-1 --one-time 240 --recurring 8 --period monthly --reason 'two plan tasks'", 'Goal and budget card.'],
      ],
    },
    {
      title: 'Run it',
      examples: [
        ['ton threads create --crew --flow FL-12 --step cache-deps --worktree --message "Cache CI deps"', 'Crew on a plan task (only after the budget is approved).'],
        ["ton outcomes measure OC-1 6.4 --days 14 --n 260 --note 'gh run list, required runs'", 'Record a reading on every check, over the defined window.'],
        ["ton outcomes update OC-1 --stat p90 --window 7d --population 'merged PRs after the cache change' --source 'gh run list' --reason 'the old pipeline skews 14 days'", 'Propose a new definition (the owner approves; then re-measure the baseline).'],
        ["ton outcomes complete OC-1 --report 'p90 4.8 min for 7 days' --evidence https://ci.example/run/123", 'The acceptance report; the owner confirms.'],
      ],
    },
  ],
  options: [],
  notes: [
    'Outcomes accept OC-n, their id, or a bare number.',
    'Track goal and budget approval are two separate owner decisions. Before the budget is approved the captain only measures and plans: `ton threads create` refuses crew on the plan.',
    'Spend is the estimated cost of the turns in the threads working for it (subscription turns at their estimated list price). At 100% it pauses and asks for more; at 80% a quiet heads-up.',
    'Aliases: "outcome", "oc" (e.g. `ton oc show 1`).',
  ],
};

export const OUTCOMES_COMMANDS: HelpCommand[] = [
  { name: 'outcomes list', description: 'List outcomes', options: [] },
  { name: 'outcomes show', description: "Show an outcome's numbers, plan and activity", options: [] },
  { name: 'outcomes propose', description: 'Propose an outcome (Track goal card)', options: [] },
  { name: 'outcomes measure', description: 'Record a reading with its window and sample', options: [] },
  { name: 'outcomes decide-definition', description: 'Approve or decline a definition change', options: [] },
  { name: 'outcomes set-goal', description: 'Set the target', options: [] },
  { name: 'outcomes set-tasks', description: 'Set the task plan', options: [] },
  { name: 'outcomes propose-budget', description: 'Ask the owner for a budget (card)', options: [] },
  { name: 'outcomes complete', description: 'Propose completing with a report', options: [] },
  { name: 'outcomes readings', description: 'List or edit readings', options: [] },
  { name: 'outcomes link', description: 'Link a thread or issue', options: [] },
];
