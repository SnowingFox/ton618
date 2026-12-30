import type {
  BillingAccount,
  BillingPlan,
  BillingUsageReport,
  LedgerEntry,
} from '@ton618/core/protocol';
import type { CAC } from 'cac';
import pc from 'picocolors';
import { isJsonMode, shouldColorize } from '../cli/ai-mode';
import { writeJson, writeLine } from '../cli/ai-output';
import { withApiHints } from '../cli/api-errors';
import { oneOf, optInt, optString } from '../cli/args';
import { SilentError } from '../errors';
import type { GlobalCliOptions, TonCommandRuntime } from '../runtime';
import { paint } from '../ui/cloud';
import {
  formatCount,
  formatMicros,
  formatPercent,
  formatRelativeTime,
  formatTokens,
  formatUntil,
  renderTable,
  shortId,
  truncate,
} from '../ui/format';

export type BillingCommandOptions = GlobalCliOptions & {
  from?: string | number;
  to?: string | number;
  groupBy?: string;
  limit?: number | string;
  note?: string | number;
};

const USAGE = 'ton billing <account|plans|usage|ledger|topup|plan> [...args]';

const PLAN_IDS: readonly BillingPlan['id'][] = ['free', 'lite', 'pro', 'max', 'enterprise'];
const GROUP_BY: readonly BillingUsageReport['groupBy'][] = [
  'day',
  'model',
  'machine',
  'thread',
  'member',
];

/**
 * Parse a dollar amount (`25`, `25.5`, `$1.23`, `0.000001`) into integer micro-USD without
 * float arithmetic. Rejects zero, negatives and more than six decimals.
 */
export const parseUsdToMicros = (input: unknown): number => {
  const text = String(input ?? '').trim().replace(/^\$/, '').replace(/,/g, '');
  const match = /^(\d+)(?:\.(\d{1,6}))?$/.exec(text);
  if (!match) {
    throw new SilentError(
      `Amount must be a positive dollar value like 25 or 12.50 (got "${String(input ?? '')}").`
    );
  }
  const micros = Number(match[1]) * 1_000_000 + Number((match[2] ?? '').padEnd(6, '0') || '0');
  if (!Number.isSafeInteger(micros) || micros <= 0) {
    throw new SilentError(`Amount must be greater than $0 (got "${String(input)}").`);
  }
  return micros;
};

/** `used / included (pct)`, or just `used` when nothing is included. */
const usedOf = (used: number, included: number, fmt: (n: number) => string): string =>
  included > 0
    ? `${fmt(used)} / ${fmt(included)} (${formatPercent(Math.min(used / included, 9.99))})`
    : `${fmt(used)} (none included)`;

export const formatBillingAccountText = (
  a: BillingAccount,
  colorize: boolean,
  now: Date
): string => {
  const bold = (s: string) => (colorize ? pc.bold(s) : s);
  const dim = (s: string) => (colorize ? pc.dim(s) : s);
  const plan = a.plan;
  // No plan or credit limits anything on this server (TON-630): only what was used.
  if (a.billingEnforced === false) {
    return [
      `${bold('Used since:')}      ${a.periodStart.slice(0, 10)}`,
      `${bold('Machine minutes:')} ${formatCount(a.machineMinutesUsed)}`,
      `${bold('Official models:')} ${formatMicros(a.modelMicrosUsed)}`,
      dim('This server has no plans or limits.'),
    ].join('\n');
  }
  const lines = [
    `${bold('Plan:')}            ${plan?.name ?? a.planId} (${a.planId})${plan ? `  ${formatMicros(plan.monthlyPriceMicros)}/mo` : ''}`,
    `${bold('Period:')}          ${a.periodStart.slice(0, 10)} → ${a.periodEnd.slice(0, 10)}  ${dim(`resets ${formatUntil(a.periodEnd, now)}`)}`,
    `${bold('Machine minutes:')} ${usedOf(a.machineMinutesUsed, a.machineMinutesIncluded, formatCount)}`,
    `${bold('Model credits:')}   ${usedOf(a.modelMicrosUsed, a.modelMicrosIncluded, formatMicros)}`,
    `${bold('Balance:')}         ${paint(formatMicros(a.balanceMicros), a.balanceMicros < 0 ? 'bad' : 'plain', colorize)}`,
    `${bold('Awake memory:')}    ${a.awakeMemoryGb} GB / ${plan?.memoryCapGb ?? '?'} GB cap`,
    `${bold('Out of credits:')}  ${a.outOfCredits ? paint('yes', 'bad', colorize) : paint('no', 'good', colorize)}`,
  ];
  if (a.outOfCredits) {
    lines.push(
      paint(
        'New Cloud and Official turns wait until credits are added (Settings → Billing). Your own agents and keys keep working.',
        'warn',
        colorize
      )
    );
  }
  return lines.join('\n');
};

export const formatPlansText = (
  plans: BillingPlan[],
  currentPlanId: string | undefined,
  colorize: boolean
): string => {
  const bold = (s: string) => (colorize ? pc.bold(s) : s);
  if (plans.length === 0) return `${bold('Plans (0):')}\n  (no plans configured)`;
  const sorted = [...plans].sort((a, b) => a.sortOrder - b.sortOrder);
  return [
    bold(`Plans (${plans.length}):`),
    renderTable(
      ['PLAN', 'NAME', 'PRICE/MO', 'MACHINE MIN', 'MODEL CREDITS', 'MEMORY CAP', 'MAX SIZE', 'API RPM'],
      sorted.map((p) => [
        p.id === currentPlanId ? `${p.id} *` : p.id,
        p.name,
        formatMicros(p.monthlyPriceMicros),
        formatCount(p.includedMachineMinutes),
        formatMicros(p.includedModelMicros),
        `${p.memoryCapGb} GB`,
        p.maxSize,
        formatCount(p.apiRpm),
      ]),
      colorize
    ),
    ...(currentPlanId ? ['* current plan'] : []),
  ].join('\n');
};

export const formatUsageReportText = (r: BillingUsageReport, colorize: boolean): string => {
  const bold = (s: string) => (colorize ? pc.bold(s) : s);
  const t = r.totals;
  const lines = [
    `${bold(`Usage ${r.from.slice(0, 10)} → ${r.to.slice(0, 10)} by ${r.groupBy}:`)}  machine=${formatCount(t.machineMinutes)} min (${formatMicros(t.machineMicros)})  model=${formatMicros(t.modelMicros)}  tokens in=${formatTokens(t.inputTokens)} out=${formatTokens(t.outputTokens)}${t.byokTokens ? ` byok=${formatTokens(t.byokTokens)}` : ''}  total=${formatMicros(t.machineMicros + t.modelMicros)}`,
  ];
  if (r.buckets.length === 0) {
    lines.push(
      r.groupBy === 'thread' && t.machineMinutes + (t.awakeSeconds ?? 0) + t.machineMicros + t.modelMicros + t.inputTokens + t.outputTokens + t.byokTokens > 0
        ? '  (threads are listed only for a signed-in person)'
        : '  (no usage in this window)'
    );
    return lines.join('\n');
  }
  lines.push(
    renderTable(
      [r.groupBy.toUpperCase(), 'MACHINE MIN', 'MACHINE $', 'MODEL $', 'IN TOK', 'OUT TOK', 'BYOK TOK', 'TOTAL $'],
      r.buckets.map((b) => [
        truncate(!b.key ? b.label || '-' : b.label && b.label !== b.key ? `${b.label} (${shortId(b.key, 12)})` : b.key, 40),
        formatCount(b.machineMinutes),
        formatMicros(b.machineMicros),
        formatMicros(b.modelMicros),
        formatTokens(b.inputTokens),
        formatTokens(b.outputTokens),
        formatTokens(b.byokTokens),
        formatMicros(b.machineMicros + b.modelMicros),
      ]),
      colorize
    )
  );
  return lines.join('\n');
};

const ledgerRef = (e: LedgerEntry): string => {
  if (e.machineId) return `machine ${shortId(e.machineId)}`;
  if (e.modelKey) return e.modelKey;
  if (e.threadId) return `thread ${shortId(e.threadId)}`;
  if (e.apiKeyId) return `key ${shortId(e.apiKeyId)}`;
  return '-';
};

export const formatLedgerText = (
  entries: LedgerEntry[],
  colorize: boolean,
  now: Date
): string => {
  const bold = (s: string) => (colorize ? pc.bold(s) : s);
  if (entries.length === 0) return `${bold('Ledger (0):')}\n  (no entries)`;
  return [
    bold(`Ledger (${entries.length}):`),
    renderTable(
      ['ID', 'TIME', 'TYPE', 'SOURCE', 'AMOUNT', 'MACHINE MIN', 'REF', 'DESCRIPTION'],
      entries.map((e) => [
        String(e.id),
        formatRelativeTime(e.createdAt, now),
        e.entryType,
        e.source || '-',
        paint(formatMicros(e.amountMicros), e.amountMicros > 0 ? 'good' : e.amountMicros < 0 ? 'warn' : 'muted', colorize),
        e.machineMinutes ? formatCount(e.machineMinutes) : '-',
        truncate(ledgerRef(e), 28),
        truncate(e.description || '', 40),
      ]),
      colorize
    ),
  ].join('\n');
};

export const runBillingCommand = async (
  args: string[],
  options: BillingCommandOptions,
  runtime: TonCommandRuntime
): Promise<number> => {
  const [subcommand, ...rest] = args;
  const client = runtime.createClient(options);
  const colorize = shouldColorize(options, runtime);
  const now = runtime.now();
  const json = isJsonMode(options);

  return withApiHints({ feature: 'billing' }, async () => {
    switch (subcommand) {
      case undefined:
      case 'account':
      case 'show': {
        const account = await client.getBillingAccount();
        if (json) {
          writeJson(runtime, account);
          return 0;
        }
        writeLine(runtime, formatBillingAccountText(account, colorize, now));
        return 0;
      }

      case 'plans': {
        const [plans, account] = await Promise.all([
          client.listBillingPlans(),
          // The current-plan marker is a nicety; a member key without billing read still sees plans.
          client.getBillingAccount().catch(() => undefined),
        ]);
        if (json) {
          writeJson(runtime, plans);
          return 0;
        }
        writeLine(
          runtime,
          account?.billingEnforced === false
            ? 'This server has no plans or limits.'
            : formatPlansText(plans, account?.planId, colorize)
        );
        return 0;
      }

      case 'usage': {
        const groupBy = oneOf(optString(options.groupBy), GROUP_BY, '--group-by');
        const report = await client.getBillingUsage({
          from: optString(options.from),
          to: optString(options.to),
          groupBy,
        });
        if (json) {
          writeJson(runtime, report);
          return 0;
        }
        writeLine(runtime, formatUsageReportText(report, colorize));
        return 0;
      }

      case 'ledger': {
        const limit = optInt(options.limit, '--limit', 1, 1000) ?? 50;
        const entries = await client.listLedger({ limit });
        if (json) {
          writeJson(runtime, entries);
          return 0;
        }
        writeLine(runtime, formatLedgerText(entries, colorize, now));
        return 0;
      }

      case 'topup':
      case 'top-up': {
        if (rest[0] === undefined) {
          throw new SilentError('Usage: ton billing topup <usd> [--note <text>]');
        }
        const amountMicros = parseUsdToMicros(rest[0]);
        const account = await client.topUp({ amountMicros, note: optString(options.note) });
        if (json) {
          writeJson(runtime, account);
          return 0;
        }
        writeLine(
          runtime,
          `Added ${formatMicros(amountMicros)}. Balance is now ${formatMicros(account.balanceMicros)}${account.outOfCredits ? ' (still out of credits)' : ''}.`
        );
        return 0;
      }

      case 'plan':
      case 'change-plan': {
        const planId = oneOf(optString(rest[0]), PLAN_IDS, 'planId');
        if (!planId) {
          throw new SilentError(`Usage: ton billing plan <${PLAN_IDS.join('|')}>`);
        }
        const account = await client.changePlan({ planId });
        if (json) {
          writeJson(runtime, account);
          return 0;
        }
        writeLine(
          runtime,
          `Workspace plan is now ${account.plan?.name ?? account.planId} (${account.planId}): ${formatCount(account.machineMinutesIncluded)} machine minutes and ${formatMicros(account.modelMicrosIncluded)} model credits included per period.`
        );
        return 0;
      }

      default:
        throw new SilentError(`Unknown billing subcommand "${subcommand}". Usage: ${USAGE}`);
    }
  });
};

export const registerBillingCommand = (cli: CAC, runtime: TonCommandRuntime) => {
  cli
    .command('billing [...args]', 'Plan, credits, usage, ledger, top-ups')
    .usage(USAGE)
    .option('--from <date>', 'Usage window start, YYYY-MM-DD or RFC3339 (usage)')
    .option('--to <date>', 'Usage window end, YYYY-MM-DD or RFC3339 (usage)')
    .option('--group-by <key>', 'day | model | machine | thread | member (usage)')
    .option('--limit <n>', 'Max ledger entries (ledger, default 50)')
    .option('--note <text>', 'Ledger note (topup; server operator only)')
    .action((args: string[] | undefined, options: BillingCommandOptions) =>
      runBillingCommand((args ?? []).map(String), options, runtime)
    );
};
