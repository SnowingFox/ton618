import type { HelpCommand } from './types';

const FLOWS_NOTE =
  "A flow is the plan for one request: steps, what waits on what, and who is on each. It is what your owner sees in the captain's Flows tab, so they can tell what they asked for and how far along each piece is. A step's status is an issue status (needs_you, todo, in_progress, in_review, done, cancelled) taken from its linked issue and crew thread. Only the captain and the owner change the plan: crew propose (`ton flows propose`) and note progress on their own step. Keep each step true (done/cancelled when finished or dropped, needs_you only while waiting on the owner, todo + note + `ton wake` when waiting on later data); a step idle for 12h gets the captain one `[flow stale]` wake.";

const FLOWS_WORKFLOW =
  "Workflow: owner asks for something with several parts -> `ton flows create '<title>' --step ...` (quotes their message) -> `ton issues create` + `ton threads create --crew --issue <code> --flow <FL-n> --step <key>` per step -> crew note progress on their own step and propose plan changes (`ton flows propose`) -> the captain accepts or declines (`ton flows accept|decline`) -> `ton flows note` keeps the one-line summary current -> `ton flows close`.";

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
    ["flows step note <FL-n> <key> '<one line>'", 'Progress note on a step (crew: on their own step)'],
    ["flows propose <FL-n> '<what>' [--detail '<why>'] [--step <key>] [--spec <file>]", 'Crew: ask the captain to change the plan (wakes the captain)'],
    ['flows accept|decline <FL-n> <proposal>', 'Captain: apply (its spec, if any) or reject a proposal'],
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
        ['--status <s>', 'auto | needs_you | todo | in_progress | in_review | done | cancelled (issue statuses; auto = derive from links)'],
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
        ["ton flows step set FL-3 cookies --status needs_you --note 'Waiting on a staging account'", 'Captain: the step needs the owner, with the reason.'],
        ["ton flows propose FL-3 'Split e2e per browser' --detail 'Firefox needs its own clipboard shim'", 'Crew: ask the captain to change the plan.'],
        ['ton flows accept FL-3 abcdef12', 'Captain: apply the proposal.'],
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
    'Status is an issue status, taken from links: the linked issue (done, in_review, …), its crew thread (running -> in_progress; waiting on the owner or crashed -> needs_you), else todo. A todo step shows as waiting until everything before it is done.',
    'A step that sits in progress or needs_you with nothing moving for 12 hours (TON618_FLOW_STALE_AFTER), 2 hours once its crew finished its turn (TON618_FLOW_QUIET_AFTER), or whose crew was released, shows a quiet "idle 14h" and its captain gets one `[flow stale]` wake to settle it. A step with nothing linked whose predecessors are all finished shows as ready, and the captain is nudged after 1 hour (TON618_FLOW_READY_AFTER).',
    'Prefer `--status auto` on linked steps: a manual status hides the issue. When a linked issue is done or cancelled, its step drops a manual status the captain or crew set before that. A person\'s own status always stands.',
    'A flow whose steps are all done or cancelled, with no crew still at work, closes by itself (not an open outcome plan, nor one with pending proposals); new work reopens it. Once a person (not the captain) reopens a flow, ton618 never closes it again: it shows "ready to close" and asks the captain to close it (`ton flows close`). ton618 never finishes a step.',
    "Only the captain and the owner change the plan; crew of that captain may propose and note progress on their own step. Agents can close or cancel a flow but not delete it.",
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
  { name: 'flows propose', description: 'Propose a plan change to the captain (crew)', options: [] },
  { name: 'flows accept', description: 'Accept or decline a proposal (captain)', options: [] },
  { name: 'flows close', description: 'Close, cancel or reopen a flow', options: [] },
  { name: 'flows events', description: "Print a flow's timeline", options: [] },
];
