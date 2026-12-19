import { existsSync, readFileSync } from 'node:fs';
import { dirname, join } from 'node:path';
import { fileURLToPath } from 'node:url';

/** Short product tagline shown in root help output. */
export const TAGLINE = 'Control plane CLI for Galaxia fleets, bots, and sessions.';

/**
 * Read the CLI version from the nearest `@galaxiaio/cli` package.json.
 * Works from source (`src/`), bundled (`dist/cli.js`), or linked installs.
 */
export const getCliVersion = (): string => {
  let current = dirname(fileURLToPath(import.meta.url));
  for (let depth = 0; depth < 6; depth += 1) {
    const packagePath = join(current, 'package.json');
    if (existsSync(packagePath)) {
      try {
        const pkg = JSON.parse(readFileSync(packagePath, 'utf-8')) as {
          name?: string;
          version?: string;
        };
        if (pkg.name === '@galaxiaio/cli' && pkg.version) {
          return pkg.version;
        }
      } catch {
        // Keep walking up.
      }
    }

    const next = dirname(current);
    if (next === current) {
      break;
    }
    current = next;
  }

  return '0.1.0';
};

/** Quick pointers from root help to detailed command group manuals. */
export const DETAILED_HELP: [command: string, description: string][] = [
  ['galaxia help status', 'Show workspace overview, fleet, and health commands'],
  ['galaxia help threads', 'Show thread inspection, spawning, messaging, and gate controls'],
  ['galaxia help worktree', 'Show git worktree/branch commands and thread self-awareness'],
  ['galaxia help issues', 'Show native galaxia issues (not GitHub Issues): sub-issues, links, comments, events'],
  ['galaxia help flows', 'Show flows: the plan graph per request your owner sees on the captain Overview'],
  ['galaxia help outcomes', "Show outcomes: a captain's measurable goal with readings, budget and plan"],
  ['galaxia help prs', 'Show pull requests, stacked diffs, PR creation, and restacking'],
  ['galaxia help bots', 'Show bot, workspace files (soul/memory/crew-rules/notes), and crew commands'],
  ['galaxia help tasks', 'Show background subagent/shell tasks and server jobs'],
  ['galaxia help targets', 'Show execution targets, git inspection, and projects'],
  ['galaxia help models', 'Show models, providers, quotas, usage, and gateway commands'],
  ['galaxia help devices', 'Show devices: pairing, paired computers and SSH hosts'],
  ['galaxia help cloud', 'Show cloud sandboxes: availability, history with request ids, end, extend, logs, snapshots'],
  ['galaxia help env', "Show a project's machine environment and prebuilds"],
  ['galaxia help billing', 'Show plan, credits, usage, ledger, and top-ups'],
  ['galaxia help api-keys', 'Show API keys and whoami'],
  ['galaxia help grants', 'Show connector accounts and permission grants'],
  ['galaxia help admin', 'Show runs, traces, events, stability, gateway, and audit'],
  ['galaxia help connectors', 'Show Lark/GitHub connectors and how bots reply to external conversations'],
  ['galaxia agent-context', 'Print every command, flag, and description as JSON (for agents)'],
  ['galaxia help browser', 'Show desktop browser commands: open, snapshot, click, fill, read, screenshot'],
];
