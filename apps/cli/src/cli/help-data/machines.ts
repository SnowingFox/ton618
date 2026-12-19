import type { HelpCommand } from './types';

export const DEVICES_GROUP_COMMAND: HelpCommand = {
  name: 'devices',
  description:
    'Devices (the web app\'s Devices page): paired always-on computers (pairing, revoke) and SSH hosts (add with a key). Cloud sandboxes are `galaxia cloud`. The legacy cloud machine commands (wake, sleep, keep awake, checkpoints) remain for operators and admins',
  usageText:
    'galaxia devices <list|show|wake|sleep|keep-awake|cancel-keep-awake|create|checkpoint|restore|delete|events|sizes|config|setup-key|add-ssh|ssh-key|pairings|approve|reject|revoke|rm> [...args] [options]',
  subcommands: [
    ['devices list [--paired]', 'Paired computers and SSH hosts (Online, Offline, Needs a key). Cloud sandboxes: `galaxia cloud list`'],
    ['devices show <id|name>', 'A paired device (node, platform, last seen) or SSH host; operators: also a cloud machine'],
    ['devices setup-key [--shared]', 'Install line + `galaxia-daemon pair --key …` for a headless computer (single use, 15 min)'],
    ['devices add-ssh --host <h> --user <u> --key <file> [--port 22] [--name] [--shared] [--yes]', 'Add an SSH host with its private key: tests the connection, shows the host key to trust, stores the key encrypted'],
    ['devices ssh-key <device> --key <file> [--yes]', 'Add or replace the key of an SSH host (a "Needs a key" row)'],
    ['devices pairings', 'Pending pairing requests with their codes'],
    ['devices approve <code|pairingId> [--name] [--shared]', 'Approve the device showing <code>'],
    ['devices reject <code|pairingId>', 'Reject a pairing request'],
    ['devices revoke <nodeId> [--yes]', 'Revoke a paired device and disconnect it'],
    ['devices rm <id|name> [--yes]', 'Revoke a paired device or remove an SSH host (operators: also delete a cloud machine)'],
    ['devices list --machines [--project <id>]', 'Operators and admins: legacy cloud machines (status, sleep countdown, threads)'],
    ['devices wake <id> [--wait]', 'Operators and admins: wake a sleeping cloud machine; --wait blocks until it is ready'],
    ['devices sleep <id>', 'Operators and admins: checkpoint and stop a cloud machine now'],
    ['devices keep-awake <id> [--hours 1-4]', 'Operators and admins: hold a cloud machine awake with a manual lease'],
    ['devices cancel-keep-awake <id>', 'Operators and admins: release the manual keep-awake lease'],
    ['devices create [--name] [--project] [--size] [--provider] [--no-start]', 'Operators and admins: create a cloud machine'],
    ['devices checkpoint <id>', 'Operators and admins: capture a portable checkpoint (repos, unpushed work, sessions)'],
    ['devices restore <id> <checkpointId>', 'Operators and admins: restore a checkpoint onto a fresh instance'],
    ['devices delete <id> [--yes]', 'Operators and admins: delete a cloud machine, its disk and snapshots'],
    ['devices events <id> [--limit <n>]', 'Operators and admins: lifecycle and telemetry events for one cloud machine'],
    ['devices sizes', 'Operators and admins: machine sizes with vCPU, memory, disk, $/h and plan locks'],
    ['devices config', 'Operators and admins: machine providers, lifecycle policy, and the default provider'],
  ],
  optionGroups: [
    {
      title: 'Listing',
      options: [
        ['--paired', 'Only paired devices (list; the default now)'],
        ['--machines', 'Operators and admins: legacy cloud machines (list)'],
        ['--project <id>', 'Operators and admins: cloud machines of a project (list, create)'],
      ],
    },
    {
      title: 'Cloud machines (operators and admins)',
      options: [
        ['--name <name>', 'Machine name (create) or device name (approve)'],
        ['--size <id>', 'Size ID from `galaxia devices sizes` (create)'],
        ['--provider <id>', 'cloudflare | aws (create; default from config)'],
        ['--no-start', 'Create without starting (create)'],
        ['--wait', 'Block until ready or failed (wake)'],
        ['--wait-timeout <sec>', 'Max wait in seconds (wake --wait, default 600)'],
        ['--hours <n>', 'Keep-awake hours, 1-4 (keep-awake, default 4)'],
        ['--limit <n>', 'Max events (events, default 50)'],
      ],
    },
    {
      title: 'Pairing and SSH hosts',
      options: [
        ['--shared', 'Share with the workspace instead of personal (approve, add-ssh)'],
        ['--host <host>', 'SSH host name or IP (add-ssh)'],
        ['--port <port>', 'SSH port (add-ssh, default 22)'],
        ['--user <user>', 'SSH login (add-ssh)'],
        ['--key <file>', 'Private key file, sent once and stored encrypted (add-ssh, ssh-key)'],
        ['--passphrase <passphrase>', 'Passphrase of an encrypted key, used once (add-ssh, ssh-key)'],
        ['--cwd <path>', 'Default folder on the SSH host (add-ssh)'],
        ['-y, --yes', 'Skip the delete/revoke and host key prompts; required with --ai or without a TTY'],
      ],
    },
  ],
  options: [],
  exampleGroups: [
    {
      title: 'Everyday',
      examples: [
        ['galaxia devices list', 'Paired computers and SSH hosts: which are online. Cloud sandboxes: `galaxia cloud list`.'],
        ['galaxia devices list --machines', 'Operators and admins: legacy cloud machines.'],
        ['galaxia devices wake 3f2a --wait', 'Operators and admins: wake a cloud machine and wait until it is ready.'],
      ],
    },
    {
      title: 'Pairing a devbox',
      examples: [
        ['galaxia-daemon pair --server http://host:8618', 'On the device: prints a pairing code.'],
        ['galaxia devices approve K7QX-2M9P --name gpu-box --shared', 'Approve it here by code.'],
        ['galaxia devices revoke gpu-box --yes', 'Revoke by node id, name, or hostname.'],
      ],
    },
    {
      title: 'SSH hosts',
      examples: [
        ['galaxia devices add-ssh --host gpu.example.com --user dev --key ~/.ssh/gpu_ed25519', 'Test with the key, trust the host key shown, add the host.'],
        ['galaxia devices ssh-key cn-devbox --key ./cn_ed25519 --yes', 'Give a "Needs a key" host its key (scripts: --yes trusts the host key shown).'],
      ],
    },
  ],
  notes: [
    'Alias: "device". `galaxia machines` (aliases "machine", "m") is the same command for operators and admins; its `list` and `show` cover cloud machines only.',
    'Threads that run in the cloud use disposable cloud sandboxes, not devices: see `galaxia cloud`.',
    'Ids accept a unique prefix or the name; paired devices also match their hostname.',
    'Cloud machine statuses: starting, active (a run holds it), idle (sleeps after the idle timeout), saving, sleeping, hibernated, reclaimed, waking, error.',
    'Cloud machines (operators and admins) sleep on their own when idle. Paired devices are always on: no sleep, wake, keep-awake or billing.',
    'SSH hosts connect from the server with their own key only: the CLI reads the key file you name and sends it once; it never reads ~/.ssh/config or uses an ssh-agent. The key is stored encrypted and never shown again; the host key is pinned when you add the host.',
    'Errors: machine_asleep (409) → wake it; out_of_credits (402) → `galaxia billing account`.',
  ],
};

/** `galaxia help machines`: the alias, pointing at `galaxia devices`. */
export const MACHINES_GROUP_COMMAND: HelpCommand = {
  ...DEVICES_GROUP_COMMAND,
  name: 'machines',
  description:
    'Operators and admins: alias of `galaxia devices` for legacy cloud machines. `galaxia machines` and `galaxia machines list` list cloud machines only. Cloud sandboxes are `galaxia cloud`.',
  usageText:
    'galaxia machines <list|create|show|wake|sleep|keep-awake|cancel-keep-awake|checkpoint|restore|delete|events|sizes|config> [...args] [options]',
  subcommands: [
    ['machines list [--project <id>]', 'List cloud machines: status, size, provider, generation, sleep countdown, threads'],
    ['machines show <id>', 'Cloud machine detail: leases, instance, checkpoints, latest metrics'],
    ['machines wake <id> [--wait]', 'Wake a sleeping machine; --wait blocks until it is ready'],
    ['machines sizes', 'Sizes with vCPU, memory, disk, $/h, machine-min/min and plan locks'],
  ],
  notes: [
    'Aliases: "machine", "m". Prefer `galaxia devices`; every `galaxia devices` subcommand works here too.',
  ],
};

export const ENV_GROUP_COMMAND: HelpCommand = {
  name: 'env',
  description: "A project's machine environment (.galaxia/setup.json): show, edit, version, sync, and prebuild",
  usageText:
    'galaxia env <show|edit|export|versions|rollback|sync|prebuild|prebuilds|prebuild-log> [...args] [--project <id|name>]',
  subcommands: [
    ['env show', 'Repositories, scripts, startup tasks, commands, prebuild state'],
    ['env edit --file <setup.json> [--note]', 'Validate and save a new version'],
    ['env export [--out <file>]', 'Print or write the current spec in setup.json format'],
    ['env versions', 'Version history (* = current)'],
    ['env rollback <version>', 'Make an older version current again (as a new version)'],
    ['env sync', 'Re-read .galaxia/setup.json from the repo default branch'],
    ['env prebuild [--test] [--wait]', 'Start a prebuild (test builds never become current)'],
    ['env prebuilds', 'List prebuilds'],
    ['env prebuild-log <id>', 'Print a prebuild log'],
  ],
  options: [
    ['--project <id>', 'Project ID or name (default: $GALAXIA_PROJECT_ID or the only project)'],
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
        ['galaxia env export --out .galaxia/setup.json', 'Write the current spec into the repo.'],
        ['galaxia env edit --file .galaxia/setup.json --note "add redis"', 'Upload an edited spec as a new version.'],
        ['galaxia env prebuild --test --wait', 'Try a build without making it current.'],
      ],
    },
  ],
  notes: [
    'Aliases: "environment", "environments".',
    'setup.json needs "format_version": 1 and a "repositories" array; edit validates before uploading.',
  ],
};

export const MACHINES_COMMANDS: HelpCommand[] = [
  { name: 'devices list', description: 'Paired computers and SSH hosts with their state', options: [] },
  { name: 'devices pairings', description: 'Pending device pairings', options: [] },
  { name: 'env show', description: "Show a project's machine environment", options: [] },
];
