import { existsSync, mkdirSync, readFileSync, statSync, writeFileSync } from 'node:fs';
import { basename, dirname, resolve as resolvePath } from 'node:path';
import {
  buildDriveFilePath,
  validateDriveCaptainId,
  validateDrivePathSegments,
  type DriveEntry,
  type DriveEntryVersion,
  type DriveListResponse,
} from '@ton618/core/protocol';
import type { CAC } from 'cac';
import pc from 'picocolors';
import { isJsonMode, shouldColorize } from '../cli/ai-mode';
import { writeJson, writeLine } from '../cli/ai-output';
import { confirmDestructive } from '../cli/confirm';
import { SilentError } from '../errors';
import {
  resolveCaptainRef,
  resolveCurrentThreadId,
  type GlobalCliOptions,
  type TonCommandRuntime,
} from '../runtime';
import { formatBytes, formatRelativeTime, renderTable } from '../ui/format';

export type DriveCommandOptions = GlobalCliOptions & {
  entry?: string | number;
  bot?: string;
  recursive?: boolean;
  r?: boolean;
  query?: string;
  q?: string;
  output?: string | boolean;
  o?: string | boolean;
  note?: string;
  mime?: string;
  rev?: string | number;
  force?: boolean;
  f?: boolean;
  markdown?: boolean;
  m?: boolean;
  alt?: string;
  limit?: string | number;
  yes?: boolean;
  y?: boolean;
};

const IMAGE_EXTS = new Set([
  '.png',
  '.jpg',
  '.jpeg',
  '.gif',
  '.webp',
  '.avif',
  '.bmp',
  '.ico',
  '.svg',
]);

export function isDriveImage(pathOrName: string, mimeType?: string): boolean {
  if (mimeType && mimeType.toLowerCase().startsWith('image/')) return true;
  const lower = pathOrName.toLowerCase();
  const dot = lower.lastIndexOf('.');
  return dot >= 0 && IMAGE_EXTS.has(lower.slice(dot));
}

export function formatDriveMarkdownLink(
  name: string,
  url: string,
  mimeType?: string,
  alt?: string,
): string {
  const label = (alt?.trim() || name || 'file').replace(/[\[\]]/g, '\\$&');
  return isDriveImage(name, mimeType) ? `![${label}](${url})` : `[${label}](${url})`;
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

const resolveDriveCaptainId = async (
  options: DriveCommandOptions,
  runtime: TonCommandRuntime,
): Promise<string> => {
  const client = runtime.createClient(options);
  const raw = options.bot ?? options.captain;
  const explicit = raw === undefined ? undefined : String(raw).trim();
  let resolved: string | undefined;
  if (explicit && explicit !== 'me') {
    resolved = await resolveCaptainRef(client, explicit, runtime, options);
  } else if (runtime.resolveCaptainId(options)) {
    resolved = await resolveCaptainRef(client, explicit, runtime, options);
  } else {
    const threadId = resolveCurrentThreadId(runtime);
    if (threadId) {
      resolved = await resolveParentCaptainFromThread(client, threadId);
      if (!resolved) {
        throw new SilentError(
          `Thread ${threadId} has no parent captain. Pass --captain <id> (or set $TON618_CAPTAIN_ID).`,
        );
      }
    } else {
      resolved = await resolveCaptainRef(client, explicit, runtime, options);
    }
  }
  try {
    return validateDriveCaptainId(resolved);
  } catch (err) {
    throw new SilentError(err instanceof Error ? err.message : `Invalid captainId: ${resolved}`);
  }
};

function assertValidDrivePath(rawPath: string, opts?: { allowEmpty?: boolean }): string {
  try {
    return validateDrivePathSegments(rawPath, opts).join('/');
  } catch (err) {
    throw new SilentError(err instanceof Error ? err.message : `Invalid Drive path: ${rawPath}`);
  }
}

function parsePositiveIntOption(raw: string | number | undefined, flag: string): number | undefined {
  if (raw === undefined || raw === '') return undefined;
  const n = typeof raw === 'number' ? raw : Number.parseInt(String(raw).trim(), 10);
  if (!Number.isFinite(n) || n <= 0) {
    throw new SilentError(`${flag} must be a positive integer`);
  }
  return n;
}

export function formatDriveListText(res: DriveListResponse, colorize: boolean, now = new Date()): string {
  const bold = (s: string) => (colorize ? pc.bold(s) : s);
  const dim = (s: string) => (colorize ? pc.dim(s) : s);
  const loc = res.path ? `/${res.path}` : '/';
  const quotaPart =
    res.quotaBytes > 0
      ? `${formatBytes(res.usedBytes)} used (workspace ${formatBytes(res.workspaceUsedBytes)} / ${formatBytes(res.quotaBytes)})`
      : `${formatBytes(res.usedBytes)} used`;
  const header = `${bold(`Drive ${loc}`)}  ${dim(`${res.entries.length} item(s) · ${quotaPart}`)}`;
  if (res.entries.length === 0) {
    return `${header}\n  (empty)`;
  }
  const rows = res.entries.map((e) => [
    e.kind === 'folder' ? `${e.path}/` : e.path,
    e.kind === 'folder' ? 'folder' : formatBytes(e.sizeBytes),
    e.kind === 'folder' ? '-' : `v${e.version}`,
    e.authorName || e.authorKind || '-',
    formatRelativeTime(e.updatedAt, now),
  ]);
  return [header, renderTable(['PATH', 'SIZE', 'VER', 'AUTHOR', 'UPDATED'], rows, colorize)].join('\n');
}

export function formatDriveVersionsText(
  filePath: string,
  versions: DriveEntryVersion[],
  colorize: boolean,
  now = new Date(),
): string {
  const bold = (s: string) => (colorize ? pc.bold(s) : s);
  const dim = (s: string) => (colorize ? pc.dim(s) : s);
  const header = `${bold(filePath)}  ${dim(`${versions.length} version(s)`)}`;
  if (versions.length === 0) {
    return `${header}\n  (no versions)`;
  }
  const rows = versions.map((v) => [
    `v${v.version}`,
    formatBytes(v.sizeBytes),
    v.sha256.slice(0, 10),
    v.authorName || v.authorKind || '-',
    formatRelativeTime(v.createdAt, now),
    v.note || '',
  ]);
  return [header, renderTable(['VER', 'SIZE', 'SHA256', 'AUTHOR', 'CREATED', 'NOTE'], rows, colorize)].join('\n');
}

function formatDriveEntryStat(
  entry: DriveEntry,
  versions: DriveEntryVersion[],
  colorize: boolean,
  now = new Date(),
): string {
  const bold = (s: string) => (colorize ? pc.bold(s) : s);
  const dim = (s: string) => (colorize ? pc.dim(s) : s);
  const lines = [
    `${bold(entry.path)}  ${dim(entry.kind)}`,
    `  Size:    ${entry.kind === 'folder' ? '-' : formatBytes(entry.sizeBytes)}`,
  ];
  if (entry.kind === 'file') {
    lines.push(`  MIME:    ${entry.mimeType || 'application/octet-stream'}`);
    lines.push(`  Version: v${entry.version}`);
    if (entry.sha256) lines.push(`  SHA256:  ${entry.sha256}`);
    if (entry.url) lines.push(`  URL:     ${entry.url}`);
  }
  if (entry.authorName || entry.authorKind) {
    lines.push(`  Author:  ${entry.authorName || entry.authorKind}${entry.threadId ? ` (${entry.threadId})` : ''}`);
  }
  lines.push(`  Updated: ${formatRelativeTime(entry.updatedAt, now)}`);
  if (versions.length > 0) {
    lines.push('');
    lines.push(formatDriveVersionsText(entry.path, versions, colorize, now));
  }
  return lines.join('\n');
}

export const runDriveCommand = async (
  args: string[],
  options: DriveCommandOptions,
  runtime: TonCommandRuntime,
): Promise<number> => {
  const [subcommand, ...rest] = args;
  const client = runtime.createClient(options);
  const colorize = shouldColorize(options, runtime);
  const recursive = Boolean(options.recursive || options.r);

  if (!subcommand || subcommand === 'ls' || subcommand === 'list') {
    const dirPath = rest[0] ? assertValidDrivePath(String(rest[0]), { allowEmpty: true }) : '';
    const captainId = await resolveDriveCaptainId(options, runtime);
    const query = options.query ?? options.q;
    const limit = parsePositiveIntOption(options.limit, '--limit');
    const res = await client.listDriveEntries(captainId, {
      path: dirPath || undefined,
      recursive,
      q: query ? String(query) : undefined,
      limit,
    });
    if (isJsonMode(options)) {
      writeJson(runtime, res);
      return 0;
    }
    writeLine(runtime, formatDriveListText(res, colorize, runtime.now()));
    return 0;
  }

  switch (subcommand) {
    case 'put':
    case 'upload': {
      const localArg = rest[0];
      if (!localArg) {
        throw new SilentError('Usage: ton drive put <local-file> [<drive-path>] [--note "..."]');
      }
      const absLocal = resolvePath(runtime.cwd, String(localArg));
      if (!existsSync(absLocal)) {
        throw new SilentError(`Local file not found: ${localArg}`);
      }
      const st = statSync(absLocal);
      if (!st.isFile()) {
        throw new SilentError(`Not a regular file: ${localArg}`);
      }
      const fileName = basename(absLocal);
      const rawDest = rest[1] ? String(rest[1]).trim() : '';
      const destPath = assertValidDrivePath(
        !rawDest ? fileName : rawDest.endsWith('/') ? `${rawDest}${fileName}` : rawDest,
      );

      const captainId = await resolveDriveCaptainId(options, runtime);
      const rawBytes = readFileSync(absLocal);
      const blob = new Blob([rawBytes], options.mime ? { type: String(options.mime) } : undefined);
      const uploaded = await client.uploadDriveFile({
        captainId,
        file: blob,
        path: destPath,
        name: fileName,
        mimeType: options.mime ? String(options.mime) : undefined,
        note: options.note ? String(options.note) : undefined,
      });

      const entry = uploaded.entry;
      const url = entry.url || buildDriveFilePath(captainId, entry.path);
      const markdown = formatDriveMarkdownLink(entry.name, url, entry.mimeType);

      if (isJsonMode(options)) {
        writeJson(runtime, { ...uploaded, url, markdown });
        return 0;
      }
      const tag = uploaded.unchanged ? 'unchanged' : `v${entry.version}`;
      writeLine(
        runtime,
        `Uploaded ${entry.path} (${formatBytes(entry.sizeBytes)}, ${tag})\n  URL:      ${url}\n  Markdown: ${markdown}`,
      );
      return 0;
    }

    case 'get':
    case 'download': {
      const rawDrivePath = rest[0] ? String(rest[0]).trim() : '';
      const entryId = options.entry === undefined ? '' : String(options.entry).trim();
      if (!rawDrivePath && !entryId) {
        throw new SilentError('Usage: ton drive get <drive-path> [-o <local-path|->] [--rev <n>]');
      }
      const captainId = await resolveDriveCaptainId(options, runtime);
      const version = parsePositiveIntOption(options.rev, '--rev');
      const drivePath = entryId
        ? (await client.getSharedDriveFile(captainId, entryId, version ?? 0)).path
        : assertValidDrivePath(rawDrivePath);
      const { bytes, contentType } = await client.fetchDriveFileBytes(captainId, drivePath, { version });
      const outArg = options.output ?? options.o ?? (rest[1] ? String(rest[1]) : undefined);
      // cac/mri parses `-o -` as boolean `true` (bare `-` after a flag); treat both `-` and `true` as stdout.
      if (outArg === '-' || outArg === true) {
        if (runtime.stdoutBytes) {
          runtime.stdoutBytes(bytes);
        } else {
          runtime.stdout(Buffer.from(bytes).toString('utf-8'));
        }
        return 0;
      }
      const outPath = resolvePath(
        runtime.cwd,
        // A folder (`-o dir/`) keeps the file's name.
        outArg ? (String(outArg).endsWith('/') ? `${outArg}${basename(drivePath)}` : String(outArg)) : basename(drivePath) || 'file',
      );
      mkdirSync(dirname(outPath), { recursive: true });
      writeFileSync(outPath, bytes);
      if (isJsonMode(options)) {
        writeJson(runtime, {
          captainId,
          path: drivePath,
          version: version ?? null,
          output: outPath,
          sizeBytes: bytes.byteLength,
          contentType,
        });
        return 0;
      }
      writeLine(runtime, `Saved ${drivePath} (${formatBytes(bytes.byteLength)}) to ${outPath}`);
      return 0;
    }

    case 'link': {
      const rawDrivePath = rest[0] ? String(rest[0]).trim() : '';
      if (!rawDrivePath) {
        throw new SilentError('Usage: ton drive link <drive-path> [--rev <n>] [--markdown] [--alt "..."]');
      }
      const drivePath = assertValidDrivePath(rawDrivePath);
      const captainId = await resolveDriveCaptainId(options, runtime);
      const version = parsePositiveIntOption(options.rev, '--rev');
      const stat = await client.statDriveEntry(captainId, drivePath);
      if (stat.entry.kind !== 'file') {
        throw new SilentError(`Cannot link folder "${stat.entry.path}"; pass a file path`);
      }
      const url = buildDriveFilePath(captainId, stat.entry.path, { version });
      const markdown = formatDriveMarkdownLink(stat.entry.name, url, stat.entry.mimeType, options.alt);
      if (isJsonMode(options)) {
        writeJson(runtime, {
          captainId,
          path: stat.entry.path,
          version: version ?? stat.entry.version,
          mimeType: stat.entry.mimeType,
          isImage: isDriveImage(stat.entry.name, stat.entry.mimeType),
          url,
          markdown,
        });
        return 0;
      }
      writeLine(runtime, options.markdown || options.m ? markdown : url);
      return 0;
    }

    case 'mv':
    case 'move': {
      const rawFrom = rest[0] ? String(rest[0]).trim() : '';
      const rawTo = rest[1] ? String(rest[1]).trim() : '';
      if (!rawFrom || !rawTo) {
        throw new SilentError('Usage: ton drive mv <from-path> <to-path> [--force]');
      }
      const from = assertValidDrivePath(rawFrom);
      const fromBase = from.split('/').pop() || '';
      const to = assertValidDrivePath(rawTo.endsWith('/') && fromBase ? `${rawTo}${fromBase}` : rawTo);
      const captainId = await resolveDriveCaptainId(options, runtime);
      const moved = await client.moveDriveEntry({
        captainId,
        from,
        to,
        overwrite: Boolean(options.force || options.f),
      });
      if (isJsonMode(options)) {
        writeJson(runtime, moved);
        return 0;
      }
      writeLine(runtime, `Moved ${from} -> ${moved.path}`);
      return 0;
    }

    case 'rm':
    case 'remove':
    case 'delete': {
      const rawDrivePath = rest[0] ? String(rest[0]).trim() : '';
      if (!rawDrivePath) {
        throw new SilentError('Usage: ton drive rm <drive-path> [-r|--recursive] [-y|--yes]');
      }
      const drivePath = assertValidDrivePath(rawDrivePath);
      if (recursive) {
        await confirmDestructive(
          runtime,
          options,
          `Recursively delete Drive path "${drivePath}" and all contents under it?`,
          `recursively delete Drive path "${drivePath}"`,
        );
      }
      const captainId = await resolveDriveCaptainId(options, runtime);
      const res = await client.deleteDriveEntry({
        captainId,
        path: drivePath,
        recursive,
      });
      if (isJsonMode(options)) {
        writeJson(runtime, { captainId, path: drivePath, deleted: res.deleted });
        return 0;
      }
      writeLine(runtime, `Removed ${drivePath} (${res.deleted} item${res.deleted === 1 ? '' : 's'})`);
      return 0;
    }

    case 'mkdir': {
      const rawDrivePath = rest[0] ? String(rest[0]).trim() : '';
      if (!rawDrivePath) {
        throw new SilentError('Usage: ton drive mkdir <drive-path>');
      }
      const drivePath = assertValidDrivePath(rawDrivePath);
      const captainId = await resolveDriveCaptainId(options, runtime);
      const folder = await client.createDriveFolder(captainId, drivePath);
      if (isJsonMode(options)) {
        writeJson(runtime, folder);
        return 0;
      }
      writeLine(runtime, `Created folder ${folder.path}/`);
      return 0;
    }

    case 'history':
    case 'versions': {
      const rawDrivePath = rest[0] ? String(rest[0]).trim() : '';
      if (!rawDrivePath) {
        throw new SilentError('Usage: ton drive history <drive-path>');
      }
      const drivePath = assertValidDrivePath(rawDrivePath);
      const captainId = await resolveDriveCaptainId(options, runtime);
      const res = await client.listDriveVersions(captainId, drivePath);
      if (isJsonMode(options)) {
        writeJson(runtime, res);
        return 0;
      }
      writeLine(runtime, formatDriveVersionsText(res.path, res.versions, colorize, runtime.now()));
      return 0;
    }

    case 'stat': {
      const rawDrivePath = rest[0] ? String(rest[0]).trim() : '';
      if (!rawDrivePath) {
        throw new SilentError('Usage: ton drive stat <drive-path>');
      }
      const drivePath = assertValidDrivePath(rawDrivePath);
      const captainId = await resolveDriveCaptainId(options, runtime);
      const res = await client.statDriveEntry(captainId, drivePath);
      if (isJsonMode(options)) {
        writeJson(runtime, res);
        return 0;
      }
      writeLine(runtime, formatDriveEntryStat(res.entry, res.versions, colorize, runtime.now()));
      return 0;
    }

    case 'restore': {
      const rawDrivePath = rest[0] ? String(rest[0]).trim() : '';
      const version = parsePositiveIntOption(options.rev ?? rest[1], '--rev');
      if (!rawDrivePath || !version) {
        throw new SilentError('Usage: ton drive restore <drive-path> --rev <n>');
      }
      const drivePath = assertValidDrivePath(rawDrivePath);
      const captainId = await resolveDriveCaptainId(options, runtime);
      const restored = await client.restoreDriveVersion({ captainId, path: drivePath, version });
      if (isJsonMode(options)) {
        writeJson(runtime, restored);
        return 0;
      }
      writeLine(runtime, `Restored ${restored.path} from v${version} as v${restored.version}`);
      return 0;
    }

    default:
      throw new SilentError(
        `Unknown drive subcommand "${subcommand}". Use: ls, put, get, link, mv, rm, mkdir, history, stat, restore (run "ton help drive").`,
      );
  }
};

export const registerDriveCommand = (cli: CAC, runtime: TonCommandRuntime): void => {
  cli
    .command('drive [...args]', "Manage a captain's shared Drive (put, ls, get, link, mv, rm, history)")
    .alias('drv')
    .option('--bot <id>', 'Captain ID or code (default: $TON618_CAPTAIN_ID / $TON618_BOT_ID)')
    .option('-r, --recursive', 'List or remove folders recursively')
    .option('-q, --query <text>', 'Filter entries by name or path (ls)')
    .option('-o, --output [path]', 'Local output path, or - for stdout (get)')
    .option('--note <text>', 'Version note (put)')
    .option('--mime <type>', 'Override MIME type (put)')
    .option('--entry <id>', 'A file by its id, as a message hands it over, instead of its path (get)')
    .option('--rev <n>', 'Historical version number (get, link, restore)')
    .option('-f, --force', 'Overwrite destination file if it exists (mv)')
    .option('-m, --markdown', 'Print a Markdown image/link snippet instead of the bare URL (link)')
    .option('--alt <text>', 'Alt/link label for --markdown (link)')
    .option('--limit <n>', 'Maximum entries returned (ls)')
    .option('-y, --yes', 'Skip recursive delete confirmation (rm -r; required with --ai or without a TTY)')
    .action(async (args: string[], options: DriveCommandOptions) => {
      await runDriveCommand(args, options, runtime);
    });
};
