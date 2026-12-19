import type { ApiKey, ApiKeyScope, CreatedApiKey, WhoAmI } from '@galaxia/core/protocol';
import type { CAC } from 'cac';
import pc from 'picocolors';
import { isJsonMode, shouldColorize } from '../cli/ai-mode';
import { writeJson, writeLine } from '../cli/ai-output';
import { withApiHints } from '../cli/api-errors';
import { optInt, optList } from '../cli/args';
import { confirmDestructive } from '../cli/confirm';
import { resolveApiKeyId } from '../cli/resolve';
import { SilentError } from '../errors';
import type { GlobalCliOptions, GalaxiaCommandRuntime } from '../runtime';
import { paint } from '../ui/cloud';
import {
  formatCount,
  formatRelativeTime,
  formatUntil,
  renderTable,
  shortId,
  truncate,
} from '../ui/format';

export type ApiKeysCommandOptions = GlobalCliOptions & {
  scope?: string | string[];
  expiresDays?: number | string;
  service?: boolean;
  yes?: boolean;
};

const USAGE = 'galaxia api-keys <list|create|revoke> [...args]';

export const API_KEY_SCOPES: readonly ApiKeyScope[] = [
  '*',
  'gateway',
  'threads',
  'machines',
  'read',
  'admin',
];

const keyState = (k: ApiKey, now: Date): { text: string; tone: 'good' | 'bad' | 'muted' } => {
  if (k.revokedAt) return { text: 'revoked', tone: 'bad' };
  if (k.expiresAt && Date.parse(k.expiresAt) <= now.getTime()) return { text: 'expired', tone: 'muted' };
  return { text: 'active', tone: 'good' };
};

export const formatApiKeyListText = (
  keys: ApiKey[],
  colorize: boolean,
  now: Date
): string => {
  const bold = (s: string) => (colorize ? pc.bold(s) : s);
  if (keys.length === 0) {
    return `${bold('API keys (0):')}\n  (none; create one with \`galaxia api-keys create <name>\`)`;
  }
  return [
    bold(`API keys (${keys.length}):`),
    renderTable(
      ['ID', 'NAME', 'PREFIX', 'SCOPES', 'KIND', 'STATE', 'RPM', 'LAST USED', 'EXPIRES', 'CREATED'],
      keys.map((k) => {
        const state = keyState(k, now);
        return [
          k.id,
          truncate(k.name, 24),
          k.prefix,
          k.scopes.join(',') || '-',
          k.kind,
          paint(state.text, state.tone, colorize),
          k.rateLimitRpm ? formatCount(k.rateLimitRpm) : '-',
          formatRelativeTime(k.lastUsedAt, now),
          k.expiresAt ? formatUntil(k.expiresAt, now) : 'never',
          formatRelativeTime(k.createdAt, now),
        ];
      }),
      colorize
    ),
  ].join('\n');
};

/** The secret goes on stdout on its own line so `| tail -1` or `--json | jq -r .secret` captures it. */
export const formatCreatedApiKeyText = (created: CreatedApiKey, colorize: boolean, now: Date): string => {
  const k = created.key;
  const warn = 'Copy this secret now. It is shown once and cannot be retrieved again.';
  return [
    `Created API key "${k.name}" (${k.id})  scopes=${k.scopes.join(',') || '-'}  expires=${k.expiresAt ? `${k.expiresAt.slice(0, 10)} (${formatUntil(k.expiresAt, now)})` : 'never'}`,
    colorize ? pc.yellow(pc.bold(warn)) : warn,
    'Use it as `--token <secret>`, `$GALAXIA_TOKEN`, or `Authorization: Bearer <secret>`.',
    '',
    colorize ? pc.bold(created.secret) : created.secret,
  ].join('\n');
};

export const formatWhoAmIText = (w: WhoAmI, colorize: boolean): string => {
  const bold = (s: string) => (colorize ? pc.bold(s) : s);
  const lines = [
    `${bold('Principal:')} ${w.kind}${w.role ? ` (${w.role})` : ''}`,
    `${bold('Workspace:')} ${w.workspaceId}`,
  ];
  if (w.userId) lines.push(`${bold('User:')}      ${w.userId}`);
  if (w.apiKeyId) lines.push(`${bold('API key:')}   ${w.apiKeyId}`);
  if (w.scopes && w.scopes.length > 0) lines.push(`${bold('Scopes:')}    ${w.scopes.join(', ')}`);
  if (w.nodeId) lines.push(`${bold('Node:')}      ${w.nodeId}`);
  if (w.machineId) lines.push(`${bold('Machine:')}   ${w.machineId}`);
  if (w.kind === 'local_owner') {
    lines.push(paint('Trusted loopback request: full owner access without a token.', 'muted', colorize));
  }
  return lines.join('\n');
};

export const runApiKeysCommand = async (
  args: string[],
  options: ApiKeysCommandOptions,
  runtime: GalaxiaCommandRuntime
): Promise<number> => {
  const [subcommand, ...rest] = args;
  const client = runtime.createClient(options);
  const colorize = shouldColorize(options, runtime);
  const now = runtime.now();
  const json = isJsonMode(options);
  const ref = rest[0];

  return withApiHints(
    { feature: 'API keys', noun: 'API key', ref, listCommand: 'galaxia api-keys list' },
    async () => {
      switch (subcommand) {
        case undefined:
        case 'list':
        case 'ls': {
          const keys = await client.listApiKeys();
          if (json) {
            writeJson(runtime, keys);
            return 0;
          }
          writeLine(runtime, formatApiKeyListText(keys, colorize, now));
          return 0;
        }

        case 'create':
        case 'new': {
          const name = rest.join(' ').trim();
          if (!name) {
            throw new SilentError(
              'Usage: galaxia api-keys create <name> [--scope gateway,threads,...] [--expires-days N]'
            );
          }
          const scopes = optList(options.scope);
          const unknown = scopes.filter((s) => !(API_KEY_SCOPES as readonly string[]).includes(s));
          if (unknown.length > 0) {
            throw new SilentError(
              `Unknown scope${unknown.length > 1 ? 's' : ''} ${unknown.join(', ')}. Valid scopes: ${API_KEY_SCOPES.join(', ')}.`
            );
          }
          const created = await client.createApiKey({
            name,
            scopes: scopes.length > 0 ? (scopes as ApiKeyScope[]) : undefined,
            kind: options.service === true ? 'service' : undefined,
            expiresInDays: optInt(options.expiresDays, '--expires-days', 1, 3650),
          });
          if (json) {
            writeJson(runtime, created);
            return 0;
          }
          writeLine(runtime, formatCreatedApiKeyText(created, colorize, now));
          return 0;
        }

        case 'revoke':
        case 'delete':
        case 'rm': {
          if (!ref) throw new SilentError('Usage: galaxia api-keys revoke <id> [--yes]');
          const id = await resolveApiKeyId(client, ref);
          await confirmDestructive(
            runtime,
            options,
            `Revoke API key ${shortId(id)}? Clients using it stop working immediately.`,
            `revoke API key ${shortId(id)}`
          );
          await client.revokeApiKey(id);
          if (json) {
            writeJson(runtime, { ok: true, apiKeyId: id, action: 'revoke' });
            return 0;
          }
          writeLine(runtime, `Revoked API key ${id}.`);
          return 0;
        }

        default:
          throw new SilentError(`Unknown api-keys subcommand "${subcommand}". Usage: ${USAGE}`);
      }
    }
  );
};

export const runWhoAmICommand = async (
  options: GlobalCliOptions,
  runtime: GalaxiaCommandRuntime
): Promise<number> => {
  const client = runtime.createClient(options);
  return withApiHints({ feature: 'auth' }, async () => {
    const who = await client.whoami();
    // W14: the GitHub account linked to this user (older servers have no /api/auth/me).
    const me = await client.authMe().catch(() => undefined);
    if (isJsonMode(options)) {
      writeJson(runtime, me?.githubLogin ? { ...who, githubLogin: me.githubLogin, githubId: me.githubId } : who);
      return 0;
    }
    const colorize = shouldColorize(options, runtime);
    let text = formatWhoAmIText(who, colorize);
    if (me?.githubLogin) text += `\n${colorize ? pc.bold('GitHub:') : 'GitHub:'}    @${me.githubLogin}`;
    writeLine(runtime, text);
    return 0;
  });
};

export const registerApiKeysCommands = (cli: CAC, runtime: GalaxiaCommandRuntime) => {
  cli
    .command('api-keys [...args]', 'Create, list, and revoke workspace API keys')
    .alias('api-key')
    .alias('keys')
    .usage(USAGE)
    .option('--scope <scopes>', `Comma-separated scopes: ${API_KEY_SCOPES.join(', ')} (create)`)
    .option('--expires-days <n>', 'Expire after N days (create; default never)')
    .option('--service', 'Service key not tied to a user (create)')
    .option('-y, --yes', 'Skip revoke confirmation (required with --ai)')
    .action((args: string[] | undefined, options: ApiKeysCommandOptions) =>
      runApiKeysCommand((args ?? []).map(String), options, runtime)
    );

  cli
    .command('whoami', 'Show who the server thinks you are (principal, role, scopes)')
    .action((options: GlobalCliOptions) => runWhoAmICommand(options, runtime));
};
