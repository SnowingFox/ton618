import type { HelpCommand } from './types';

export const DEVICES_GROUP_COMMAND: HelpCommand = {
  name: 'devices',
  description:
    'Devices (the web app\'s Devices page): cloud machines that sleep when idle (wake, sleep, keep awake, checkpoints) and paired always-on devices (pairing, revoke)',
  usageText:
    'ton devices <list|show|wake|sleep|keep-awake|cancel-keep-awake|create|checkpoint|restore|delete|events|sizes|config|setup-key|pairings|approve|reject|revoke|rm> [...args] [options]',
  subcommands: [
    ['devices list [--machines|--paired] [--project <id>]', 'Cloud machines (status, sleep countdown, threads) and paired devices (online, access, platform)'],
    ['devices show <id|name>', 'A cloud machine (leases, instance, checkpoints, metrics) or a paired device (node, platform, last seen)'],
    ['devices wake <id> [--wait]', 'Wake a sleeping cloud machine; --wait blocks until it is ready'],
    ['devices sleep <id>', 'Checkpoint and stop a cloud machine now instead of waiting for the idle timeout'],
    ['devices keep-awake <id> [--hours 1-4]', 'Hold a cloud machine awake with a manual lease'],
    ['devices cancel-keep-awake <id>', 'Release the manual keep-awake lease'],
    ['devices create [--name] [--project] [--size] [--provider] [--no-start]', 'Create a cloud machine (provisions in the background)'],
    ['devices checkpoint <id>', 'Capture a portable checkpoint (repos, unpushed work, sessions)'],
    ['devices restore <id> <checkpointId>', 'Restore a checkpoint onto a fresh instance'],
    ['devices delete <id> [--yes]', 'Delete a cloud machine, its disk and snapshots'],
    ['devices events <id> [--limit <n>]', 'Lifecycle and telemetry events for one cloud machine'],
    ['devices sizes', 'Machine sizes with vCPU, memory, disk, $/h, machine-min/min and plan locks'],
    ['devices config', 'Machine providers, lifecycle policy, and the default provider'],
    ['devices setup-key [--shared] [--pool]', 'Install line + `ton618-daemon pair --key …` for a headless computer (single use, 15 min)'],
    ['devices pairings', 'Pending pairing requests with their codes'],
    ['devices approve <code|pairingId> [--name] [--shared]', 'Approve the device showing <code>'],
    ['devices reject <code|pairingId>', 'Reject a pairing request'],
    ['devices revoke <nodeId> [--yes]', 'Revoke a paired device and disconnect it'],
    ['devices rm <id|name> [--yes]', 'Delete a cloud machine or revoke a paired device, whichever the id names'],
  ],
  optionGroups: [
    {
      title: 'Listing',
      options: [
        ['--machines', 'Only cloud machines (list)'],
        ['--paired', 'Only paired devices (list)'],
        ['--project <id>', 'Cloud machines of a project (list, create)'],
      ],
    },
    {
      title: 'Cloud machine lifecycle',
      options: [
        ['--name <name>', 'Machine name (create) or device name (approve)'],
        ['--size <id>', 'Size ID from `ton devices sizes` (create)'],
        ['--provider <id>', 'docker | cloudflare | aws (create; default from config)'],
        ['--no-start', 'Create without starting (create)'],
        ['--wait', 'Block until ready or failed (wake)'],
        ['--wait-timeout <sec>', 'Max wait in seconds (wake --wait, default 600)'],
        ['--hours <n>', 'Keep-awake hours, 1-4 (keep-awake, default 4)'],
        ['--limit <n>', 'Max events (events, default 50)'],
      ],
    },
    {
      title: 'Pairing',
      options: [
        ['--shared', 'Share with the workspace instead of personal (approve)'],
        ['-y, --yes', 'Skip the delete/revoke prompt; required with --ai or without a TTY'],
      ],
    },
  ],
  options: [],
  exampleGroups: [
    {
      title: 'Everyday lifecycle',
      examples: [
        ['ton devices list', 'Cloud machines and paired devices: which are awake, asleep, online, and when machines sleep.'],
        ['ton devices wake 3f2a --wait', 'Wake a cloud machine by id prefix and wait until it is ready.'],
        ['ton devices keep-awake 3f2a --hours 2', 'Stop it from idling to sleep for two hours.'],
        ['ton devices create --name api --project ton618 --size medium', 'Create a medium cloud machine for a project.'],
        ['ton devices delete 3f2a --yes --ai', 'Delete without a prompt (scripts and agents).'],
      ],
    },
    {
      title: 'Pairing a devbox',
      examples: [
        ['ton618-daemon pair --server http://host:8618', 'On the device: prints a pairing code.'],
        ['ton devices approve K7QX-2M9P --name gpu-box --shared', 'Approve it here by code.'],
        ['ton devices revoke gpu-box --yes', 'Revoke by node id, name, or hostname.'],
      ],
    },
  ],
  notes: [
    'Alias: "device". `ton machines` (aliases "machine", "m") is the same command; its `list` and `show` cover cloud machines only.',
    'Ids accept a unique prefix or the name; paired devices also match their hostname.',
    'Cloud machine statuses: starting, active (a run holds it), idle (sleeps after the idle timeout), saving, sleeping, hibernated, reclaimed, waking, error.',
    'Cloud machines sleep on their own when idle; agents wake them automatically when a turn starts. Paired devices are always on: no sleep, wake, keep-awake or billing.',
    'Errors: machine_asleep (409) → wake it; out_of_credits (402) → `ton billing account`.',
  ],
};

/** `ton help machines`: the alias, pointing at `ton devices`. */
export const MACHINES_GROUP_COMMAND: HelpCommand = {
  ...DEVICES_GROUP_COMMAND,
  name: 'machines',
  description:
    'Alias of `ton devices` (cloud machines and paired devices). `ton machines` and `ton machines list` list cloud machines only.',
  usageText:
    'ton machines <list|create|show|wake|sleep|keep-awake|cancel-keep-awake|checkpoint|restore|delete|events|sizes|config> [...args] [options]',
  subcommands: [
    ['machines list [--project <id>]', 'List cloud machines: status, size, provider, generation, sleep countdown, threads'],
    ['machines show <id>', 'Cloud machine detail: leases, instance, checkpoints, latest metrics'],
    ['machines wake <id> [--wait]', 'Wake a sleeping machine; --wait blocks until it is ready'],
    ['machines sizes', 'Sizes with vCPU, memory, disk, $/h, machine-min/min and plan locks'],
  ],
  notes: [
    'Aliases: "machine", "m". Prefer `ton devices`; every `ton devices` subcommand works here too.',
  ],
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
  { name: 'devices list', description: 'Cloud machines and paired devices with their state', options: [] },
  { name: 'devices wake', description: 'Wake a cloud machine (--wait until ready)', options: [] },
  { name: 'devices keep-awake', description: 'Hold a cloud machine awake (1-4 hours)', options: [] },
  { name: 'devices pairings', description: 'Pending device pairings', options: [] },
  { name: 'env show', description: "Show a project's machine environment", options: [] },
];
