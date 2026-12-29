import type { BotStackLayer } from '@ton618/core/protocol';
import type { CAC } from 'cac';
import { isJsonMode, shouldColorize } from '../cli/ai-mode';
import { writeJson, writeLine } from '../cli/ai-output';
import { optString } from '../cli/args';
import { SilentError } from '../errors';
import type { TonCommandRuntime } from '../runtime';
import { runCreatePRCommand } from './prs-create';
import { runDiffPRCommand } from './prs-diff';
import { currentBranchOf } from './prs-githost';
import {
  formatLayerResultsText,
  formatLayerTreeText,
  landLayer,
  readLocalLayers,
  trackLayer,
  type LocalLayer,
} from './prs-layers';
import {
  computeRestackPlan,
  formatRestackPlanText,
  runRestackPRsCommand,
  type RestackPlan,
  type RestackStep,
} from './prs-restack';
import {
  fetchScopedPRs,
  resolveStackOnBase,
  type PRScopeResult,
  type PRsCommandOptions,
} from './prs-scope';
import {
  formatPRListText,
  formatPRStacksText,
  groupPRStacks,
  sortStackBottomUp,
  type PRStack,
} from './prs-stack';

export {
  computeRestackPlan,
  fetchScopedPRs,
  formatPRListText,
  formatPRStacksText,
  formatRestackPlanText,
  groupPRStacks,
  resolveStackOnBase,
  sortStackBottomUp,
  type PRScopeResult,
  type PRStack,
  type PRsCommandOptions,
  type RestackPlan,
  type RestackStep,
};

const USAGE =
  'ton prs <list|diff|stack|create|restack|land|track> [...args] [--project <id>] [--bot <id>] [--thread <id|me>]';

type LayerView = LocalLayer | BotStackLayer;

export const runPRsCommand = async (
  args: string[],
  options: PRsCommandOptions,
  runtime: TonCommandRuntime
): Promise<number> => {
  const [subcommand, ...rest] = args;
  const client = runtime.createClient(options);
  const colorize = shouldColorize(options, runtime);

  switch (subcommand) {
    case undefined:
    case 'list':
    case 'ls': {
      const scope = await fetchScopedPRs(client, options, runtime);
      if (isJsonMode(options)) {
        writeJson(runtime, scope.raw);
        return 0;
      }
      writeLine(runtime, formatPRListText(scope.pullRequests, colorize));
      if (scope.raw.missing?.length) writeLine(runtime, `No answer from the Git host of: ${scope.raw.missing.join(', ')}`);
      return 0;
    }

    case 'stack':
    case 'stacks': {
      // PR stacks from GitHub plus branch-chain layers (git metadata): from the server for a
      // bot's crew (`--bot`, or inside a bot), else from the repository in the current directory.
      let scope: PRScopeResult | undefined;
      let scopeError: unknown;
      try {
        scope = await fetchScopedPRs(client, options, runtime);
      } catch (err) {
        scopeError = err;
      }
      let layers: LayerView[] = [];
      if (scope?.kind === 'bot') {
        try {
          layers = (await client.getBotStack(scope.botId)).layers ?? [];
        } catch {
          layers = [];
        }
      } else {
        layers = await readLocalLayers(runtime, runtime.cwd).catch(() => [] as LocalLayer[]);
      }
      if (!scope && layers.length === 0) throw scopeError;
      const prs = scope?.pullRequests ?? [];
      if (isJsonMode(options)) {
        writeJson(runtime, { ...groupPRStacks(prs), layers });
        return 0;
      }
      const parts: string[] = [];
      const tree = formatLayerTreeText(layers, colorize);
      if (scope) {
        const prText = formatPRStacksText(prs, colorize);
        // Without stacked PRs the PR section is noise when branch layers exist.
        if (!tree || groupPRStacks(prs).stacks.length > 0) parts.push(prText);
      }
      if (tree) parts.push(tree);
      writeLine(runtime, parts.join('\n\n'));
      return 0;
    }

    case 'track': {
      // Record a branch's stacked-diff parent (what --base does for a new crew worktree).
      const parent = optString(options.base) ?? optString(options.stackOn);
      const branch = rest[0]?.trim() || (await currentBranchOf(runtime));
      if (!parent || !branch) {
        throw new SilentError('Usage: ton prs track [<branch>] --base <parent-branch>');
      }
      const tracked = await trackLayer(runtime, runtime.cwd, branch, parent);
      if (isJsonMode(options)) {
        writeJson(runtime, tracked);
        return 0;
      }
      writeLine(runtime, `Tracking ${tracked.branch} as a layer on ${tracked.parent}${tracked.parentSha ? ` (fork point ${tracked.parentSha.slice(0, 8)})` : ''}.`);
      return 0;
    }

    case 'land': {
      const branch = rest[0]?.trim() || (await currentBranchOf(runtime));
      if (!branch) {
        throw new SilentError('Usage: ton prs land [<branch>] [--into <parent>] [--squash [--message "..."]] [--push] [--dry-run]');
      }
      const res = await landLayer(runtime, runtime.cwd, {
        branch,
        into: optString(options.into),
        squash: options.squash === true,
        message: optString(options.message),
        push: options.push === true,
        dryRun: options.dryRun === true,
      });
      if (isJsonMode(options)) {
        writeJson(runtime, res);
        return 0;
      }
      if ('dryRun' in res) {
        const kids = res.children.length > 0 ? ` Then re-parent and restack: ${res.children.join(', ')}.` : '';
        writeLine(runtime, `Would land ${res.branch} into ${res.into} (${res.mode}).${kids}`);
        return 0;
      }
      const lines = [
        `Landed ${res.branch} into ${res.into} (${res.mode}): ${res.oldInto.slice(0, 8)} -> ${res.newInto.slice(0, 8)}${res.pushed ? `, pushed ${res.into}` : ''}.`,
      ];
      if (res.reparented.length > 0) {
        lines.push(formatLayerResultsText(res.restack, `Re-parented onto ${res.into} and restacked:`));
      }
      writeLine(runtime, lines.join('\n'));
      return 0;
    }

    case 'diff':
      return runDiffPRCommand(client, rest, options, runtime);

    case 'create':
    case 'new':
      return runCreatePRCommand(client, rest, options, runtime);

    case 'restack':
      return runRestackPRsCommand(client, options, runtime, colorize);

    default:
      throw new SilentError(
        `Unknown prs subcommand "${subcommand}". Usage: ${USAGE}`
      );
  }
};

export const registerPRsCommand = (
  cli: CAC,
  runtime: TonCommandRuntime
): void => {
  cli
    .command(
      'prs [...args]',
      'Inspect pull requests, view stacked diffs, create PRs, restack and land stacked branches'
    )
    .alias('pr')
    .usage(USAGE)
    .option('--project <id>', 'Project ID, slug, or name (list, diff, stack, create, restack)')
    .option('--bot <id>', 'Bot ID, prefix, name, or "me" (list, stack)')
    .option('--thread <id>', 'Thread ID, prefix, or "me" (list, stack)')
    .option('--refresh', 'Bypass PR cache and refresh from GitHub (list, stack)')
    .option('--stat', 'Only the files and the checks, no diff (diff)')
    .option('--file <path>', 'The whole diff of one file (diff)')
    .option('--title <title>', 'Pull request title (create)')
    .option('--body <text>', 'Pull request description body (create)')
    .option('--base <ref>', 'Base branch (create), parent branch (track), or base whose stacks to restack (restack)')
    .option('--stack-on <ref>', 'Stack on a PR number or branch name (create)')
    .option('--draft', 'Create pull request as draft (create)')
    .option('--ready', 'Create pull request ready for review (create)')
    .option('--issue <code|id>', 'Link created PR to an issue and set status to in_review (create; default $TON618_ISSUE_CODE)')
    .option('--push', 'Push: rebased branches with --force-with-lease (restack, land) and the landed-into branch (land)')
    .option('--dry-run', 'Print the plan without modifying git state (restack, land)')
    .option('--into <branch>', 'Branch to land into; default the recorded parent (land)')
    .option('--squash', 'Land as one squash commit instead of a fast-forward (land)')
    .option('--message <text>', 'Squash commit subject (land --squash)')
    .action((args: string[] | undefined, options: PRsCommandOptions) =>
      runPRsCommand((args ?? []).map(String), options, runtime)
    );
};
