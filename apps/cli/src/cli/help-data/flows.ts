import type { HelpCommand } from './types';

const FLOWS_NOTE =
  "A flow is the plan for one request: steps, what waits on what, and who is on each. It is what your owner sees at the top of your Overview, so they can tell what they asked for and how far along each piece is. Step status follows the linked issue and crew thread; set it by hand only for blocked/needs_you/skipped or to force done.";

const FLOWS_WORKFLOW =
  "Workflow: owner asks for something with several parts -> `ton flows create '<title>' --step ...` (quotes their message) -> `ton issues create` + `ton threads create --crew --issue <code> --flow <FL-n> --step <key>` per step -> crew adjust their own step (`ton flows step set`) -> `ton flows note` keeps the one-line summary current -> `ton flows close`.";

export const FLOWS_GROUP_COMMAND: HelpCommand = {
  name: 'flows',
  description: `${FLOWS_NOTE}\n${FLOWS_WORKFLOW}`,
  usageText: 'ton flows <list|show|create|apply|step|note|rename|close|events> [...args] [options]',
  subcommands: [
    ['flows list [--all] [--captain <id|me>]', "Active flows with a progress bar (inside a captain or crew: that captain's)"],
    ['flows show <FL-n>', 'Lane graph of a flow: steps, forks and joins, links, notes'],
    ["flows create '<title>' --step <spec> [--step <spec> ...]", "Draw a flow in one call; quotes the owner's latest message (--request to override)"],
    ['flows apply <FL-n> <spec.json|->', 'Upsert steps by key from JSON; --prune removes steps missing from the spec'],
    ["flows step add <FL-n> <key>:'<title>' [--after a,b] [--before c]", 'Add a step; --before splices it in front of existing steps'],
    ['flows step set <FL-n> <key> [--status ...] [--note ...] [--issue ...] [--thread ...]', 'Change one step (status override, note, links, title, predecessors)'],
    ['flows step rm <FL-n> <key>', 'Remove a step; what waited on it now waits on its predecessors'],
    ["flows note <FL-n> '<one line>'", "Replace the flow's summary line (what the owner reads first)"],
    ["flows rename <FL-n> '<title>'", 'Rename a flow'],
    ['flows close <FL-n> [--cancel|--reopen]', 'Close as done, cancel, or reopen'],
    ['flows events <FL-n>', 'Timeline: who added, linked, blocked or finished what'],
  ],
  optionGroups: [
    {
      title: 'Step specs (create, step add)',
      options: [
        ["--step key:'Title'", 'A step with key `key` (letters, digits, -)'],
        ["--step 'key<a,b:Title'", 'A step that waits on steps a and b'],
        ["--step 'Title'", 'A step whose key is derived from the title'],
        ['--after <a,b>', 'Predecessors (step add/set; on create: every later step without its own <...)'],
        ['--before <c>', 'Steps that should wait on this one (step add/set)'],
      ],
    },
    {
      title: 'Changing a step (step set, step add)',
      options: [
        ['--status <s>', 'auto | todo | working | review | blocked | needs_you | done | skipped | failed (auto = derive from links)'],
        ["--note '<text>'", 'One-line progress note shown under the step'],
        ['--issue <code|none>', 'Link the issue whose status the step follows'],
        ['--thread <TH-n|me|none>', 'Link the crew thread doing it'],
        ["--title '<text>'", 'Rename the step'],
      ],
    },
    {
      title: 'Listing & creating',
      options: [
        ['--captain <id|me>', 'Captain whose flows to list or draw (default: $TON618_BOT_ID, or the crew thread\'s captain)'],
        ['--all', 'Include finished flows (list)'],
        ['--state <s>', 'active | done | cancelled | finished | all (list)'],
        ["--request '<text>'", "The owner's request to quote (create)"],
        ["--summary '<text>'", 'Initial one-line summary (create)'],
      ],
    },
  ],
  exampleGroups: [
    {
      title: 'Draw a plan with a fork and a join',
      examples: [
        [
          "ton flows create 'Safari login fix' --step repro:'Reproduce in Safari 18' --step 'fix<repro:Restore return URL' --step 'cookies<repro:Compare session cookies' --step 'land<fix,cookies:Review & land'",
          'Four steps: repro first, then fix and cookies in parallel, then land.',
        ],
        ['ton threads create --crew --issue TON-88 --flow FL-3 --step fix --worktree --message "Fix TON-88"', 'Put a crew thread on the fix step (links TH and TON-88 to it).'],
        ['ton flows show FL-3', 'See the lane graph with live status.'],
      ],
    },
    {
      title: 'Crew and captain keep it current',
      examples: [
        ["ton flows step set FL-3 cookies --status blocked --note 'Waiting on a staging account'", 'Mark a step blocked with the reason.'],
        ["ton flows step add FL-3 private:'Private browsing' --after repro --before land", 'Splice a new parallel step into the plan.'],
        ["ton flows note FL-3 'Fix merged; cookies still blocked on staging'", 'Update the summary line the owner reads first.'],
        ['ton flows close FL-3', 'Close it once the work landed.'],
      ],
    },
  ],
  options: [],
  notes: [
    'Draw a flow when a request has several steps or parallel crew; one-step asks need no flow.',
    'Flows accept FL-n, their id, or a bare number. Steps are addressed by key.',
    'Status follows links: issue done -> done, in_review -> review, needs_you -> needs you; a running crew thread -> working; waiting on the owner -> needs you. A step with no links is ready once everything before it is done.',
    'Crew threads may edit their own captain\'s flows; nobody else\'s. Agents can close or cancel a flow but not delete it.',
    'Aliases: "flow", "fl" (e.g. `ton fl show 3`).',
  ],
};

export const FLOWS_COMMANDS: HelpCommand[] = [
  { name: 'flows list', description: 'List flows with progress', options: [] },
  { name: 'flows show', description: 'Show a flow as a lane graph', options: [] },
  { name: 'flows create', description: 'Draw a flow from step specs', options: [] },
  { name: 'flows apply', description: 'Upsert flow steps from a JSON spec', options: [] },
  { name: 'flows step', description: 'Add, change or remove one step', options: [] },
  { name: 'flows note', description: "Replace a flow's summary line", options: [] },
  { name: 'flows close', description: 'Close, cancel or reopen a flow', options: [] },
  { name: 'flows events', description: "Print a flow's timeline", options: [] },
];
