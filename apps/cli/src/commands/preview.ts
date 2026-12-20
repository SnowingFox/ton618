import { existsSync, readFileSync, realpathSync, statSync } from 'node:fs';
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

const FORBIDDEN_PREVIEW_PORTS: Readonly<Record<number, string>> = {
  22: 'SSH',
  5900: 'VNC desktop',
  6080: 'desktop websockify',
  18443: 'host TLS relay',
  18618: 'host API relay',
  18873: 'host rsync relay',
  49983: 'sandbox envd control plane',
};

const VALID_VISIBILITIES = new Set<SandboxPreviewVisibility>(['link', 'workspace', 'private']);

function validateCliPort(port: number): void {
  if (!Number.isInteger(port) || port <= 0 || port > 65535) {
    throw new SilentError(`Invalid port ${port}: must be 80 or between 1024 and 65535.`);
  }
  const blocked = FORBIDDEN_PREVIEW_PORTS[port];
  if (blocked) {
    throw new SilentError(`Port ${port} is reserved (${blocked}) and cannot be exposed.`);
  }
  if (port !== 80 && port < 1024) {
    throw new SilentError(`Privileged port ${port} cannot be exposed; use port 80 or 1024-65535.`);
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

function resolveAllowedRoots(runtime: TonCommandRuntime): string[] {
  const candidates = [
    runtime.cwd,
    runtime.env.TON618_WORKTREE_PATH,
    runtime.env.TON618_PROJECT_DIR,
    runtime.env.TON618_DRIVE_DIR,
    '/workspace',
  ].filter((v): v is string => typeof v === 'string' && v.trim().length > 0);

  const roots: string[] = [];
  for (const dir of candidates) {
    try {
      if (existsSync(dir)) {
        const real = realpathSync(dir);
        if (!roots.includes(real)) roots.push(real);
      }
    } catch {
      // ignore inaccessible optional roots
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
 * Resolves and validates a local HTML file for `ton preview expose --file <path>`.
 * Rejects path traversal and symlinks that escape the thread's workspace or Captain Drive.
 */
export function resolveSafePreviewHtmlFile(
  rawFile: string,
  runtime: TonCommandRuntime
): { realPath: string; displayPath: string; sizeBytes: number } {
  const trimmed = rawFile.trim();
  if (!trimmed) {
    throw new SilentError('Provide a path to an HTML file with --file <path>.');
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

  const roots = resolveAllowedRoots(runtime);
  const matchingRoot = roots.find((r) => isWithinRoot(realPath, r));
  if (!matchingRoot) {
    throw new SilentError(
      `Refusing to expose "${trimmed}": resolved path escapes the workspace/Drive root.`
    );
  }

  const st = statSync(realPath);
  if (!st.isFile()) {
    throw new SilentError(`"${trimmed}" is not a regular file.`);
  }
  const ext = path.extname(realPath).toLowerCase();
  if (ext !== '.html' && ext !== '.htm') {
    throw new SilentError(`HTML preview file must have a .html or .htm extension (got "${ext || 'none'}").`);
  }
  if (st.size === 0) {
    throw new SilentError(`HTML preview file "${trimmed}" is empty.`);
  }
  if (st.size > MAX_HTML_PREVIEW_BYTES) {
    throw new SilentError(
      `HTML preview file "${trimmed}" (${formatBytes(st.size)}) exceeds the 20 MiB limit.`
    );
  }

  const rel = path.relative(matchingRoot, realPath).split(path.sep).join('/');
  const displayPath = rel && !rel.startsWith('..') ? rel : path.basename(realPath);
  return { realPath, displayPath, sizeBytes: st.size };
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
      const resolved = resolveSafePreviewHtmlFile(file!, runtime);
      const bytes = readFileSync(resolved.realPath);
      const blob = new Blob([bytes], { type: 'text/html; charset=utf-8' });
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
    .option('--visibility <level>', 'Access visibility: link (default), workspace, or private')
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
