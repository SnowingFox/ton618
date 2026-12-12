import type { HelpCommand } from './types';

export const PRS_GROUP_COMMAND: HelpCommand = {
  name: 'prs',
  description:
    'Inspect pull requests, view stacked diff chains, create PRs, and restack branches bottom-up',
  usageText: 'ton prs <list|stack|create|restack> [...args] [options]',
  subcommands: [
    ['prs list [options]', 'List pull requests with state, stack position, checks, branches, and diff'],
    ['prs stack [options]', 'Group pull requests into stacked chains printed bottom-up (1/3, 2/3, 3/3)'],
    ['prs create --title "..." [options]', 'Push HEAD, open a PR via gh, optionally stack on another PR and link an issue'],
    ['prs restack [options]', 'Rebase stacked branches bottom-up onto their parent (supports --dry-run and --push)'],
  ],
  optionGroups: [
    {
      title: 'Scope (smart default: $TON618_BOT_ID > $TON618_THREAD_ID > $TON618_PROJECT_ID)',
      options: [
        ['--project <id>', 'Project ID, slug, or name'],
        ['--bot <id|me>', 'Bot ID, prefix, name, or "me" ($TON618_BOT_ID): PRs of the bot\'s crew threads and issues'],
        ['--thread <id|me>', 'Thread ID, prefix, or "me"'],
        ['--refresh', 'Bypass cached PR metadata and refresh from GitHub'],
      ],
    },
    {
      title: 'Creating pull requests (create)',
      options: [
        ['--title <title>', 'Pull request title (required)'],
        ['--body <text>', 'Pull request body description'],
        ['--base <ref>', 'Target base branch'],
        ['--stack-on <prNumber|branch>', 'Stack on an existing PR number (uses its head branch) or branch name'],
        ['--draft', 'Create the pull request as a draft'],
        ['--ready', 'Create the pull request ready for review'],
        ['--issue <code|id>', 'Link PR to issue and set status to in_review (default: $TON618_ISSUE_CODE)'],
      ],
    },
    {
      title: 'Restacking stacked diffs (restack)',
      options: [
        ['--base <ref>', 'Restack all open stacks rooted at this base branch'],
        ['--push', 'Push rebased branches using git push --force-with-lease'],
        ['--dry-run', 'Print the exact rebase plan without modifying git state'],
      ],
    },
  ],
  exampleGroups: [
    {
      title: 'Viewing PRs & stacks',
      examples: [
        ['ton prs list', 'List PRs for the active bot, thread, or project.'],
        ['ton prs list --bot me', "Inside a bot: your crew's PRs (the same as plain `ton prs list` there)."],
        ['ton prs stack --project ton618', 'Display stacked PR chains bottom-up with checks and URLs.'],
      ],
    },
    {
      title: 'Creating & restacking stacked PRs',
      examples: [
        ['ton prs create --title "Part 2: API handlers" --stack-on 42 --draft --issue TON-12', 'Open a draft PR stacked on PR #42 and link TON-12 (moving it to in_review).'],
        ['ton prs restack --dry-run', 'Preview the bottom-up rebase plan for the current branch stack.'],
        ['ton prs restack --base main --push', 'Rebase all open stacks targeting main and force-push with lease.'],
      ],
    },
  ],
  options: [],
  notes: [
    'Alias: "pr" (e.g. `ton pr ls`, `ton pr stack`, `ton pr restack --dry-run`).',
    '`prs create` runs `git push -u origin HEAD` when needed and calls `gh pr create` in the current working directory.',
    'When `--issue <code|id>` or $TON618_ISSUE_CODE is set on `prs create`, the new PR is automatically linked and the issue transitions to `in_review`.',
  ],
};

export const PRS_COMMANDS: HelpCommand[] = [
  { name: 'prs list', description: 'List pull requests with stack position, checks, and diff', options: [] },
  { name: 'prs stack', description: 'Show stacked PR chains ordered bottom-up', options: [] },
  { name: 'prs create', description: 'Push and open a PR (with optional --stack-on and --issue)', options: [] },
  { name: 'prs restack', description: 'Rebase stacked PR branches bottom-up onto their parent', options: [] },
];
