import type { HelpCommand } from './types';

export const DEVICES_GROUP_COMMAND: HelpCommand = {
  name: 'devices',
  description:
    'Devices (the web app\'s Devices page): paired always-on computers (pairing, revoke) and SSH hosts (add with a key). Cloud sandboxes are `ton cloud`. The legacy cloud machine commands (wake, sleep, keep awake, checkpoints) remain for operators and admins',
  usageText:
    'ton devices <list|show|wake|sleep|keep-awake|cancel-keep-awake|create|checkpoint|restore|delete|events|sizes|config|setup-key|add-ssh|ssh-key|pairings|approve|reject|revoke|rm> [...args] [options]',
  subcommands: [
    ['devices list [--paired]', 'Paired computers and SSH hosts (Online, Offline, Needs a key). Cloud sandboxes: `ton cloud list`'],
    ['devices show <id|name>', 'A paired device (node, platform, last seen) or SSH host; operators: also a cloud machine'],
    ['devices setup-key [--shared]', 'Install line + `ton618-daemon pair --key …` for a headless computer (single use, 15 min)'],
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
        ['--size <id>', 'Size ID from `ton devices sizes` (create)'],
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
        ['ton devices list', 'Paired computers and SSH hosts: which are online. Cloud sandboxes: `ton cloud list`.'],
        ['ton devices list --machines', 'Operators and admins: legacy cloud machines.'],
        ['ton devices wake 3f2a --wait', 'Operators and admins: wake a cloud machine and wait until it is ready.'],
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
    {
      title: 'SSH hosts',
      examples: [
        ['ton devices add-ssh --host gpu.example.com --user dev --key ~/.ssh/gpu_ed25519', 'Test with the key, trust the host key shown, add the host.'],
        ['ton devices ssh-key cn-devbox --key ./cn_ed25519 --yes', 'Give a "Needs a key" host its key (scripts: --yes trusts the host key shown).'],
      ],
    },
  ],
  notes: [
    'Alias: "device". `ton machines` (aliases "machine", "m") is the same command for operators and admins; its `list` and `show` cover cloud machines only.',
    'Threads that run in the cloud use disposable cloud sandboxes, not devices: see `ton cloud`.',
    'Ids accept a unique prefix or the name; paired devices also match their hostname.',
    'Cloud machine statuses: starting, active (a run holds it), idle (sleeps after the idle timeout), saving, sleeping, hibernated, reclaimed, waking, error.',
    'Cloud machines (operators and admins) sleep on their own when idle. Paired devices are always on: no sleep, wake, keep-awake or billing.',
    'SSH hosts connect from the server with their own key only: the CLI reads the key file you name and sends it once; it never reads ~/.ssh/config or uses an ssh-agent. The key is stored encrypted and never shown again; the host key is pinned when you add the host.',
    'Errors: machine_asleep (409) → wake it; out_of_credits (402) → `ton billing account`.',
  ],
};

/** `ton help machines`: the alias, pointing at `ton devices`. */
export const MACHINES_GROUP_COMMAND: HelpCommand = {
  ...DEVICES_GROUP_COMMAND,
  name: 'machines',
  description:
    'Operators and admins: alias of `ton devices` for legacy cloud machines. `ton machines` and `ton machines list` list cloud machines only. Cloud sandboxes are `ton cloud`.',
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
  description: "A project's environment for Cloud sandboxes: show, edit, version, sync, and prebuild",
  usageText:
    'ton env <show|edit|export|versions|rollback|sync|prebuild|prebuilds|prebuild-log> [...args] [--project <id|name>]',
  subcommands: [
    ['env show', 'Repositories, scripts, startup tasks, commands, prebuild state'],
    ['env edit --file <file> [--note]', 'Validate and save a new version'],
    ['env export [--out <file>]', 'Print or write the whole environment as JSON, for env edit'],
    ['env versions', 'Version history (* = current)'],
    ['env rollback <version>', 'Make an older version current again (as a new version)'],
    ['env sync', 'Re-read .ton618/setup.json from the repo default branch'],
    ['env prebuild [--test] [--wait]', 'Start a prebuild (test builds never become current)'],
    ['env prebuilds', 'List prebuilds'],
    ['env prebuild-log <id>', 'Print a prebuild log'],
  ],
  options: [
    ['--project <id>', 'Project ID or name (default: $TON618_PROJECT_ID or the only project)'],
    ['--file <path>', 'Environment file to upload, from env export (edit)'],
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
        ['ton env export --out environment.json', 'Write the whole environment to a file.'],
        ['ton env edit --file environment.json --note "add redis"', 'Upload an edited spec as a new version.'],
        ['ton env prebuild --test --wait', 'Try a build without making it current.'],
      ],
    },
  ],
  notes: [
    'Aliases: "environment", "environments".',
    'The file needs "format_version": 1 and a "repositories" array; edit validates before uploading. A repository\'s own .ton618/setup.json is another format: only scripts, timeouts, startup tasks and commands.',
  ],
};

export const MACHINES_COMMANDS: HelpCommand[] = [
  { name: 'devices list', description: 'Paired computers and SSH hosts with their state', options: [] },
  { name: 'devices pairings', description: 'Pending device pairings', options: [] },
  { name: 'env show', description: "Show a project's machine environment", options: [] },
];
