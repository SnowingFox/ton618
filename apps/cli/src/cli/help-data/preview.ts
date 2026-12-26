import type { HelpCommand } from './types';

export const PREVIEW_GROUP_COMMAND: HelpCommand = {
  name: 'preview',
  description:
    'Expose static HTML artifacts or live Cloud sandbox HTTP services at `<domain>/sandbox-preview/<id>` with strict opaque-origin CSP isolation and owner-only machine Wake.',
  usageText: 'ton preview <expose|ls|rm> [...args] [options]',
  subcommands: [
    ['preview expose --port <n> [--title "..."]', 'Expose a live HTTP service port inside this Cloud sandbox'],
    ['preview expose --file <path> [--title "..."]', 'Snapshot a local HTML file (<= 20 MiB) so it stays viewable even when the sandbox sleeps'],
    ['preview ls [--thread <id>] [--all]', 'List exposed previews for the current thread'],
    ['preview rm <id>', 'Revoke a preview immediately (returns 404 on /sandbox-preview/<id>)'],
  ],
  optionGroups: [
    {
      title: 'Exposing previews',
      options: [
        ['--port <n>', 'HTTP port inside the Cloud sandbox (80 or 1024-65535; reserved system ports blocked)'],
        ['--file <path>', 'Path to a local .html or .htm file inside the workspace or Drive (max 20 MiB)'],
        ['--title <text>', 'Short human-readable title shown in the transcript card and right-pane tab'],
        ['--visibility <level>', 'Who can open it: workspace (people who can open the thread, the default for --port), link (anyone with the link, the default for --file), or private (only its owner). For a port, only a person can choose link'],
      ],
    },
    {
      title: 'Listing & managing',
      options: [
        ['--thread <id>', 'Thread ID to inspect (defaults to $TON618_THREAD_ID)'],
        ['--all', 'Include revoked previews in `ls` output'],
      ],
    },
  ],
  exampleGroups: [
    {
      title: 'Expose an HTML build or running dev server',
      examples: [
        ['ton preview expose --port 8787 --title "Corner Court"', 'Expose a running HTTP server on port 8787 inside this Cloud sandbox.'],
        ['ton preview expose --file ./dist/index.html --title "Interactive Report"', 'Upload a static HTML snapshot that keeps working after the sandbox sleeps.'],
        ['ton preview ls', 'List active previews for the current thread.'],
        ['ton preview rm <id>', 'Revoke a preview link immediately.'],
      ],
    },
  ],
  options: [],
  notes: [
    '`ton preview expose` is agent-only: the server only accepts active turn tokens (`$TON618_TOKEN`) and pins the preview to the turn thread.',
    'Served at `<domain>/sandbox-preview/<id>` with `Content-Security-Policy: sandbox ...` (no `allow-same-origin`) so untrusted HTML/JS can never access app cookies, localStorage, or `/api/*`.',
    'A port preview is for the people who can open its thread. Its owner, or somebody who can edit the thread, can open it to anyone with the link in the preview\'s ⋯ menu. An agent can\'t.',
    'When a Cloud sandbox sleeps, only the preview owner can click "Wake machine" (consuming Machine minutes); other viewers can view only while awake.',
  ],
};

export const PREVIEW_COMMANDS: HelpCommand[] = [
  { name: 'preview expose', description: 'Expose a Cloud sandbox HTTP port or static HTML snapshot', options: [] },
  { name: 'preview ls', description: 'List exposed previews for the current thread', options: [] },
  { name: 'preview rm', description: 'Revoke an exposed preview immediately', options: [] },
];
