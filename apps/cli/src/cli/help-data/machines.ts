import type { HelpCommand } from './types';

export const MACHINES_GROUP_COMMAND: HelpCommand = {
  name: 'machines',
  description:
    'Cloud sandboxes: one per cloud thread (list, show with lifecycle and checkpoint, wake); sizes and lifecycle policy',
  usageText: 'ton machines <list|show|wake|events|sizes|config> [...args] [options]',
  subcommands: [
    ['machines list [--project <id>]', 'List sandboxes: thread, status, size, provider, sleep countdown, last checkpoint'],
    ['machines show <id>', 'Detail: thread, instance, current checkpoint and history, metrics, lifecycle events'],
    ['machines wake <id> [--wait]', "Start a thread's sleeping sandbox; --wait blocks until it is ready"],
    ['machines events <id> [--limit <n>]', 'Lifecycle and telemetry events for one sandbox'],
    ['machines sizes', 'Sizes with vCPU, memory, disk, $/h, machine-min/min and plan locks'],
    ['machines config', 'Providers, lifecycle policy, and the default provider'],
  ],
  options: [
    ['--project <id>', 'Project ID or name (list filter)'],
    ['--wait', 'Block until ready or failed (wake)'],
    ['--wait-timeout <sec>', 'Max wait in seconds (wake --wait, default 600)'],
    ['--limit <n>', 'Max events (events, default 50)'],
  ],
  exampleGroups: [
    {
      title: 'Everyday',
      examples: [
        ['ton threads create --cloud --project ton618 --message "Fix the flaky test"', 'Start a cloud thread: it gets its own sandbox.'],
        ['ton machines list', 'See which sandboxes are active, idle, or asleep and when they sleep.'],
        ['ton machines show 3f2a', 'Lifecycle timeline and the checkpoint of one sandbox.'],
        ['ton machines wake 3f2a --wait', 'Wake by id prefix and wait until it is ready.'],
      ],
    },
  ],
  notes: [
    'Aliases: "machine", "m". Ids accept a unique prefix or the sandbox name.',
    'Every cloud thread runs on its own sandbox, created with the thread; archiving or deleting the thread deletes it (its checkpoint is kept until it expires).',
    'Statuses: starting, active (a run holds it), idle (sleeps after the idle timeout), saving, sleeping, hibernated, reclaimed (disk deleted), waking, error.',
    'Sandboxes sleep on their own when idle and wake when a turn starts.',
    'Errors: machine_asleep (409) → wake it; out_of_credits (402) → `ton billing account`.',
  ],
};

export const DEVICES_GROUP_COMMAND: HelpCommand = {
  name: 'devices',
  description: 'Paired devices and pool nodes (always-on devboxes): list, approve or reject pairings, revoke',
  usageText: 'ton devices <list|pairings|approve|reject|revoke> [...args] [options]',
  subcommands: [
    ['devices list', 'Paired devices with online state, access, and platform'],
    ['devices pairings', 'Pending pairing requests with their codes'],
    ['devices approve <code|pairingId> [--name] [--shared]', 'Approve the device showing <code>'],
    ['devices reject <code|pairingId>', 'Reject a pairing request'],
    ['devices revoke <nodeId> [--yes]', 'Revoke a device and disconnect it'],
  ],
  options: [
    ['--name <name>', 'Device name (approve; default: the requested name)'],
    ['--shared', 'Share with the workspace instead of personal (approve)'],
    ['-y, --yes', 'Skip the revoke prompt; required with --ai or without a TTY'],
  ],
  exampleGroups: [
    {
      title: 'Pairing a devbox',
      examples: [
        ['ton618-daemon pair --server http://host:8618', 'On the device: prints a pairing code.'],
        ['ton devices approve K7QX-2M9P --name gpu-box --shared', 'Approve it here by code.'],
        ['ton devices revoke gpu-box --yes', 'Revoke by node id, name, or hostname.'],
      ],
    },
  ],
  notes: ['Alias: "device". Devices are always on: no sleep, no lifecycle, no billing.'],
};

export const ENV_GROUP_COMMAND: HelpCommand = {
  name: 'env',
  description: "A project's machine environment (.ton618/setup.json): show, edit, version, sync, and prebuild",
  usageText:
    'ton env <show|edit|export|versions|rollback|sync|prebuild|prebuilds|prebuild-log> [...args] [--project <id|name>]',
  subcommands: [
    ['env show', 'Repositories, scripts, startup tasks, commands, prebuild state'],
    ['env edit --file <setup.json> [--note]', 'Validate and save a new version'],
    ['env export [--out <file>]', 'Print or write the current spec in setup.json format'],
    ['env versions', 'Version history (* = current)'],
    ['env rollback <version>', 'Make an older version current again (as a new version)'],
    ['env sync', 'Re-read .ton618/setup.json from the repo default branch'],
    ['env prebuild [--test] [--wait]', 'Start a prebuild (test builds never become current)'],
    ['env prebuilds', 'List prebuilds'],
    ['env prebuild-log <id>', 'Print a prebuild log'],
  ],
  options: [
    ['--project <id>', 'Project ID or name (default: $TON618_PROJECT_ID or the only project)'],
    ['--file <path>', 'setup.json to upload (edit)'],
    ['--note <text>', 'Version note (edit)'],
    ['--out <path>', 'Write the spec to a file (export)'],
    ['--test', 'Non-activating test build (prebuild)'],
    ['--wait', 'Block until the prebuild finishes (prebuild)'],
    ['--wait-timeout <sec>', 'Max wait in seconds (prebuild --wait, default 3600)'],
  ],
  exampleGroups: [
    {
      title: 'Editing the environment',
      examples: [
        ['ton env export --out .ton618/setup.json', 'Write the current spec into the repo.'],
        ['ton env edit --file .ton618/setup.json --note "add redis"', 'Upload an edited spec as a new version.'],
        ['ton env prebuild --test --wait', 'Try a build without making it current.'],
      ],
    },
  ],
  notes: [
    'Aliases: "environment", "environments".',
    'setup.json needs "format_version": 1 and a "repositories" array; edit validates before uploading.',
  ],
};

export const MACHINES_COMMANDS: HelpCommand[] = [
  { name: 'machines list', description: 'List cloud sandboxes (one per cloud thread) and their sleep state', options: [] },
  { name: 'machines wake', description: "Wake a thread's sandbox (--wait until ready)", options: [] },
  { name: 'machines sizes', description: 'Machine sizes, prices, and plan locks', options: [] },
  { name: 'devices', description: 'Paired devices and pending pairings', options: [] },
  { name: 'env show', description: "Show a project's machine environment", options: [] },
];
