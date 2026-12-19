import type { HelpCommand } from './types';

export const WORKTREE_GROUP_COMMAND: HelpCommand = {
  name: 'worktree',
  description:
    'List, create, switch, and remove git worktrees; move a thread onto a branch or isolated worktree',
  usageText: 'galaxia worktree <list|current|create|switch|rm> [...args] [options]',
  subcommands: [
    ['worktree list', 'Worktrees of the repo with branch, HEAD, flags, and the threads in each'],
    ['worktree current', 'Where this thread (or $PWD) sits: branch, worktree, repo root, dirty'],
    ['worktree create <branch> [--base <ref>] [--new]', 'Ensure a worktree for <branch> and move the thread into it'],
    ['worktree create <branch> --no-switch', 'Only add the worktree; the thread stays where it is'],
    ['worktree switch <branch> [--new] [--base <ref>]', 'Check out <branch> for the thread (re-points to its worktree if it has one)'],
    ['worktree rm <path|branch> [--force]', 'Remove a linked worktree (never the main checkout); the branch is kept'],
  ],
  optionGroups: [
    {
      title: 'Context (default: the calling thread, $GALAXIA_THREAD_ID)',
      options: [
        ['--thread <id|me>', 'Thread whose effective cwd selects the repo ("me" = $GALAXIA_THREAD_ID)'],
        ['--project <id>', 'Project ID, slug, or name (its target + cwd)'],
        ['--target <id>', 'Execution target ID or name (with --cwd)'],
        ['--cwd <path>', 'Repository directory on the target (alone: $GALAXIA_TARGET_ID or default target)'],
      ],
    },
    {
      title: 'Branches & removal',
      options: [
        ['--branch <name>', 'Branch to create/switch (same as the positional)'],
        ['--base <ref>', 'Start point when the branch is created (default: current HEAD)'],
        ['--new', 'Require a new branch; fail with 409 if it already exists'],
        ['--no-switch', 'create: add the worktree without moving the thread'],
        ['--force', 'rm: remove even with uncommitted changes'],
        ['--json', 'Print the raw API object'],
      ],
    },
  ],
  exampleGroups: [
    {
      title: 'Inside an agent thread',
      examples: [
        ['galaxia wt current', 'Show your branch, effective cwd, worktree, and dirty state.'],
        ['galaxia wt create feat/login --base main', 'Move yourself to an isolated worktree for feat/login, then `cd` to the printed path for this turn.'],
        ['galaxia wt list', 'See every worktree of your repo and which threads run in each.'],
        ['galaxia wt switch fix/typo', 'Switch your checkout to fix/typo in place (or join its existing worktree).'],
      ],
    },
    {
      title: 'Bots & scripts',
      examples: [
        ['galaxia wt create feat/api --thread 2e12067d', 'Give a crew thread its own worktree; its next turn starts there.'],
        ['galaxia wt list --project galaxia', 'Worktrees of a registered project.'],
        ['galaxia wt create spike/x --target local-target --cwd ~/dev/repo --no-switch', 'Add a worktree without any thread.'],
        ['galaxia wt rm feat/api', 'Remove the worktree checked out on feat/api.'],
      ],
    },
  ],
  options: [],
  notes: [
    'Aliases: "wt", "worktrees". Without a context flag, $GALAXIA_THREAD_ID is used.',
    'Moving a thread takes effect from its next turn; the agent running now should `cd` to the new path.',
    '`current` outside a thread inspects $PWD with the local git binary.',
  ],
};

export const WORKTREE_COMMANDS: HelpCommand[] = [
  { name: 'worktree list', description: 'List worktrees of a repo and the threads in each', options: [] },
  { name: 'worktree current', description: 'Show branch/worktree of this thread or $PWD', options: [] },
  { name: 'worktree create', description: 'Create a worktree and move the thread into it', options: [] },
  { name: 'worktree switch', description: 'Switch the thread to another branch', options: [] },
  { name: 'worktree rm', description: 'Remove a linked worktree', options: [] },
];
