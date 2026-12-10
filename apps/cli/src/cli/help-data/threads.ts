import type { HelpCommand } from './types';

export const THREADS_GROUP_COMMAND: HelpCommand = {
  name: 'threads',
  description: 'Inspect, spawn, message, steer, watch, and unblock session threads',
  usageText: 'ton threads <subcommand> [...args] [options]',
  subcommands: [
    ['threads list [options]', 'List threads with status/project/target/captain filters'],
    ['threads show <id> [options]', 'Inspect thread summary, turns, blocks, pending gates, and tasks'],
    ['threads create [options]', 'Create a thread (optionally as your crew and/or with initial message)'],
    ['threads send <id> <message>', 'Send a new user turn to an idle thread'],
    ['threads steer <id> <text>', 'Steer an actively running turn mid-flight'],
    ['threads cancel <id>', 'Cancel the active turn on a thread'],
    ['threads compact <id>', 'Compact conversation context on a thread'],
    ['threads update <id> [options]', 'Update title, harness, model, effort, permission, pin, archive'],
    ['threads delete <id> [--yes]', 'Delete a thread permanently'],
    ['threads approve <id> <approvalId> <decision>', 'Approve or deny a pending tool approval'],
    ['threads answer <id> <questionId> [options]', 'Answer or skip a pending question block'],
    ['threads plan <id> <planId> <decision>', 'Approve or request changes on a proposed plan'],
    ['threads watch <id> [options]', 'Poll a thread until it leaves running state'],
  ],
  optionGroups: [
    {
      title: 'Listing & inspection',
      options: [
        ['--status <status>', 'Filter by idle|running|awaiting_approval|awaiting_question|awaiting_plan|error'],
        ['--project <id>', 'Filter or target project (ID, slug, or name)'],
        ['--target <id>', 'Filter or target execution target (ID or name)'],
        ['--captain <id>', 'Filter/assign captain ID (or "me" for $TON618_CAPTAIN_ID)'],
        ['--captains-only', 'List only captain threads (list)'],
        ['--archived', 'Include archived threads (list)'],
        ['-q, --query <text>', 'Search threads by title (list)'],
        ['--limit <n>', 'Max threads to list (default 50)'],
        ['--tail <n>', 'Show last N blocks in `show` (default 12)'],
        ['--full', 'Show full block contents without truncation (show)'],
        ['--blocks', 'Include tool/thinking blocks in `show`'],
      ],
    },
    {
      title: 'Creating & sending turns',
      options: [
        ['--title <title>', 'Thread title (create, update)'],
        ['-m, --message <text>', 'Initial or turn message (create, send)'],
        ['--crew', 'Assign created thread to active captain ($TON618_CAPTAIN_ID / --captain)'],
        ['--cwd <path>', 'Working directory (create)'],
        ['--branch <name>', 'Git branch (create)'],
        ['--worktree', 'Create an isolated git worktree for --branch (create)'],
        ['--harness <id>', 'Harness: claude-code | codex | opencode'],
        ['--model <key>', 'Model key (e.g. claude-opus-5-5)'],
        ['--route <id>', 'Model route ID (e.g. magpie)'],
        ['--effort <level>', 'Effort: low | medium | high | xhigh | max'],
        ['--fast', 'Enable fast mode'],
        ['--plan-mode', 'Start in read-only plan mode'],
        ['--permission <mode>', 'Permission mode: bypassPermissions | auto | acceptEdits | default'],
      ],
    },
    {
      title: 'Interactive gates & watching',
      options: [
        ['--answer <k=v>', 'Question answer pair; repeatable (answer)'],
        ['--answers-json <json>', 'JSON map of questionId -> answer(s) (answer)'],
        ['--skip', 'Skip the pending question (answer)'],
        ['--feedback <text>', 'Feedback when requesting plan changes (plan)'],
        ['--interval <sec>', 'Poll interval in seconds for watch (default 2)'],
        ['--wait-timeout <sec>', 'Max seconds to wait in watch (default 300)'],
        ['-y, --yes', 'Skip delete confirmation'],
      ],
    },
  ],
  exampleGroups: [
    {
      title: 'Inspecting threads',
      examples: [
        ['ton threads list --status running', 'Show all currently running threads.'],
        ['ton threads show abe88bb5', 'Inspect a thread by short UUID prefix.'],
        ['ton threads show 2e12067d --blocks --tail 20', 'See recent tool calls and pending questions.'],
      ],
    },
    {
      title: 'Spawning & controlling crew threads',
      examples: [
        ['ton threads create --crew --title "Fix tests" --message "Run go test and fix failures"', 'Spawn a crew thread assigned to $TON618_CAPTAIN_ID and launch turn 1.'],
        ['ton threads send abe88bb5 "Summarize your changes"', 'Send a follow-up turn.'],
        ['ton threads steer abe88bb5 "Skip UI tests for now"', 'Steer an in-flight turn.'],
        ['ton threads watch abe88bb5 --wait-timeout 180', 'Wait until the thread finishes or needs attention.'],
      ],
    },
    {
      title: 'Answering approvals, questions & plans',
      examples: [
        ['ton threads approve <id> <approvalId> approve', 'Approve a pending tool call.'],
        ['ton threads answer <id> <questionId> --answer q1="Option 1"', 'Answer a pending question block.'],
        ['ton threads plan <id> <planId> approve', 'Approve a proposed plan and begin execution.'],
      ],
    },
  ],
  options: [],
  notes: [
    'Aliases: "thread", "th" (e.g. `ton th show 2e12067d`).',
    'Thread IDs accept unambiguous short hex prefixes (e.g. first 8 chars) or "me" for $TON618_CAPTAIN_ID.',
  ],
};

export const THREADS_COMMANDS: HelpCommand[] = [
  { name: 'threads list', description: 'List threads with optional filters', options: [] },
  { name: 'threads show', description: 'Inspect thread turns, blocks, pending gates, and tasks', options: [] },
  { name: 'threads create', description: 'Spawn a new thread (optionally as captain crew)', options: [] },
  { name: 'threads send', description: 'Send a message turn to a thread', options: [] },
  { name: 'threads steer', description: 'Steer an active turn mid-flight', options: [] },
  { name: 'threads cancel', description: 'Cancel an active turn', options: [] },
  { name: 'threads watch', description: 'Wait until a thread leaves running state', options: [] },
];
