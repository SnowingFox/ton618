import type { HelpCommand } from './types';

export const PRS_GROUP_COMMAND: HelpCommand = {
  name: 'prs',
  description:
    'Inspect pull requests, view stacked diffs (PR stacks and branch layers), create PRs, restack and land layers',
  usageText: 'ton prs <list|diff|stack|create|restack|land|track> [...args] [options]',
  subcommands: [
    ['prs list [options]', 'List pull requests with state, stack position, checks, branches, and diff'],
    ['prs diff <number|url> [options]', 'Read a pull request without a checkout: its files with +/-, its checks, and the diff'],
    ['prs stack [options]', 'Show stacked PR chains and branch layers bottom-up (parent, ahead/behind, needs restack); with --bot, your crew\'s layers'],
    ['prs create --title "..." [options]', 'Push HEAD and open a PR with your connected GitHub account (no gh login), optionally stack on another PR and link an issue'],
    ['prs restack [options]', 'Rebase stacked layers bottom-up onto their parents, branch chains first, else PR stacks (--dry-run, --push)'],
    ['prs land [<branch>] [options]', 'Merge a finished layer into its parent or batch branch (fast-forward or --squash), then re-parent and restack its children'],
    ['prs track [<branch>] --base <parent>', 'Record a branch as a layer on <parent> (done for you by --base on crew/worktree creation)'],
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
      title: 'Reading a pull request (diff)',
      options: [
        ['--stat', 'Only the files and the checks, no diff'],
        ['--file <path>', 'The whole diff of one file'],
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
        ['--base <ref>', 'Restack every layer (or open PR stack) rooted at this base branch'],
        ['--push', 'Push rebased branches using git push --force-with-lease'],
        ['--dry-run', 'Print the exact rebase plan without modifying git state'],
      ],
    },
    {
      title: 'Landing and tracking layers (land, track)',
      options: [
        ['--into <branch>', 'Branch to land into (default: the layer\'s recorded parent)'],
        ['--squash', 'Land as one squash commit instead of a fast-forward'],
        ['--message <text>', 'Subject of the squash commit'],
        ['--push', 'Push the landed-into branch and force-push restacked children'],
        ['--dry-run', 'Print what would land and which children restack'],
        ['--base <parent>', 'Parent branch to record (track)'],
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
      title: 'Reviewing a pull request',
      examples: [
        ['ton prs diff 42', 'The files, the checks and the diff of PR #42.'],
        ['ton prs diff acme/api#42 --stat', 'Only files and checks, of a repository you name (the address of the PR works too).'],
        ['ton prs diff 42 --file src/server.ts', 'One file in full, when the diff was cut.'],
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
    {
      title: 'Layers inside one batch PR',
      examples: [
        ['git switch -c batch/auth origin/main && git push -u origin batch/auth', 'Create the batch branch the layers will land into.'],
        ["ton threads create --crew --issue TON-21 --worktree --base batch/auth --message '...'", 'Start a crew on a layer of the batch (its parent is recorded).'],
        ["ton threads create --crew --issue TON-22 --worktree --base <TON-21 branch> --message '...'", 'Start a dependent layer right away, on top of the first.'],
        ['ton prs stack --bot me', "See every crew's layer: parent, ahead/behind, needs restack."],
        ['ton prs land ton618/ton-21-auth-api --push', 'Land a finished layer into batch/auth and restack the layers above it.'],
        ["ton prs create --base main --title 'Auth: API + UI'", 'Open the one PR for the batch from the batch branch.'],
      ],
    },
  ],
  options: [],
  notes: [
    'Alias: "pr" (e.g. `ton pr ls`, `ton pr stack`, `ton pr restack --dry-run`).',
    '`prs diff` reads the pull request on the server, with the access of the person the turn works for: no checkout and no gh. An agent can read the repositories of its own project and of its captain\'s and fellow crew\'s projects. A check that is "running" or "queued" has no result yet.',
    '`prs create` runs `git push -u origin HEAD` when needed, then the server opens the PR with the connected account of the person the turn works for. On a shared computer or in the cloud the push uses the same access, for this repository only (`ton git-credential`), and gh there is never used. On their own computer git keeps its own login, and gh steps in when no account is connected. Never ask for `gh auth login`.',
    '`gh pr create` is only a fallback for a repository the App doesn\'t cover, and only on the owner\'s own computer (never in cloud sandboxes, on shared devices, for another member\'s turn or in unattended runs).',
    'When `--issue <code|id>` or $TON618_ISSUE_CODE is set on `prs create`, the new PR is automatically linked and the issue transitions to `in_review`.',
    'Layers are git metadata shared by every worktree of a repository: `branch.<name>.ton-parent` (parent branch), `ton-parent-sha` (fork point) and `ton-landed`. They are recorded by `--base` on `ton threads create --crew --worktree` and `ton worktree create`, by `prs create --stack-on`, and by `prs track`.',
    '`prs restack` rebases each layer in the worktree that has it checked out (a temporary worktree when none does) and replays only the layer\'s own commits. A layer with uncommitted changes is skipped, with everything above it.',
  ],
};

export const PRS_COMMANDS: HelpCommand[] = [
  { name: 'prs list', description: 'List pull requests with stack position, checks, and diff', options: [] },
  { name: 'prs diff', description: 'Read a pull request: files, checks and diff', options: [] },
  { name: 'prs stack', description: 'Show stacked PR chains ordered bottom-up', options: [] },
  { name: 'prs create', description: 'Push and open a PR (with optional --stack-on and --issue)', options: [] },
  { name: 'prs restack', description: 'Rebase stacked layers bottom-up onto their parents', options: [] },
  { name: 'prs land', description: 'Merge a finished layer into its parent or batch branch, then restack its children', options: [] },
  { name: 'prs track', description: 'Record a branch as a stacked layer on a parent branch', options: [] },
];
