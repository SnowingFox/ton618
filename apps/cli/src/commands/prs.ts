import type {
  BotPullRequestsResponse,
  ProjectPullRequestsResponse,
  PullRequestInfo,
  ThreadPullRequestsResponse,
} from '@ton618/core/protocol';
import type { Ton618ApiClient } from '@ton618/core/api';
import type { CAC } from 'cac';
import pc from 'picocolors';
import { isJsonMode, shouldColorize } from '../cli/ai-mode';
import { writeJson, writeLine } from '../cli/ai-output';
import { optString } from '../cli/args';
import { resolveIssueRef } from '../cli/resolve';
import { SilentError } from '../errors';
import {
  resolveCaptainRef,
  resolveCurrentThreadId,
  resolveProjectId,
  resolveThreadId,
  type GlobalCliOptions,
  type TonCommandRuntime,
} from '../runtime';
import { formatStatus, renderTable, truncate } from '../ui/format';
import { isPathInside, normalizePath } from '../ui/git';
import { parseGitHubPRUrl } from './issues';
import {
  computeLayerRestackPlan,
  readTrunkBranch,
  executeLayerRestack,
  formatLayerPlanText,
  formatLayerResultsText,
  formatLayerTreeText,
  landLayer,
  readLocalLayers,
  trackLayer,
  type LocalLayer,
} from './prs-layers';

export type PRsCommandOptions = GlobalCliOptions & {
  project?: string | number;
  bot?: string | number;
  thread?: string | number;
  refresh?: boolean;
  title?: string;
  body?: string;
  base?: string | number;
  stackOn?: string | number;
  draft?: boolean;
  ready?: boolean;
  issue?: string | number;
  push?: boolean;
  dryRun?: boolean;
  into?: string | number;
  squash?: boolean;
  message?: string;
};

const USAGE =
  'ton prs <list|stack|create|restack|land|track> [...args] [--project <id>] [--bot <id>] [--thread <id|me>]';

export type PRScopeResult =
  | { kind: 'bot'; botId: string; raw: BotPullRequestsResponse; pullRequests: PullRequestInfo[] }
  | { kind: 'project'; projectId: string; raw: ProjectPullRequestsResponse; pullRequests: PullRequestInfo[] }
  | { kind: 'thread'; threadId: string; raw: ThreadPullRequestsResponse; pullRequests: PullRequestInfo[] };

export type PRStack = {
  stackId: string;
  baseBranch: string;
  repo?: string;
  prs: PullRequestInfo[];
};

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

const isActivePR = (pr: PullRequestInfo): boolean =>
  pr.state === 'open' || pr.state === 'draft';

const repoKeyOf = (pr: PullRequestInfo): string =>
  (pr.fullRepo || pr.repo || '').toLowerCase();

/**
 * Fetch pull requests from the API using explicit flags (`--thread`, `--project`, `--bot`/`--captain`),
 * falling back to `$TON618_BOT_ID`, `$TON618_THREAD_ID`, `$TON618_PROJECT_ID`, `$TON618_CAPTAIN_ID`,
 * and optionally matching `runtime.cwd` against registered projects.
 */
export const fetchScopedPRs = async (
  client: Ton618ApiClient,
  options: PRsCommandOptions,
  runtime: TonCommandRuntime,
  opts: { allowCwdFallback?: boolean } = {}
): Promise<PRScopeResult> => {
  const refresh = options.refresh === true;

  const threadFlag = optString(options.thread);
  if (threadFlag) {
    const threadId = await resolveThreadId(client, threadFlag, runtime, options);
    const raw = await client.getThreadPRs(threadId, refresh);
    return { kind: 'thread', threadId, raw, pullRequests: raw.pullRequests ?? [] };
  }

  const projectFlag = optString(options.project);
  if (projectFlag) {
    const projectId = await resolveProjectId(client, projectFlag);
    const raw = await client.listProjectPRs(projectId, refresh);
    return { kind: 'project', projectId, raw, pullRequests: raw.pullRequests ?? [] };
  }

  const botFlag = optString(options.bot) ?? optString(options.captain);
  if (botFlag) {
    const botId = await resolveCaptainRef(client, botFlag, runtime, options);
    const raw = await client.getBotPRs(botId, refresh);
    return { kind: 'bot', botId, raw, pullRequests: raw.pullRequests ?? [] };
  }

  // Smart defaults from session environment: $TON618_BOT_ID > $TON618_THREAD_ID > $TON618_PROJECT_ID > $TON618_CAPTAIN_ID.
  const envBot = runtime.env.TON618_BOT_ID?.trim();
  if (envBot) {
    const raw = await client.getBotPRs(envBot, refresh);
    return { kind: 'bot', botId: envBot, raw, pullRequests: raw.pullRequests ?? [] };
  }

  const envThread = resolveCurrentThreadId(runtime);
  if (envThread) {
    const raw = await client.getThreadPRs(envThread, refresh);
    return { kind: 'thread', threadId: envThread, raw, pullRequests: raw.pullRequests ?? [] };
  }

  const envProject = runtime.env.TON618_PROJECT_ID?.trim();
  if (envProject) {
    const raw = await client.listProjectPRs(envProject, refresh);
    return { kind: 'project', projectId: envProject, raw, pullRequests: raw.pullRequests ?? [] };
  }

  const envCaptain = runtime.env.TON618_CAPTAIN_ID?.trim();
  if (envCaptain) {
    const raw = await client.getBotPRs(envCaptain, refresh);
    return { kind: 'bot', botId: envCaptain, raw, pullRequests: raw.pullRequests ?? [] };
  }

  if (opts.allowCwdFallback) {
    const projects = await client.listProjects();
    let best: { id: string; len: number } | undefined;
    for (const proj of projects) {
      if (!proj.cwd) continue;
      if (isPathInside(runtime.cwd, proj.cwd)) {
        const len = normalizePath(proj.cwd).length;
        if (!best || len > best.len) {
          best = { id: proj.id, len };
        }
      }
    }
    if (best) {
      const raw = await client.listProjectPRs(best.id, refresh);
      return { kind: 'project', projectId: best.id, raw, pullRequests: raw.pullRequests ?? [] };
    }
  }

  throw new SilentError(
    'No PR scope found. Pass --project <id>, --bot <id>, or --thread <id|me> (or run inside a ton618 session with $TON618_BOT_ID / $TON618_THREAD_ID / $TON618_PROJECT_ID).'
  );
};

/** Find a PR's parent PR within `candidates` via `stackParentNumber` or matching `headBranch === child.baseBranch`. */
const findParentInList = (
  pr: PullRequestInfo,
  candidates: PullRequestInfo[]
): PullRequestInfo | undefined => {
  const repo = repoKeyOf(pr);
  if (pr.stackParentNumber && pr.stackParentNumber !== pr.number) {
    const byNum = candidates.find(
      (p) =>
        p.number === pr.stackParentNumber &&
        (!repo || !repoKeyOf(p) || repoKeyOf(p) === repo)
    );
    if (byNum) return byNum;
  }
  if (pr.baseBranch) {
    const byBranch = candidates.find(
      (p) =>
        p.number !== pr.number &&
        p.headBranch === pr.baseBranch &&
        (!repo || !repoKeyOf(p) || repoKeyOf(p) === repo)
    );
    if (byBranch) return byBranch;
  }
  return undefined;
};

/**
 * Topologically order PRs within a stack bottom-up (base/root PR first, leaf PRs last).
 * Falls back to `stackPosition` and PR number for deterministic tie-breaking.
 */
export const sortStackBottomUp = (prs: PullRequestInfo[]): PullRequestInfo[] => {
  if (prs.length <= 1) return [...prs];

  const byKey = new Map<string, PullRequestInfo>();
  const keyOf = (p: PullRequestInfo) => `${repoKeyOf(p)}#${p.number}`;
  for (const pr of prs) {
    byKey.set(keyOf(pr), pr);
  }

  const inDegree = new Map<string, number>();
  const children = new Map<string, string[]>();
  for (const pr of prs) {
    const k = keyOf(pr);
    inDegree.set(k, 0);
    children.set(k, []);
  }

  for (const pr of prs) {
    const parent = findParentInList(pr, prs);
    if (!parent) continue;
    const pk = keyOf(parent);
    const ck = keyOf(pr);
    if (pk === ck) continue;
    children.get(pk)!.push(ck);
    inDegree.set(ck, (inDegree.get(ck) ?? 0) + 1);
  }

  const compare = (aKey: string, bKey: string): number => {
    const a = byKey.get(aKey)!;
    const b = byKey.get(bKey)!;
    const posA = a.stackPosition ?? Number.MAX_SAFE_INTEGER;
    const posB = b.stackPosition ?? Number.MAX_SAFE_INTEGER;
    if (posA !== posB) return posA - posB;
    return a.number - b.number;
  };

  const ready = [...inDegree.entries()]
    .filter(([, deg]) => deg === 0)
    .map(([k]) => k)
    .sort(compare);

  const ordered: PullRequestInfo[] = [];
  const visited = new Set<string>();

  while (ready.length > 0) {
    const current = ready.shift()!;
    if (visited.has(current)) continue;
    visited.add(current);
    ordered.push(byKey.get(current)!);

    for (const child of children.get(current) ?? []) {
      const next = (inDegree.get(child) ?? 1) - 1;
      inDegree.set(child, next);
      if (next === 0 && !visited.has(child)) {
        ready.push(child);
        ready.sort(compare);
      }
    }
  }

  // Append any cycle participants deterministically.
  if (ordered.length < prs.length) {
    const remaining = [...byKey.keys()]
      .filter((k) => !visited.has(k))
      .sort(compare);
    for (const k of remaining) {
      ordered.push(byKey.get(k)!);
    }
  }

  return ordered;
};

/**
 * Group PRs into stacked chains (ordered bottom-up) and standalone PRs.
 * Uses server `stackId` when present, and also discovers branch-linked stacks
 * (`child.baseBranch === parent.headBranch`) when `stackId` is absent.
 */
export const groupPRStacks = (
  prs: PullRequestInfo[]
): { stacks: PRStack[]; standalone: PullRequestInfo[] } => {
  const byStackId = new Map<string, PullRequestInfo[]>();
  const ungrouped: PullRequestInfo[] = [];

  for (const pr of prs) {
    const sid = pr.stackId?.trim();
    if (sid) {
      const list = byStackId.get(sid) ?? [];
      list.push(pr);
      byStackId.set(sid, list);
    } else {
      ungrouped.push(pr);
    }
  }

  const stacks: PRStack[] = [];
  const leftover: PullRequestInfo[] = [...ungrouped];

  for (const [stackId, members] of byStackId.entries()) {
    const isMulti =
      members.length >= 2 || members.some((m) => (m.stackSize ?? 0) > 1);
    if (!isMulti) {
      leftover.push(...members);
      continue;
    }
    const sorted = sortStackBottomUp(members);
    const root = sorted[0]!;
    stacks.push({
      stackId,
      baseBranch: root.baseBranch || 'main',
      repo: root.fullRepo || root.repo,
      prs: sorted,
    });
  }

  // Discover connected components among remaining PRs via parent/child branch links.
  if (leftover.length > 0) {
    const keyOf = (p: PullRequestInfo) => `${repoKeyOf(p)}#${p.number}`;
    const adj = new Map<string, Set<string>>();
    const byKey = new Map<string, PullRequestInfo>();
    for (const pr of leftover) {
      const k = keyOf(pr);
      byKey.set(k, pr);
      adj.set(k, new Set());
    }
    for (const pr of leftover) {
      const parent = findParentInList(pr, leftover);
      if (!parent) continue;
      const pk = keyOf(parent);
      const ck = keyOf(pr);
      if (pk !== ck) {
        adj.get(pk)!.add(ck);
        adj.get(ck)!.add(pk);
      }
    }

    const seen = new Set<string>();
    const standalone: PullRequestInfo[] = [];

    for (const pr of leftover) {
      const start = keyOf(pr);
      if (seen.has(start)) continue;
      const queue = [start];
      const component: PullRequestInfo[] = [];
      seen.add(start);
      while (queue.length > 0) {
        const cur = queue.shift()!;
        component.push(byKey.get(cur)!);
        for (const next of adj.get(cur) ?? []) {
          if (!seen.has(next)) {
            seen.add(next);
            queue.push(next);
          }
        }
      }
      if (component.length >= 2) {
        const sorted = sortStackBottomUp(component);
        const root = sorted[0]!;
        stacks.push({
          stackId: root.stackId?.trim() || `stack-${root.number}`,
          baseBranch: root.baseBranch || 'main',
          repo: root.fullRepo || root.repo,
          prs: sorted,
        });
      } else {
        standalone.push(component[0]!);
      }
    }

    stacks.sort((a, b) => {
      const repoCmp = (a.repo ?? '').localeCompare(b.repo ?? '');
      if (repoCmp !== 0) return repoCmp;
      return (a.prs[0]?.number ?? 0) - (b.prs[0]?.number ?? 0);
    });

    return { stacks, standalone };
  }

  stacks.sort((a, b) => {
    const repoCmp = (a.repo ?? '').localeCompare(b.repo ?? '');
    if (repoCmp !== 0) return repoCmp;
    return (a.prs[0]?.number ?? 0) - (b.prs[0]?.number ?? 0);
  });

  return { stacks, standalone: [] };
};

const formatPRTag = (pr: PullRequestInfo): string =>
  pr.repo ? `${pr.repo}#${pr.number}` : `#${pr.number}`;

const formatChecksCell = (
  checks: PullRequestInfo['checksState'],
  colorize: boolean
): string => {
  if (!checks || checks === 'none') return '-';
  return formatStatus(checks, colorize);
};

const formatDiffCell = (pr: PullRequestInfo, colorize: boolean): string => {
  if (pr.additions === undefined && pr.deletions === undefined) return '-';
  const add = `+${pr.additions ?? 0}`;
  const del = `-${pr.deletions ?? 0}`;
  return colorize ? `${pc.green(add)}/${pc.red(del)}` : `${add}/${del}`;
};

const formatBranchesCell = (pr: PullRequestInfo, maxWidth = 38): string => {
  if (!pr.baseBranch && !pr.headBranch) return '-';
  return truncate(`${pr.baseBranch || '?'} <- ${pr.headBranch || '?'}`, maxWidth);
};

export const formatPRListText = (
  prs: PullRequestInfo[],
  colorize: boolean,
  heading?: string
): string => {
  const bold = (s: string) => (colorize ? pc.bold(s) : s);
  const title = heading ?? `Pull Requests (${prs.length}):`;
  if (prs.length === 0) {
    return `${bold(title)}\n  (no pull requests found)`;
  }

  // Fallback stack labels derived from branch links if server did not populate stackPosition/stackSize.
  const derivedStackLabel = new Map<string, string>();
  const { stacks } = groupPRStacks(prs);
  for (const stack of stacks) {
    for (let i = 0; i < stack.prs.length; i += 1) {
      const pr = stack.prs[i]!;
      const total = Math.max(stack.prs.length, pr.stackSize ?? 0);
      const pos = pr.stackPosition ?? i + 1;
      derivedStackLabel.set(`${repoKeyOf(pr)}#${pr.number}`, `${pos}/${total}`);
    }
  }

  const rows = prs.map((pr) => {
    const stackCell =
      pr.stackSize && pr.stackSize > 1 && pr.stackPosition
        ? `${pr.stackPosition}/${pr.stackSize}`
        : (derivedStackLabel.get(`${repoKeyOf(pr)}#${pr.number}`) ?? '-');
    return [
      formatPRTag(pr),
      formatStatus(pr.state, colorize),
      stackCell,
      formatChecksCell(pr.checksState, colorize),
      formatBranchesCell(pr),
      formatDiffCell(pr, colorize),
      truncate(pr.title || '(untitled)', 44),
    ];
  });

  return [
    bold(title),
    renderTable(
      ['PR', 'STATE', 'STACK', 'CHECKS', 'BRANCHES', 'DIFF', 'TITLE'],
      rows,
      colorize
    ),
  ].join('\n');
};

export const formatPRStacksText = (
  prs: PullRequestInfo[],
  colorize: boolean
): string => {
  const bold = (s: string) => (colorize ? pc.bold(s) : s);
  const dim = (s: string) => (colorize ? pc.dim(s) : s);
  const { stacks, standalone } = groupPRStacks(prs);

  if (stacks.length === 0) {
    if (standalone.length === 0) {
      return `${bold('PR Stacks (0):')}\n  (no pull requests found)`;
    }
    return [
      bold('PR Stacks (0):'),
      `  No stacked PRs found (${standalone.length} standalone PR${standalone.length === 1 ? '' : 's'} — run \`ton prs list\` to view).`,
    ].join('\n');
  }

  const sections: string[] = [];
  for (const stack of stacks) {
    const repoPrefix = stack.repo ? `${stack.repo} · ` : '';
    const header =
      bold(`Stack ${stack.stackId}`) +
      dim(` (${repoPrefix}${stack.prs.length} PRs, base: ${stack.baseBranch}):`);
    const total = Math.max(
      stack.prs.length,
      ...stack.prs.map((p) => p.stackSize ?? 0)
    );
    const rows = stack.prs.map((pr, idx) => {
      const pos = pr.stackPosition ?? idx + 1;
      return [
        `${pos}/${total}`,
        formatPRTag(pr),
        formatBranchesCell(pr, 44),
        formatStatus(pr.state, colorize),
        formatChecksCell(pr.checksState, colorize),
        pr.url,
      ];
    });
    sections.push(
      [
        header,
        renderTable(
          ['POS', 'PR', 'BRANCHES', 'STATE', 'CHECKS', 'URL'],
          rows,
          colorize
        ),
      ].join('\n')
    );
  }

  if (standalone.length > 0) {
    sections.push(
      dim(
        `Standalone PRs not in a stack: ${standalone.length} (run \`ton prs list\` to view).`
      )
    );
  }

  return sections.join('\n\n');
};

/**
 * Resolve `--stack-on <prNumber|branch>` to a git base branch name.
 * Numeric inputs (including `#42`) look up that PR's `headBranch` via the API;
 * non-numeric inputs are treated directly as a branch name.
 */
export const resolveStackOnBase = async (
  rawStackOn: string,
  client: Ton618ApiClient,
  options: PRsCommandOptions,
  runtime: TonCommandRuntime
): Promise<string> => {
  const trimmed = rawStackOn.trim();
  if (!trimmed) {
    throw new SilentError('--stack-on requires a PR number or branch name.');
  }
  const stripped = trimmed.startsWith('#') ? trimmed.slice(1) : trimmed;
  if (/^\d+$/.test(stripped)) {
    const prNumber = Number(stripped);
    const scope = await fetchScopedPRs(client, options, runtime, {
      allowCwdFallback: true,
    });
    const match = scope.pullRequests.find((p) => p.number === prNumber);
    if (!match) {
      throw new SilentError(
        `PR #${prNumber} not found. Run \`ton prs list\` to see available PRs.`
      );
    }
    if (!match.headBranch) {
      throw new SilentError(
        `PR #${prNumber} has no head branch recorded; pass --base <branch> explicitly.`
      );
    }
    return match.headBranch;
  }
  return trimmed;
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

const extractPRUrlFromGhOutput = (stdout: string): string | undefined => {
  const urlMatch = /https?:\/\/\S+\/pull\/\d+/i.exec(stdout);
  if (urlMatch) return urlMatch[0];
  const lines = stdout
    .split(/\r?\n/)
    .map((l) => l.trim())
    .filter(Boolean);
  for (let i = lines.length - 1; i >= 0; i -= 1) {
    if (/^https?:\/\//i.test(lines[i]!)) {
      return lines[i]!;
    }
  }
  return undefined;
};

type LayerView = LocalLayer | (import('@ton618/core/protocol').BotStackLayer);

/** raw origin remote URL (if configured). */
const originRemoteUrl = async (runtime: TonCommandRuntime): Promise<string | undefined> => {
  const res = await runtime.runGit(['remote', 'get-url', 'origin'], runtime.cwd);
  if (res.exitCode !== 0) return undefined;
  return res.stdout.trim() || undefined;
};

/** owner/name of the origin remote when it is on github.com. */
const originRepoSlug = async (runtime: TonCommandRuntime): Promise<string | undefined> => {
  const raw = await originRemoteUrl(runtime);
  if (!raw) return undefined;
  const m = /github\.com[:/]([\w.-]+)\/([\w.-]+?)(?:\.git)?\/?$/i.exec(raw);
  return m ? `${m[1]}/${m[2]}` : undefined;
};

/** origin's default branch (origin/HEAD), when known. */
const defaultBaseOf = async (runtime: TonCommandRuntime): Promise<string | undefined> => {
  const res = await runtime.runGit(['symbolic-ref', '--short', 'refs/remotes/origin/HEAD'], runtime.cwd);
  if (res.exitCode !== 0) return undefined;
  return res.stdout.trim().replace(/^origin\//, '') || undefined;
};

const currentBranchOf = async (runtime: TonCommandRuntime): Promise<string | undefined> => {
  const res = await runtime.runGit(['symbolic-ref', '-q', '--short', 'HEAD'], runtime.cwd);
  return res.exitCode === 0 ? res.stdout.trim() || undefined : undefined;
};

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

    case 'create':
    case 'new': {
      const title =
        optString(options.title) ??
        (rest.length > 0 ? rest.join(' ').trim() : undefined);
      if (!title) {
        throw new SilentError(
          'Usage: ton prs create --title "..." [--body "..."] [--base <ref>] [--stack-on <prNumber|branch>] [--draft | --ready] [--issue <code|id>]'
        );
      }
      if (options.draft === true && options.ready === true) {
        throw new SilentError('Cannot pass both --draft and --ready.');
      }

      const rawBase = optString(options.base);
      const rawStackOn = optString(options.stackOn);
      if (rawBase && rawStackOn) {
        throw new SilentError(
          'Pass either --base <ref> or --stack-on <prNumber|branch>, not both.'
        );
      }

      const baseBranch = rawStackOn
        ? await resolveStackOnBase(rawStackOn, client, options, runtime)
        : rawBase;

      // Push HEAD to origin if no upstream is configured or local commits are ahead.
      const upstream = await runtime.runGit(
        ['rev-parse', '--abbrev-ref', '--symbolic-full-name', '@{u}'],
        runtime.cwd
      );
      let needsPush = upstream.exitCode !== 0;
      if (!needsPush) {
        const ahead = await runtime.runGit(
          ['rev-list', '--count', '@{u}..HEAD'],
          runtime.cwd
        );
        needsPush = ahead.exitCode !== 0 || Number(ahead.stdout.trim()) > 0;
      }

      if (needsPush) {
        const pushRes = await runtime.runGit(
          ['push', '-u', 'origin', 'HEAD'],
          runtime.cwd
        );
        if (pushRes.exitCode !== 0) {
          throw new SilentError(
            `git push failed: ${pushRes.stderr.trim() || pushRes.stdout.trim() || `exit ${pushRes.exitCode}`}`
          );
        }
      }

      const body = optString(options.body) ?? '';
      // Cloud-first (TON-74): the server opens the PR through the ton618 GitHub App (your own
      // GitHub sign-in when connected, else the app installation), so no gh login is needed.
      // A repository the app doesn't cover falls back to the local gh CLI.
      let prUrl: string | undefined;
      let via = 'app';
      const head = await currentBranchOf(runtime);
      const originUrl = await originRemoteUrl(runtime);
      const repoSlug = await originRepoSlug(runtime);
      const threadId = runtime.env.TON618_THREAD_ID?.trim() || undefined;
      const isNonGitHubOrigin = Boolean(originUrl && !repoSlug);
      let fallbackToGh = false;
      if (isNonGitHubOrigin) {
        if (!head) {
          throw new SilentError('Could not determine the current git branch for creating a merge request.');
        }
        try {
          const res = await client.createGitHostPull({
            repoUrl: originUrl,
            threadId,
            head,
            base: baseBranch || (await defaultBaseOf(runtime)) || 'main',
            title,
            body,
            draft: options.draft === true,
          });
          prUrl = res.pullRequest.htmlUrl;
          via = res.via;
        } catch (err) {
          const code = (err as { code?: string }).code;
          const details = (err as { details?: { pullRequest?: { htmlUrl?: string } } }).details;
          if (code === 'pr_exists' && details?.pullRequest?.htmlUrl) {
            prUrl = details.pullRequest.htmlUrl;
            via = 'existing';
          } else {
            throw new SilentError(`Creating the merge request failed: ${(err as Error).message}`);
          }
        }
      } else {
        fallbackToGh = !head || (!repoSlug && !threadId);
      }
      if (!isNonGitHubOrigin && !fallbackToGh) {
        try {
          const res = await client.createGitHubPull({
            repo: repoSlug,
            threadId,
            head,
            base: baseBranch || (await defaultBaseOf(runtime)) || 'main',
            title,
            body,
            draft: options.draft === true,
          });
          prUrl = res.pullRequest.htmlUrl;
          via = res.via;
        } catch (err) {
          const code = (err as { code?: string }).code;
          const details = (err as { details?: { pullRequest?: { htmlUrl?: string } } }).details;
          if (code === 'pr_exists' && details?.pullRequest?.htmlUrl) {
            prUrl = details.pullRequest.htmlUrl;
            via = 'existing';
          } else if (code === 'github_app_missing' || code === 'not_found' || code === 'http_404' || code === 'validation_error') {
            fallbackToGh = true;
          } else {
            throw new SilentError(`Creating the pull request failed: ${(err as Error).message}`);
          }
        }
      }
      if (fallbackToGh) {
        const ghArgs = ['pr', 'create', '--title', title, '--body', body];
        if (baseBranch) {
          ghArgs.push('--base', baseBranch);
        }
        if (options.draft === true) {
          ghArgs.push('--draft');
        }
        const ghRes = await runtime.runGh(ghArgs, runtime.cwd);
        if (ghRes.exitCode !== 0) {
          throw new SilentError(
            `The ton618 GitHub App doesn't cover this repository and gh pr create failed: ${ghRes.stderr.trim() || ghRes.stdout.trim() || `exit ${ghRes.exitCode}`}\n` +
              'Add the repository to the app in Settings → Integrations → GitHub (or sign in to gh on this machine).'
          );
        }
        prUrl = extractPRUrlFromGhOutput(ghRes.stdout);
        via = 'gh';
      }

      // A PR opened on another branch makes this branch a layer on it (for restack/land).
      if (rawStackOn && baseBranch) {
        const head = await currentBranchOf(runtime);
        if (head && head !== baseBranch) {
          await trackLayer(runtime, runtime.cwd, head, baseBranch).catch(() => undefined);
        }
      }

      const issueRaw =
        optString(options.issue) || runtime.env.TON618_ISSUE_CODE?.trim();

      let linkedIssue:
        | { ref: string; linkId: string; status: 'in_review' }
        | undefined;
      if (issueRaw && prUrl) {
        const issueRef = await resolveIssueRef(client, issueRaw);
        const parsed = parseGitHubPRUrl(prUrl);
        const link = await client.addIssueLink(issueRef, {
          kind: 'pr',
          prUrl,
          ...(parsed.repo ? { repo: parsed.repo } : {}),
          ...(parsed.prNumber ? { prNumber: parsed.prNumber } : {}),
        });
        await client.updateIssue(issueRef, { status: 'in_review' });
        linkedIssue = { ref: issueRef, linkId: link.id, status: 'in_review' };
      }

      if (isJsonMode(options)) {
        writeJson(runtime, {
          url: prUrl ?? null,
          title,
          base: baseBranch ?? null,
          draft: options.draft === true,
          pushed: needsPush,
          via,
          issue: linkedIssue ?? null,
        });
        return 0;
      }

      const lines = [
        `Created PR${options.draft ? ' (draft)' : ''}${prUrl ? `: ${prUrl}` : ''}`,
      ];
      if (baseBranch) {
        lines.push(`Base: ${baseBranch}`);
      }
      if (linkedIssue) {
        lines.push(
          `Linked to issue ${linkedIssue.ref} (status -> in_review).`
        );
      }
      writeLine(runtime, lines.join('\n'));
      return 0;
    }

    case 'restack': {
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
    }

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
    .option('--project <id>', 'Project ID, slug, or name (list, stack, create, restack)')
    .option('--bot <id>', 'Bot ID, prefix, name, or "me" (list, stack)')
    .option('--thread <id>', 'Thread ID, prefix, or "me" (list, stack)')
    .option('--refresh', 'Bypass PR cache and refresh from GitHub (list, stack)')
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
