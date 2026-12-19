import type { HelpCommand } from './types';

export const GITHUB_APP_GROUP_COMMAND: HelpCommand = {
  name: 'github-app',
  description: 'The galaxia GitHub App: sign-in with GitHub and repo access for cloud agents',
  usageText: 'galaxia github-app <create|show|delete> [options]',
  subcommands: [
    ['github-app create [--org <org>] [--name <name>] [--base-url <url>]', 'Register the app through GitHub\'s manifest flow (opens the browser; you click "Create GitHub App")'],
    ['github-app show [--refresh]', 'The app, its owner, install link, and installations'],
    ['github-app delete [--yes]', 'Remove the app from galaxia (delete it on GitHub too)'],
  ],
  options: [
    ['--org <org>', 'Create under an organization (default: your account)'],
    ['--name <name>', 'App name (default galaxia-<random>)'],
    ['--base-url <url>', 'Browser URL of galaxia (default http://localhost:5178)'],
    ['--timeout <minutes>', 'How long create waits for the registration (default 15)'],
    ['--no-open', 'Print the page path instead of opening a browser'],
    ['--refresh', 'Re-list installations from GitHub (show)'],
    ['-y, --yes', 'Skip the delete prompt; required with --ai or without a TTY'],
  ],
  exampleGroups: [
    {
      title: 'Set up GitHub once',
      examples: [
        ['galaxia github-app create', 'Confirm on GitHub; the callback on http://localhost:5178 finishes the setup.'],
        ['galaxia auth login', 'Sign in with GitHub (links your account; pushes are attributed to you).'],
        ['galaxia github installations', 'Accounts and repositories the app can reach.'],
      ],
    },
  ],
  notes: [
    'Secrets (private key, client secret) stay on the server, encrypted; they are never printed.',
    'Webhooks are off locally (no public URL); installations are re-listed on demand.',
  ],
};

export const AUTH_GROUP_COMMAND: HelpCommand = {
  name: 'auth',
  description: 'Sign in with GitHub',
  usageText: 'galaxia auth <login|logout|status> [options]',
  subcommands: [
    ['auth login', 'Open the GitHub sign-in in the browser and wait for it'],
    ['auth status', 'Who you are, with your GitHub login'],
    ['auth logout', 'End this client\'s session'],
  ],
  options: [
    ['--base-url <url>', 'Browser URL of galaxia (default http://localhost:5178)'],
    ['--no-open', 'Print the URL instead of opening a browser'],
  ],
  notes: ['Access: GALAXIA_GITHUB_ALLOWED (logins, org:<name>); empty lets only the first user in, as owner.'],
};

export const GITHUB_GROUP_COMMAND: HelpCommand = {
  name: 'github',
  description: 'Installations of the galaxia GitHub App',
  usageText: 'galaxia github installations [--refresh]',
  subcommands: [['github installations', 'Accounts and repositories the app can reach']],
  options: [['--refresh', 'Re-list installations from GitHub']],
};

export const LOGIN_HELP_COMMAND: HelpCommand = {
  name: 'login',
  description: 'Sign in to a Galaxia server via browser and save CLI credentials',
  usageText: 'galaxia login [--server <url>] [--no-open] [--timeout <sec>]',
  options: [
    ['--server <url>', 'Target Galaxia server URL (default: $GALAXIA_API_URL, config, or https://ton618.ai-skills.sh)'],
    ['--no-open', 'Print the sign-in URL instead of opening a browser'],
    ['--timeout <sec>', 'How long to wait for browser approval (default 300)'],
  ],
  notes: [
    'Saves { apiUrl, token, workspaceId, user } to ~/.galaxia/config.json with mode 0600.',
    'Run `galaxia logout` to revoke the session and clear the saved CLI token.',
  ],
};

export const LOGOUT_HELP_COMMAND: HelpCommand = {
  name: 'logout',
  description: 'Revoke the current CLI session and clear saved credentials',
  usageText: 'galaxia logout [--server <url>]',
  options: [
    ['--server <url>', 'Target Galaxia server URL to revoke the session on'],
  ],
};

export const GITHUB_COMMANDS: HelpCommand[] = [
  { name: 'login', description: 'Sign in to a Galaxia server via browser (galaxia login / galaxia logout)', options: [] },
  { name: 'logout', description: 'Revoke CLI session and clear saved credentials', options: [] },
  { name: 'github-app', description: 'The galaxia GitHub App (create, show, delete)', options: [] },
  { name: 'auth', description: 'Sign in with GitHub (login, logout, status)', options: [] },
  { name: 'github', description: 'GitHub App installations', options: [] },
];
