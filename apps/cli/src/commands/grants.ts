import type {
  ConnectorAccount,
  ConnectorInfo,
  GrantAction,
  PermissionGrant,
} from '@ton618/core/protocol';
import type { CAC } from 'cac';
import pc from 'picocolors';
import { isJsonMode, shouldColorize } from '../cli/ai-mode';
import { writeJson, writeLine } from '../cli/ai-output';
import { withApiHints } from '../cli/api-errors';
import { optInt, optList, optString } from '../cli/args';
import { confirmDestructive } from '../cli/confirm';
import { resolveApiKeyId, resolveGrantId, resolveMachineId } from '../cli/resolve';
import { SilentError } from '../errors';
import {
  resolveProjectId,
  resolveThreadId,
  type GlobalCliOptions,
  type TonCommandRuntime,
} from '../runtime';
import { paint } from '../ui/cloud';
import {
  formatRelativeTime,
  formatUntil,
  renderTable,
  shortId,
  truncate,
} from '../ui/format';

export type GrantsCommandOptions = GlobalCliOptions & {
  connector?: string;
  account?: string | number;
  principal?: string | number;
  resource?: string;
  actions?: string | string[];
  action?: string;
  expiresDays?: number | string;
  yes?: boolean;
};

type Client = ReturnType<TonCommandRuntime['createClient']>;
type PrincipalType = PermissionGrant['principalType'];

const GRANTS_USAGE = 'ton grants <list|create|delete|check> [...args]';
const CONNECTORS_USAGE = 'ton connectors <list|discover> [...args]';
const CREATE_USAGE =
  'ton grants create --connector github --principal machine:<id>|thread:<id>|project:<id>|user:<id>|api_key:<id>|workspace --resource repo:owner/name --actions read,write [--expires-days N]';
const CHECK_USAGE =
  'ton grants check --connector <id> --principal <type:id|workspace> --resource <resource> --action <read|write|admin>';

const GRANT_ACTIONS: readonly GrantAction[] = ['read', 'write', 'admin'];
const PRINCIPAL_TYPES: readonly PrincipalType[] = [
  'workspace',
  'user',
  'project',
  'machine',
  'thread',
  'api_key',
];

/**
 * Parse `--principal` (`machine:<id>`, `thread:<id>`, `project:<id>`, `user:<id>`,
 * `api_key:<id>`, `workspace`) and resolve short ids/names for machines, threads,
 * projects and API keys.
 */
export const resolvePrincipal = async (
  client: Client,
  raw: string | undefined,
  runtime: TonCommandRuntime,
  options: GlobalCliOptions
): Promise<{ principalType: PrincipalType; principalId?: string }> => {
  if (!raw) {
    throw new SilentError(
      `--principal is required: one of ${PRINCIPAL_TYPES.map((t) => (t === 'workspace' ? t : `${t}:<id>`)).join(', ')}.`
    );
  }
  const sep = raw.indexOf(':');
  const typeText = (sep === -1 ? raw : raw.slice(0, sep)).trim().toLowerCase().replace('-', '_');
  const ref = sep === -1 ? '' : raw.slice(sep + 1).trim();
  const type = (typeText === 'apikey' || typeText === 'key' ? 'api_key' : typeText) as PrincipalType;
  if (!(PRINCIPAL_TYPES as readonly string[]).includes(type)) {
    throw new SilentError(
      `Unknown principal "${raw}". Use ${PRINCIPAL_TYPES.map((t) => (t === 'workspace' ? t : `${t}:<id>`)).join(', ')}.`
    );
  }
  if (type === 'workspace') return { principalType: 'workspace' };
  if (!ref) throw new SilentError(`--principal ${type} needs an id: ${type}:<id>.`);
  switch (type) {
    case 'machine':
      return { principalType: type, principalId: await resolveMachineId(client, ref) };
    case 'thread':
      return { principalType: type, principalId: await resolveThreadId(client, ref, runtime, options) };
    case 'project':
      return { principalType: type, principalId: await resolveProjectId(client, ref) };
    case 'api_key':
      return { principalType: type, principalId: await resolveApiKeyId(client, ref) };
    default:
      return { principalType: type, principalId: ref };
  }
};

const formatPrincipal = (g: Pick<PermissionGrant, 'principalType' | 'principalId'>): string =>
  g.principalType === 'workspace' || !g.principalId || g.principalId === '*'
    ? g.principalType
    : `${g.principalType}:${g.principalType === 'user' ? g.principalId : shortId(g.principalId)}`;

export const formatGrantListText = (
  grants: PermissionGrant[],
  colorize: boolean,
  now: Date
): string => {
  const bold = (s: string) => (colorize ? pc.bold(s) : s);
  if (grants.length === 0) {
    return `${bold('Grants (0):')}\n  (none; machines and threads get no connector credentials until you grant them)`;
  }
  return [
    bold(`Grants (${grants.length}):`),
    renderTable(
      ['ID', 'CONNECTOR', 'PRINCIPAL', 'RESOURCE', 'ACTIONS', 'EXPIRES', 'CREATED'],
      grants.map((g) => [
        g.id,
        g.connector,
        formatPrincipal(g),
        truncate(g.resource || '*', 40),
        g.actions.join(','),
        g.expiresAt ? formatUntil(g.expiresAt, now) : 'never',
        formatRelativeTime(g.createdAt, now),
      ]),
      colorize
    ),
  ].join('\n');
};

const accountRows = (accounts: ConnectorAccount[], colorize: boolean, now: Date): string[][] =>
  accounts.map((a) => [
    a.id,
    a.connector,
    truncate(a.accountLabel, 28),
    a.source,
    paint(a.status, a.status === 'connected' ? 'good' : a.status === 'needs_reconnect' ? 'warn' : 'muted', colorize),
    truncate(a.scopes.join(',') || '-', 28),
    formatRelativeTime(a.lastCheckedAt, now),
  ]);

const ACCOUNT_HEADERS = ['ACCOUNT', 'CONNECTOR', 'LABEL', 'SOURCE', 'STATUS', 'SCOPES', 'CHECKED'];

export const formatConnectorInfoText = (
  connectors: ConnectorInfo[],
  colorize: boolean,
  now: Date
): string => {
  const bold = (s: string) => (colorize ? pc.bold(s) : s);
  if (connectors.length === 0) return `${bold('Connectors (0):')}\n  (no connectors available)`;
  const accounts = connectors.flatMap((c) => c.accounts ?? []);
  const lines = [
    bold(`Connectors (${connectors.length}):`),
    renderTable(
      ['ID', 'NAME', 'RESOURCES', 'ACCOUNTS'],
      connectors.map((c) => [c.id, c.name, c.resourceHint || '-', String(c.accounts?.length ?? 0)]),
      colorize
    ),
    '',
  ];
  if (accounts.length === 0) {
    lines.push(`${bold('Accounts (0):')}\n  (none connected; run \`ton connectors discover <id>\` to pick up local credentials)`);
  } else {
    lines.push(bold(`Accounts (${accounts.length}):`));
    lines.push(renderTable(ACCOUNT_HEADERS, accountRows(accounts, colorize, now), colorize));
  }
  return lines.join('\n');
};

export const formatConnectorAccountsText = (
  connectorId: string,
  accounts: ConnectorAccount[],
  colorize: boolean,
  now: Date
): string => {
  const bold = (s: string) => (colorize ? pc.bold(s) : s);
  if (accounts.length === 0) {
    return `${bold(`Discovered ${connectorId} accounts (0):`)}\n  (nothing found; sign in locally first, e.g. \`gh auth login\` for GitHub)`;
  }
  return [
    bold(`Discovered ${connectorId} accounts (${accounts.length}):`),
    renderTable(ACCOUNT_HEADERS, accountRows(accounts, colorize, now), colorize),
  ].join('\n');
};

const parseActions = (value: unknown, flag: string): GrantAction[] => {
  const actions = optList(value);
  const bad = actions.filter((a) => !(GRANT_ACTIONS as readonly string[]).includes(a));
  if (bad.length > 0) {
    throw new SilentError(`${flag} accepts ${GRANT_ACTIONS.join(', ')} (got ${bad.join(', ')}).`);
  }
  return actions as GrantAction[];
};

export const runGrantsCommand = async (
  args: string[],
  options: GrantsCommandOptions,
  runtime: TonCommandRuntime
): Promise<number> => {
  const [subcommand, ...rest] = args;
  const client = runtime.createClient(options);
  const colorize = shouldColorize(options, runtime);
  const now = runtime.now();
  const json = isJsonMode(options);
  const ref = rest[0];

  return withApiHints(
    { feature: 'permission grants', noun: 'grant', ref, listCommand: 'ton grants list' },
    async () => {
      switch (subcommand) {
        case undefined:
        case 'list':
        case 'ls': {
          const grants = await client.listGrants();
          if (json) {
            writeJson(runtime, grants);
            return 0;
          }
          writeLine(runtime, formatGrantListText(grants, colorize, now));
          return 0;
        }

        case 'create':
        case 'new':
        case 'add': {
          const connector = optString(options.connector);
          if (!connector) throw new SilentError(`Usage: ${CREATE_USAGE}`);
          const actions = parseActions(options.actions ?? options.action, '--actions');
          if (actions.length === 0) {
            throw new SilentError(`--actions is required (${GRANT_ACTIONS.join(', ')}). Usage: ${CREATE_USAGE}`);
          }
          const principal = await resolvePrincipal(client, optString(options.principal), runtime, options);
          const grant = await client.createGrant({
            connector,
            accountId: optString(options.account),
            ...principal,
            resource: optString(options.resource),
            actions,
            expiresInDays: optInt(options.expiresDays, '--expires-days', 1, 3650),
          });
          if (json) {
            writeJson(runtime, grant);
            return 0;
          }
          writeLine(
            runtime,
            `Granted ${formatPrincipal(grant)} ${grant.actions.join(',')} on ${grant.connector} ${grant.resource || '*'}${grant.expiresAt ? ` until ${grant.expiresAt.slice(0, 10)}` : ''} (grant ${grant.id}).`
          );
          return 0;
        }

        case 'delete':
        case 'revoke':
        case 'rm': {
          if (!ref) throw new SilentError('Usage: ton grants delete <id> [--yes]');
          const id = await resolveGrantId(client, ref);
          await confirmDestructive(
            runtime,
            options,
            `Delete grant ${shortId(id)}? Credentials issued under it stop working.`,
            `delete grant ${shortId(id)}`
          );
          await client.deleteGrant(id);
          if (json) {
            writeJson(runtime, { ok: true, grantId: id, action: 'delete' });
            return 0;
          }
          writeLine(runtime, `Deleted grant ${id}.`);
          return 0;
        }

        case 'check':
        case 'test': {
          const connector = optString(options.connector);
          const resource = optString(options.resource);
          const [action] = parseActions(options.action ?? options.actions, '--action');
          if (!connector || !resource || !action) throw new SilentError(`Usage: ${CHECK_USAGE}`);
          const principal = await resolvePrincipal(client, optString(options.principal), runtime, options);
          const result = await client.checkGrant({ connector, resource, action, ...principal });
          if (json) {
            writeJson(runtime, result);
          } else {
            const who = formatPrincipal({ principalType: principal.principalType, principalId: principal.principalId ?? '' });
            writeLine(
              runtime,
              `${result.allowed ? paint('allowed', 'good', colorize) : paint('denied', 'bad', colorize)}: ${who} ${action} ${connector} ${resource}${result.reason ? ` (${result.reason})` : ''}`
            );
          }
          return result.allowed ? 0 : 1;
        }

        default:
          throw new SilentError(`Unknown grants subcommand "${subcommand}". Usage: ${GRANTS_USAGE}`);
      }
    }
  );
};

export const runConnectorsCommand = async (
  args: string[],
  options: GrantsCommandOptions,
  runtime: TonCommandRuntime
): Promise<number> => {
  const [subcommand, ...rest] = args;
  const client = runtime.createClient(options);
  const colorize = shouldColorize(options, runtime);
  const now = runtime.now();
  const json = isJsonMode(options);
  const ref = rest[0];

  return withApiHints(
    { feature: 'connectors', noun: 'connector', ref, listCommand: 'ton connectors list' },
    async () => {
      switch (subcommand) {
        case undefined:
        case 'list':
        case 'ls': {
          const connectors = await client.listPermissionConnectors();
          if (json) {
            writeJson(runtime, connectors);
            return 0;
          }
          writeLine(runtime, formatConnectorInfoText(connectors, colorize, now));
          return 0;
        }

        case 'discover': {
          if (!ref) throw new SilentError('Usage: ton connectors discover <connectorId>   (e.g. github)');
          const accounts = await client.discoverPermissionConnector(ref);
          if (json) {
            writeJson(runtime, accounts);
            return 0;
          }
          writeLine(runtime, formatConnectorAccountsText(ref, accounts, colorize, now));
          return 0;
        }

        default:
          throw new SilentError(`Unknown connectors subcommand "${subcommand}". Usage: ${CONNECTORS_USAGE}`);
      }
    }
  );
};

export const registerGrantsCommands = (cli: CAC, runtime: TonCommandRuntime) => {
  cli
    .command('grants [...args]', 'Connector permission grants for machines, threads, projects')
    .alias('grant')
    .usage(GRANTS_USAGE)
    .option('--connector <id>', 'Connector, e.g. github (create, check)')
    .option('--account <id>', 'Connector account ID (create; default: the workspace account)')
    .option('--principal <ref>', 'machine:<id> | thread:<id> | project:<id> | user:<id> | api_key:<id> | workspace')
    .option('--resource <res>', 'Resource, e.g. repo:owner/name (create, check)')
    .option('--actions <list>', 'Comma-separated: read,write,admin (create)')
    .option('--action <action>', 'read | write | admin (check)')
    .option('--expires-days <n>', 'Expire after N days (create; default never)')
    .option('-y, --yes', 'Skip delete confirmation (required with --ai)')
    .action((args: string[] | undefined, options: GrantsCommandOptions) =>
      runGrantsCommand((args ?? []).map(String), options, runtime)
    );

  cli
    .command('connectors [...args]', 'Connector accounts (GitHub, Lark) that grants hand out')
    .alias('connector')
    .usage(CONNECTORS_USAGE)
    .action((args: string[] | undefined, options: GrantsCommandOptions) =>
      runConnectorsCommand((args ?? []).map(String), options, runtime)
    );
};
