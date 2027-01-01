import type { BotStackLayer, CaptainCard, Thread } from '@ton618/core/protocol';
import { readFileSync } from 'node:fs';
import { isAbsolute, resolve as resolvePath } from 'node:path';
import type { CAC } from 'cac';
import pc from 'picocolors';
import { isJsonMode, shouldColorize } from '../../cli/ai-mode';
import { writeJson, writeLine } from '../../cli/ai-output';
import { SilentError } from '../../errors';
import {
  resolveCaptainRef,
  resolveProjectId,
  resolveTargetId,
  resolveThreadId,
  targetPlace,
  type TonCommandRuntime,
} from '../../runtime';
import {
  formatRelativeTime,
  formatStatus,
  renderTable,
  shortId,
  truncate,
} from '../../ui/format';
import { formatWhere } from '../../ui/git';
import type { CaptainsCommandOptions } from './types';
import { notDelivered } from '../undelivered-messages';

export const formatCaptainListText = (
  captains: CaptainCard[],
  colorize: boolean,
  now: Date,
  activeCaptainId?: string
): string => {
  const bold = (s: string) => (colorize ? pc.bold(s) : s);
  const dim = (s: string) => (colorize ? pc.dim(s) : s);

  if (captains.length === 0) {
    return `${bold('Bots (0):')}\n  (no bots yet: ton bots create --name <name>)`;
  }

  const rows = captains.map((c) => {
    const label = activeCaptainId === c.id ? `${c.title} (you)` : c.title;
    return [
      shortId(c.id),
      label,
      formatStatus(c.status, colorize),
      c.harness,
      `${c.openCrewCount}/${c.crewCount}`,
      c.needsYou ? (colorize ? pc.yellow('NEEDS_YOU') : 'NEEDS_YOU') : dim('ok'),
      formatRelativeTime(c.lastActivityAt, now),
      truncate(c.captainDescription || c.preview, 44),
    ];
  });

  return [
    bold(`Bots (${captains.length}):`),
    renderTable(
      ['ID', 'NAME', 'STATUS', 'HARNESS', 'CREW', 'ATTN', 'ACTIVE', 'ROLE'],
      rows,
      colorize
    ),
  ].join('\n');
};

/** LAYER cell for a crew thread: `on <parent> +ahead/-behind`, restack need, children. */
export const formatLayerCell = (layer: BotStackLayer | undefined, colorize: boolean): string => {
  if (!layer) return '-';
  const parts: string[] = [];
  if (layer.landedInto) {
    parts.push(`landed in ${layer.landedInto}`);
  } else if (layer.parent) {
    parts.push(`on ${layer.parent} +${layer.ahead}/-${layer.behind}`);
    if (layer.needsRestack) parts.push(colorize ? pc.yellow('RESTACK') : 'RESTACK');
  }
  if (layer.children && layer.children.length > 0) {
    parts.push(`${layer.children.length} child${layer.children.length === 1 ? '' : 'ren'}`);
  }
  return parts.join(' ') || '-';
};

export const formatCrewListText = (
  captainId: string,
  crew: Thread[],
  colorize: boolean,
  now: Date,
  home?: string,
  layers: BotStackLayer[] = []
): string => {
  const bold = (s: string) => (colorize ? pc.bold(s) : s);
  if (crew.length === 0) {
    return `${bold(`Crew for bot ${shortId(captainId)} (0):`)}\n  (no crew threads assigned)`;
  }

  // The LAYER column only appears when some crew branch is a stacked layer.
  const layerByThread = new Map<string, BotStackLayer>();
  for (const l of layers) {
    if (l.threadId) layerByThread.set(l.threadId, l);
  }
  const showLayers = layerByThread.size > 0;

  const rows = crew.map((t) => {
    const row = [
      shortId(t.id),
      formatStatus(t.status, colorize),
      truncate(t.title || 'untitled', 36),
      t.harness,
      formatWhere(t, home, 36),
    ];
    if (showLayers) row.push(formatLayerCell(layerByThread.get(t.id), colorize));
    row.push(formatRelativeTime(t.lastActivityAt, now));
    return row;
  });
  const headers = ['ID', 'STATUS', 'TITLE', 'HARNESS', 'WHERE'];
  if (showLayers) headers.push('LAYER');
  headers.push('ACTIVE');

  const lines = [bold(`Crew for bot ${shortId(captainId)} (${crew.length}):`), renderTable(headers, rows, colorize)];
  const behind = layers.filter((l) => l.needsRestack);
  if (behind.length > 0) {
    lines.push(
      `${behind.length} layer${behind.length === 1 ? '' : 's'} behind ${behind.length === 1 ? 'its parent' : 'their parents'} (${behind.map((l) => l.branch).join(', ')}): restack with \`ton prs restack\` in that worktree, or \`ton threads tell <id> "restack on <parent>"\`. Shape: \`ton prs stack\`.`
    );
  }
  return lines.join('\n');
};

/** Text for `ton bots show`: who the bot is, where its home is, and its crew. */
export const formatBotShowText = (
  bot: CaptainCard,
  colorize: boolean,
  now: Date
): string => {
  const label = (name: string) => {
    const padded = `${name}:`.padEnd(10);
    return colorize ? pc.bold(padded) : padded;
  };
  return [
    `${label('Bot')}${bot.title} (${bot.id})`,
    `${label('Status')}${formatStatus(bot.status, colorize)}${bot.needsYou ? '  NEEDS_YOU' : ''}`,
    `${label('Role')}${bot.captainDescription || '-'}`,
    `${label('Runs on')}${bot.harness}${bot.modelKey ? ` (${bot.modelKey})` : ''}  target=${bot.targetId}${bot.projectId ? `  project=${bot.projectId}` : ''}`,
    `${label('Home')}${bot.botHome || '(created on its first turn)'}`,
    `${label('Cwd')}${bot.worktreePath || bot.cwd || '-'}`,
    `${label('Crew')}${bot.openCrewCount}/${bot.crewCount} open`,
    `${label('Active')}${formatRelativeTime(bot.lastActivityAt, now)}`,
  ].join('\n');
};

/** Read a local text file for a flag like `--soul-file` (`-` reads stdin). */
export const readTextFile = (path: string, runtime: TonCommandRuntime): string => {
  const resolved = path === '-' ? 0 : isAbsolute(path) ? path : resolvePath(runtime.cwd, path);
  try {
    return readFileSync(resolved, 'utf-8');
  } catch (error) {
    throw new SilentError(
      `Cannot read ${path}: ${error instanceof Error ? error.message : String(error)}`
    );
  }
};

export const runCaptainsCommand = async (
  args: string[],
  options: CaptainsCommandOptions,
  runtime: TonCommandRuntime
): Promise<number> => {
  const [subcommand, ...rest] = args;
  const client = runtime.createClient(options);
  const colorize = shouldColorize(options, runtime);

  switch (subcommand) {
    case undefined:
    case 'list':
    case 'ls': {
      const captains = await client.listBots();
      if (isJsonMode(options)) {
        writeJson(runtime, captains);
        return 0;
      }
      writeLine(
        runtime,
        formatCaptainListText(
          captains,
          colorize,
          runtime.now(),
          runtime.resolveCaptainId(options)
        )
      );
      return 0;
    }

    case 'show':
    case 'get': {
      const botId = await resolveCaptainRef(client, rest[0], runtime, options);
      const bot = await client.getBot(botId);
      if (isJsonMode(options)) {
        writeJson(runtime, bot);
        return 0;
      }
      writeLine(runtime, formatBotShowText(bot, colorize, runtime.now()));
      return 0;
    }

    case 'create':
    case 'new': {
      const name = options.name?.trim() || rest[0]?.trim();
      if (!name) {
        throw new SilentError(
          'Usage: ton bots create --name <name> [--description <text>] [--soul-file <path>] [--message <text>]'
        );
      }
      const targetId = options.target
        ? await resolveTargetId(client, options.target)
        : undefined;
      const projectId = options.project
        ? await resolveProjectId(client, options.project, targetId ? targetPlace(targetId) : undefined)
        : undefined;

      const soul = options.soulFile
        ? readTextFile(options.soulFile, runtime)
        : undefined;

      const created = await client.createBot({
        name,
        description: options.description?.trim() || undefined,
        soul,
        projectId,
        targetId,
        cwd: options.cwd?.trim() || undefined,
        branch: options.branch?.trim() || undefined,
        harness: options.harness,
        modelKey: options.model?.trim() || undefined,
        routeId: options.route?.trim() || undefined,
        effort: options.effort,
        fastMode: options.fast,
        permissionMode: options.permission,
        pinned: options.pin,
        initialMessage: options.message?.trim() || undefined,
      });

      if (isJsonMode(options)) {
        writeJson(runtime, created);
        return 0;
      }
      writeLine(
        runtime,
        `Created bot ${created.id} (${shortId(created.id)})  name=${JSON.stringify(created.title)}  status=${formatStatus(created.status, colorize)}${created.botHome ? `  home=${created.botHome}` : ''}`
      );
      if (created.firstMessage?.waits) writeLine(runtime, `Its first message waits: ${created.firstMessage.waits}.`);
      return 0;
    }

    case 'update': {
      const captainId = await resolveCaptainRef(
        client,
        rest[0],
        runtime,
        options
      );
      const updated = await client.updateBot(captainId, {
        name: options.name,
        description: options.description,
        harness: options.harness,
        modelKey: options.model,
        routeId: options.route,
        effort: options.effort,
        permissionMode: options.permission,
        pinned: options.pin,
        archived: options.archive,
      });
      if (isJsonMode(options)) {
        writeJson(runtime, updated);
        return 0;
      }
      writeLine(
        runtime,
        `Updated bot ${shortId(updated.id)}  name=${JSON.stringify(updated.title)}${notDelivered(updated)}`
      );
      return 0;
    }

    case 'crew': {
      const captainId = await resolveCaptainRef(
        client,
        rest[0],
        runtime,
        options
      );
      const crew = await client.listCaptainCrew(
        captainId,
        options.archived === true
      );
      if (isJsonMode(options)) {
        writeJson(runtime, crew);
        return 0;
      }
      // Stack layers are best effort: crew still lists when git on a target can't be read.
      const layers = crew.some((t) => !t.archived && t.branch)
        ? await client.getBotStack(captainId).then((r) => r.layers ?? [], () => [])
        : [];
      writeLine(
        runtime,
        formatCrewListText(
          captainId,
          crew,
          colorize,
          runtime.now(),
          runtime.env.HOME,
          layers
        )
      );
      return 0;
    }

    case 'recruit': {
      const rawThreadId = rest[0];
      if (!rawThreadId) {
        throw new SilentError(
          'Usage: ton bots recruit <threadId> [botId]'
        );
      }
      const captainId = await resolveCaptainRef(
        client,
        rest[1],
        runtime,
        options
      );
      const threadId = await resolveThreadId(
        client,
        rawThreadId,
        runtime,
        options
      );
      const updated = await client.recruitCaptainCrew(captainId, threadId);
      if (isJsonMode(options)) {
        writeJson(runtime, updated);
        return 0;
      }
      writeLine(
        runtime,
        `Recruited thread ${shortId(updated.id)} (${JSON.stringify(updated.title)}) into bot ${shortId(captainId)}.`
      );
      return 0;
    }

    case 'release': {
      const rawThreadId = rest[0];
      if (!rawThreadId) {
        throw new SilentError(
          'Usage: ton bots release <threadId> [botId]'
        );
      }
      const captainId = await resolveCaptainRef(
        client,
        rest[1],
        runtime,
        options
      );
      const threadId = await resolveThreadId(
        client,
        rawThreadId,
        runtime,
        options
      );
      const left = await client.releaseCaptainCrew(captainId, threadId);
      if (isJsonMode(options)) {
        writeJson(runtime, { ok: true, captainId, threadId, action: 'release', ...left });
        return 0;
      }
      writeLine(
        runtime,
        `Released thread ${shortId(threadId)} from bot ${shortId(captainId)}.${notDelivered(left)}`
      );
      return 0;
    }

    default:
      throw new SilentError(
        `Unknown bots subcommand "${subcommand}". Usage: ton bots <list|show|create|update|crew|recruit|release>`
      );
  }
};

export const registerCaptainsCommand = (
  cli: CAC,
  runtime: TonCommandRuntime
) => {
  cli
    .command(
      'bots [...args]',
      'Manage bots: persistent coordinators with a home, soul and memory, and their crew'
    )
    .alias('captains')
    .alias('captain')
    .alias('cap')
    .usage('ton bots <list|show|create|update|crew|recruit|release> [...args]')
    .option('--name <name>', 'Bot display name (create, update)')
    .option('--description <text>', 'What the bot is for (create, update)')
    .option('--soul-file <path>', 'Seed SOUL.md from a local file (create)')
    .option('--project <id>', 'Project ID or name (create)')
    .option('--target <id>', 'Runtime: target ID or name the bot runs on (create)')
    .option('--cwd <path>', 'Working directory (create; default: the bot\'s home)')
    .option('--branch <name>', 'Git branch (create)')
    .option('--harness <id>', 'Harness: claude-code | codex | opencode')
    .option('--model <key>', 'Model key')
    .option('--route <id>', 'Model route ID')
    .option('--effort <level>', 'Effort level')
    .option('--fast', 'Enable fast mode')
    .option('--permission <mode>', 'Permission mode')
    .option('-m, --message <text>', 'Initial message (create)')
    .option('--pin', 'Pin bot')
    .option('--archive', 'Archive bot (update)')
    .option('--archived', 'Include archived crew threads (crew)')
    .action((args: string[] | undefined, options: CaptainsCommandOptions) =>
      runCaptainsCommand(args ?? [], options, runtime)
    );
};
