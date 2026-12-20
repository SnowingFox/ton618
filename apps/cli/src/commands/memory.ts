import {
  CAPTAIN_MEMORY_KINDS,
  type CaptainMemory,
  type CaptainMemoryKind,
  type CaptainMemoryListResponse,
} from '@ton618/core/protocol';
import type { CAC } from 'cac';
import pc from 'picocolors';
import { isJsonMode, shouldColorize } from '../cli/ai-mode';
import { writeJson, writeLine } from '../cli/ai-output';
import { SilentError } from '../errors';
import {
  resolveCaptainRef,
  resolveCurrentThreadId,
  type GlobalCliOptions,
  type TonCommandRuntime,
} from '../runtime';
import { formatRelativeTime, renderTable } from '../ui/format';
import { readTextFile } from './captains';

export type MemoryCommandOptions = GlobalCliOptions & {
  bot?: string;
  kind?: string;
  text?: string;
  detail?: string;
  detailFile?: string;
  pin?: boolean;
  unpin?: boolean;
  archive?: boolean;
  unarchive?: boolean;
  archived?: boolean;
  dedupe?: boolean;
  query?: string;
  q?: string;
  limit?: string | number;
  offset?: string | number;
};

const VALID_KINDS = new Set<string>(CAPTAIN_MEMORY_KINDS);

function parseMemoryKind(raw: string | undefined): CaptainMemoryKind | undefined {
  if (raw === undefined) return undefined;
  const clean = String(raw).trim().toLowerCase();
  if (!clean) return undefined;
  if (!VALID_KINDS.has(clean)) {
    throw new SilentError(
      `Invalid memory kind "${raw}". Expected one of: ${CAPTAIN_MEMORY_KINDS.join(', ')}.`,
    );
  }
  return clean as CaptainMemoryKind;
}

const resolveParentCaptainFromThread = async (
  client: ReturnType<TonCommandRuntime['createClient']>,
  threadId: string,
): Promise<string | undefined> => {
  const pick = (th: {
    id: string;
    isCaptain?: boolean;
    integrationBotId?: string;
    captainId?: string;
  }) => {
    if (th.isCaptain) return th.id;
    return th.integrationBotId?.trim() || th.captainId?.trim() || undefined;
  };
  const detail = await client.getThread(threadId, undefined, { limitTurns: 1 });
  const direct = pick(detail.thread);
  if (direct) return direct;
  const parentId = detail.thread.parentThreadId?.trim();
  if (!parentId) return undefined;
  const parentDetail = await client.getThread(parentId, undefined, { limitTurns: 1 });
  return pick(parentDetail.thread);
};

export const resolveMemoryCaptainId = async (
  options: MemoryCommandOptions,
  runtime: TonCommandRuntime,
): Promise<string> => {
  const client = runtime.createClient(options);
  const raw = options.bot ?? options.captain;
  const explicit = raw === undefined ? undefined : String(raw).trim();
  if (explicit && explicit !== 'me') {
    return resolveCaptainRef(client, explicit, runtime, options);
  }
  if (runtime.resolveCaptainId(options)) {
    return resolveCaptainRef(client, explicit, runtime, options);
  }
  const threadId = resolveCurrentThreadId(runtime);
  if (threadId) {
    const parent = await resolveParentCaptainFromThread(client, threadId);
    if (parent) return parent;
    throw new SilentError(
      `Thread ${threadId} has no parent captain. Pass --captain <id> (or set $TON618_CAPTAIN_ID).`,
    );
  }
  return resolveCaptainRef(client, explicit, runtime, options);
};

function shortId(id: string): string {
  return id.length > 8 ? id.slice(0, 8) : id;
}

function formatAuthor(entry: CaptainMemory): string {
  if (entry.authorName?.trim()) return entry.authorName.trim();
  if (entry.source === 'import') return 'MEMORY.md';
  return entry.source;
}

export function formatMemoryListText(
  res: CaptainMemoryListResponse,
  colorize: boolean,
): string {
  const bold = (s: string) => (colorize ? pc.bold(s) : s);
  const dim = (s: string) => (colorize ? pc.dim(s) : s);
  const summaryParts = [`${res.counts.active} active`];
  if (res.counts.pinned > 0) summaryParts.push(`${res.counts.pinned} pinned`);
  if (res.counts.archived > 0) summaryParts.push(`${res.counts.archived} archived`);
  const header = bold('Captain Memory') + dim(`  ${summaryParts.join(' · ')}`);
  if (res.entries.length === 0) {
    return `${header}\n  (no memory entries)`;
  }
  const rows = res.entries.map((entry) => {
    const prefix = entry.pinned ? '★ ' : '';
    const suffix = entry.archived ? ' [archived]' : '';
    const detailMark = entry.detail?.trim() ? ' +' : '';
    return [
      shortId(entry.id),
      entry.kind,
      `${prefix}${entry.text}${detailMark}${suffix}`,
      formatAuthor(entry),
      formatRelativeTime(entry.updatedAt || entry.createdAt),
    ];
  });
  const out = [
    header,
    renderTable(['ID', 'KIND', 'MEMORY', 'AUTHOR', 'UPDATED'], rows, colorize),
  ];
  if (res.hasMore && res.nextOffset) {
    out.push(dim(`(more entries available — pass --offset ${res.nextOffset})`));
  }
  return out.join('\n');
}

export function formatMemoryEntryText(
  entry: CaptainMemory,
  colorize: boolean,
): string {
  const bold = (s: string) => (colorize ? pc.bold(s) : s);
  const dim = (s: string) => (colorize ? pc.dim(s) : s);
  const badges: string[] = [entry.kind];
  if (entry.pinned) badges.push('pinned');
  if (entry.archived) badges.push('archived');
  const lines = [
    `${bold(shortId(entry.id))}  ${dim(`[${badges.join(' · ')}]`)}`,
    entry.text,
    dim(`Author: ${formatAuthor(entry)} (${entry.source}) · Updated: ${entry.updatedAt}`),
  ];
  if (entry.detail?.trim()) {
    lines.push('', entry.detail.trimEnd());
  }
  return lines.join('\n');
}

export const runMemoryCommand = async (
  args: string[],
  options: MemoryCommandOptions,
  runtime: TonCommandRuntime,
): Promise<number> => {
  const [rawAction, ...rest] = args;
  const action = rawAction ?? 'ls';
  const client = runtime.createClient(options);
  const colorize = shouldColorize(options, runtime);
  const by = runtime.env.TON618_THREAD_ID?.trim() || undefined;
  const captainId = await resolveMemoryCaptainId(options, runtime);

  switch (action) {
    case 'ls':
    case 'list': {
      const kind = parseMemoryKind(options.kind);
      const q = (options.query ?? options.q)?.trim() || undefined;
      let limit: number | undefined;
      if (options.limit !== undefined) {
        const n = Number.parseInt(String(options.limit), 10);
        if (!Number.isFinite(n) || n <= 0) {
          throw new SilentError('--limit must be a positive integer.');
        }
        limit = n;
      }
      let offset: number | undefined;
      if (options.offset !== undefined) {
        const n = Number.parseInt(String(options.offset), 10);
        if (!Number.isFinite(n) || n < 0) {
          throw new SilentError('--offset must be a non-negative integer.');
        }
        offset = n;
      }
      const res = await client.memory.list(captainId, {
        kind,
        q,
        includeArchived: Boolean(options.archived),
        limit,
        offset,
      });
      if (isJsonMode(options)) {
        writeJson(runtime, res);
        return 0;
      }
      writeLine(runtime, formatMemoryListText(res, colorize));
      return 0;
    }

    case 'show':
    case 'get': {
      const id = rest[0]?.trim();
      if (!id) {
        throw new SilentError('Usage: ton memory show <id>');
      }
      const entry = await client.memory.get(captainId, id);
      if (isJsonMode(options)) {
        writeJson(runtime, entry);
        return 0;
      }
      writeLine(runtime, formatMemoryEntryText(entry, colorize));
      return 0;
    }

    case 'add': {
      const text = (options.text ?? rest.join(' ')).trim();
      if (!text) {
        throw new SilentError(
          'Usage: ton memory add "<one-line fact>" [--kind decision|convention|preference|learning|fact] [--detail "..."] [--pin]',
        );
      }
      const kind = parseMemoryKind(options.kind) ?? 'fact';
      const detail = options.detailFile
        ? readTextFile(options.detailFile, runtime)
        : options.detail;
      const res = await client.memory.create({
        captainId,
        kind,
        text,
        detail,
        pinned: Boolean(options.pin),
        dedupe: Boolean(options.dedupe),
        by,
      });
      if (isJsonMode(options)) {
        writeJson(runtime, res);
        return 0;
      }
      if (res.created === false) {
        writeLine(runtime, `Already saved (${shortId(res.entry.id)}): ${res.entry.text}`);
        return 0;
      }
      writeLine(
        runtime,
        `Saved ${res.entry.kind} memory ${shortId(res.entry.id)}${res.entry.pinned ? ' [pinned]' : ''}: ${res.entry.text}`,
      );
      return 0;
    }

    case 'edit':
    case 'update': {
      const [id, ...extraWords] = rest;
      if (!id?.trim()) {
        throw new SilentError(
          'Usage: ton memory edit <id> [--text "..."] [--kind <kind>] [--detail "..."] [--pin|--unpin] [--archive|--unarchive]',
        );
      }
      const kind = parseMemoryKind(options.kind);
      const inlineText = extraWords.join(' ').trim();
      const text = options.text !== undefined ? String(options.text) : inlineText || undefined;
      const detail = options.detailFile
        ? readTextFile(options.detailFile, runtime)
        : options.detail !== undefined
          ? String(options.detail)
          : undefined;
      if (options.pin && options.unpin) {
        throw new SilentError('Pass either --pin or --unpin, not both.');
      }
      if (options.archive && options.unarchive) {
        throw new SilentError('Pass either --archive or --unarchive, not both.');
      }
      const pinned = options.pin ? true : options.unpin ? false : undefined;
      const archived = options.archive ? true : options.unarchive ? false : undefined;
      if (
        kind === undefined &&
        text === undefined &&
        detail === undefined &&
        pinned === undefined &&
        archived === undefined
      ) {
        throw new SilentError(
          'Nothing to update. Pass at least one of --text, --kind, --detail, --detail-file, --pin, --unpin, --archive, --unarchive.',
        );
      }
      const res = await client.memory.update({
        captainId,
        entryId: id.trim(),
        kind,
        text,
        detail,
        pinned,
        archived,
        by,
      });
      if (isJsonMode(options)) {
        writeJson(runtime, res);
        return 0;
      }
      writeLine(
        runtime,
        `Updated memory ${shortId(res.entry.id)} [${res.entry.kind}${res.entry.pinned ? ' · pinned' : ''}${res.entry.archived ? ' · archived' : ''}]: ${res.entry.text}`,
      );
      return 0;
    }

    case 'rm':
    case 'delete':
    case 'del': {
      const id = rest[0]?.trim();
      if (!id) {
        throw new SilentError('Usage: ton memory rm <id>');
      }
      const res = await client.memory.delete(captainId, id);
      if (isJsonMode(options)) {
        writeJson(runtime, res);
        return 0;
      }
      writeLine(runtime, `Deleted memory ${shortId(res.id)} (${res.counts.active} active remaining).`);
      return 0;
    }

    default:
      throw new SilentError(
        `Unknown memory action "${action}". Usage: ton memory <ls|add|edit|rm|show> [...args]`,
      );
  }
};

export const registerMemoryCommand = (cli: CAC, runtime: TonCommandRuntime) => {
  cli
    .command('memory [...args]', "Read or update a captain/workstream's durable Memory")
    .alias('mem')
    .usage('ton memory <ls|add|edit|rm|show> [...args] [options]')
    .option('--captain <id>', 'Captain or workstream ID, code, or name (default: $TON618_CAPTAIN_ID)')
    .option('--bot <id>', 'Alias for --captain')
    .option('--kind <kind>', 'Entry kind: decision, convention, preference, learning, or fact')
    .option('--text <text>', 'One-line memory summary (add/edit)')
    .option('--detail <markdown>', 'Optional markdown detail (add/edit)')
    .option('--detail-file <path>', 'Read markdown detail from file ("-" for stdin)')
    .option('--pin', 'Pin entry so it always loads first in preambles')
    .option('--unpin', 'Remove pin from entry (edit)')
    .option('--archive', 'Archive entry out of active preambles (edit)')
    .option('--unarchive', 'Restore archived entry (edit)')
    .option('--archived', 'Include archived entries when listing (ls)')
    .option('--dedupe', 'Skip insert if an active entry with identical text exists (add)')
    .option('-q, --query <text>', 'Search text, detail, or author (ls)')
    .option('--limit <n>', 'Max entries to return (ls)')
    .option('--offset <n>', 'Pagination offset for listing (ls)')
    .action((args: string[] | undefined, options: MemoryCommandOptions) =>
      runMemoryCommand((args ?? []).map(String), options, runtime),
    );
};
