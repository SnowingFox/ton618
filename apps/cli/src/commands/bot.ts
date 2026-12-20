import type { BotFilesResponse, BotMemory } from '@ton618/core/protocol';
import type { CAC } from 'cac';
import pc from 'picocolors';
import { isJsonMode, shouldColorize } from '../cli/ai-mode';
import { writeJson, writeLine } from '../cli/ai-output';
import { SilentError } from '../errors';
import {
  resolveCaptainRef,
  type GlobalCliOptions,
  type TonCommandRuntime,
} from '../runtime';
import { formatBytes, renderTable } from '../ui/format';
import { readTextFile } from './captains';
import { runMemoryCommand, type MemoryCommandOptions } from './memory';

export type BotCommandOptions = GlobalCliOptions & {
  bot?: string;
  setFile?: string;
};

/** The bot this command is about: `--bot`, else `$TON618_BOT_ID` / `$TON618_CAPTAIN_ID` / `--captain`. */
const resolveBotId = (
  options: BotCommandOptions,
  runtime: TonCommandRuntime
): Promise<string> =>
  resolveCaptainRef(
    runtime.createClient(options),
    // cac parses an all-digit id prefix such as `--bot 54060114` as a number.
    options.bot === undefined ? undefined : String(options.bot),
    runtime,
    options
  );

/** Text for `ton bot memory`: MEMORY.md, then the memory/ notes it keeps details in. */
export const formatBotMemoryText = (
  memory: BotMemory,
  colorize: boolean
): string => {
  const bold = (s: string) => (colorize ? pc.bold(s) : s);
  const dim = (s: string) => (colorize ? pc.dim(s) : s);
  const lines = [
    bold(`MEMORY.md`) +
      dim(
        `  ${memory.home}/MEMORY.md · ${memory.lineCount} lines (sessions load ${memory.lineCap})`
      ),
    memory.memory.trimEnd() || '(empty)',
  ];
  lines.push('');
  if (memory.notes.length === 0) {
    lines.push(dim('memory/: no notes yet'));
  } else {
    lines.push(bold(`memory/ (${memory.notes.length}):`));
    for (const note of memory.notes) {
      lines.push(
        `  ${note.path}  ${dim(`${note.size} bytes${note.truncated ? ', truncated' : ''}`)}`
      );
    }
  }
  return lines.join('\n');
};

/** Text for `ton bot files`: table of workspace files inside the bot's home folder. */
export const formatBotFilesText = (
  res: BotFilesResponse,
  colorize: boolean
): string => {
  const bold = (s: string) => (colorize ? pc.bold(s) : s);
  const dim = (s: string) => (colorize ? pc.dim(s) : s);
  const header =
    bold(`Bot workspace files (${res.files.length}):`) +
    (res.home ? dim(`  ${res.home}`) : '');
  if (res.files.length === 0) {
    return `${header}\n  (no files)`;
  }
  const rows = res.files.map((f) => [
    f.path,
    f.category,
    formatBytes(f.size),
    f.editable ? 'yes' : 'no',
  ]);
  return [
    header,
    renderTable(['PATH', 'CATEGORY', 'SIZE', 'EDITABLE'], rows, colorize),
  ].join('\n');
};

const runBotMarkdownFileSubcommand = async (
  subcommand: string,
  filePath: string,
  rest: string[],
  options: BotCommandOptions,
  runtime: TonCommandRuntime
): Promise<number> => {
  const client = runtime.createClient(options);
  const by = runtime.env.TON618_THREAD_ID?.trim() || undefined;
  const botId = await resolveBotId(options, runtime);

  if (options.setFile) {
    const text = readTextFile(options.setFile, runtime);
    const saved = await client.saveBotFile(botId, filePath, text, by);
    if (isJsonMode(options)) {
      writeJson(runtime, saved);
      return 0;
    }
    const bytes = saved.size ?? saved.content.length;
    writeLine(
      runtime,
      `Saved ${filePath} (${bytes} bytes) to ${saved.home}/${filePath}`
    );
    return 0;
  }

  if (rest.length > 0) {
    throw new SilentError(
      `Usage: ton bot ${subcommand} [--set-file <path>]  (pass the new ${filePath} as a file, not inline text)`
    );
  }

  const file = await client.getBotFile(botId, filePath);
  if (isJsonMode(options)) {
    writeJson(runtime, file);
    return 0;
  }
  writeLine(runtime, file.content || '(empty)');
  return 0;
};

export const runBotCommand = async (
  args: string[],
  options: BotCommandOptions,
  runtime: TonCommandRuntime
): Promise<number> => {
  const [subcommand, ...rest] = args;
  const client = runtime.createClient(options);
  const by = runtime.env.TON618_THREAD_ID?.trim() || undefined;

  switch (subcommand) {
    case 'soul': {
      const botId = await resolveBotId(options, runtime);
      if (options.setFile) {
        const text = readTextFile(options.setFile, runtime);
        const saved = await client.setBotSoul(botId, text, by);
        if (isJsonMode(options)) {
          writeJson(runtime, saved);
          return 0;
        }
        writeLine(
          runtime,
          `Saved SOUL.md (${saved.soul.length} bytes) to ${saved.home}/SOUL.md`
        );
        return 0;
      }
      if (rest.length > 0) {
        throw new SilentError(
          'Usage: ton bot soul [--set-file <path>]  (pass the new SOUL.md as a file, not inline text)'
        );
      }
      const soul = await client.getBotSoul(botId);
      if (isJsonMode(options)) {
        writeJson(runtime, soul);
        return 0;
      }
      writeLine(runtime, soul.soul || '(empty)');
      return 0;
    }

    case 'memory': {
      const [action, ...factWords] = rest;
      if (action === 'ls' || action === 'edit' || action === 'update' || action === 'rm' || action === 'delete') {
        return runMemoryCommand(rest, options as MemoryCommandOptions, runtime);
      }
      if (action === 'show' && factWords.length > 0) {
        return runMemoryCommand(rest, options as MemoryCommandOptions, runtime);
      }
      const botId = await resolveBotId(options, runtime);
      if (action === undefined || action === 'show' || action === 'list') {
        const memory = await client.getBotMemory(botId);
        if (isJsonMode(options)) {
          writeJson(runtime, memory);
          return 0;
        }
        writeLine(
          runtime,
          formatBotMemoryText(memory, shouldColorize(options, runtime))
        );
        return 0;
      }
      if (action !== 'add') {
        throw new SilentError(
          `Unknown bot memory action "${action}". Usage: ton bot memory [ls|add "<fact>"|edit <id>|rm <id>|show <id>]`
        );
      }
      const fact = factWords.join(' ').trim();
      if (!fact) {
        throw new SilentError('Usage: ton bot memory add "<fact>"');
      }
      const memory = await client.addBotMemory(botId, fact, { by });
      if (isJsonMode(options)) {
        writeJson(runtime, memory);
        return 0;
      }
      writeLine(
        runtime,
        memory.added === false
          ? 'Already in MEMORY.md; nothing added.'
          : `Added to MEMORY.md (${memory.lineCount} lines).`
      );
      return 0;
    }

    case 'crew-rules':
      return runBotMarkdownFileSubcommand(
        'crew-rules',
        'CREW.md',
        rest,
        options,
        runtime
      );

    case 'notes':
      return runBotMarkdownFileSubcommand(
        'notes',
        'NOTES.md',
        rest,
        options,
        runtime
      );

    case 'files': {
      const botId = await resolveBotId(options, runtime);
      const res = await client.listBotFiles(botId);
      if (isJsonMode(options)) {
        writeJson(runtime, res);
        return 0;
      }
      writeLine(
        runtime,
        formatBotFilesText(res, shouldColorize(options, runtime))
      );
      return 0;
    }

    case undefined:
      throw new SilentError(
        'Usage: ton bot <soul|memory|crew-rules|notes|files> [...]  (bot id: --bot <id>, $TON618_BOT_ID or $TON618_CAPTAIN_ID)'
      );

    default:
      throw new SilentError(
        `Unknown bot subcommand "${subcommand}". Usage: ton bot <soul|memory|crew-rules|notes|files>; for the list of bots use ton bots.`
      );
  }
};

/** `ton bot soul|memory|crew-rules|notes|files`: the calling bot's (or `--bot <id>`'s) workspace files. */
export const registerBotCommand = (cli: CAC, runtime: TonCommandRuntime) => {
  cli
    .command('bot [...args]', "Read or update a bot's workspace files (SOUL.md, MEMORY.md, CREW.md, NOTES.md)")
    .usage('ton bot <soul|memory|crew-rules|notes|files> [...args] [--bot <id>]')
    .option('--bot <id>', 'Bot ID, prefix or name (default: $TON618_BOT_ID / $TON618_CAPTAIN_ID)')
    .option('--set-file <path>', 'Replace SOUL.md, CREW.md, or NOTES.md with this file ("-" reads stdin)')
    .action((args: string[] | undefined, options: BotCommandOptions) =>
      runBotCommand((args ?? []).map(String), options, runtime)
    );
};
