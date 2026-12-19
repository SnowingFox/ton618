import type {
  HarnessId,
  MCPServer,
  ModelCatalogEntry,
  ModelRouteKind,
  ProviderConfig,
  QuotaStatus,
  UsageAnalyticsResponse,
  UsageRange,
} from '@galaxia/core/protocol';
import type { CAC } from 'cac';
import pc from 'picocolors';
import { isJsonMode, shouldColorize } from '../cli/ai-mode';
import { writeJson, writeLine } from '../cli/ai-output';
import { SilentError } from '../errors';
import {
  resolveTargetId,
  type GlobalCliOptions,
  type GalaxiaCommandRuntime,
} from '../runtime';
import {
  formatCost,
  formatRelativeTime,
  formatStatus,
  formatTokens,
  renderTable,
  shortId,
  truncate,
} from '../ui/format';

export type ModelsCommandOptions = GlobalCliOptions & {
  harness?: HarnessId;
  route?: ModelRouteKind;
};

export type ProvidersCommandOptions = GlobalCliOptions & {
  node?: string;
};

export type QuotasCommandOptions = GlobalCliOptions & {
  probe?: boolean;
  target?: string;
};

export type UsageCommandOptions = GlobalCliOptions & {
  range?: UsageRange;
  from?: string;
  to?: string;
  harness?: HarnessId | 'all';
  limit?: number;
};

export const formatModelsListText = (
  models: ModelCatalogEntry[],
  colorize: boolean
): string => {
  const bold = (s: string) => (colorize ? pc.bold(s) : s);
  if (models.length === 0) {
    return `${bold('Models (0):')}\n  (no models available)`;
  }

  const rows = models.map((m) => [
    m.key,
    truncate(m.name, 26),
    m.routeLabel || m.routeId,
    m.routeKind,
    m.harnesses.join(','),
    m.contextWindow ? `${Math.round(m.contextWindow / 1000)}k` : '-',
    m.efforts.join(','),
  ]);

  return [
    bold(`Models (${models.length}):`),
    renderTable(
      ['KEY', 'NAME', 'ROUTE', 'KIND', 'HARNESSES', 'CTX', 'EFFORTS'],
      rows,
      colorize
    ),
  ].join('\n');
};

export const formatProvidersListText = (
  providers: ProviderConfig[],
  colorize: boolean
): string => {
  const bold = (s: string) => (colorize ? pc.bold(s) : s);
  if (providers.length === 0) {
    return `${bold('Providers (0):')}\n  (no providers configured)`;
  }

  const rows = providers.map((p) => [
    p.id,
    p.name,
    p.kind,
    p.routeKind,
    formatStatus(p.enabled ? 'online' : 'offline', colorize),
    truncate(p.baseUrl || '-', 36),
  ]);

  return [
    bold(`Providers (${providers.length}):`),
    renderTable(
      ['ID', 'NAME', 'KIND', 'ROUTE', 'STATE', 'BASE_URL'],
      rows,
      colorize
    ),
  ].join('\n');
};

export const formatQuotasText = (
  quotas: QuotaStatus[],
  colorize: boolean,
  now: Date
): string => {
  const bold = (s: string) => (colorize ? pc.bold(s) : s);
  if (quotas.length === 0) {
    return `${bold('Quotas (0):')}\n  (no quota data — run \`galaxia quotas --probe\` to probe)`;
  }

  const rows = quotas.map((q) => {
    const winSummary =
      q.windows && q.windows.length > 0
        ? q.windows
            .map((w) => `${w.label}:${Math.round(w.leftPercent)}%left`)
            .join('  ')
        : q.balance || '-';
    return [
      q.provider,
      q.source,
      q.authState,
      q.planTier || '-',
      truncate(q.accountLabel || '-', 24),
      winSummary,
      formatRelativeTime(q.updatedAt, now),
    ];
  });

  return [
    bold(`Quotas (${quotas.length}):`),
    renderTable(
      ['PROVIDER', 'SOURCE', 'AUTH', 'TIER', 'ACCOUNT', 'WINDOWS', 'UPDATED'],
      rows,
      colorize
    ),
  ].join('\n');
};

export const formatUsageText = (
  usage: UsageAnalyticsResponse,
  colorize: boolean
): string => {
  const bold = (s: string) => (colorize ? pc.bold(s) : s);
  const t = usage.totals;
  const lines: string[] = [
    `${bold(`Usage (${usage.range}):`)}  cost=${formatCost(t.totalCostUsd)}  tokens=${formatTokens(t.totalTokens)} (in=${formatTokens(t.inputTokens)} out=${formatTokens(t.outputTokens)} cacheRead=${formatTokens(t.cacheReadTokens)})  turns=${t.turnCount}  threads=${t.threadCount}`,
  ];

  if (usage.byHarness.length > 0) {
    lines.push('');
    lines.push(bold('By Harness:'));
    lines.push(
      renderTable(
        ['HARNESS', 'SESSIONS', 'TURNS', 'TOKENS', 'COST'],
        usage.byHarness.map((r) => [
          r.label || r.key,
          String(r.sessions),
          String(r.turns),
          formatTokens(r.tokens),
          formatCost(r.costUsd),
        ]),
        colorize
      )
    );
  }

  if (usage.byModel.length > 0) {
    lines.push('');
    lines.push(bold('By Model:'));
    lines.push(
      renderTable(
        ['MODEL', 'SESSIONS', 'TURNS', 'TOKENS', 'COST'],
        usage.byModel.slice(0, 15).map((r) => [
          truncate(r.label || r.key, 36),
          String(r.sessions),
          String(r.turns),
          formatTokens(r.tokens),
          formatCost(r.costUsd),
        ]),
        colorize
      )
    );
  }

  if (usage.turns.length > 0) {
    lines.push('');
    lines.push(bold(`Recent Turns (${usage.turns.length}):`));
    lines.push(
      renderTable(
        ['THREAD', 'HARNESS', 'MODEL', 'TOKENS', 'COST', 'TITLE'],
        usage.turns.map((r) => [
          shortId(r.threadId),
          String(r.harness),
          truncate(r.model, 24),
          formatTokens(r.totalTokens),
          formatCost(r.costUsd),
          truncate(r.threadTitle, 30),
        ]),
        colorize
      )
    );
  }

  return lines.join('\n');
};

export const formatMcpListText = (
  servers: MCPServer[],
  colorize: boolean
): string => {
  const bold = (s: string) => (colorize ? pc.bold(s) : s);
  if (servers.length === 0) {
    return `${bold('MCP Servers (0):')}\n  (no MCP servers configured)`;
  }

  const rows = servers.map((s) => [
    shortId(s.id),
    s.name,
    s.transport,
    s.scope,
    formatStatus(s.enabled ? 'online' : 'offline', colorize),
    truncate(s.url || [s.command, ...(s.args ?? [])].join(' '), 40),
  ]);

  return [
    bold(`MCP Servers (${servers.length}):`),
    renderTable(
      ['ID', 'NAME', 'TRANSPORT', 'SCOPE', 'ENABLED', 'ENDPOINT'],
      rows,
      colorize
    ),
  ].join('\n');
};

export const registerTelemetryCommands = (
  cli: CAC,
  runtime: GalaxiaCommandRuntime
) => {
  cli
    .command('models', 'List available models across routes and harnesses')
    .alias('model')
    .option('--harness <id>', 'Filter by harness (claude-code|codex|opencode)')
    .option('--route <kind>', 'Filter by routeKind (subscription|magpie|byok|builtin)')
    .action(async (options: ModelsCommandOptions) => {
      const client = runtime.createClient(options);
      let models = await client.listModels();
      if (options.harness) {
        models = models.filter((m) => m.harnesses.includes(options.harness!));
      }
      if (options.route) {
        models = models.filter((m) => m.routeKind === options.route);
      }
      if (isJsonMode(options)) {
        writeJson(runtime, models);
        return 0;
      }
      writeLine(
        runtime,
        formatModelsListText(models, shouldColorize(options, runtime))
      );
      return 0;
    });

  cli
    .command('providers [...args]', 'List or discover model providers')
    .alias('provider')
    .option('--node <id>', 'Host node ID (discover)')
    .action(async (args: string[] | undefined, options: ProvidersCommandOptions) => {
      const sub = (args ?? [])[0];
      const client = runtime.createClient(options);
      const colorize = shouldColorize(options, runtime);

      if (sub === 'discover') {
        const discovered = await client.discoverProviders(options.node);
        if (isJsonMode(options)) {
          writeJson(runtime, discovered);
          return 0;
        }
        const rows = discovered.map((d) => [
          d.id,
          d.name,
          d.routeKind,
          formatStatus(d.available ? 'online' : 'offline', colorize),
          d.planTier || d.balance || '-',
          truncate(d.baseUrl || d.source, 36),
        ]);
        writeLine(
          runtime,
          discovered.length === 0
            ? 'No providers discovered.'
            : renderTable(
                ['ID', 'NAME', 'ROUTE', 'STATE', 'PLAN/BAL', 'SOURCE'],
                rows,
                colorize
              )
        );
        return 0;
      }

      if (sub && sub !== 'list' && sub !== 'ls') {
        throw new SilentError(
          `Unknown providers subcommand "${sub}". Usage: galaxia providers [list|discover]`
        );
      }

      const providers = await client.listProviders();
      if (isJsonMode(options)) {
        writeJson(runtime, providers);
        return 0;
      }
      writeLine(runtime, formatProvidersListText(providers, colorize));
      return 0;
    });

  cli
    .command('quotas', 'Show or probe provider rate-limit quota windows')
    .alias('quota')
    .option('--probe', 'Run a live quota probe before displaying')
    .option('--target <id>', 'Target ID or name for live probe')
    .action(async (options: QuotasCommandOptions) => {
      const client = runtime.createClient(options);
      const targetId = options.target
        ? await resolveTargetId(client, options.target)
        : undefined;
      const quotas = options.probe
        ? await client.probeQuotas(targetId)
        : await client.listQuotas();
      if (isJsonMode(options)) {
        writeJson(runtime, quotas);
        return 0;
      }
      writeLine(
        runtime,
        formatQuotasText(
          quotas,
          shouldColorize(options, runtime),
          runtime.now()
        )
      );
      return 0;
    });

  cli
    .command('usage', 'Show token and USD usage analytics')
    .option('--range <range>', 'Window: 24h | 7d | 30d | 90d | all | custom (default 7d)')
    .option('--from <date>', 'Start date (YYYY-MM-DD or RFC3339)')
    .option('--to <date>', 'End date (YYYY-MM-DD or RFC3339)')
    .option('--harness <id>', 'Filter by harness')
    .option('--limit <n>', 'Max recent turns (default 15)')
    .action(async (options: UsageCommandOptions) => {
      const client = runtime.createClient(options);
      const usage = await client.getUsage({
        range: options.range ?? (options.from || options.to ? 'custom' : '7d'),
        from: options.from,
        to: options.to,
        harness: options.harness,
        limit: options.limit ?? 15,
      });
      if (isJsonMode(options)) {
        writeJson(runtime, usage);
        return 0;
      }
      writeLine(
        runtime,
        formatUsageText(usage, shouldColorize(options, runtime))
      );
      return 0;
    });

  cli
    .command('mcp', 'List configured MCP servers')
    .action(async (options: GlobalCliOptions) => {
      const client = runtime.createClient(options);
      const servers = await client.listMcpServers();
      if (isJsonMode(options)) {
        writeJson(runtime, servers);
        return 0;
      }
      writeLine(
        runtime,
        formatMcpListText(servers, shouldColorize(options, runtime))
      );
      return 0;
    });
};
