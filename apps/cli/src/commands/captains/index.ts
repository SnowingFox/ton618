import type { CaptainCard, Thread } from '@ton618/core/protocol';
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

export const formatCaptainListText = (
  captains: CaptainCard[],
  colorize: boolean,
  now: Date,
  activeCaptainId?: string
): string => {
  const bold = (s: string) => (colorize ? pc.bold(s) : s);
  const dim = (s: string) => (colorize ? pc.dim(s) : s);

  if (captains.length === 0) {
    return `${bold('Captains (0):')}\n  (no captains configured)`;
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
    bold(`Captains (${captains.length}):`),
    renderTable(
      ['ID', 'NAME', 'STATUS', 'HARNESS', 'CREW', 'ATTN', 'ACTIVE', 'ROLE'],
      rows,
      colorize
    ),
  ].join('\n');
};

export const formatCrewListText = (
  captainId: string,
  crew: Thread[],
  colorize: boolean,
  now: Date,
  home?: string
): string => {
  const bold = (s: string) => (colorize ? pc.bold(s) : s);
  if (crew.length === 0) {
    return `${bold(`Crew for captain ${shortId(captainId)} (0):`)}\n  (no crew threads assigned)`;
  }

  const rows = crew.map((t) => [
    shortId(t.id),
    formatStatus(t.status, colorize),
    truncate(t.title || 'untitled', 36),
    t.harness,
    formatWhere(t, home, 36),
    formatRelativeTime(t.lastActivityAt, now),
  ]);

  return [
    bold(`Crew for captain ${shortId(captainId)} (${crew.length}):`),
    renderTable(
      ['ID', 'STATUS', 'TITLE', 'HARNESS', 'WHERE', 'ACTIVE'],
      rows,
      colorize
    ),
  ].join('\n');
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
      const captains = await client.listCaptains();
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

    case 'create':
    case 'new': {
      const name = options.name?.trim() || rest[0]?.trim();
      if (!name) {
        throw new SilentError(
          'Usage: ton captains create --name <name> [--description <text>] [--message <text>]'
        );
      }
      const projectId = options.project
        ? await resolveProjectId(client, options.project)
        : undefined;
      const targetId = options.target
        ? await resolveTargetId(client, options.target)
        : undefined;

      const created = await client.createCaptain({
        name,
        description: options.description?.trim() || undefined,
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
        `Created captain ${created.id} (${shortId(created.id)})  name=${JSON.stringify(created.title)}  status=${formatStatus(created.status, colorize)}`
      );
      return 0;
    }

    case 'update': {
      const captainId = await resolveCaptainRef(
        client,
        rest[0],
        runtime,
        options
      );
      const updated = await client.updateCaptain(captainId, {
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
        `Updated captain ${shortId(updated.id)}  name=${JSON.stringify(updated.title)}`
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
      writeLine(
        runtime,
        formatCrewListText(
          captainId,
          crew,
          colorize,
          runtime.now(),
          runtime.env.HOME
        )
      );
      return 0;
    }

    case 'recruit': {
      const rawThreadId = rest[0];
      if (!rawThreadId) {
        throw new SilentError(
          'Usage: ton captains recruit <threadId> [--captain <captainId>]'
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
        `Recruited thread ${shortId(updated.id)} (${JSON.stringify(updated.title)}) into captain ${shortId(captainId)}.`
      );
      return 0;
    }

    case 'release': {
      const rawThreadId = rest[0];
      if (!rawThreadId) {
        throw new SilentError(
          'Usage: ton captains release <threadId> [--captain <captainId>]'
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
      await client.releaseCaptainCrew(captainId, threadId);
      if (isJsonMode(options)) {
        writeJson(runtime, { ok: true, captainId, threadId, action: 'release' });
        return 0;
      }
      writeLine(
        runtime,
        `Released thread ${shortId(threadId)} from captain ${shortId(captainId)}.`
      );
      return 0;
    }

    default:
      throw new SilentError(
        `Unknown captains subcommand "${subcommand}". Usage: ton captains <list|create|update|crew|recruit|release>`
      );
  }
};

export const registerCaptainsCommand = (
  cli: CAC,
  runtime: TonCommandRuntime
) => {
  cli
    .command(
      'captains [...args]',
      'Manage Captain supervisor threads and recruited crew'
    )
    .alias('captain')
    .alias('cap')
    .usage('ton captains <list|create|update|crew|recruit|release> [...args]')
    .option('--name <name>', 'Captain display name (create, update)')
    .option('--description <text>', 'Captain role description (create, update)')
    .option('--project <id>', 'Project ID or name (create)')
    .option('--target <id>', 'Target ID or name (create)')
    .option('--cwd <path>', 'Working directory (create)')
    .option('--branch <name>', 'Git branch (create)')
    .option('--harness <id>', 'Harness: claude-code | codex | opencode')
    .option('--model <key>', 'Model key')
    .option('--route <id>', 'Model route ID')
    .option('--effort <level>', 'Effort level')
    .option('--fast', 'Enable fast mode')
    .option('--permission <mode>', 'Permission mode')
    .option('-m, --message <text>', 'Initial message (create)')
    .option('--pin', 'Pin captain')
    .option('--archive', 'Archive captain (update)')
    .option('--archived', 'Include archived crew threads (crew)')
    .action((args: string[] | undefined, options: CaptainsCommandOptions) =>
      runCaptainsCommand(args ?? [], options, runtime)
    );
};
