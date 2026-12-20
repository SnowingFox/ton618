import type { PullRequestInfo } from '@ton618/core/protocol';
import type { Ton618ApiClient } from '@ton618/core/api';
import pc from 'picocolors';
import { isJsonMode } from '../cli/ai-mode';
import { writeJson, writeLine } from '../cli/ai-output';
import { optString } from '../cli/args';
import { SilentError } from '../errors';
import type { TonCommandRuntime } from '../runtime';
import {
  computeLayerRestackPlan,
  executeLayerRestack,
  formatLayerPlanText,
  formatLayerResultsText,
  readLocalLayers,
  readTrunkBranch,
  type LocalLayer,
} from './prs-layers';
import { fetchScopedPRs, type PRsCommandOptions } from './prs-scope';
import {
  findParentInList,
  groupPRStacks,
  isActivePR,
  sortStackBottomUp,
  type PRStack,
} from './prs-stack';

export type RestackStep = {
  prNumber: number;
  branch: string;
  onto: string;
  oldUpstream?: string;
  stackId: string;
  stackPosition: number;
  stackSize: number;
};

export type RestackPlan = {
  mode: 'branch' | 'base';
  currentBranch?: string;
  baseRef?: string;
  stacks: PRStack[];
  steps: RestackStep[];
};

/**
 * Compute the bottom-up topological restack plan for open/draft PR stacks.
 * - When `baseRef` is passed (`--base`), selects all open stacks rooted at `baseRef`
 *   and rebases the root PR onto `baseRef` followed by each child PR onto its parent.
 * - Otherwise, finds the open stack containing `currentBranch` and rebases each child
 *   PR onto its parent (plus handles a merged parent PR via `--onto <trunk> <mergedBranch>`).
 */
export const computeRestackPlan = (
  prs: PullRequestInfo[],
  opts: { currentBranch?: string; baseRef?: string }
): RestackPlan => {
  const active = prs.filter((p) => isActivePR(p) && Boolean(p.headBranch));
  const merged = prs.filter((p) => p.state === 'merged' && Boolean(p.headBranch));

  const { stacks: multiStacks, standalone } = groupPRStacks(active);

  // Include standalone active PRs when they either have a merged parent or `--base` targets them.
  const allCandidateStacks: PRStack[] = [
    ...multiStacks,
    ...standalone.map((pr) => ({
      stackId: pr.stackId?.trim() || `pr-${pr.number}`,
      baseBranch: pr.baseBranch || 'main',
      repo: pr.fullRepo || pr.repo,
      prs: [pr],
    })),
  ];

  // Resolve effective root base when a stack's root PR was based on a now-merged PR.
  const findMergedParent = (pr: PullRequestInfo): PullRequestInfo | undefined =>
    findParentInList(pr, merged);

  const effectiveRootBase = (stack: PRStack): string => {
    const root = stack.prs[0];
    if (!root) return stack.baseBranch;
    const mergedParent = findMergedParent(root);
    return mergedParent?.baseBranch || root.baseBranch || stack.baseBranch;
  };

  let selectedStacks: PRStack[];
  const mode: 'branch' | 'base' = opts.baseRef ? 'base' : 'branch';

  if (opts.baseRef) {
    selectedStacks = allCandidateStacks.filter(
      (s) =>
        s.baseBranch === opts.baseRef || effectiveRootBase(s) === opts.baseRef
    );
  } else if (opts.currentBranch) {
    selectedStacks = allCandidateStacks.filter((s) =>
      s.prs.some((p) => p.headBranch === opts.currentBranch)
    );
  } else {
    selectedStacks = [];
  }

  const steps: RestackStep[] = [];
  for (const stack of selectedStacks) {
    const ordered = sortStackBottomUp(stack.prs);
    const total = ordered.length;
    const stackBranches = new Set(ordered.map((p) => p.headBranch!));

    for (let i = 0; i < ordered.length; i += 1) {
      const pr = ordered[i]!;
      const branch = pr.headBranch!;
      const parentInStack = findParentInList(pr, ordered);

      if (parentInStack && parentInStack.headBranch) {
        steps.push({
          prNumber: pr.number,
          branch,
          onto: parentInStack.headBranch,
          stackId: stack.stackId,
          stackPosition: i + 1,
          stackSize: total,
        });
        continue;
      }

      // Root PR of this active stack:
      const mergedParent = findMergedParent(pr);
      if (mergedParent && mergedParent.headBranch) {
        const trunk = opts.baseRef || mergedParent.baseBranch || 'main';
        steps.push({
          prNumber: pr.number,
          branch,
          onto: trunk,
          oldUpstream: mergedParent.headBranch,
          stackId: stack.stackId,
          stackPosition: i + 1,
          stackSize: total,
        });
        continue;
      }

      // If `--base` was explicitly passed, also rebase the root PR onto `--base`.
      if (opts.baseRef && !stackBranches.has(opts.baseRef)) {
        steps.push({
          prNumber: pr.number,
          branch,
          onto: opts.baseRef,
          stackId: stack.stackId,
          stackPosition: i + 1,
          stackSize: total,
        });
      }
    }
  }

  return {
    mode,
    currentBranch: opts.currentBranch,
    baseRef: opts.baseRef,
    stacks: selectedStacks,
    steps,
  };
};

export const formatRestackPlanText = (
  plan: RestackPlan,
  opts: { push: boolean; dryRun: boolean; colorize: boolean }
): string => {
  const bold = (s: string) => (opts.colorize ? pc.bold(s) : s);
  const dim = (s: string) => (opts.colorize ? pc.dim(s) : s);

  if (plan.steps.length === 0) {
    if (plan.mode === 'base') {
      return `No open PR stacks targeting "${plan.baseRef}" need restacking.`;
    }
    const cur = plan.currentBranch
      ? `Branch "${plan.currentBranch}"`
      : 'Current checkout';
    return `${cur} has no child branches to restack. Pass --base <ref> to restack all open stacks targeting a base branch.`;
  }

  const header = opts.dryRun
    ? bold(`Restack plan (dry-run, ${plan.steps.length} step${plan.steps.length === 1 ? '' : 's'}):`)
    : bold(`Restack plan (${plan.steps.length} step${plan.steps.length === 1 ? '' : 's'}):`);

  const lines = [header];
  for (let i = 0; i < plan.steps.length; i += 1) {
    const step = plan.steps[i]!;
    const cmd = step.oldUpstream
      ? `git rebase --onto ${step.onto} ${step.oldUpstream} ${step.branch}`
      : `git rebase ${step.onto} ${step.branch}`;
    lines.push(
      `  ${i + 1}. PR #${step.prNumber} (${step.stackPosition}/${step.stackSize}): ${cmd}`
    );
    if (opts.push) {
      lines.push(
        `     ${dim(`git push --force-with-lease origin ${step.branch}`)}`
      );
    }
  }
  return lines.join('\n');
};

export const runRestackPRsCommand = async (
  client: Ton618ApiClient,
  options: PRsCommandOptions,
  runtime: TonCommandRuntime,
  colorize: boolean
): Promise<number> => {
  const baseRef = optString(options.base);
  const push = options.push === true;
  const dryRun = options.dryRun === true;

  const branchRes = await runtime.runGit(
    ['symbolic-ref', '-q', '--short', 'HEAD'],
    runtime.cwd
  );
  const currentBranch =
    branchRes.exitCode === 0 ? branchRes.stdout.trim() || undefined : undefined;

  // Branch-chain layers (git metadata) first: they cover stacks inside one batch branch
  // and layers that have no pull request yet.
  const localLayers = await readLocalLayers(runtime, runtime.cwd).catch(() => [] as LocalLayer[]);
  // origin/HEAD only matters when the current branch is not a layer itself (is it trunk?).
  const trunk =
    localLayers.length > 0 && currentBranch && !baseRef && !localLayers.some((l) => l.branch === currentBranch)
      ? await readTrunkBranch(runtime, runtime.cwd).catch(() => '')
      : '';
  const layerSteps = computeLayerRestackPlan(localLayers, { currentBranch, baseRef, trunk });
  if (layerSteps.length > 0) {
    if (dryRun) {
      if (isJsonMode(options)) {
        writeJson(runtime, { mode: 'layers', dryRun, push, currentBranch: currentBranch ?? null, base: baseRef ?? null, steps: layerSteps, executed: [] });
        return 0;
      }
      writeLine(runtime, formatLayerPlanText(layerSteps, { push, colorize }));
      return 0;
    }
    const results = await executeLayerRestack(runtime, runtime.cwd, layerSteps, { push });
    if (isJsonMode(options)) {
      writeJson(runtime, { mode: 'layers', dryRun, push, currentBranch: currentBranch ?? null, base: baseRef ?? null, steps: layerSteps, executed: results });
      return 0;
    }
    const rebased = results.filter((r) => r.status === 'rebased').length;
    writeLine(
      runtime,
      formatLayerResultsText(results, `Restacked ${rebased} of ${results.length} layer${results.length === 1 ? '' : 's'}${push ? ' (pushed with --force-with-lease)' : ''}:`)
    );
    return results.some((r) => r.status === 'skipped') ? 1 : 0;
  }

  const scope = await fetchScopedPRs(client, options, runtime, {
    allowCwdFallback: true,
  });

  const plan = computeRestackPlan(scope.pullRequests, {
    currentBranch,
    baseRef,
  });

  if (dryRun || plan.steps.length === 0) {
    if (isJsonMode(options)) {
      writeJson(runtime, {
        dryRun,
        push,
        currentBranch: currentBranch ?? null,
        base: baseRef ?? null,
        steps: plan.steps,
        executed: [],
      });
      return 0;
    }
    writeLine(
      runtime,
      formatRestackPlanText(plan, { push, dryRun, colorize })
    );
    return 0;
  }

  // Execute steps bottom-up, tracking each branch's pre-rebase tip so children can use `--onto`.
  const oldTips = new Map<string, string>();
  const rebasedBranches = new Set<string>();
  const executed: Array<{
    prNumber: number;
    branch: string;
    onto: string;
    command: string[];
    pushed: boolean;
  }> = [];

  for (const step of plan.steps) {
    // Capture pre-rebase tip of `step.branch` before moving it, so its children know the old base SHA.
    const tipRes = await runtime.runGit(
      ['rev-parse', '-q', '--verify', step.branch],
      runtime.cwd
    );
    if (tipRes.exitCode === 0 && tipRes.stdout.trim()) {
      oldTips.set(step.branch, tipRes.stdout.trim());
    }

    const oldParentSha =
      step.oldUpstream ??
      (rebasedBranches.has(step.onto) ? oldTips.get(step.onto) : undefined);

    const rebaseArgs = oldParentSha
      ? ['rebase', '--onto', step.onto, oldParentSha, step.branch]
      : ['rebase', step.onto, step.branch];

    const res = await runtime.runGit(rebaseArgs, runtime.cwd);
    if (res.exitCode !== 0) {
      throw new SilentError(
        `Rebase failed for PR #${step.prNumber} (${step.branch} onto ${step.onto}): ${res.stderr.trim() || res.stdout.trim() || `exit ${res.exitCode}`}. Resolve conflicts and run \`git rebase --continue\`, or \`git rebase --abort\` to cancel.`
      );
    }

    rebasedBranches.add(step.branch);
    executed.push({
      prNumber: step.prNumber,
      branch: step.branch,
      onto: step.onto,
      command: ['git', ...rebaseArgs],
      pushed: false,
    });
  }

  if (push) {
    for (const item of executed) {
      const pushRes = await runtime.runGit(
        ['push', '--force-with-lease', 'origin', item.branch],
        runtime.cwd
      );
      if (pushRes.exitCode !== 0) {
        throw new SilentError(
          `git push --force-with-lease failed for ${item.branch}: ${pushRes.stderr.trim() || pushRes.stdout.trim() || `exit ${pushRes.exitCode}`}`
        );
      }
      item.pushed = true;
    }
  }

  // Restore the original checked-out branch when possible.
  if (currentBranch) {
    await runtime.runGit(['checkout', currentBranch], runtime.cwd);
  }

  if (isJsonMode(options)) {
    writeJson(runtime, {
      dryRun: false,
      push,
      currentBranch: currentBranch ?? null,
      base: baseRef ?? null,
      steps: plan.steps,
      executed,
    });
    return 0;
  }

  const summary = [
    `Restacked ${executed.length} branch${executed.length === 1 ? '' : 'es'}${push ? ' and pushed with --force-with-lease' : ''}:`,
    ...executed.map(
      (item, idx) =>
        `  ${idx + 1}. PR #${item.prNumber}: ${item.branch} -> onto ${item.onto}${item.pushed ? ' (pushed)' : ''}`
    ),
  ];
  writeLine(runtime, summary.join('\n'));
  return 0;
};
