import type { HelpCommand } from './types';

export const TARGETS_GROUP_COMMAND: HelpCommand = {
  name: 'targets',
  description: 'Inspect execution targets (local, SSH host, Docker), git status, files, and branches',
  usageText: 'ton targets <list|probe|git|files|dirs|branches|discover|docker> [...args] [options]',
  subcommands: [
    ['targets list', 'List configured execution targets with health & installed harnesses'],
    ['targets probe <id>', 'Probe target health and installed agent CLIs'],
    ['targets git <id> [--cwd <path>]', 'Show git branch, ahead/behind, and dirty files on a target'],
    ['targets files <id> [--cwd <path>] [-q <q>]', 'List files on a target'],
    ['targets dirs <id> [-q <q>] [--limit <n>]', 'Browse directories on a target'],
    ['targets branches <id> [--cwd <path>]', 'List git branches on a target'],
    ['targets discover docker [--node <id>]', 'Discover Docker containers on a node (SSH hosts: `ton devices add-ssh`)'],
    ['targets docker <id> <start|stop|restart>', 'Control a Docker container target'],
  ],
  options: [
    ['--cwd <path>', 'Target working directory (git, files, branches)'],
    ['-q, --query <text>', 'Search filter (files, dirs)'],
    ['--limit <n>', 'Max entries (dirs)'],
    ['--node <id>', 'Host node ID (discover)'],
    ['--diff', 'Include patch diffs in `targets git`'],
  ],
  exampleGroups: [
    {
      title: 'Inspecting targets & repos',
      examples: [
        ['ton targets list', 'List local, SSH, and Docker execution targets.'],
        ['ton targets probe local-target', 'Re-probe health and installed CLIs on local-target.'],
        ['ton targets git local-target --cwd /path/to/repo', 'Inspect git branch and dirty file summary.'],
        ['ton targets discover docker', 'Discover Docker containers on this computer.'],
      ],
    },
  ],
  notes: ['Aliases: "target", "tgt". Target IDs also match by target name.'],
};

export const PROJECTS_GROUP_COMMAND: HelpCommand = {
  name: 'projects',
  description: 'List and manage registered Ton618 projects',
  usageText: 'ton projects <list|create|update|delete|folders> [...args] [options]',
  subcommands: [
    ['projects list', 'List workspace projects'],
    ['projects create --name <name> --cwd <path> [--personal | --workspace] [options]', 'Register a new project: for you alone (default) or for the workspace'],
    ['projects create --name <name> --folder <a> --folder <b> [options]', 'One project with several folders (first = primary, max 10)'],
    ['projects update <id> [options]', 'Update project defaults or instructions'],
    ['projects update <id> --repo-url <url|none>', 'Set, change or remove the Git address (checked before it is saved)'],
    ['projects delete <id> [--yes] [--save-sandbox]', 'Delete a project. Only a person can, in the web or the desktop app. --save-sandbox: save a cloud sandbox that several threads share first'],
    ['projects folders list <project>', "A project's folders and where each is on your machines"],
    ['projects folders add <project> <path...> [--target <id>]', 'Add existing folders (up to 10 per project)'],
    ['projects folders remove <project> <folder>', 'Remove an extra folder (files stay)'],
    ['projects folders set-primary <project> <folder>', 'Make a folder the primary (thread working directory)'],
  ],
  options: [
    ['--name <name>', 'Project name'],
    ['--target <id>', 'Execution target ID or name (default: local-target)'],
    ['--cwd <path>', 'Repository path on target'],
    ['--folder <path>', 'A project folder, repeatable (up to 10); the first is the primary'],
    ['--repo-url <url>', 'Git address the cloud clones; on update "none" removes it'],
    ['--personal', 'Only you can open the new project (default). Workspace admins see its name, source, device and last use'],
    ['--workspace', 'Everyone in the workspace sees the new project'],
    ['--clone', 'Clone --repo-url if directory does not exist'],
    ['--branch <name>', 'Default branch'],
    ['--harness <id>', 'Default harness'],
    ['--model <key>', 'Default model key'],
    ['--description <text>', 'Project description'],
    ['-y, --yes', 'Skip delete confirmation'],
  ],
  exampleGroups: [
    {
      title: 'Managing projects',
      examples: [
        ['ton projects list', 'List all workspace projects with target and default harness.'],
        ['ton projects create --name ton618 --cwd /path/to/repo', 'Register a local repository as a personal project.'],
        ['ton projects create --name api --repo-url https://github.com/acme/api.git --workspace', 'A project that everyone in the workspace sees.'],
        ['ton projects create --name stack --folder ~/dev/web --folder ~/dev/api', 'One project with two folders; threads start in web.'],
        ['ton projects folders add stack ~/dev/docs', 'Add another folder to the project.'],
        ['ton projects folders set-primary stack api', 'Threads start in api from now on.'],
      ],
    },
  ],
  notes: ['Aliases: "project", "proj".'],
};

export const INFRA_COMMANDS: HelpCommand[] = [
  { name: 'targets list', description: 'List execution targets and probed harnesses', options: [] },
  { name: 'targets git', description: 'Inspect git status and diff on a target', options: [] },
  { name: 'projects list', description: 'List workspace projects', options: [] },
  { name: 'nodes', description: 'List connected host and daemon nodes', options: [] },
  { name: 'gateway', description: 'Check daemon-relayed Magpie gateway status', options: [] },
];
