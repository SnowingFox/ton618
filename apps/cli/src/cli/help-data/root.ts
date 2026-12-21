import { existsSync, readFileSync } from 'node:fs';
import { dirname, join } from 'node:path';
import { fileURLToPath } from 'node:url';

/** Short product tagline shown in root help output. */
export const TAGLINE = 'Control plane CLI for Ton618 fleets, bots, and sessions.';

/** The CLI version tsup bakes into the bundle (tsup.config.ts `define`); absent from source runs. */
declare const __TON_CLI_VERSION__: string | undefined;

/**
 * The CLI version: baked into the bundle at build time (the server syncs `dist/cli.js` alone into
 * cloud sandboxes, with no package.json beside it), else the nearest `@ton618/cli` package.json.
 * Works from source (`src/`), bundled (`dist/cli.js`), or linked installs.
 */
export const getCliVersion = (): string => {
  if (typeof __TON_CLI_VERSION__ === 'string' && __TON_CLI_VERSION__) {
    return __TON_CLI_VERSION__;
  }
  let current = dirname(fileURLToPath(import.meta.url));
  for (let depth = 0; depth < 6; depth += 1) {
    const packagePath = join(current, 'package.json');
    if (existsSync(packagePath)) {
      try {
        const pkg = JSON.parse(readFileSync(packagePath, 'utf-8')) as {
          name?: string;
          version?: string;
        };
        if (pkg.name === '@ton618/cli' && pkg.version) {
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
  ['ton help status', 'Show workspace overview, fleet, and health commands'],
  ['ton help threads', 'Show thread inspection, spawning, messaging, and gate controls'],
  ['ton help worktree', 'Show git worktree/branch commands and thread self-awareness'],
  ['ton help issues', 'Show native ton618 issues (not GitHub Issues): sub-issues, links, comments, events'],
  ['ton help flows', 'Show flows: the plan graph per request your owner sees on the captain Overview'],
  ['ton help outcomes', "Show outcomes: a captain's measurable goal with readings, budget and plan"],
  ['ton help prs', 'Show pull requests, stacked diffs, PR creation, and restacking'],
  ['ton help bots', 'Show bot, workspace files (soul/memory/crew-rules/notes), and crew commands'],
  ['ton help drive', "Show Captain Drive: shared versioned artifacts that survive sandbox reclaim"],
  ['ton help memory', "Show Captain & Workstream Memory: durable decisions, conventions, preferences, learnings"],
  ['ton help tasks', 'Show background subagent/shell tasks and server jobs'],
  ['ton help targets', 'Show execution targets, git inspection, and projects'],
  ['ton help models', 'Show models, providers, quotas, usage, and gateway commands'],
  ['ton help devices', 'Show devices: pairing, paired computers and SSH hosts'],
  ['ton help cloud', 'Show cloud sandboxes: availability, history with request ids, end, extend, logs, snapshots'],
  ['ton help preview', 'Show sandbox previews: expose HTML snapshots or sandbox HTTP ports at /sandbox-preview/<id>'],
  ['ton help env', "Show a project's machine environment and prebuilds"],
  ['ton help billing', 'Show plan, credits, usage, ledger, and top-ups'],
  ['ton help api-keys', 'Show API keys and whoami'],
  ['ton help grants', 'Show connector accounts and permission grants'],
  ['ton help admin', 'Show runs, traces, events, stability, gateway, and audit'],
  ['ton help connectors', 'Show Lark/GitHub connectors and how bots reply to external conversations'],
  ['ton agent-context', 'Print every command, flag, and description as JSON (for agents)'],
  ['ton help browser', 'Show desktop browser commands: open, snapshot, click, fill, read, screenshot'],
];
