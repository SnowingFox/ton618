import { describe, expect, test } from 'bun:test';
import type {
  BillingAccount,
  BillingPlan,
  BillingUsageReport,
  LedgerEntry,
} from '@ton618/core/protocol';
import { runCli } from '../../src/cli/app';
import { formatUsageReportText, parseUsdToMicros } from '../../src/commands/billing';
import { formatMicros } from '../../src/ui/format';
import { apiError, missingEndpoint, plain, ton } from './cloud-fixtures';
import { createTestRuntime } from './helpers';

const plans: BillingPlan[] = [
  {
    id: 'pro',
    name: 'Pro',
    monthlyPriceMicros: 200_000_000,
    includedMachineMinutes: 12_000,
    includedModelMicros: 100_000_000,
    memoryCapGb: 64,
    maxSize: 'ultra',
    maxVcpu: 0,
    maxMemoryGb: 0,
    driveGb: 0,
    snapshotGb: 0,
    apiRpm: 600,
    sortOrder: 3,
  },
  {
    id: 'free',
    name: 'Free',
    monthlyPriceMicros: 0,
    includedMachineMinutes: 0,
    includedModelMicros: 0,
    memoryCapGb: 4,
    maxSize: 'small',
    maxVcpu: 0,
    maxMemoryGb: 0,
    driveGb: 0,
    snapshotGb: 0,
    apiRpm: 30,
    sortOrder: 1,
  },
];

const account: BillingAccount = {
  workspaceId: 'default',
  planId: 'pro',
  plan: plans[0]!,
  periodStart: '2026-12-01T00:00:00Z',
  periodEnd: '2027-01-01T00:00:00Z',
  machineMinutesUsed: 3_000,
  machineMinutesIncluded: 12_000,
  modelMicrosUsed: 25_500_000,
  modelMicrosIncluded: 100_000_000,
  balanceMicros: 12_340_000,
  awakeMemoryGb: 12,
  outOfCredits: false,
  updatedAt: '2026-12-09T23:00:00Z',
};

const report: BillingUsageReport = {
  from: '2026-12-01T00:00:00Z',
  to: '2026-12-10T00:00:00Z',
  groupBy: 'machine',
  totals: {
    key: 'total',
    machineMinutes: 3000,
    machineMicros: 5_000_000,
    modelMicros: 25_500_000,
    inputTokens: 1_200_000,
    outputTokens: 300_000,
    byokTokens: 0,
  },
  buckets: [
    {
      key: 'a1b2c3d4-0000-4000-8000-000000000001',
      label: 'api-box',
      machineMinutes: 2500,
      machineMicros: 4_166_667,
      modelMicros: 20_000_000,
      inputTokens: 1_000_000,
      outputTokens: 250_000,
      byokTokens: 0,
    },
  ],
};

const ledger: LedgerEntry[] = [
  {
    id: 42,
    workspaceId: 'default',
    entryType: 'topup',
    source: 'external',
    amountMicros: 25_000_000,
    machineMinutes: 0,
    description: 'December',
    createdAt: '2026-12-09T23:00:00Z',
  },
  {
    id: 41,
    workspaceId: 'default',
    entryType: 'machine_time',
    source: 'included_minutes',
    amountMicros: -6_667,
    machineMinutes: 4,
    machineId: 'a1b2c3d4-0000-4000-8000-000000000001',
    createdAt: '2026-12-09T22:00:00Z',
  },
];

const handler = ({ method, path, body }: { method: string; path: string; body?: unknown }) => {
  if (path === '/api/billing/account') return { body: account };
  if (path === '/api/billing/plans') return { body: plans };
  if (path === '/api/billing/usage') return { body: report };
  if (path === '/api/billing/ledger') return { body: ledger };
  if (method === 'POST' && path === '/api/admin/billing/topup') {
    return { body: { ...account, balanceMicros: account.balanceMicros + (body as { amountMicros: number }).amountMicros } };
  }
  if (method === 'POST' && path === '/api/admin/billing/plan') {
    return { body: { ...account, planId: 'free', plan: plans[1], machineMinutesIncluded: 0, modelMicrosIncluded: 0 } };
  }
  return { status: 404, body: { code: 'not_found', error: 'not found' } };
};

describe('money and amounts', () => {
  test('formatMicros prints dollars from integer micros', () => {
    expect(formatMicros(0)).toBe('$0.00');
    expect(formatMicros(1_230_000)).toBe('$1.23');
    expect(formatMicros(1_234_500_000)).toBe('$1,234.50');
    expect(formatMicros(-120_000)).toBe('-$0.12');
    expect(formatMicros(4_200)).toBe('$0.0042');
    expect(formatMicros(undefined)).toBe('$0.00');
  });

  test('parseUsdToMicros never uses floats and rejects junk', () => {
    expect(parseUsdToMicros('25')).toBe(25_000_000);
    expect(parseUsdToMicros('$12.50')).toBe(12_500_000);
    expect(parseUsdToMicros(0.1)).toBe(100_000);
    expect(parseUsdToMicros('0.000001')).toBe(1);
    expect(parseUsdToMicros('1,000')).toBe(1_000_000_000);
    expect(() => parseUsdToMicros('0')).toThrow('greater than $0');
    expect(() => parseUsdToMicros('-5')).toThrow('positive dollar value');
    expect(() => parseUsdToMicros('1.0000001')).toThrow('positive dollar value');
    expect(() => parseUsdToMicros('ten')).toThrow('positive dollar value');
  });
});

describe('ton billing', () => {
  test('account is the default and shows plan, period, usage, balance', async () => {
    const { runtime, output, requests } = createTestRuntime(handler);
    expect(await runCli(ton('billing'), '/repo', runtime)).toBe(0);
    expect(requests.map((r) => r.path)).toEqual(['/api/billing/account']);
    const text = plain(output.stdout);
    expect(text).toContain('Plan:            Pro (pro)  $200.00/mo');
    expect(text).toContain('Period:          2026-12-01 → 2027-01-01  resets in 22d 0h 0m 0s');
    expect(text).toContain('Machine minutes: 3,000 / 12,000 (25.0%)');
    expect(text).toContain('Model credits:   $25.50 / $100.00 (25.5%)');
    expect(text).toContain('Balance:         $12.34');
    expect(text).toContain('Awake memory:    12 GB / 64 GB cap');
    expect(text).toContain('Out of credits:  no');

    output.stdout = '';
    expect(await runCli(ton('billing', 'account', '--json'), '/repo', runtime)).toBe(0);
    expect(JSON.parse(output.stdout)).toEqual(account);
  });

  test('account warns when out of credits', async () => {
    const { runtime, output } = createTestRuntime(() => ({
      body: { ...account, outOfCredits: true, balanceMicros: -1_000_000 },
    }));
    expect(await runCli(ton('billing'), '/repo', runtime)).toBe(0);
    const text = plain(output.stdout);
    expect(text).toContain('Out of credits:  yes');
    expect(text).toContain('Balance:         -$1.00');
    expect(text).toContain('New Cloud and Official turns wait');
  });

  test('a server without limits names what was used and no plan (TON-630)', async () => {
    const { runtime, output } = createTestRuntime(({ path }) =>
      path === '/api/billing/plans' ? { body: plans } : { body: { ...account, billingEnforced: false } }
    );
    expect(await runCli(ton('billing'), '/repo', runtime)).toBe(0);
    expect(await runCli(ton('billing', 'plans'), '/repo', runtime)).toBe(0);
    const text = plain(output.stdout);
    expect(text).toContain('Machine minutes: 3,000\n');
    expect(text).toContain('Official models: $25.50\n');
    expect(text.match(/This server has no plans or limits\./g)).toHaveLength(2);
    for (const none of ['Pro', 'Balance', ' / ', 'included', 'cap']) expect(text).not.toContain(none);
  });

  test('plans are sorted with the current plan marked', async () => {
    const { runtime, output } = createTestRuntime(handler);
    expect(await runCli(ton('billing', 'plans'), '/repo', runtime)).toBe(0);
    const lines = plain(output.stdout).split('\n');
    expect(lines[2]).toMatch(/^free\s+Free\s+\$0\.00\s+0\s+\$0\.00\s+4 GB\s+small\s+30$/);
    expect(lines[3]).toMatch(/^pro \*\s+Pro\s+\$200\.00\s+12,000\s+\$100\.00\s+64 GB\s+ultra\s+600$/);

    output.stdout = '';
    expect(await runCli(ton('billing', 'plans', '--json'), '/repo', runtime)).toBe(0);
    expect(JSON.parse(output.stdout)).toEqual(plans);
  });

  test('usage passes from/to/groupBy and validates --group-by', async () => {
    const { runtime, output, requests } = createTestRuntime(handler);
    expect(
      await runCli(ton('billing', 'usage', '--from', '2026-12-01', '--to', '2026-12-10', '--group-by', 'machine'), '/repo', runtime)
    ).toBe(0);
    expect(requests.at(-1)).toMatchObject({
      path: '/api/billing/usage',
      query: '?from=2026-12-01&to=2026-12-10&groupBy=machine',
    });
    const text = plain(output.stdout);
    expect(text).toContain('Usage 2026-12-01 → 2026-12-10 by machine:  machine=3,000 min ($5.00)  model=$25.50  tokens in=1.20M out=300.0k  total=$30.50');
    expect(text).toMatch(/api-box \(a1b2c3d4-000\)\s+2,500\s+\$4\.17\s+\$20\.00\s+1\.00M\s+250\.0k\s+0\s+\$24\.17/);

    output.stderr = '';
    const before = requests.length;
    expect(await runCli(ton('billing', 'usage', '--group-by', 'week'), '/repo', runtime)).toBe(1);
    expect(output.stderr).toContain('--group-by must be one of day, model, machine, thread, member (got "week")');
    expect(requests.length).toBe(before);
  });

  test('ledger passes --limit and colours credits/debits', async () => {
    const { runtime, output, requests } = createTestRuntime(handler);
    expect(await runCli(ton('billing', 'ledger', '--limit', '2'), '/repo', runtime)).toBe(0);
    expect(requests.at(-1)).toMatchObject({ path: '/api/billing/ledger', query: '?limit=2' });
    const text = plain(output.stdout);
    expect(text).toMatch(/42\s+1h ago\s+topup\s+external\s+\$25\.00\s+-\s+-\s+December/);
    expect(text).toMatch(/41\s+2h ago\s+machine_time\s+included_minutes\s+-\$0\.0067\s+4\s+machine a1b2c3d4/);
  });

  test('topup converts dollars to micros; plan validates the id', async () => {
    const { runtime, output, requests } = createTestRuntime(handler);
    expect(await runCli(ton('billing', 'topup', '25.50', '--note', 'Dec'), '/repo', runtime)).toBe(0);
    expect(requests.at(-1)).toMatchObject({
      method: 'POST',
      path: '/api/admin/billing/topup',
      body: { amountMicros: 25_500_000, note: 'Dec' },
    });
    expect(plain(output.stdout)).toContain('Added $25.50. Balance is now $37.84.');

    expect(await runCli(ton('billing', 'plan', 'free', '--json'), '/repo', runtime)).toBe(0);
    expect(requests.at(-1)).toMatchObject({ method: 'POST', path: '/api/admin/billing/plan', body: { planId: 'free' } });

    output.stderr = '';
    expect(await runCli(ton('billing', 'plan', 'gold'), '/repo', runtime)).toBe(1);
    expect(output.stderr).toContain('planId must be one of free, lite, pro, max, enterprise (got "gold")');
    output.stderr = '';
    expect(await runCli(ton('billing', 'topup'), '/repo', runtime)).toBe(1);
    expect(output.stderr).toContain('Usage: ton billing topup <usd>');
  });

  test('403 on admin actions and 402 out_of_credits get hints; missing API is explained', async () => {
    const forbidden = createTestRuntime(() => apiError(403, 'forbidden', 'admin only'));
    expect(await runCli(ton('billing', 'topup', '5'), '/repo', forbidden.runtime)).toBe(1);
    expect(forbidden.output.stderr).toContain('Permission denied: admin only.');

    const broke = createTestRuntime(() => apiError(402, 'out_of_credits', 'your workspace is out of credits'));
    expect(await runCli(ton('billing', 'plan', 'pro'), '/repo', broke.runtime)).toBe(1);
    expect(broke.output.stderr).toContain('an admin can add credits with `ton billing topup <usd>`');

    const missing = createTestRuntime(() => missingEndpoint());
    expect(await runCli(ton('billing'), '/repo', missing.runtime)).toBe(1);
    expect(missing.output.stderr).toContain('This ton618-server has no billing API');
  });
});

describe('usage by thread without a list', () => {
  const none = { key: 'total', machineMinutes: 0, machineMicros: 0, modelMicros: 0, inputTokens: 0, outputTokens: 0, byokTokens: 0 };
  const text = (totals: Partial<BillingUsageReport['totals']>, buckets: BillingUsageReport['buckets'] = []) =>
    formatUsageReportText({ from: '2026-12-01T00:00:00Z', to: '2026-12-02T00:00:00Z', groupBy: 'thread', totals: { ...none, ...totals }, buckets }, false);

  test('says that nothing was used only when nothing was', () => {
    expect(text({})).toContain('no usage in this window');
    for (const used of [{ inputTokens: 10 }, { machineMinutes: 10 }, { awakeSeconds: 30 }, { byokTokens: 5 }]) {
      expect(text(used)).toContain('signed-in person');
      expect(text(used)).not.toContain('no usage in this window');
    }
  });

  test('other threads are a line without an id', () => {
    const out = text({ inputTokens: 10 }, [{ ...none, key: '', label: 'Other threads', inputTokens: 10 }]);
    expect(out).toContain('Other threads');
    expect(out).not.toContain('Other threads (');
  });
});
