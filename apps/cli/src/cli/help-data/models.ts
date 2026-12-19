import type { HelpCommand } from './types';

export const MODELS_HELP_COMMAND: HelpCommand = {
  name: 'models',
  description: 'Inspect available models, providers, rate-limit quotas, usage analytics, and MCP servers',
  usageText: 'galaxia <models|providers|quotas|usage|mcp> [...args] [options]',
  subcommands: [
    ['models [--harness <id>] [--route <kind>]', 'List available models across subscription, Magpie, and BYOK routes'],
    ['providers [list|discover]', 'List configured providers or run live discovery'],
    ['quotas [--probe] [--target <id>]', 'Show rate-limit quota windows (or re-probe live)'],
    ['usage [--range 24h|7d|30d|90d|all]', 'Show token and USD usage analytics by harness, model, and turn'],
    ['mcp', 'List configured MCP servers'],
  ],
  options: [
    ['--harness <id>', 'Filter models or usage by harness (claude-code|codex|opencode)'],
    ['--route <kind>', 'Filter models by routeKind (subscription|magpie|byok|builtin)'],
    ['--probe', 'Trigger a fresh quota probe before displaying (quotas)'],
    ['--target <id>', 'Target ID for quota probe (quotas)'],
    ['--range <range>', 'Usage window: 24h | 7d | 30d | 90d | all | custom (default 7d)'],
    ['--from <date>', 'Start date YYYY-MM-DD or RFC3339 when range=custom (usage)'],
    ['--to <date>', 'End date YYYY-MM-DD or RFC3339 when range=custom (usage)'],
    ['--limit <n>', 'Max recent turns in usage output (default 15)'],
    ['--node <id>', 'Node ID for provider discovery (providers discover)'],
  ],
  exampleGroups: [
    {
      title: 'Telemetry & configuration',
      examples: [
        ['galaxia models --harness claude-code', 'List models compatible with Claude Code.'],
        ['galaxia quotas', 'Show remaining 5h/7d rate-limit windows across providers.'],
        ['galaxia usage --range 7d', 'Show 7-day token and cost breakdown by harness and model.'],
        ['galaxia providers discover', 'Run fresh provider discovery on the active node.'],
        ['galaxia mcp', 'List configured MCP servers.'],
      ],
    },
  ],
};

export const TELEMETRY_COMMANDS: HelpCommand[] = [
  { name: 'models', description: 'List available models across routes', options: [] },
  { name: 'providers', description: 'List or discover configured model providers', options: [] },
  { name: 'quotas', description: 'Inspect or probe provider quota windows', options: [] },
  { name: 'usage', description: 'Show token and cost usage analytics', options: [] },
  { name: 'mcp', description: 'List configured MCP servers', options: [] },
];
