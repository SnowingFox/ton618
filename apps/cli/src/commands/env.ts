import { mkdirSync, readFileSync, writeFileSync } from 'node:fs';
import { dirname, isAbsolute, resolve } from 'node:path';
import type {
  Environment,
  EnvironmentSpec,
  EnvironmentVersion,
  Prebuild,
} from '@galaxia/core/protocol';
import type { CAC } from 'cac';
import pc from 'picocolors';
import { isAICommand, isJsonMode, shouldColorize } from '../cli/ai-mode';
import { writeJson, writeLine } from '../cli/ai-output';
import { withApiHints } from '../cli/api-errors';
import { optInt, optString } from '../cli/args';
import { isFullId, matchByPrefix } from '../cli/resolve';
import { SilentError } from '../errors';
import {
  resolveProjectId,
  type GlobalCliOptions,
  type GalaxiaCommandRuntime,
} from '../runtime';
import { paint, uniquePrefixes, type Tone } from '../ui/cloud';
import {
  formatDuration,
  formatRelativeTime,
  renderTable,
  shortId,
  truncate,
} from '../ui/format';

export type EnvCommandOptions = GlobalCliOptions & {
  project?: string | number;
  file?: string;
  note?: string | number;
  out?: string;
  test?: boolean;
  wait?: boolean;
  waitTimeout?: number;
};

type Client = ReturnType<GalaxiaCommandRuntime['createClient']>;

const USAGE =
  'galaxia env <show|edit|export|versions|rollback|sync|prebuild|prebuilds|prebuild-log> [...args] [--project <id|name>]';

const PREBUILD_DONE = new Set(['ready', 'failed', 'superseded', 'test']);
const DEFAULT_WAIT_TIMEOUT_SEC = 3600;
const WAIT_POLL_MS = 3000;

// ── Project / environment resolution ─────────────────────────────────────

/**
 * The project an `env` command targets: `--project`, else `$GALAXIA_PROJECT_ID` (set inside
 * every galaxia thread), else the workspace's only active project.
 */
export const resolveEnvProjectId = async (
  client: Client,
  options: EnvCommandOptions,
  runtime: GalaxiaCommandRuntime
): Promise<string> => {
  const explicit = optString(options.project);
  if (explicit) return resolveProjectId(client, explicit);
  const fromEnv = runtime.env.GALAXIA_PROJECT_ID?.trim();
  if (fromEnv) return fromEnv;
  const projects = (await client.listProjects()).filter((p) => !p.archived);
  if (projects.length === 1) return projects[0]!.id;
  if (projects.length === 0) {
    throw new SilentError('No projects yet. Create one with `galaxia projects create` first.');
  }
  const names = projects
    .slice(0, 6)
    .map((p) => `${p.name} (${shortId(p.id)})`)
    .join(', ');
  throw new SilentError(
    `Several projects exist; pick one with --project <id|name>: ${names}${projects.length > 6 ? ', …' : ''}`
  );
};

const loadEnvironment = async (
  client: Client,
  options: EnvCommandOptions,
  runtime: GalaxiaCommandRuntime
): Promise<Environment> =>
  client.getProjectEnvironment(await resolveEnvProjectId(client, options, runtime));

// ── setup.json validation ────────────────────────────────────────────────

const isObject = (v: unknown): v is Record<string, unknown> =>
  typeof v === 'object' && v !== null && !Array.isArray(v);

const checkString = (
  errors: string[],
  obj: Record<string, unknown>,
  key: string,
  path: string,
  required = false
) => {
  const v = obj[key];
  if (v === undefined) {
    if (required) errors.push(`${path}.${key} is required`);
    return;
  }
  if (typeof v !== 'string' || (required && !v.trim())) {
    errors.push(`${path}.${key} must be a${required ? ' non-empty' : ''} string`);
  }
};

const checkInt = (
  errors: string[],
  obj: Record<string, unknown>,
  key: string,
  path: string,
  min: number,
  max: number
) => {
  const v = obj[key];
  if (v === undefined) return;
  if (typeof v !== 'number' || !Number.isInteger(v) || v < min || v > max) {
    errors.push(`${path}.${key} must be a whole number ${min}..${max}`);
  }
};

const checkBool = (errors: string[], obj: Record<string, unknown>, key: string, path: string) => {
  const v = obj[key];
  if (v !== undefined && typeof v !== 'boolean') errors.push(`${path}.${key} must be true or false`);
};

const checkTasks = (
  errors: string[],
  value: unknown,
  path: string,
  withTimeout: boolean
) => {
  if (value === undefined) return;
  if (!Array.isArray(value)) {
    errors.push(`${path} must be an array`);
    return;
  }
  value.forEach((task, i) => {
    const at = `${path}[${i}]`;
    if (!isObject(task)) {
      errors.push(`${at} must be an object`);
      return;
    }
    checkString(errors, task, 'name', at, true);
    checkString(errors, task, 'command', at, true);
    checkString(errors, task, 'cwd', at);
    checkInt(errors, task, 'port', at, 1, 65535);
    if (withTimeout) checkInt(errors, task, 'timeout', at, 1, 3600);
  });
};

/**
 * Validate a `.galaxia/setup.json` document (format_version 1) and return it as an
 * {@link EnvironmentSpec}. Accepts a bare spec, or an `Environment`/`{spec}` wrapper as
 * printed by `galaxia env show --json`. Throws a SilentError listing every problem.
 */
export const parseSetupJson = (text: string, source: string): EnvironmentSpec => {
  let parsed: unknown;
  try {
    parsed = JSON.parse(text);
  } catch (error) {
    throw new SilentError(
      `${source} is not valid JSON: ${error instanceof Error ? error.message : String(error)}`
    );
  }
  const doc = isObject(parsed) && isObject(parsed.spec) ? parsed.spec : parsed;
  if (!isObject(doc)) {
    throw new SilentError(`${source} must contain a JSON object (the setup.json spec).`);
  }

  const errors: string[] = [];
  const fv = doc.format_version;
  if (fv === undefined) errors.push('format_version is required (use 1)');
  else if (fv !== 1) errors.push(`format_version must be 1 (got ${JSON.stringify(fv)})`);
  checkString(errors, doc, 'size', 'spec');
  checkString(errors, doc, 'image', 'spec');

  if (!Array.isArray(doc.repositories)) {
    errors.push('repositories must be an array (use [] for none)');
  } else {
    doc.repositories.forEach((repo, i) => {
      const at = `repositories[${i}]`;
      if (!isObject(repo)) {
        errors.push(`${at} must be an object`);
        return;
      }
      checkString(errors, repo, 'url', at, true);
      checkString(errors, repo, 'branch', at);
      checkString(errors, repo, 'path', at);
      checkBool(errors, repo, 'lazy', at);
      checkBool(errors, repo, 'prebuild', at);
      if (repo.scripts !== undefined) {
        if (!isObject(repo.scripts)) errors.push(`${at}.scripts must be an object`);
        else {
          checkString(errors, repo.scripts, 'initialize', `${at}.scripts`);
          checkString(errors, repo.scripts, 'refresh', `${at}.scripts`);
        }
      }
      if (repo.timeouts !== undefined) {
        if (!isObject(repo.timeouts)) errors.push(`${at}.timeouts must be an object`);
        else {
          checkInt(errors, repo.timeouts, 'initialize', `${at}.timeouts`, 60, 3600);
          checkInt(errors, repo.timeouts, 'refresh', `${at}.timeouts`, 60, 3600);
        }
      }
    });
  }

  checkTasks(errors, doc.startup, 'startup', true);
  checkTasks(errors, doc.commands, 'commands', false);

  if (doc.env !== undefined) {
    if (!isObject(doc.env)) errors.push('env must be an object of string values');
    else {
      for (const [k, v] of Object.entries(doc.env)) {
        if (typeof v !== 'string') errors.push(`env.${k} must be a string`);
      }
    }
  }

  if (doc.prebuild !== undefined) {
    if (!isObject(doc.prebuild)) errors.push('prebuild must be an object like {"enabled": false}');
    else {
      if (typeof doc.prebuild.enabled !== 'boolean') errors.push('prebuild.enabled must be true or false');
      checkBool(errors, doc.prebuild, 'smallerSizes', 'prebuild');
    }
  }

  if (errors.length > 0) {
    throw new SilentError(
      `${source} is not a valid setup.json:\n${errors.map((e) => `  - ${e}`).join('\n')}`
    );
  }
  return {
    ...(doc as unknown as EnvironmentSpec),
    prebuild: (doc.prebuild as EnvironmentSpec['prebuild'] | undefined) ?? { enabled: false },
  };
};

/** Serialise a spec in the `.galaxia/setup.json` layout (2-space JSON, trailing newline). */
export const formatSetupJson = (spec: EnvironmentSpec): string =>
  `${JSON.stringify(spec, null, 2)}\n`;

// ── Text formatting ──────────────────────────────────────────────────────

const prebuildTone = (status: string): Tone =>
  status === 'ready'
    ? 'good'
    : status === 'failed'
      ? 'bad'
      : status === 'queued' || status === 'building'
        ? 'warn'
        : 'muted';

export const formatEnvironmentText = (
  env: Environment,
  colorize: boolean,
  now: Date
): string => {
  const bold = (s: string) => (colorize ? pc.bold(s) : s);
  const dim = (s: string) => (colorize ? pc.dim(s) : s);
  const spec = env.spec;
  const cur = env.currentPrebuild;
  const lines = [
    `${bold(`Environment ${env.name}`)} ${dim(env.id)}`,
    `  project:   ${env.projectId ?? '-'}`,
    `  version:   v${env.currentVersion}   source: ${env.source === 'repo' ? 'repo (.galaxia/setup.json)' : 'app'}   updated: ${formatRelativeTime(env.updatedAt, now)}`,
    `  prebuild:  ${env.prebuildEnabled ? 'enabled' : 'disabled'}${cur ? `   current: ${shortId(cur.id)} ${paint(cur.status, prebuildTone(cur.status), colorize)} (v${cur.envVersion}, ${formatRelativeTime(cur.completedAt ?? cur.createdAt, now)})` : ''}`,
    `  size:      ${spec.size || 'default'}${spec.image ? `   image: ${spec.image}` : ''}`,
  ];

  const repos = spec.repositories ?? [];
  lines.push('');
  if (repos.length === 0) {
    lines.push(`${bold('Repositories (0):')} ${dim('none')}`);
  } else {
    lines.push(bold(`Repositories (${repos.length}):`));
    lines.push(
      renderTable(
        ['URL', 'BRANCH', 'PATH', 'SCRIPTS', 'FLAGS'],
        repos.map((r) => [
          truncate(r.url, 48),
          r.branch || 'default',
          r.path || '-',
          [r.scripts?.initialize ? 'initialize' : '', r.scripts?.refresh ? 'refresh' : '']
            .filter(Boolean)
            .join(',') || '-',
          [r.lazy ? 'lazy' : '', r.prebuild === false ? 'no-prebuild' : ''].filter(Boolean).join(',') || '-',
        ]),
        colorize
      )
    );
  }

  const startup = spec.startup ?? [];
  if (startup.length > 0) {
    lines.push('');
    lines.push(bold(`Startup tasks (${startup.length}):`));
    for (const t of startup) {
      lines.push(`  ${t.name}: ${truncate(t.command, 60)}${t.port ? `  (port ${t.port})` : ''}`);
    }
  }
  const commands = spec.commands ?? [];
  if (commands.length > 0) {
    lines.push('');
    lines.push(bold(`Commands (${commands.length}):`));
    for (const c of commands) {
      lines.push(`  ${c.name}: ${truncate(c.command, 60)}${c.port ? `  (port ${c.port})` : ''}`);
    }
  }
  const envVars = Object.keys(spec.env ?? {}).sort();
  if (envVars.length > 0) {
    lines.push('');
    lines.push(`${bold(`Env vars (${envVars.length}):`)} ${envVars.join(', ')}`);
  }
  lines.push('');
  lines.push(dim('Edit: galaxia env export --out .galaxia/setup.json, change it, then galaxia env edit --file .galaxia/setup.json'));
  return lines.join('\n');
};

export const formatVersionsText = (
  versions: EnvironmentVersion[],
  current: number | undefined,
  colorize: boolean,
  now: Date
): string => {
  const bold = (s: string) => (colorize ? pc.bold(s) : s);
  if (versions.length === 0) return `${bold('Versions (0):')}\n  (no versions)`;
  return [
    bold(`Versions (${versions.length}):`),
    renderTable(
      ['VERSION', 'AUTHOR', 'REPOS', 'CREATED', 'NOTE'],
      versions.map((v) => [
        `v${v.version}${v.version === current ? ' *' : ''}`,
        truncate(v.author || '-', 20),
        String(v.spec?.repositories?.length ?? 0),
        formatRelativeTime(v.createdAt, now),
        truncate(v.note || '', 48),
      ]),
      colorize
    ),
  ].join('\n');
};

export const formatPrebuildsText = (
  prebuilds: Prebuild[],
  colorize: boolean,
  now: Date
): string => {
  const bold = (s: string) => (colorize ? pc.bold(s) : s);
  if (prebuilds.length === 0) {
    return `${bold('Prebuilds (0):')}\n  (none; start one with \`galaxia env prebuild\`)`;
  }
  const ids = uniquePrefixes(prebuilds.map((p) => p.id));
  return [
    bold(`Prebuilds (${prebuilds.length}):`),
    renderTable(
      ['ID', 'STATUS', 'CURRENT', 'VERSION', 'TRIGGER', 'PROVIDER', 'TIER', 'DURATION', 'CREATED'],
      prebuilds.map((p) => [
        ids.get(p.id) ?? shortId(p.id),
        paint(p.status, prebuildTone(p.status), colorize),
        p.isCurrent ? 'yes' : '',
        `v${p.envVersion}`,
        p.trigger,
        p.provider,
        p.sizeTier || '-',
        p.durationMs > 0 ? formatDuration(p.durationMs) : '-',
        formatRelativeTime(p.createdAt, now),
      ]),
      colorize
    ),
  ].join('\n');
};

// ── Prebuild wait ────────────────────────────────────────────────────────

const waitForPrebuild = async (
  client: Client,
  first: Prebuild,
  options: EnvCommandOptions,
  runtime: GalaxiaCommandRuntime
): Promise<number> => {
  const json = isJsonMode(options);
  const live = !json && runtime.isTTY && !isAICommand(options, runtime);
  const timeoutSec =
    typeof options.waitTimeout === 'number' && options.waitTimeout > 0
      ? options.waitTimeout
      : DEFAULT_WAIT_TIMEOUT_SEC;
  const startMs = runtime.now().getTime();
  const deadline = startMs + timeoutSec * 1000;
  let prebuild = first;
  let last = '';

  while (true) {
    if (!json) {
      if (live) {
        runtime.stdout(
          `\r\x1b[2KPrebuild ${shortId(prebuild.id)}: ${prebuild.status}  ${formatDuration(runtime.now().getTime() - startMs)}`
        );
      } else if (prebuild.status !== last) {
        writeLine(runtime, `Prebuild ${shortId(prebuild.id)}: ${prebuild.status}`);
        last = prebuild.status;
      }
    }
    if (PREBUILD_DONE.has(prebuild.status)) {
      if (live) runtime.stdout('\r\x1b[2K');
      const failed = prebuild.status === 'failed';
      if (json) {
        writeJson(runtime, prebuild);
      } else if (failed) {
        const tail = (prebuild.log ?? '').trimEnd().split('\n').slice(-20).join('\n');
        runtime.stderr(
          `Prebuild ${shortId(prebuild.id)} failed${prebuild.error ? `: ${prebuild.error}` : ''}.${tail ? `\nLast log lines:\n${tail}` : ''}\nFull log: galaxia env prebuild-log ${shortId(prebuild.id)}\n`
        );
      } else {
        writeLine(
          runtime,
          `Prebuild ${shortId(prebuild.id)} ${prebuild.status}${prebuild.durationMs > 0 ? ` in ${formatDuration(prebuild.durationMs)}` : ''}${prebuild.isCurrent ? ' (now current)' : ''}.`
        );
      }
      return failed ? 1 : 0;
    }
    if (runtime.now().getTime() >= deadline) {
      if (live) runtime.stdout('\r\x1b[2K');
      if (json) writeJson(runtime, { timedOut: true, prebuild });
      else
        runtime.stderr(
          `Timed out after ${formatDuration(timeoutSec * 1000)} waiting for prebuild ${shortId(prebuild.id)} (still ${prebuild.status}).\n`
        );
      return 1;
    }
    await runtime.sleep(WAIT_POLL_MS);
    prebuild = await client.getPrebuild(prebuild.id);
  }
};

// ── Command ──────────────────────────────────────────────────────────────

const readSetupFile = (path: string, runtime: GalaxiaCommandRuntime): { text: string; abs: string } => {
  const abs = isAbsolute(path) ? path : resolve(runtime.cwd, path);
  try {
    return { text: readFileSync(abs, 'utf-8'), abs };
  } catch (error) {
    throw new SilentError(
      `Cannot read ${path}: ${error instanceof Error ? error.message : String(error)}`
    );
  }
};

export const runEnvCommand = async (
  args: string[],
  options: EnvCommandOptions,
  runtime: GalaxiaCommandRuntime
): Promise<number> => {
  const [subcommand, ...rest] = args;
  const client = runtime.createClient(options);
  const colorize = shouldColorize(options, runtime);
  const now = runtime.now();
  const json = isJsonMode(options);
  const ref = rest[0] === undefined ? undefined : String(rest[0]);

  return withApiHints({ feature: 'environments', noun: 'environment' }, async () => {
    switch (subcommand) {
      case undefined:
      case 'show':
      case 'get': {
        const env = await loadEnvironment(client, options, runtime);
        if (json) {
          writeJson(runtime, env);
          return 0;
        }
        writeLine(runtime, formatEnvironmentText(env, colorize, now));
        return 0;
      }

      case 'edit':
      case 'set':
      case 'apply': {
        const file = optString(options.file) ?? ref;
        if (!file) {
          throw new SilentError('Usage: galaxia env edit --file <setup.json> [--note <text>] [--project <id|name>]');
        }
        const { text } = readSetupFile(file, runtime);
        const spec = parseSetupJson(text, file);
        const projectId = await resolveEnvProjectId(client, options, runtime);
        const env = await client.updateProjectEnvironment(projectId, {
          spec,
          note: optString(options.note),
        });
        if (json) {
          writeJson(runtime, env);
          return 0;
        }
        writeLine(
          runtime,
          `Saved environment ${env.name} as v${env.currentVersion} (${spec.repositories.length} repo${spec.repositories.length === 1 ? '' : 's'}).${env.prebuildEnabled ? ' A prebuild for this version starts in the background; follow with `galaxia env prebuilds`.' : ''}`
        );
        return 0;
      }

      case 'export': {
        const env = await loadEnvironment(client, options, runtime);
        const body = formatSetupJson(env.spec);
        const out = optString(options.out);
        if (!out) {
          runtime.stdout(body);
          return 0;
        }
        const abs = isAbsolute(out) ? out : resolve(runtime.cwd, out);
        mkdirSync(dirname(abs), { recursive: true });
        writeFileSync(abs, body, 'utf-8');
        if (json) {
          writeJson(runtime, { ok: true, path: abs, version: env.currentVersion });
          return 0;
        }
        writeLine(runtime, `Wrote environment ${env.name} v${env.currentVersion} to ${abs}.`);
        return 0;
      }

      case 'versions':
      case 'history': {
        const env = await loadEnvironment(client, options, runtime);
        const versions = await client.listEnvironmentVersions(env.id);
        if (json) {
          writeJson(runtime, versions);
          return 0;
        }
        writeLine(runtime, formatVersionsText(versions, env.currentVersion, colorize, now));
        return 0;
      }

      case 'rollback': {
        const version = optInt(ref?.replace(/^v/i, ''), 'version', 1);
        if (version === undefined) {
          throw new SilentError('Usage: galaxia env rollback <version> [--project <id|name>]');
        }
        const env = await loadEnvironment(client, options, runtime);
        const updated = await client.rollbackEnvironment(env.id, version);
        if (json) {
          writeJson(runtime, updated);
          return 0;
        }
        writeLine(
          runtime,
          `Rolled environment ${updated.name} back to the v${version} spec; it is now v${updated.currentVersion}.`
        );
        return 0;
      }

      case 'sync':
      case 'sync-repo': {
        const env = await loadEnvironment(client, options, runtime);
        const updated = await client.syncEnvironmentRepo(env.id);
        if (json) {
          writeJson(runtime, updated);
          return 0;
        }
        writeLine(
          runtime,
          updated.currentVersion === env.currentVersion
            ? `Environment ${updated.name} already matches .galaxia/setup.json on the default branch (v${updated.currentVersion}).`
            : `Synced environment ${updated.name} from .galaxia/setup.json: v${env.currentVersion} -> v${updated.currentVersion}.`
        );
        return 0;
      }

      case 'prebuild': {
        const env = await loadEnvironment(client, options, runtime);
        const prebuild = await client.startPrebuild(env.id, { test: options.test === true });
        if (options.wait === true) {
          return waitForPrebuild(client, prebuild, options, runtime);
        }
        if (json) {
          writeJson(runtime, prebuild);
          return 0;
        }
        writeLine(
          runtime,
          `Started ${options.test === true ? 'test ' : ''}prebuild ${prebuild.id} for ${env.name} v${prebuild.envVersion} (${prebuild.status}).${options.test === true ? ' A test build never becomes current.' : ''} Follow with \`galaxia env prebuild-log ${shortId(prebuild.id)}\` or pass --wait.`
        );
        return 0;
      }

      case 'prebuilds': {
        const env = await loadEnvironment(client, options, runtime);
        const prebuilds = await client.listPrebuilds(env.id);
        if (json) {
          writeJson(runtime, prebuilds);
          return 0;
        }
        writeLine(runtime, formatPrebuildsText(prebuilds, colorize, now));
        return 0;
      }

      case 'prebuild-log':
      case 'log': {
        if (!ref) throw new SilentError('Usage: galaxia env prebuild-log <prebuildId> [--project <id|name>]');
        let prebuildId = ref.trim();
        // Short prefixes resolve within the project's environment; full ids go straight through.
        if (!isFullId(prebuildId)) {
          const env = await loadEnvironment(client, options, runtime);
          const prebuilds = await client.listPrebuilds(env.id);
          prebuildId = matchByPrefix(
            prebuilds.map((p) => ({ id: p.id, label: `${p.status} v${p.envVersion}` })),
            prebuildId,
            // Unmatched ids go to the server as typed (a prebuild of another project).
            { noun: 'prebuild', listCommand: 'galaxia env prebuilds', strict: false }
          );
        }
        const prebuild = await withApiHints(
          { feature: 'environments', noun: 'prebuild', ref: prebuildId, listCommand: 'galaxia env prebuilds' },
          () => client.getPrebuild(prebuildId)
        );
        if (json) {
          writeJson(runtime, prebuild);
          return 0;
        }
        const header = `# prebuild ${prebuild.id}  ${prebuild.status}  v${prebuild.envVersion}${prebuild.durationMs > 0 ? `  ${formatDuration(prebuild.durationMs)}` : ''}${prebuild.error ? `  error: ${prebuild.error}` : ''}`;
        writeLine(runtime, `${colorize ? pc.dim(header) : header}\n${prebuild.log?.trimEnd() || '(no log output yet)'}`);
        return 0;
      }

      default:
        throw new SilentError(`Unknown env subcommand "${subcommand}". Usage: ${USAGE}`);
    }
  });
};

export const registerEnvCommand = (cli: CAC, runtime: GalaxiaCommandRuntime) => {
  cli
    .command('env [...args]', "Show and edit a project's machine environment and prebuilds")
    .alias('environment')
    .alias('environments')
    .usage(USAGE)
    .option('--project <id>', 'Project ID or name (default: $GALAXIA_PROJECT_ID or the only project)')
    .option('--file <path>', 'setup.json to upload (edit)')
    .option('--note <text>', 'Version note (edit)')
    .option('--out <path>', 'Write setup.json here instead of stdout (export)')
    .option('--test', 'Test build that never becomes current (prebuild)')
    .option('--wait', 'Block until the prebuild finishes (prebuild)')
    .option('--wait-timeout <sec>', 'Max seconds to wait (prebuild --wait, default 3600)')
    .action((args: string[] | undefined, options: EnvCommandOptions) =>
      runEnvCommand((args ?? []).map(String), options, runtime)
    );
};
