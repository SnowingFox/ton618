import type { HelpCommand } from './types';

export const ISSUES_GROUP_COMMAND: HelpCommand = {
  name: 'issues',
  description:
    'Track native issues, sub-issues, thread/PR links, comments, and GitHub imports',
  usageText:
    'ton issues <list|show|create|update|delete|link|unlink|comment|import-github> [...args] [options]',
  subcommands: [
    ['issues list [options]', 'List issues filtered by project, bot, status, parent, thread, or query'],
    ['issues show <code|id>', 'Show issue details, description, sub-issues, linked threads/PRs, and comments'],
    ['issues create --title "..." [options]', 'Create a new issue or sub-issue (defaults project/bot from env)'],
    ['issues update <code|id> [options]', 'Update title, description, status, priority, parent, assignee, or labels'],
    ['issues delete <code|id>', 'Delete an issue'],
    ['issues link <code|id> [options]', 'Link a thread (--thread) or pull request (--pr / --repo + --pr-number)'],
    ['issues unlink <code|id> <linkId>', 'Remove a thread or PR link from an issue'],
    ['issues comment <code|id> "<body...>"', 'Post a comment on an issue'],
    ['issues import-github --project <id> [options]', 'Import GitHub issues from a project repository'],
  ],
  optionGroups: [
    {
      title: 'Filtering (list)',
      options: [
        ['--project <id>', 'Project ID, slug, or name'],
        ['--captain <id|me>', 'Bot ID, prefix, name, or "me"'],
        ['--status <status>', 'todo | in_progress | in_review | done | cancelled | open'],
        ['--parent <code|id>', 'Filter to direct sub-issues of this parent'],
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
        ['--status <status>', 'todo | in_progress | in_review | done | cancelled'],
        ['--priority <priority>', 'none | low | medium | high | urgent'],
        ['--parent <code|id|none>', 'Parent issue code or ID ("none" clears on update)'],
        ['--assign <threadId|none>', 'Assign thread ID/prefix/"me" ("none" clears on update)'],
        ['--labels <a,b>', 'Comma-separated labels ("none" clears on update)'],
      ],
    },
    {
      title: 'Linking & GitHub import',
      options: [
        ['--thread <id|me>', 'Thread to link (link)'],
        ['--pr <url>', 'GitHub PR URL to link (link)'],
        ['--repo <owner/repo>', 'Repository owner/repo for PR link (link)'],
        ['--pr-number <n>', 'PR number for PR link (link)'],
        ['--state <open|closed|all>', 'GitHub issue state filter (import-github)'],
        ['--numbers <1,2,3>', 'Comma-separated GitHub issue numbers to import (import-github)'],
      ],
    },
  ],
  exampleGroups: [
    {
      title: 'Tracking & organizing work',
      examples: [
        ['ton issues list --status open --root', 'List open root issues.'],
        ['ton issues create --title "Add OAuth PKCE" --priority high --labels auth,backend', 'Create an issue (uses $TON618_PROJECT_ID and $TON618_BOT_ID by default).'],
        ['ton issues create --title "Write token tests" --parent TON-12', 'Create a sub-issue under TON-12.'],
        ['ton issues show TON-12', 'Inspect description, sub-issues, linked threads/PRs, and comments.'],
        ['ton issues update TON-12 --status in_progress --assign me', 'Mark TON-12 in progress and assign it to the current thread.'],
      ],
    },
    {
      title: 'Links, comments & GitHub import',
      examples: [
        ['ton issues link TON-12 --pr https://github.com/org/repo/pull/42', 'Link a pull request to TON-12.'],
        ['ton issues comment TON-12 "Auth flow verified on staging"', 'Post a progress comment.'],
        ['ton issues import-github --project ton618 --state open --numbers 14,15', 'Import selected open GitHub issues.'],
      ],
    },
  ],
  options: [],
  notes: [
    'Aliases: "issue", "iss" (e.g. `ton iss ls`, `ton issue show TON-12`).',
    'Issues accept their short code (e.g. `TON-12`), full UUID, or unique short ID prefix.',
    '`issues create` defaults `--project` from $TON618_PROJECT_ID and `--captain` from $TON618_BOT_ID / $TON618_CAPTAIN_ID when omitted.',
  ],
};

export const ISSUES_COMMANDS: HelpCommand[] = [
  { name: 'issues list', description: 'List issues with status/project/bot/parent filters', options: [] },
  { name: 'issues show', description: 'Inspect an issue, its sub-issues, links, and comments', options: [] },
  { name: 'issues create', description: 'Create a new issue or sub-issue', options: [] },
  { name: 'issues update', description: 'Update issue status, priority, parent, or assignee', options: [] },
  { name: 'issues link', description: 'Link a thread or pull request to an issue', options: [] },
  { name: 'issues comment', description: 'Post a comment on an issue', options: [] },
  { name: 'issues import-github', description: 'Import GitHub issues into a project', options: [] },
];
