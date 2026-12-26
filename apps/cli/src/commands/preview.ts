import {
  closeSync,
  constants,
  existsSync,
  fstatSync,
  lstatSync,
  openSync,
  readSync,
  realpathSync,
} from 'node:fs';
import { homedir } from 'node:os';
import path from 'node:path';
import type { CAC } from 'cac';
import type { SandboxPreview, SandboxPreviewVisibility } from '@ton618/core';
import pc from 'picocolors';
import { isJsonMode, shouldColorize } from '../cli/ai-mode';
import { writeJson, writeLine } from '../cli/ai-output';
import { optInt, optString } from '../cli/args';
import { SilentError } from '../errors';
import { resolveCurrentThreadId, type TonCommandRuntime } from '../runtime';
import { formatBytes, renderTable } from '../ui/format';

const MAX_HTML_PREVIEW_BYTES = 20 * 1024 * 1024; // 20 MiB

// Reserved system ports rejected before sending a request (L-1: generic client message).
const RESERVED_PREVIEW_PORTS = new Set<number>([22, 5900, 6080, 18443, 18618, 18873, 49983]);

const VALID_VISIBILITIES = new Set<SandboxPreviewVisibility>(['link', 'workspace', 'private']);

const WHO_CAN_OPEN: Record<SandboxPreviewVisibility, string> = {
  workspace: 'for people who can open this thread',
  link: 'for anyone with the link',
  private: 'only for its owner',
};

// Top-level system or multi-user directories that must NEVER be treated as a trusted workspace root (M-5).
const FORBIDDEN_ROOTS = new Set<string>([
  '/',
  '/bin',
  '/dev',
  '/etc',
  '/home',
  '/lib',
  '/lib64',
  '/opt',
  '/private',
  '/private/etc',
  '/private/tmp',
  '/private/var',
  '/proc',
  '/root',
  '/run',
  '/sbin',
  '/srv',
  '/sys',
  '/tmp',
  '/usr',
  '/var',
  '/Applications',
  '/Library',
  '/System',
  '/Users',
  '/Volumes',
]);

const FORBIDDEN_SYSTEM_PREFIXES = ['/etc/', '/proc/', '/sys/', '/dev/', '/private/etc/', '/System/', '/Library/'];

function validateCliPort(port: number): void {
  if (!Number.isInteger(port) || port <= 0 || port > 65535) {
    throw new SilentError(`Invalid port ${port}: must be 80 or between 1024 and 65535.`);
  }
  if (RESERVED_PREVIEW_PORTS.has(port) || (port !== 80 && port < 1024)) {
    throw new SilentError(`Port ${port} is a reserved system port and cannot be exposed.`);
  }
}

function parseVisibility(raw: string | undefined): SandboxPreviewVisibility | undefined {
  if (!raw) return undefined;
  const v = raw.trim().toLowerCase() as SandboxPreviewVisibility;
  if (!VALID_VISIBILITIES.has(v)) {
    throw new SilentError(`Invalid --visibility "${raw}": expected link, workspace, or private.`);
  }
  return v;
}

/**
 * Returns true iff realDir is a concrete workspace/Drive directory and NOT the filesystem root,
 * user home root, or a sensitive OS/system directory (M-5).
 */
export function isSafeWorkspaceRoot(realDir: string): boolean {
  const normalized = path.resolve(realDir);
  if (normalized === path.parse(normalized).root) return false;
  if (FORBIDDEN_ROOTS.has(normalized)) return false;
  for (const prefix of FORBIDDEN_SYSTEM_PREFIXES) {
    if (normalized.startsWith(prefix)) return false;
  }
  try {
    const realHome = realpathSync(homedir());
    if (normalized === realHome) return false;
  } catch {
    if (normalized === path.resolve(homedir())) return false;
  }
  // Allow dedicated sandbox mount `/workspace` (depth 1); require depth >= 2 elsewhere.
  if (normalized === '/workspace') return true;
  const segments = normalized.split(path.sep).filter(Boolean);
  return segments.length >= 2;
}

function resolveAllowedRoots(runtime: TonCommandRuntime): string[] {
  // Prefer runtime-declared workspace/Drive roots; validate EVERY root through isSafeWorkspaceRoot
  // so `/` or system dirs from cwd or env overrides are never trusted (M-5).
  const explicit = [
    runtime.env.TON618_WORKTREE_PATH,
    runtime.env.TON618_PROJECT_DIR,
    runtime.env.TON618_DRIVE_DIR,
    '/workspace',
  ].filter((v): v is string => typeof v === 'string' && v.trim().length > 0);

  const candidates = [...explicit, runtime.cwd];
  const roots: string[] = [];
  for (const dir of candidates) {
    try {
      if (!existsSync(dir)) continue;
      const real = realpathSync(dir);
      if (isSafeWorkspaceRoot(real) && !roots.includes(real)) {
        roots.push(real);
      }
    } catch {
      // ignore inaccessible candidate root
    }
  }
  return roots;
}

function isWithinRoot(realTarget: string, realRoot: string): boolean {
  if (realTarget === realRoot) return true;
  const prefix = realRoot.endsWith(path.sep) ? realRoot : `${realRoot}${path.sep}`;
  return realTarget.startsWith(prefix);
}

/**
 * Resolves, validates, opens with O_NOFOLLOW, fstat-checks, and reads a local HTML file for
 * `ton preview expose --file <path>` (M-5). Fails closed on filesystem roots, symlink escapes,
 * non-regular files, non-HTML extensions, and files exceeding 20 MiB.
 */
export function readSafePreviewHtmlFile(
  rawFile: string,
  runtime: TonCommandRuntime
): { realPath: string; displayPath: string; sizeBytes: number; bytes: Uint8Array<ArrayBuffer> } {
  const trimmed = rawFile.trim();
  if (!trimmed) {
    throw new SilentError('Provide a path to an HTML file with --file <path>.');
  }
  const roots = resolveAllowedRoots(runtime);
  if (roots.length === 0) {
    throw new SilentError(
      'Refusing to expose file: current directory is not inside a trusted workspace or Drive root.'
    );
  }
  const abs = path.isAbsolute(trimmed) ? path.resolve(trimmed) : path.resolve(runtime.cwd, trimmed);
  if (!existsSync(abs)) {
    throw new SilentError(`File not found: ${trimmed}`);
  }
  let realPath: string;
  try {
    realPath = realpathSync(abs);
  } catch {
    throw new SilentError(`Could not resolve file path: ${trimmed}`);
  }

  const matchingRoot = roots.find((r) => isWithinRoot(realPath, r));
  if (!matchingRoot) {
    throw new SilentError(
      `Refusing to expose "${trimmed}": resolved path escapes the trusted workspace/Drive root.`
    );
  }

  const ext = path.extname(realPath).toLowerCase();
  if (ext !== '.html' && ext !== '.htm') {
    throw new SilentError(
      `HTML preview file must have a .html or .htm extension (got "${ext || 'none'}").`
    );
  }

  // Open the validated real path with O_NOFOLLOW and verify regular file + size via fstat on the fd.
  const openFlags = constants.O_RDONLY | (constants.O_NOFOLLOW ?? 0);
  let fd: number;
  try {
    fd = openSync(realPath, openFlags);
  } catch {
    throw new SilentError(`Could not safely open "${trimmed}" (symlink or unreadable file).`);
  }

  try {
    const st = fstatSync(fd);
    const pathStat = lstatSync(realPath);
    const parentReal = realpathSync(path.dirname(realPath));
    // L-1: Re-verify inode identity (dev + ino), non-symlink type, and parent-directory containment
    // AFTER opening with O_NOFOLLOW to close TOCTOU parent-symlink swaps.
    if (!st.isFile() || !pathStat.isFile()) {
      throw new SilentError(`"${trimmed}" is not a regular file.`);
    }
    if (st.dev !== pathStat.dev || st.ino !== pathStat.ino) {
      throw new SilentError(`Refusing to expose "${trimmed}": file changed during validation.`);
    }
    if (!isWithinRoot(parentReal, matchingRoot)) {
      throw new SilentError(
        `Refusing to expose "${trimmed}": parent directory escaped the trusted workspace/Drive root.`
      );
    }
    if (st.size === 0) {
      throw new SilentError(`HTML preview file "${trimmed}" is empty.`);
    }
    if (st.size > MAX_HTML_PREVIEW_BYTES) {
      throw new SilentError(
        `HTML preview file "${trimmed}" (${formatBytes(st.size)}) exceeds the 20 MiB limit.`
      );
    }

    const chunks: Buffer[] = [];
    const scratch = Buffer.allocUnsafe(64 * 1024);
    let total = 0;
    for (;;) {
      const n = readSync(fd, scratch, 0, scratch.length, null);
      if (n <= 0) break;
      total += n;
      if (total > MAX_HTML_PREVIEW_BYTES) {
        throw new SilentError(`HTML preview file "${trimmed}" exceeds the 20 MiB limit.`);
      }
      chunks.push(Buffer.from(scratch.subarray(0, n)));
    }
    if (total === 0) {
      throw new SilentError(`HTML preview file "${trimmed}" is empty.`);
    }

    const rel = path.relative(matchingRoot, realPath).split(path.sep).join('/');
    const displayPath = rel && !rel.startsWith('..') ? rel : path.basename(realPath);
    const joined = Buffer.concat(chunks, total);
    const bytes = new Uint8Array(new ArrayBuffer(joined.byteLength));
    bytes.set(joined);
    return {
      realPath,
      displayPath,
      sizeBytes: total,
      bytes,
    };
  } finally {
    closeSync(fd);
  }
}

/** Convenience alias preserving metadata inspection in tests. */
export function resolveSafePreviewHtmlFile(
  rawFile: string,
  runtime: TonCommandRuntime
): { realPath: string; displayPath: string; sizeBytes: number } {
  const { realPath, displayPath, sizeBytes } = readSafePreviewHtmlFile(rawFile, runtime);
  return { realPath, displayPath, sizeBytes };
}

function previewUrlForOutput(preview: SandboxPreview, apiUrl: string): string {
  if (/^https?:\/\//i.test(preview.url)) return preview.url;
  const base = apiUrl.replace(/\/+$/, '');
  const p = preview.path || `/sandbox-preview/${preview.id}`;
  return `${base}${p.startsWith('/') ? p : `/${p}`}`;
}

function formatState(state: SandboxPreview['state'], color: boolean): string {
  if (!color) return state;
  if (state === 'awake') return pc.green(state);
  if (state === 'waking') return pc.yellow(state);
  return pc.dim(state);
}

export async function runPreviewCommand(
  args: string[],
  options: Record<string, unknown>,
  runtime: TonCommandRuntime
): Promise<number> {
  const [subRaw, ...rest] = args;
  const sub = (subRaw ?? 'ls').toLowerCase();
  const jsonMode = isJsonMode(options);
  const color = shouldColorize(options, runtime);
  const client = runtime.createClient(options);
  const apiUrl = runtime.resolveApiUrl(options);

  if (sub === 'expose' || sub === 'add' || sub === 'create') {
    const port = optInt(options.port, '--port', 1, 65535);
    const file = optString(options.file);
    const title = optString(options.title);
    const visibility = parseVisibility(optString(options.visibility));

    if (port !== undefined && file) {
      throw new SilentError('Specify either --port <n> or --file <path>, not both.');
    }
    if (port === undefined && !file) {
      throw new SilentError(
        'Usage: ton preview expose --port <n> [--title "..."] | --file <path> [--title "..."]'
      );
    }

    let preview: SandboxPreview;
    if (port !== undefined) {
      validateCliPort(port);
      preview = await client.previews.exposePort({ port, title, visibility });
    } else {
      const resolved = readSafePreviewHtmlFile(file!, runtime);
      const blob = new Blob([resolved.bytes], { type: 'text/html; charset=utf-8' });
      preview = await client.previews.exposeHtml({
        file: blob,
        filePath: resolved.displayPath,
        title,
        visibility,
      });
    }

    const fullUrl = previewUrlForOutput(preview, apiUrl);
    if (jsonMode) {
      writeJson(runtime, { ...preview, url: fullUrl });
      return 0;
    }

    const targetLabel =
      preview.kind === 'port' ? `Port ${preview.port}` : preview.filePath || 'HTML';
    writeLine(
      runtime,
      `${color ? pc.bold('Exposed preview') : 'Exposed preview'}  ${targetLabel}  ${preview.title}`
    );
    writeLine(runtime, `  URL:   ${fullUrl}`);
    writeLine(runtime, `  ID:    ${preview.id}`);
    writeLine(runtime, `  State: ${formatState(preview.state, color)}`);
    writeLine(runtime, `  Opens: ${WHO_CAN_OPEN[preview.visibility]}`);
    if (preview.note) writeLine(runtime, preview.note);
    return 0;
  }

  if (sub === 'ls' || sub === 'list') {
    const threadOpt = optString(options.thread) ?? resolveCurrentThreadId(runtime);
    const includeRevoked = Boolean(options.all);
    const res = threadOpt
      ? await client.previews.listByThread(threadOpt, { includeRevoked })
      : await client.previews.list({ includeRevoked });

    if (jsonMode) {
      writeJson(runtime, res);
      return 0;
    }
    if (res.previews.length === 0) {
      writeLine(runtime, 'No exposed previews.');
      return 0;
    }
    const rows = res.previews.map((p) => [
      p.id.slice(0, 10),
      p.kind === 'port' ? `port:${p.port}` : 'html',
      p.title,
      formatState(p.state, color),
      previewUrlForOutput(p, apiUrl),
    ]);
    writeLine(runtime, renderTable(['ID', 'KIND', 'TITLE', 'STATE', 'URL'], rows, color));
    return 0;
  }

  if (sub === 'rm' || sub === 'revoke' || sub === 'delete') {
    const id = rest[0]?.trim();
    if (!id) {
      throw new SilentError('Usage: ton preview rm <id>');
    }
    const revoked = await client.previews.revoke(id);
    if (jsonMode) {
      writeJson(runtime, revoked);
      return 0;
    }
    writeLine(runtime, `Revoked preview ${revoked.id} (${revoked.title}).`);
    return 0;
  }

  throw new SilentError(`Unknown preview subcommand "${subRaw}". Try: expose, ls, rm.`);
}

export const registerPreviewCommand = (cli: CAC, runtime: TonCommandRuntime): void => {
  cli
    .command('preview [...args]', 'Expose and manage isolated sandbox previews (expose, ls, rm)')
    .alias('previews')
    .option('--port <n>', 'Cloud sandbox HTTP service port to expose (80 or 1024-65535)')
    .option('--file <path>', 'Local HTML file (.html/.htm, max 20 MiB) to snapshot and expose')
    .option('--title <text>', 'Display title for the preview card and tab')
    .option('--visibility <level>', 'Who can open it: workspace (people who can open the thread, the default for --port), link (anyone with the link, the default for --file), or private (only its owner). For a port, only a person can choose link')
    .option('--thread <id>', 'Thread ID to list previews for (ls)')
    .option('--all', 'Include revoked previews (ls)')
    .option('--json', 'Output JSON')
    .option('--ai', 'Output compact machine-readable JSON')
    .option('--api-url <url>', 'Ton618 server URL')
    .option('--token <token>', 'Auth bearer token')
    .action(async (args: string[], options: Record<string, unknown>) => {
      const code = await runPreviewCommand(args ?? [], options, runtime);
      if (code !== 0) process.exitCode = code;
    });
};
