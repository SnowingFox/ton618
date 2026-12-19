import type { HelpCommand } from './types';

export const BILLING_GROUP_COMMAND: HelpCommand = {
  name: 'billing',
  description: 'Plan, included machine minutes and model credits, balance, usage reports, ledger, top-ups',
  usageText: 'galaxia billing <account|plans|usage|ledger|topup|plan> [...args] [options]',
  subcommands: [
    ['billing account', 'Plan, period, minutes and credits used/included, balance, out-of-credits'],
    ['billing plans', 'Available plans and what they include (* = current)'],
    ['billing usage [--from --to --group-by]', 'Machine and model spend grouped by day, model, machine, thread, or member'],
    ['billing ledger [--limit <n>]', 'Append-only ledger entries, newest first'],
    ['billing topup <usd> [--note]', 'Add credits by hand, no payment (server operator only)'],
    ['billing plan <planId>', 'Change the plan by hand, no payment (server operator only)'],
  ],
  options: [
    ['--from <date>', 'Usage window start, YYYY-MM-DD or RFC3339 (usage)'],
    ['--to <date>', 'Usage window end, YYYY-MM-DD or RFC3339 (usage)'],
    ['--group-by <key>', 'day | model | machine | thread | member (usage)'],
    ['--limit <n>', 'Max ledger entries (ledger, default 50)'],
    ['--note <text>', 'Ledger note (topup)'],
  ],
  exampleGroups: [
    {
      title: 'Credits and spend',
      examples: [
        ['galaxia billing', 'Show the account summary.'],
        ['galaxia billing usage --group-by machine', 'Which machines used the most minutes this period.'],
        ['galaxia billing topup 25 --note "December"', 'Add $25.00 to the balance.'],
      ],
    },
  ],
  notes: ['Amounts are integer micro-USD on the wire and print as dollars.'],
};

export const BILLING_COMMANDS: HelpCommand[] = [
  { name: 'billing', description: 'Plan, credits, balance, and usage', options: [] },
];
