import type { RelatedThreads } from '@galaxia/core/protocol';
import type { CAC, Command } from 'cac';
import { findHelpGroup } from './help';
import { getCliVersion } from './help-data/root';
import type { HelpCommand } from './help-data/types';

export const AGENT_CONTEXT_SCHEMA_VERSION = 1;

export type AgentContextFlag = {
  /** Raw flag as registered, e.g. `-m, --message <text>`. */
  flag: string;
  /** Spellings that parse, e.g. `["-m", "--message"]`. */
  names: string[];
  takesValue: boolean;
  negated?: boolean;
  description: string;
};

export type AgentContextArgument = {
  name: string;
  required: boolean;
  variadic: boolean;
};

export type AgentContextSubcommand = {
  /** Full command path, e.g. `connectors reply`. */
  command: string;
  name: string;
  usage: string;
  description: string;
};

export type AgentContextCommand = {
  command: string;
  aliases: string[];
  description: string;
  usage: string;
  arguments: AgentContextArgument[];
  flags: AgentContextFlag[];
  subcommands: AgentContextSubcommand[];
  examples: { command: string; description: string }[];
  notes: string[];
};

export type AgentContextSchema = {
  schemaVersion: number;
  cli: 'galaxia';
  version: string;
  usage: string;
  /** One-line "Your setup" summary, present when run inside a bot ($GALAXIA_BOT_ID). */
  setup?: string;
  /**
   * Inside a thread ($GALAXIA_THREAD_ID): the threads that matter to it (captain, fellow crew,
   * same/parent/child issues, same branch), running first. Best effort; absent on error.
   */
  related?: AgentContextRelated;
  globalFlags: AgentContextFlag[];
  commandCount: number;
  commands: AgentContextCommand[];
};

export type AgentContextRelated = {
  hint: string;
  thread: string;
  threads: Array<{
    code: string;
    title: string;
    status: string;
    relations: string[];
    nowDoing?: string;
  }>;
  truncated?: boolean;
};

export const RELATED_HINT =
  'Before duplicating work or touching the same files, check peers: `galaxia threads related`, then `galaxia threads peek <code>`; message one with `galaxia threads tell <code> "..."`.';

/** The compact `related` section of `galaxia agent-context` built from the related-threads API. */
export const toAgentContextRelated = (related: RelatedThreads): AgentContextRelated => ({
  hint: RELATED_HINT,
  thread: related.code || related.threadId,
  threads: related.items.map((t) => ({
    code: t.code || t.threadId,
    title: t.title,
    status: t.needsYou ? `needs_you:${t.status}` : t.status,
    relations: t.relations,
    ...(t.nowDoing ? { nowDoing: t.nowDoing } : {}),
  })),
  ...(related.truncated ? { truncated: true } : {}),
});

/** `-m, --message <text>` -> `["-m", "--message"]`. */
const flagSpellings = (rawName: string): string[] =>
  rawName
    .replace(/[<[].*$/, '')
    .split(/[\s,]+/)
    .map((s) => s.trim())
    .filter((s) => s.startsWith('-'));

const toFlag = (
  option: Command['options'][number],
  fallbackDescription?: string
): AgentContextFlag => ({
  flag: option.rawName,
  names: flagSpellings(option.rawName),
  takesValue: /[<[]/.test(option.rawName),
  ...(option.negated ? { negated: true } : {}),
  description: option.description || fallbackDescription || '',
});

/** Parse a help-data subcommand usage (`captains crew [captainId]`) into its name (`crew`). */
const subcommandName = (group: string, usage: string): string => {
  const tokens = usage.trim().split(/\s+/);
  const start = tokens[0] === group ? 1 : 0;
  const name: string[] = [];
  for (const token of tokens.slice(start)) {
    if (/^[<[\-"']/.test(token)) break;
    name.push(token);
  }
  return name.join(' ');
};

const helpOptionDescriptions = (help?: HelpCommand): Map<string, string> => {
  const out = new Map<string, string>();
  const rows = [
    ...(help?.options ?? []),
    ...(help?.optionGroups ?? []).flatMap((g) => g.options),
  ];
  for (const [raw, description] of rows) {
    for (const m of raw.matchAll(/--?([A-Za-z0-9][\w-]*)/g)) {
      const name = m[1]?.replace(/^no-/, '');
      if (name && !out.has(name)) out.set(name, description);
    }
  }
  return out;
};

const describeCommand = (command: Command): AgentContextCommand => {
  const help = findHelpGroup(command.name);
  const optionDescriptions = helpOptionDescriptions(help);
  // One help entry can cover several commands (`bots` and `bot`): keep only the rows that belong
  // to this command, i.e. rows whose usage starts with this command or with none of its siblings.
  const ownNames = new Set([command.name, ...command.aliasNames]);
  const siblingNames = new Set(
    (help?.subcommands ?? [])
      .map(([usage]) => usage.trim().split(/\s+/)[0] ?? '')
      .filter((first) => first !== '' && !ownNames.has(first) && findHelpGroup(first) === help)
  );
  const subcommands = (help?.subcommands ?? [])
    .filter(([usage]) => !siblingNames.has(usage.trim().split(/\s+/)[0] ?? ''))
    .map(([usage, description]) => {
      const name = subcommandName(command.name, usage);
      return {
        command: name ? `${command.name} ${name}` : command.name,
        name,
        usage: `galaxia ${usage.trim()}`,
        description,
      };
    })
    .filter((s) => s.name !== '');

  return {
    command: command.name,
    aliases: [...command.aliasNames],
    description: help?.description || command.description,
    usage: help?.usageText || command.usageText || `galaxia ${command.rawName}`,
    arguments: command.args.map((a) => ({
      name: a.value,
      required: a.required,
      variadic: a.variadic,
    })),
    flags: command.options.map((o) => {
      const long = flagSpellings(o.rawName).at(-1)?.replace(/^-+(no-)?/, '') ?? '';
      return toFlag(o, optionDescriptions.get(long));
    }),
    subcommands,
    examples: (help?.exampleGroups ?? []).flatMap((g) =>
      g.examples.map(([cmd, description]) => ({ command: cmd, description }))
    ),
    notes: help?.notes ?? [],
  };
};

/**
 * One line telling a bot who and where it is, from the env galaxia exports into its shell:
 * `$GALAXIA_BOT_ID`, `$GALAXIA_PROJECT_ID` and, on a cloud machine, `$GALAXIA_MACHINE_ID`.
 * Undefined outside a bot.
 */
export const agentSetupLine = (
  env: Record<string, string | undefined>
): string | undefined => {
  const botId = env.GALAXIA_BOT_ID?.trim();
  if (!botId) return undefined;
  const projectId = env.GALAXIA_PROJECT_ID?.trim();
  const machineId = env.GALAXIA_MACHINE_ID?.trim();
  const where = machineId ? `, on cloud machine ${machineId}` : '';
  if (!projectId) {
    return `Your setup: bot ${botId}, no project set${where}. Work only in the project your owner names; never infer it from what is on disk. Details: \`galaxia bots show\`.`;
  }
  return `Your setup: bot ${botId}, project ${projectId}${where}. Work only in this project unless your owner names another; never infer it from what is on disk. Crew you start (\`galaxia threads create --crew\`) default to this project. Details: \`galaxia bots show\`.`;
};

/**
 * Build the machine-readable schema of every registered `galaxia` command: cac supplies the
 * commands, aliases, arguments and flags that actually parse; help-data adds subcommands,
 * long descriptions, examples and notes. With `env` from inside a bot it also carries a
 * one-line `setup` summary.
 */
export const buildAgentContext = (
  cli: CAC,
  env: Record<string, string | undefined> = {},
  related?: RelatedThreads
): AgentContextSchema => {
  const commands = cli.commands
    .filter((c) => c.name !== '' && !c.isGlobalCommand)
    .map(describeCommand)
    .sort((a, b) => a.command.localeCompare(b.command));
  const setup = agentSetupLine(env);
  return {
    schemaVersion: AGENT_CONTEXT_SCHEMA_VERSION,
    cli: 'galaxia',
    version: getCliVersion(),
    usage: 'galaxia <command> [...args] [flags]',
    ...(setup ? { setup } : {}),
    ...(related ? { related: toAgentContextRelated(related) } : {}),
    globalFlags: cli.globalCommand.options
      // `--tree` is a hidden flag (kept off help output too).
      .filter((o) => !o.rawName.includes('--tree'))
      .map((o) => toFlag(o)),
    commandCount: commands.length,
    commands,
  };
};
