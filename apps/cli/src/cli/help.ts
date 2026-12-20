import type { CAC, Command } from 'cac';
import pc from 'picocolors';
import { renderLogo } from '../ui/banner';
import { ADMIN_COMMANDS, ADMIN_GROUP_COMMAND } from './help-data/admin';
import {
  API_KEYS_COMMANDS,
  API_KEYS_GROUP_COMMAND,
  WHOAMI_HELP_COMMAND,
} from './help-data/api-keys';
import { BILLING_COMMANDS, BILLING_GROUP_COMMAND } from './help-data/billing';
import { CAPTAINS_COMMANDS, CAPTAINS_GROUP_COMMAND } from './help-data/captains';
import { CLOUD_COMMANDS, CLOUD_GROUP_COMMAND } from './help-data/cloud';
import { PREVIEW_COMMANDS, PREVIEW_GROUP_COMMAND } from './help-data/preview';
import { GRANTS_COMMANDS, GRANTS_GROUP_COMMAND } from './help-data/grants';
import {
  AUTH_GROUP_COMMAND,
  GITHUB_APP_GROUP_COMMAND,
  GITHUB_COMMANDS,
  GITHUB_GROUP_COMMAND,
  LOGIN_HELP_COMMAND,
  LOGOUT_HELP_COMMAND,
} from './help-data/github';
import {
  DEVICES_GROUP_COMMAND,
  ENV_GROUP_COMMAND,
  MACHINES_COMMANDS,
  MACHINES_GROUP_COMMAND,
} from './help-data/machines';
import { BROWSER_COMMANDS, BROWSER_GROUP_COMMAND } from './help-data/browser';
import {
  AGENT_CONTEXT_COMMANDS,
  AGENT_CONTEXT_HELP_COMMAND,
  CONNECTORS_COMMANDS,
  CONNECTORS_GROUP_COMMAND,
} from './help-data/connectors';
import { MODELS_HELP_COMMAND, TELEMETRY_COMMANDS } from './help-data/models';
import { DETAILED_HELP, getCliVersion, TAGLINE } from './help-data/root';
import {
  FLEET_HELP_COMMAND,
  OVERVIEW_COMMANDS,
  STATUS_HELP_COMMAND,
} from './help-data/status';
import {
  INFRA_COMMANDS,
  PROJECTS_GROUP_COMMAND,
  TARGETS_GROUP_COMMAND,
} from './help-data/targets';
import {
  JOBS_HELP_COMMAND,
  TASKS_COMMANDS,
  TASKS_GROUP_COMMAND,
} from './help-data/tasks';
import { ISSUES_COMMANDS, ISSUES_GROUP_COMMAND } from './help-data/issues';
import { FLOWS_COMMANDS, FLOWS_GROUP_COMMAND } from './help-data/flows';
import { DRIVE_COMMANDS, DRIVE_GROUP_COMMAND } from './help-data/drive';
import { MEMORY_COMMANDS, MEMORY_GROUP_COMMAND } from './help-data/memory';
import { AUTOMATIONS_COMMANDS, AUTOMATIONS_GROUP_COMMAND, WAKE_GROUP_COMMAND } from './help-data/automations';
import { OUTCOMES_COMMANDS, OUTCOMES_GROUP_COMMAND } from './help-data/outcomes';
import { PRS_COMMANDS, PRS_GROUP_COMMAND } from './help-data/prs';
import { THREADS_COMMANDS, THREADS_GROUP_COMMAND } from './help-data/threads';
import type { HelpCommand } from './help-data/types';
import {
  WORKTREE_COMMANDS,
  WORKTREE_GROUP_COMMAND,
} from './help-data/worktree';

const INDENT = '  ';

/**
 * Install Ton618's custom bordered help renderer and global flags on a cac instance.
 * Mirrors ai-pkgs' help architecture: command registration stays in `commands/*`,
 * while the CLI shell owns the visual contract for `--help`, `help`, and `--tree`.
 */
export const setupHelpOverride = (cli: CAC): void => {
  cli.option(
    '--api-url <url>',
    'Ton618 server base URL (default: $TON618_API_URL or http://127.0.0.1:8618)'
  );
  cli.option('--token <token>', 'Bearer auth token (default: $TON618_TOKEN)');
  cli.option(
    '--captain <id>',
    'Active bot ID for crew operations (default: $TON618_CAPTAIN_ID / $TON618_BOT_ID)'
  );
  cli.option('--json', 'Print machine-readable JSON output');
  cli.option('--ai', 'Run in strict non-interactive mode for bots/AI automation');
  cli.option('--timeout <sec>', 'HTTP request timeout in seconds');
  cli.option('-h, --help', 'Display this message');
  cli.option('-v, --version', 'Display version number');
  cli.option('-t, --tree', 'Print the full command tree (hidden)');
};

/** Render root help or a specific command/group's detailed help block. */
export const renderHelp = (cli: CAC, cmd?: string): string => {
  if (cmd !== undefined && cmd.trim() !== '') {
    const match = findCommand(cli, cmd.trim());
    if (match) {
      return renderCommandHelp(cli, match);
    }
  }
  return renderRootHelp(cli);
};

/** Render all visible commands as a compact tree (behind `--tree`). */
export const renderTree = (cli: CAC): string => {
  const visible = visibleCommands(cli);
  const lines = boxHeader('ton');

  for (let index = 0; index < visible.length; index += 1) {
    const command = visible[index];
    if (!command) continue;
    const branch = index === visible.length - 1 ? '└──' : '├──';
    lines.push(
      `${pc.gray('│')}  ${pc.gray(branch)} ${pc.cyan(
        command.name.padEnd(18)
      )} ${command.description}`
    );
  }

  lines.push(pc.gray('└'));
  return `${lines.join('\n')}\n`;
};

const renderRootHelp = (cli: CAC): string => {
  const visible = visibleCommands(cli);
  const commandWidth = Math.max(10, ...visible.map((cmd) => cmd.name.length));
  const globalFlags = visibleGlobalFlags(cli);
  const lines = [pc.gray('┌')];

  for (const line of renderLogo().split('\n')) {
    lines.push(`${pc.gray('│')}  ${line}`);
  }
  lines.push(`${pc.gray('│')}  ${pc.dim(TAGLINE)}`);
  lines.push(`${pc.gray('│')}  ${pc.dim(`v${getCliVersion()}`)}`);
  lines.push(pc.gray('│'));
  lines.push(`${pc.gray('│')}  ${pc.bold('Usage:')}`);
  lines.push(
    `${pc.gray('│')}  ${INDENT}${pc.magenta('ton')} <command> [...args]`
  );
  lines.push(pc.gray('│'));
  lines.push(`${pc.gray('│')}  ${pc.bold('Commands:')}`);
  for (const command of visible) {
    lines.push(
      `${pc.gray('│')}  ${INDENT}${pc.cyan(
        command.name.padEnd(commandWidth)
      )}  ${command.description}`
    );
  }

  if (globalFlags.length > 0) {
    lines.push(pc.gray('│'));
    lines.push(`${pc.gray('│')}  ${pc.bold('Global flags:')}`);
    lines.push(...renderFlagRows(globalFlags));
  }

  lines.push(pc.gray('│'));
  lines.push(`${pc.gray('│')}  ${pc.bold('Detailed help:')}`);
  lines.push(...renderCommandRows(DETAILED_HELP));
  lines.push(pc.gray('│'));
  lines.push(
    `${pc.gray('│')}  ${pc.dim("Run 'ton help <command>' or 'ton <command> -h' for details.")}`
  );
  lines.push(pc.gray('└'));
  return `${lines.join('\n')}\n`;
};

const renderCommandHelp = (cli: CAC, command: HelpCommand): string => {
  const lines = boxHeader(`ton ${command.name}`);
  for (const line of command.description.split('\n')) {
    lines.push(`${pc.gray('│')}  ${line}`);
  }

  if (command.usageText) {
    lines.push(pc.gray('│'));
    lines.push(`${pc.gray('│')}  ${pc.bold('Usage:')}  ${command.usageText}`);
  }

  if (command.subcommands && command.subcommands.length > 0) {
    const commandWidth = Math.max(
      26,
      ...command.subcommands.map(([usage]) => usage.length)
    );
    lines.push(pc.gray('│'));
    lines.push(`${pc.gray('│')}  ${pc.bold('Commands:')}`);
    for (const [usage, description] of command.subcommands) {
      lines.push(
        `${pc.gray('│')}  ${INDENT}${pc.cyan(
          usage.padEnd(commandWidth)
        )}  ${description}`
      );
    }
  }

  if (command.options.length > 0) {
    lines.push(pc.gray('│'));
    lines.push(`${pc.gray('│')}  ${pc.bold('Flags:')}`);
    lines.push(...renderFlagRows(command.options));
  }

  if (command.optionGroups && command.optionGroups.length > 0) {
    lines.push(pc.gray('│'));
    lines.push(`${pc.gray('│')}  ${pc.bold('Flags:')}`);
    for (const group of command.optionGroups) {
      lines.push(`${pc.gray('│')}  ${INDENT}${pc.bold(group.title)}`);
      lines.push(...renderFlagRows(group.options, INDENT.length * 2));
    }
  }

  if (command.exampleGroups && command.exampleGroups.length > 0) {
    lines.push(pc.gray('│'));
    lines.push(`${pc.gray('│')}  ${pc.bold('Examples:')}`);
    for (const group of command.exampleGroups) {
      lines.push(`${pc.gray('│')}  ${INDENT}${pc.bold(group.title)}`);
      for (const [example, description] of group.examples) {
        lines.push(`${pc.gray('│')}  ${INDENT}${INDENT}${pc.dim(example)}`);
        lines.push(
          `${pc.gray('│')}  ${INDENT}${INDENT}${INDENT}${description}`
        );
      }
    }
  }

  if (command.notes && command.notes.length > 0) {
    lines.push(pc.gray('│'));
    lines.push(`${pc.gray('│')}  ${pc.bold('Notes:')}`);
    for (const note of command.notes) {
      lines.push(`${pc.gray('│')}  ${INDENT}${pc.dim(note)}`);
    }
  }

  const globalFlags = visibleGlobalFlags(cli);
  if (globalFlags.length > 0) {
    lines.push(pc.gray('│'));
    lines.push(`${pc.gray('│')}  ${pc.bold('Global flags:')}`);
    lines.push(...renderFlagRows(globalFlags));
  }

  lines.push(pc.gray('└'));
  return `${lines.join('\n')}\n`;
};

const boxHeader = (title: string): string[] => [
  `${pc.gray('┌')}  ${pc.cyan(pc.bold(title))}`,
  pc.gray('│'),
];

const renderFlagRows = (
  flags: [rawName: string, description: string][],
  extraIndent = 0
): string[] => {
  const flagWidth = Math.max(20, ...flags.map(([rawName]) => rawName.length));
  const indent = INDENT.repeat(1 + extraIndent / INDENT.length);
  return flags.map(
    ([rawName, description]) =>
      `${pc.gray('│')}  ${indent}${pc.dim(
        rawName.padEnd(flagWidth)
      )}  ${description}`
  );
};

const renderCommandRows = (
  rows: [command: string, description: string][]
): string[] => {
  const commandWidth = Math.max(20, ...rows.map(([command]) => command.length));
  return rows.map(
    ([command, description]) =>
      `${pc.gray('│')}  ${INDENT}${pc.cyan(
        command.padEnd(commandWidth)
      )}  ${description}`
  );
};

const visibleGlobalFlags = (
  cli: CAC
): [rawName: string, description: string][] =>
  cli.globalCommand.options
    .filter((option) => !option.names.includes('tree'))
    .map((option) => [option.rawName, option.description ?? '']);

const visibleCommands = (_cli: CAC): HelpCommand[] => [
  ...OVERVIEW_COMMANDS,
  ...THREADS_COMMANDS,
  ...WORKTREE_COMMANDS,
  ...ISSUES_COMMANDS,
  ...FLOWS_COMMANDS,
  ...DRIVE_COMMANDS,
  ...MEMORY_COMMANDS,
  ...AUTOMATIONS_COMMANDS,
  ...OUTCOMES_COMMANDS,
  ...PRS_COMMANDS,
  ...CAPTAINS_COMMANDS,
  ...CONNECTORS_COMMANDS,
  ...AGENT_CONTEXT_COMMANDS,
  ...TASKS_COMMANDS,
  ...INFRA_COMMANDS,
  ...MACHINES_COMMANDS,
  ...CLOUD_COMMANDS,
  ...PREVIEW_COMMANDS,
  ...BILLING_COMMANDS,
  ...API_KEYS_COMMANDS,
  ...GRANTS_COMMANDS,
  ...GITHUB_COMMANDS,
  ...ADMIN_COMMANDS,
  ...BROWSER_COMMANDS,
  ...TELEMETRY_COMMANDS,
];

const GROUP_LOOKUP: Record<string, HelpCommand> = {
  status: STATUS_HELP_COMMAND,
  health: STATUS_HELP_COMMAND,
  fleet: FLEET_HELP_COMMAND,
  threads: THREADS_GROUP_COMMAND,
  thread: THREADS_GROUP_COMMAND,
  th: THREADS_GROUP_COMMAND,
  worktree: WORKTREE_GROUP_COMMAND,
  worktrees: WORKTREE_GROUP_COMMAND,
  wt: WORKTREE_GROUP_COMMAND,
  issues: ISSUES_GROUP_COMMAND,
  issue: ISSUES_GROUP_COMMAND,
  iss: ISSUES_GROUP_COMMAND,
  flows: FLOWS_GROUP_COMMAND,
  flow: FLOWS_GROUP_COMMAND,
  fl: FLOWS_GROUP_COMMAND,
  drive: DRIVE_GROUP_COMMAND,
  drv: DRIVE_GROUP_COMMAND,
  memory: MEMORY_GROUP_COMMAND,
  mem: MEMORY_GROUP_COMMAND,
  automations: AUTOMATIONS_GROUP_COMMAND,
  automation: AUTOMATIONS_GROUP_COMMAND,
  auto: AUTOMATIONS_GROUP_COMMAND,
  wake: WAKE_GROUP_COMMAND,
  outcomes: OUTCOMES_GROUP_COMMAND,
  outcome: OUTCOMES_GROUP_COMMAND,
  oc: OUTCOMES_GROUP_COMMAND,
  prs: PRS_GROUP_COMMAND,
  pr: PRS_GROUP_COMMAND,
  bots: CAPTAINS_GROUP_COMMAND,
  bot: CAPTAINS_GROUP_COMMAND,
  captains: CAPTAINS_GROUP_COMMAND,
  captain: CAPTAINS_GROUP_COMMAND,
  cap: CAPTAINS_GROUP_COMMAND,
  tasks: TASKS_GROUP_COMMAND,
  task: TASKS_GROUP_COMMAND,
  jobs: JOBS_HELP_COMMAND,
  job: JOBS_HELP_COMMAND,
  targets: TARGETS_GROUP_COMMAND,
  target: TARGETS_GROUP_COMMAND,
  tgt: TARGETS_GROUP_COMMAND,
  projects: PROJECTS_GROUP_COMMAND,
  project: PROJECTS_GROUP_COMMAND,
  proj: PROJECTS_GROUP_COMMAND,
  models: MODELS_HELP_COMMAND,
  model: MODELS_HELP_COMMAND,
  providers: MODELS_HELP_COMMAND,
  provider: MODELS_HELP_COMMAND,
  quotas: MODELS_HELP_COMMAND,
  quota: MODELS_HELP_COMMAND,
  usage: MODELS_HELP_COMMAND,
  mcp: MODELS_HELP_COMMAND,
  machines: MACHINES_GROUP_COMMAND,
  machine: MACHINES_GROUP_COMMAND,
  m: MACHINES_GROUP_COMMAND,
  devices: DEVICES_GROUP_COMMAND,
  device: DEVICES_GROUP_COMMAND,
  cloud: CLOUD_GROUP_COMMAND,
  sandbox: CLOUD_GROUP_COMMAND,
  sandboxes: CLOUD_GROUP_COMMAND,
  preview: PREVIEW_GROUP_COMMAND,
  previews: PREVIEW_GROUP_COMMAND,
  env: ENV_GROUP_COMMAND,
  environment: ENV_GROUP_COMMAND,
  environments: ENV_GROUP_COMMAND,
  billing: BILLING_GROUP_COMMAND,
  'api-keys': API_KEYS_GROUP_COMMAND,
  'api-key': API_KEYS_GROUP_COMMAND,
  keys: API_KEYS_GROUP_COMMAND,
  whoami: WHOAMI_HELP_COMMAND,
  grants: GRANTS_GROUP_COMMAND,
  grant: GRANTS_GROUP_COMMAND,
  'github-app': GITHUB_APP_GROUP_COMMAND,
  auth: AUTH_GROUP_COMMAND,
  login: LOGIN_HELP_COMMAND,
  logout: LOGOUT_HELP_COMMAND,
  github: GITHUB_GROUP_COMMAND,
  admin: ADMIN_GROUP_COMMAND,
  connectors: CONNECTORS_GROUP_COMMAND,
  connector: CONNECTORS_GROUP_COMMAND,
  conn: CONNECTORS_GROUP_COMMAND,
  'agent-context': AGENT_CONTEXT_HELP_COMMAND,
  browser: BROWSER_GROUP_COMMAND,
  br: BROWSER_GROUP_COMMAND,
};

/** Detailed help-data for a command or alias name (used by `ton agent-context`). */
export const findHelpGroup = (name: string): HelpCommand | undefined =>
  GROUP_LOOKUP[name.toLowerCase()];

const findCommand = (cli: CAC, name: string): HelpCommand | undefined => {
  const normalized = name.toLowerCase();
  const groupHit = GROUP_LOOKUP[normalized];
  if (groupHit) {
    return groupHit;
  }

  // Support `ton help threads show` -> fall back to `threads` group help.
  const firstToken = normalized.split(/\s+/)[0];
  if (firstToken && GROUP_LOOKUP[firstToken]) {
    return GROUP_LOOKUP[firstToken];
  }

  const command = cli.commands.find(
    (c) => c.name === normalized || c.aliasNames.includes(normalized)
  );
  if (command) {
    return toHelpCommand(command);
  }

  return visibleCommands(cli).find((c) => c.name === normalized);
};

const toHelpCommand = (command: Command): HelpCommand => ({
  name: command.name,
  description: command.description,
  usageText: command.usageText,
  options: command.options.map((option) => [
    option.rawName,
    option.description ?? '',
  ]),
});
