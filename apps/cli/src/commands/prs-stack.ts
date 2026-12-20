import type { PullRequestInfo } from '@ton618/core/protocol';
import pc from 'picocolors';
import { formatStatus, renderTable, truncate } from '../ui/format';

export type PRStack = {
  stackId: string;
  baseBranch: string;
  repo?: string;
  prs: PullRequestInfo[];
};

export const isActivePR = (pr: PullRequestInfo): boolean =>
  pr.state === 'open' || pr.state === 'draft';

const repoKeyOf = (pr: PullRequestInfo): string =>
  (pr.fullRepo || pr.repo || '').toLowerCase();

/** Find a PR's parent PR within `candidates` via `stackParentNumber` or matching `headBranch === child.baseBranch`. */
export const findParentInList = (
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
