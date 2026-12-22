import type { HelpCommand } from './types';

/** The first thing `ton help issues` and `ton agent-context` say about issues. */
export const ISSUES_TRACKER_NOTE =
  'Issues are your native ton618 work tracker (not GitHub Issues). Bots file each piece of work as an issue and assign it to the crew thread doing it.';

const ISSUES_WORKFLOW =
  'Workflow: `ton issues create --title "..."` -> `ton threads create --crew --issue <code> --worktree --message "..."` (assigns it, in_progress) -> when blocked on the owner, use `ton issues ask <code> --question "..." [--option "..."]...` (sets needs_you) -> `ton prs create` (links the PR, in_review) -> `ton issues update <code> --status done`.';

export const ISSUES_GROUP_COMMAND: HelpCommand = {
  name: 'issues',
  description: `${ISSUES_TRACKER_NOTE}\n${ISSUES_WORKFLOW}`,
  usageText:
    'ton issues <list|show|children|events|create|update|status|assign|ask|delete|link|unlink|comment|import-github> [...args] [options]',
  subcommands: [
    ['issues list [options]', "List issues (inside a bot: that bot's issues; --all for every issue)"],
    ['issues show <code|id>', 'Show an issue: status, due date, needs-you ask, sub-issues, links, comments, recent activity'],
    ['issues children <code|id> [--status <s|open>]', 'List the sub-issues of an issue with a done count'],
    ['issues events <code|id> [--filter all|comments|agents]', 'Print the issue activity timeline (status changes, asks, answers, comments, links)'],
    ['issues create --title "..." [--parent <code>] [options]', 'Create a new issue, or a sub-issue with --parent (defaults project/bot from env)'],
    ['issues update <code|id> [options]', 'Update title, description, status, priority, parent, assignee, due date, or labels'],
    ['issues status <code|id> <status>', 'Set the status: needs_you | todo | in_progress | in_review | done | cancelled'],
    ['issues assign <code|id> <TH-n|threadId|me|none>', 'Assign the issue to a thread (also links it), or clear the assignee with none'],
    ['issues ask <code|id> --question "..." [--option "..."]... [--context "..."]', 'Ask the owner a structured question with 1-4 options (or free-text) and set needs_you'],
    ['issues delete <code|id>', 'Delete an issue'],
    ['issues link <code|id> (--thread <TH-n|me> | --pr <url>)', 'Link a thread or pull request (--pr, or --repo + --pr-number)'],
    ['issues unlink <code|id> (<linkId> | --thread <TH-n|me> | --pr <url|#n>)', 'Remove a thread or PR link from an issue'],
    ['issues comment <code|id> "<body...>"', 'Post a comment on an issue'],
    ['issues import-github --project <id> [options]', 'Import GitHub issues from a project repository'],
  ],
  optionGroups: [
    {
      title: 'Filtering (list)',
      options: [
        ['--project <id>', 'Project ID, slug, or name'],
        ['--captain <id|me>', 'Bot ID, prefix, name, or "me"'],
        ['--all', "Every issue, not just the current bot's (the default inside a bot)"],
        ['--status <status>', 'needs_you | todo | in_progress | in_review | done | cancelled | open'],
        ['--assignee <thread|me>', 'Issues assigned to a thread (ID, code like TH-12, or "me")'],
        ['--mentions <thread|me>', 'Issues whose description or comments @mention a thread'],
        ['--parent <code|id>', 'Filter to direct sub-issues of this parent (same as `issues children`)'],
        ['--root', 'Only root issues without a parent'],
        ['--thread <id|me>', 'Filter to issues linked or assigned to a thread'],
        ['-q, --query <text>', 'Search by title or code'],
        ['--limit <n>', 'Max issues to return'],
      ],
    },
    {
      title: 'Creating & updating',
      options: [
        ['--title <title>', 'Issue title (required for create)'],
        ['--description <text>', 'Markdown description'],
        ['--status <status>', 'needs_you | todo | in_progress | in_review | done | cancelled (aliases: needs-you, blocked)'],
        ['--priority <priority>', 'urgent | high | normal | low (medium/none read as normal)'],
        ['--parent <code|id|none>', 'Parent issue code or ID ("none" clears on update)'],
        ['--assign <threadId|me|none>', 'Assign thread ID/prefix/"me" ("none" clears on update)'],
        ['--due <YYYY-MM-DD|RFC3339|none>', 'Due date ("none" clears on update)'],
        ['--labels <a,b>', 'Comma-separated labels ("none" clears on update)'],
      ],
    },
    {
      title: 'Asking the owner (ask)',
      options: [
        ['--question <text>', 'One-sentence question for the owner (required)'],
        ['--option <choice>', 'Selectable option label; repeat up to 4 times (omit for free-text)'],
        ['--context <text>', 'Optional short background or trade-off'],
        ['--for <who>', 'Optional name of who the question is for'],
        ['--confirm', 'Add a single "Done" confirmation option when no --option is passed'],
        ['--no-other', 'Say that you expect one of the options; people can still answer in their own words'],
      ],
    },
    {
      title: 'Activity (events)',
      options: [['--filter <all|comments|agents>', 'Which events to show (default all)']],
    },
    {
      title: 'Linking & GitHub import',
      options: [
        ['--thread <TH-n|id|me>', 'Thread to link or unlink (link, unlink)'],
        ['--pr <url>', 'GitHub PR URL to link (link), or PR URL / #number to unlink (unlink)'],
        ['--repo <owner/repo>', 'Repository owner/repo for PR link (link)'],
        ['--pr-number <n>', 'PR number for PR link (link)'],
        ['--state <open|closed|all>', 'GitHub issue state filter (import-github)'],
        ['--numbers <1,2,3>', 'Comma-separated GitHub issue numbers to import (import-github)'],
      ],
    },
  ],
  exampleGroups: [
    {
      title: 'Bot workflow: one issue per crew thread',
      examples: [
        ['ton issues create --title "Add OAuth PKCE" --priority high --due 2026-12-20', 'File the work as an issue (project and bot come from $TON618_PROJECT_ID / $TON618_BOT_ID).'],
        ['ton threads create --crew --issue TON-12 --worktree --message "Implement TON-12"', 'Start a crew thread for it: links and assigns TON-12 and moves it to in_progress.'],
        ['ton issues ask TON-12 --question "Which OAuth redirect host should prod use?" --option "app.example.com" --option "auth.example.com" --context "Needed before registering callback URLs."', 'Blocked on the owner: ask one plain question with concrete options (sets needs_you).'],
        ['ton issues events TON-12', 'Read what happened: status changes, comments, linked PRs.'],
      ],
    },
    {
      title: 'Tracking & organizing work',
      examples: [
        ['ton issues list --status open --root', "List open root issues (inside a bot, that bot's; add --all for everyone's)."],
        ['ton issues list --assignee me', 'Issues assigned to the current thread.'],
        ['ton issues create --title "Write token tests" --parent TON-12', 'Create a sub-issue under TON-12.'],
        ['ton issues show TON-12', 'Inspect description, sub-issues, links, comments, and recent activity.'],
        ['ton issues update TON-12 --status in_progress --assign me', 'Mark TON-12 in progress and assign it to the current thread.'],
        ['ton issues assign TON-12 TH-31', 'Hand TON-12 to thread TH-31 (assigns and links it).'],
        ['ton issues status TON-12 in_review', 'Move TON-12 to in_review.'],
        ['ton issues children TON-12 --status open', 'Open sub-issues of TON-12.'],
        ['ton issues update TON-12 --due none', 'Clear the due date.'],
      ],
    },
    {
      title: 'Links, comments & GitHub import',
      examples: [
        ['ton issues link TON-12 --pr https://github.com/org/repo/pull/42', 'Link a pull request to TON-12 (`ton prs create` does this for you).'],
        ['ton issues link TON-12 --thread TH-31', 'Link another thread to TON-12 without assigning it.'],
        ['ton issues unlink TON-12 --pr 42', 'Remove the PR #42 link (or pass a link id, or --thread TH-31).'],
        ['ton issues comment TON-12 "Auth flow verified on staging"', 'Post a progress comment.'],
        ['ton issues events TON-12 --filter comments --json', 'Only the comments, as JSON.'],
        ['ton issues import-github --project ton618 --state open --numbers 14,15', 'Import selected open GitHub issues.'],
      ],
    },
  ],
  options: [],
  notes: [
    'When the owner says "issue(s)" they mean these; use GitHub Issues only when they say GitHub.',
    'Status flow: todo -> in_progress -> in_review -> done; needs_you means the owner has to decide, approve, or grant access.',
    'Aliases: "issue", "iss" (e.g. `ton iss ls`, `ton issue show TON-12`).',
    'Issues accept their short code (e.g. `TON-12`), full UUID, or unique short ID prefix. Threads accept their code (`TH-12`), ID/prefix, or "me".',
    '`assign` replaces the assignee and links the thread; `unlink --thread` removes the link but keeps an assignment (`assign <code> none` clears it).',
    'Inside a container or cloud machine the turn token may create, update, assign, link and comment, but not delete issues or remove links.',
    '`issues list` inside a bot defaults to `--captain` = $TON618_BOT_ID; `--all`, `--captain` or `--project` lift that.',
    '`issues create` defaults `--project` from $TON618_PROJECT_ID and `--captain` from $TON618_BOT_ID / $TON618_CAPTAIN_ID when omitted.',
    '`ton prs create` links the new PR to $TON618_ISSUE_CODE (or --issue) and moves that issue to in_review.',
  ],
};

export const ISSUES_COMMANDS: HelpCommand[] = [
  { name: 'issues list', description: 'List your native ton618 issues (not GitHub Issues)', options: [] },
  { name: 'issues show', description: 'Inspect an issue, its sub-issues, links, comments, and activity', options: [] },
  { name: 'issues events', description: 'Print an issue activity timeline', options: [] },
  { name: 'issues create', description: 'Create a new issue or sub-issue', options: [] },
  { name: 'issues update', description: 'Update issue status, priority, due date, parent, or assignee', options: [] },
  { name: 'issues status', description: 'Set an issue status', options: [] },
  { name: 'issues assign', description: 'Assign an issue to a thread (TH-n, id or me)', options: [] },
  { name: 'issues ask', description: 'Ask the owner a structured question with options and set needs_you', options: [] },
  { name: 'issues children', description: 'List the sub-issues of an issue', options: [] },
  { name: 'issues link', description: 'Link a thread or pull request to an issue', options: [] },
  { name: 'issues comment', description: 'Post a comment on an issue', options: [] },
  { name: 'issues import-github', description: 'Import GitHub issues into a project', options: [] },
];
