/**
 * Stacked-diff layers as plain git metadata, so stacks work with or without pull requests and
 * inside one batch branch. Every worktree of a repository shares these keys:
 *
 *   branch.<name>.galaxia-parent      the branch this layer is stacked on (a layer, a batch branch or trunk)
 *   branch.<name>.galaxia-parent-sha  the parent commit the layer was last based on (its fork point)
 *   branch.<name>.galaxia-landed      set by `galaxia prs land` once the layer was merged into that branch
 *
 * The server writes galaxia-parent/galaxia-parent-sha when a worktree is created with a base branch
 * (`galaxia threads create --crew --worktree --base <b>`, `galaxia worktree create --base <b>`) and reads
 * them for `GET /api/bots/{id}/stack` (server/internal/target/gitops_stack.go).
 */
import { mkdtempSync, rmSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import type { BranchLayer } from '@galaxia/core/protocol';
import pc from 'picocolors';
import { SilentError } from '../errors';
import type { GalaxiaCommandRuntime } from '../runtime';

export const PARENT_KEY = 'galaxia-parent';
export const PARENT_SHA_KEY = 'galaxia-parent-sha';
export const LANDED_KEY = 'galaxia-landed';
/** Pre-rename git config keys (TON-187): still read as a fallback, never written. */
export const LEGACY_PARENT_KEY = 'ton-parent';
export const LEGACY_PARENT_SHA_KEY = 'ton-parent-sha';
export const LEGACY_LANDED_KEY = 'ton-landed';

/** A layer read from the local repository, plus where it is checked out. */
export type LocalLayer = BranchLayer & {
  parentSha?: string;
  /** Worktree that has this branch checked out, if any. */
  worktree?: string;
};

export type LayerRestackStep = {
  branch: string;
  onto: string;
};

export type LayerRestackResult = {
  branch: string;
  onto: string;
  status: 'rebased' | 'up-to-date' | 'skipped';
  /** Why a step was skipped (dirty worktree, parent skipped, conflict). */
  reason?: string;
  command?: string[];
  pushed?: boolean;
};

type Git = (args: string[], cwd?: string) => Promise<{ stdout: string; stderr: string; exitCode: number }>;

const gitIn = (runtime: GalaxiaCommandRuntime, cwd: string): Git => (args, at) => runtime.runGit(args, at ?? cwd);

const ok = async (git: Git, args: string[], at?: string): Promise<string | undefined> => {
  const res = await git(args, at);
  return res.exitCode === 0 ? res.stdout.trim() : undefined;
};

const must = async (git: Git, args: string[], at?: string): Promise<string> => {
  const res = await git(args, at);
  if (res.exitCode !== 0) {
    throw new SilentError(`git ${args.join(' ')} failed: ${res.stderr.trim() || res.stdout.trim() || `exit ${res.exitCode}`}`);
  }
  return res.stdout.trim();
};

const isAncestor = async (git: Git, a: string, b: string): Promise<boolean> =>
  (await git(['merge-base', '--is-ancestor', a, b])).exitCode === 0;

/** `origin/x`, `refs/heads/x` -> `x`. */
export const normalizeParent = (ref: string): string =>
  ref.trim().replace(/^refs\/heads\//, '').replace(/^refs\/remotes\//, '').replace(/^origin\//, '');

/** Parse `git config --get-regexp` output into per-branch layer keys. */
export const parseLayerConfig = (
  out: string
): Map<string, { parent?: string; parentSha?: string; landedInto?: string }> => {
  const map = new Map<string, { parent?: string; parentSha?: string; landedInto?: string }>();
  for (const line of out.split(/\r?\n/)) {
    const sp = line.indexOf(' ');
    if (sp < 0) continue;
    const key = line.slice(0, sp);
    const value = line.slice(sp + 1).trim();
    if (!key.startsWith('branch.') || !value) continue;
    for (const [suffix, field, legacy] of [
      [`.${PARENT_SHA_KEY}`, 'parentSha', false],
      [`.${PARENT_KEY}`, 'parent', false],
      [`.${LANDED_KEY}`, 'landedInto', false],
      [`.${LEGACY_PARENT_SHA_KEY}`, 'parentSha', true],
      [`.${LEGACY_PARENT_KEY}`, 'parent', true],
      [`.${LEGACY_LANDED_KEY}`, 'landedInto', true],
    ] as const) {
      if (key.endsWith(suffix)) {
        const branch = key.slice('branch.'.length, key.length - suffix.length);
        if (!branch) break;
        const entry = map.get(branch) ?? {};
        // A branch stacked before the rename has only the legacy keys; the new key wins when both exist.
        if (!(legacy && entry[field] !== undefined)) entry[field] = value;
        map.set(branch, entry);
        break;
      }
    }
  }
  return map;
};

/** Parse `git worktree list --porcelain` into branch -> worktree path. */
export const parseWorktreeBranches = (out: string): Map<string, string> => {
  const map = new Map<string, string>();
  let path = '';
  for (const line of out.split(/\r?\n/)) {
    if (line.startsWith('worktree ')) path = line.slice('worktree '.length).trim();
    else if (line.startsWith('branch ') && path) map.set(line.slice('branch '.length).trim().replace(/^refs\/heads\//, ''), path);
  }
  return map;
};

/**
 * The commit a parent branch name stands for: the local branch, or origin/<name> when only the
 * remote has it or the local branch is strictly behind origin (a stale trunk after `git fetch`).
 */
export const resolveBranchRef = async (git: Git, name: string): Promise<{ ref: string; sha: string } | undefined> => {
  const local = await ok(git, ['rev-parse', '-q', '--verify', `refs/heads/${name}^{commit}`]);
  const remote = await ok(git, ['rev-parse', '-q', '--verify', `refs/remotes/origin/${name}^{commit}`]);
  if (local && remote && local !== remote && (await isAncestor(git, local, remote))) {
    return { ref: `origin/${name}`, sha: remote };
  }
  if (local) return { ref: name, sha: local };
  if (remote) return { ref: `origin/${name}`, sha: remote };
  return undefined;
};

/** Every branch of the repository at `cwd` that has a recorded parent, with ahead/behind counts. */
export const readLocalLayers = async (runtime: GalaxiaCommandRuntime, cwd: string): Promise<LocalLayer[]> => {
  const git = gitIn(runtime, cwd);
  const cfg = await git(['config', '--get-regexp', `^branch\\..*\\.(galaxia|ton)-(parent|parent-sha|landed)$`]);
  if (cfg.exitCode !== 0 || !cfg.stdout.trim()) return [];
  const entries = parseLayerConfig(cfg.stdout);
  if (entries.size === 0) return [];
  const worktrees = parseWorktreeBranches((await ok(git, ['worktree', 'list', '--porcelain'])) ?? '');
  const layers: LocalLayer[] = [];
  for (const [branch, e] of [...entries.entries()].sort(([a], [b]) => a.localeCompare(b))) {
    if (!e.parent) continue;
    const layer: LocalLayer = {
      branch,
      parent: e.parent,
      parentSha: e.parentSha,
      landedInto: e.landedInto,
      ahead: 0,
      behind: 0,
      worktree: worktrees.get(branch),
    };
    const head = await resolveBranchRef(git, branch);
    const parent = await resolveBranchRef(git, e.parent);
    layer.head = head?.sha;
    layer.parentHead = parent?.sha;
    if (head && parent) {
      const counts = await ok(git, ['rev-list', '--left-right', '--count', `${parent.sha}...${head.sha}`]);
      const [behind, ahead] = (counts ?? '').split(/\s+/).map((n) => Number(n) || 0);
      layer.behind = behind ?? 0;
      layer.ahead = ahead ?? 0;
    }
    layers.push(layer);
  }
  return layers;
};

/** Record `parent` as the stacked-diff parent of `branch`, with its current fork point. */
export const trackLayer = async (
  runtime: GalaxiaCommandRuntime,
  cwd: string,
  branch: string,
  rawParent: string
): Promise<{ branch: string; parent: string; parentSha?: string }> => {
  const git = gitIn(runtime, cwd);
  const parent = normalizeParent(rawParent);
  if (!parent || parent === branch) {
    throw new SilentError('A layer needs a parent branch other than itself.');
  }
  if (!(await resolveBranchRef(git, branch))) {
    throw new SilentError(`Branch "${branch}" does not exist.`);
  }
  const parentRef = await resolveBranchRef(git, parent);
  if (!parentRef) {
    throw new SilentError(`Parent branch "${parent}" does not exist locally or on origin.`);
  }
  await must(git, ['config', `branch.${branch}.${PARENT_KEY}`, parent]);
  await git(['config', '--unset', `branch.${branch}.${LANDED_KEY}`]);
  await git(['config', '--unset', `branch.${branch}.${LEGACY_LANDED_KEY}`]);
  const fork = await ok(git, ['merge-base', parentRef.sha, `refs/heads/${branch}`]);
  if (fork) await must(git, ['config', `branch.${branch}.${PARENT_SHA_KEY}`, fork]);
  return { branch, parent, parentSha: fork };
};

const TRUNK_NAMES = new Set(['main', 'master', 'trunk', 'develop']);

/** Whether branch is the repository's trunk (origin/HEAD's branch, or a conventional name). */
export const isTrunkBranch = (branch: string, trunk?: string): boolean =>
  (trunk ? branch === trunk : false) || TRUNK_NAMES.has(branch);

/** origin/HEAD's branch name ("" when the remote has no HEAD recorded). */
export const readTrunkBranch = async (runtime: GalaxiaCommandRuntime, cwd: string): Promise<string> => {
  const res = await runtime.runGit(['symbolic-ref', '-q', '--short', 'refs/remotes/origin/HEAD'], cwd);
  return res.exitCode === 0 ? res.stdout.trim().replace(/^origin\//, '') : '';
};

const activeLayers = (layers: LocalLayer[]) => layers.filter((l) => l.parent && !l.landedInto);

const childrenMap = (layers: LocalLayer[]): Map<string, string[]> => {
  const kids = new Map<string, string[]>();
  for (const l of activeLayers(layers)) {
    const list = kids.get(l.parent!) ?? [];
    list.push(l.branch);
    kids.set(l.parent!, list);
  }
  for (const list of kids.values()) list.sort();
  return kids;
};

/**
 * Bottom-up restack steps for branch-chain layers.
 * - `roots`: restack exactly these layers and everything stacked on them.
 * - `baseRef`: every layer stacked directly on that branch, and their descendants.
 * - `currentBranch`: the whole chain containing it, from its lowest layer up (when the current
 *   branch is a batch branch, every layer stacked on it). On trunk (`trunk` names it) a bare
 *   restack plans nothing: every branch made from trunk records it as parent, so sweeping them
 *   would rebase and force-push unrelated branches in other agents' worktrees. Pass `baseRef`
 *   to restack the layers on trunk on purpose.
 */
export const computeLayerRestackPlan = (
  layers: LocalLayer[],
  opts: { currentBranch?: string; baseRef?: string; roots?: string[]; trunk?: string }
): LayerRestackStep[] => {
  const active = activeLayers(layers);
  const byBranch = new Map(active.map((l) => [l.branch, l]));
  const kids = childrenMap(layers);

  let roots: string[] = [];
  if (opts.roots) {
    roots = opts.roots.filter((b) => byBranch.has(b));
  } else if (opts.baseRef) {
    roots = active.filter((l) => l.parent === opts.baseRef).map((l) => l.branch);
  } else if (opts.currentBranch) {
    const cur = opts.currentBranch;
    if (byBranch.has(cur)) {
      let top = cur;
      const seen = new Set<string>([top]);
      while (byBranch.has(byBranch.get(top)!.parent!) && !seen.has(byBranch.get(top)!.parent!)) {
        top = byBranch.get(top)!.parent!;
        seen.add(top);
      }
      roots = [top];
    } else if (!isTrunkBranch(cur, opts.trunk)) {
      roots = kids.get(cur) ?? [];
    }
  }

  const steps: LayerRestackStep[] = [];
  const visited = new Set<string>();
  const queue = [...roots].sort();
  while (queue.length > 0) {
    const b = queue.shift()!;
    if (visited.has(b)) continue;
    visited.add(b);
    const layer = byBranch.get(b);
    if (!layer) continue;
    steps.push({ branch: b, onto: layer.parent! });
    queue.push(...(kids.get(b) ?? []));
  }
  return steps;
};

export const formatLayerPlanText = (steps: LayerRestackStep[], opts: { push: boolean; colorize: boolean }): string => {
  const bold = (s: string) => (opts.colorize ? pc.bold(s) : s);
  const dim = (s: string) => (opts.colorize ? pc.dim(s) : s);
  const lines = [bold(`Restack plan (dry-run, ${steps.length} layer${steps.length === 1 ? '' : 's'}):`)];
  steps.forEach((s, i) => {
    lines.push(`  ${i + 1}. ${s.branch} -> onto ${s.onto}`);
    if (opts.push) lines.push(`     ${dim(`git push --force-with-lease origin ${s.branch}`)}`);
  });
  return lines.join('\n');
};

const dirty = async (git: Git, worktree: string): Promise<boolean> => {
  const out = await ok(git, ['status', '--porcelain', '--untracked-files=no'], worktree);
  return out === undefined || out.length > 0;
};

/**
 * Run restack steps bottom-up. Each layer is rebased in the worktree that has it checked out
 * (or a temporary worktree when none does), replaying only its own commits: those after its
 * recorded fork point (`galaxia-parent-sha`), else after its parent's pre-restack tip. A layer whose
 * worktree has uncommitted changes, or whose parent was skipped, is skipped and reported; a
 * conflict is aborted and reported, except in the caller's own worktree where it is left for
 * `git rebase --continue`.
 */
export const executeLayerRestack = async (
  runtime: GalaxiaCommandRuntime,
  cwd: string,
  steps: LayerRestackStep[],
  opts: { push?: boolean; oldBaseHints?: Map<string, string[]> } = {}
): Promise<LayerRestackResult[]> => {
  const git = gitIn(runtime, cwd);
  const layers = await readLocalLayers(runtime, cwd);
  const byBranch = new Map(layers.map((l) => [l.branch, l]));
  const worktrees = parseWorktreeBranches((await ok(git, ['worktree', 'list', '--porcelain'])) ?? '');
  const ownTop = await ok(git, ['rev-parse', '--show-toplevel']);

  const oldTips = new Map<string, string>();
  const skipped = new Set<string>();
  const results: LayerRestackResult[] = [];

  for (const step of steps) {
    const { branch, onto } = step;
    if (skipped.has(onto)) {
      skipped.add(branch);
      results.push({ branch, onto, status: 'skipped', reason: `parent ${onto} was skipped` });
      continue;
    }
    const wt = worktrees.get(branch);
    if (wt && (await dirty(git, wt))) {
      skipped.add(branch);
      results.push({ branch, onto, status: 'skipped', reason: `uncommitted changes in ${wt}; commit there, then restack` });
      continue;
    }
    const target = await resolveBranchRef(git, onto);
    const tip = await ok(git, ['rev-parse', '-q', '--verify', `refs/heads/${branch}^{commit}`]);
    if (!target || !tip) {
      skipped.add(branch);
      results.push({ branch, onto, status: 'skipped', reason: !tip ? `no local branch ${branch}` : `parent ${onto} not found` });
      continue;
    }
    oldTips.set(branch, tip);

    if (await isAncestor(git, target.sha, tip)) {
      await git(['config', `branch.${branch}.${PARENT_SHA_KEY}`, target.sha]);
      results.push({ branch, onto, status: 'up-to-date' });
      continue;
    }

    const candidates = [
      byBranch.get(branch)?.parentSha,
      ...(opts.oldBaseHints?.get(branch) ?? []),
      oldTips.get(onto),
    ].filter((c): c is string => Boolean(c));
    let oldBase: string | undefined;
    for (const c of candidates) {
      if (c !== tip && (await isAncestor(git, c, tip))) {
        oldBase = c;
        break;
      }
    }

    let at = wt;
    let temp: string | undefined;
    if (!at) {
      temp = mkdtempSync(join(tmpdir(), 'ton-restack-'));
      rmSync(temp, { recursive: true, force: true });
      await must(git, ['worktree', 'add', '-q', temp, branch]);
      at = temp;
    }
    const args = oldBase ? ['rebase', '--onto', target.ref, oldBase, branch] : ['rebase', target.ref, branch];
    const res = await git(args, at);
    if (res.exitCode !== 0) {
      const inOwnWorktree = wt !== undefined && ownTop !== undefined && wt === ownTop;
      if (!inOwnWorktree) await git(['rebase', '--abort'], at);
      if (temp) await git(['worktree', 'remove', '--force', temp]);
      const detail = res.stderr.trim() || res.stdout.trim() || `exit ${res.exitCode}`;
      throw new SilentError(
        inOwnWorktree
          ? `Rebase of ${branch} onto ${onto} stopped on a conflict: ${detail}. Resolve it, run \`git rebase --continue\`, then \`galaxia prs restack\` again for the layers above.`
          : `Rebase of ${branch} onto ${onto} hit a conflict and was aborted: ${detail}. Restack that layer from its own worktree${wt ? ` (${wt})` : ''}: \`git switch ${branch} && galaxia prs restack\`.`
      );
    }
    if (temp) await git(['worktree', 'remove', '--force', temp]);
    await git(['config', `branch.${branch}.${PARENT_SHA_KEY}`, target.sha]);
    results.push({ branch, onto, status: 'rebased', command: ['git', ...args] });
  }

  if (opts.push) {
    for (const r of results) {
      if (r.status !== 'rebased') continue;
      await must(git, ['push', '--force-with-lease', 'origin', r.branch]);
      r.pushed = true;
    }
  }
  return results;
};

export const formatLayerResultsText = (results: LayerRestackResult[], heading: string): string => {
  if (results.length === 0) return heading;
  const lines = [heading];
  results.forEach((r, i) => {
    const what =
      r.status === 'rebased'
        ? `rebased onto ${r.onto}${r.pushed ? ' (pushed)' : ''}`
        : r.status === 'up-to-date'
          ? `already on ${r.onto}`
          : `skipped: ${r.reason}`;
    lines.push(`  ${i + 1}. ${r.branch}: ${what}`);
  });
  return lines.join('\n');
};

export type LandResult = {
  branch: string;
  into: string;
  mode: 'fast-forward' | 'squash';
  oldInto: string;
  newInto: string;
  pushed: boolean;
  /** Layers that were stacked on `branch`, now re-parented onto `into`. */
  reparented: string[];
  restack: LayerRestackResult[];
};

/**
 * Land a finished layer into its parent (or batch) branch: bring it up to date with `into`,
 * fast-forward `into` to it (or add one squash commit with `squash`), mark it landed, re-parent
 * the layers stacked on it onto `into` and restack them.
 */
export const landLayer = async (
  runtime: GalaxiaCommandRuntime,
  cwd: string,
  opts: { branch: string; into?: string; squash?: boolean; message?: string; push?: boolean; dryRun?: boolean }
): Promise<LandResult | { dryRun: true; branch: string; into: string; mode: string; children: string[] }> => {
  const git = gitIn(runtime, cwd);
  const layers = await readLocalLayers(runtime, cwd);
  const layer = layers.find((l) => l.branch === opts.branch);
  const into = opts.into ? normalizeParent(opts.into) : layer?.parent;
  if (!into) {
    throw new SilentError(
      `No parent recorded for ${opts.branch}. Pass --into <branch>, or record one with \`galaxia prs track ${opts.branch} --base <parent>\`.`
    );
  }
  if (into === opts.branch) throw new SilentError('Cannot land a branch into itself.');
  const children = activeLayers(layers).filter((l) => l.parent === opts.branch).map((l) => l.branch);
  const mode = opts.squash ? 'squash' : 'fast-forward';
  if (opts.dryRun) {
    return { dryRun: true, branch: opts.branch, into, mode, children };
  }

  // A batch branch that only exists on origin gets a local branch first.
  if (!(await ok(git, ['rev-parse', '-q', '--verify', `refs/heads/${into}`]))) {
    if (!(await ok(git, ['rev-parse', '-q', '--verify', `refs/remotes/origin/${into}`]))) {
      throw new SilentError(`Branch "${into}" does not exist locally or on origin.`);
    }
    await must(git, ['branch', '--no-track', into, `origin/${into}`]);
  }
  const preTip = await must(git, ['rev-parse', '--verify', `refs/heads/${opts.branch}^{commit}`]);

  // 1. Bring the layer up to date with `into`.
  if (layer?.parent !== into) {
    // Landing somewhere other than the recorded parent: keep every commit of the branch
    // (the old fork point would drop the old parent's commits).
    await must(git, ['config', `branch.${opts.branch}.${PARENT_KEY}`, into]);
    await git(['config', '--unset', `branch.${opts.branch}.${PARENT_SHA_KEY}`]);
    await git(['config', '--unset', `branch.${opts.branch}.${LEGACY_PARENT_SHA_KEY}`]);
  }
  const pre = await executeLayerRestack(runtime, cwd, [{ branch: opts.branch, onto: into }]);
  if (pre[0]?.status === 'skipped') {
    throw new SilentError(`Cannot land ${opts.branch}: ${pre[0].reason}.`);
  }
  const tip = await must(git, ['rev-parse', '--verify', `refs/heads/${opts.branch}^{commit}`]);
  const oldInto = await must(git, ['rev-parse', '--verify', `refs/heads/${into}^{commit}`]);
  if (tip === oldInto) {
    throw new SilentError(`Nothing to land: ${opts.branch} has no commits that ${into} lacks.`);
  }
  if (!(await isAncestor(git, oldInto, tip))) {
    throw new SilentError(`${opts.branch} is not based on ${into} after restacking; restack it and retry.`);
  }

  // 2. The new tip of `into`.
  let newInto = tip;
  if (opts.squash) {
    const subjects = await ok(git, ['log', '--reverse', '--format=- %s', `${oldInto}..${tip}`]);
    const message = `${opts.message?.trim() || `Land ${opts.branch}`}${subjects ? `\n\n${subjects}` : ''}`;
    newInto = await must(git, ['commit-tree', `${tip}^{tree}`, '-p', oldInto, '-m', message]);
  }

  // 3. Move `into`: in its worktree when it is checked out, else by ref update.
  const worktrees = parseWorktreeBranches((await ok(git, ['worktree', 'list', '--porcelain'])) ?? '');
  const intoWt = worktrees.get(into);
  if (intoWt) {
    if (await dirty(git, intoWt)) {
      throw new SilentError(`Cannot land into ${into}: its worktree ${intoWt} has uncommitted changes.`);
    }
    await must(git, ['merge', '--ff-only', '-q', newInto], intoWt);
  } else {
    await must(git, ['update-ref', `refs/heads/${into}`, newInto, oldInto]);
  }
  await must(git, ['config', `branch.${opts.branch}.${LANDED_KEY}`, into]);

  // 4. Re-parent and restack what was stacked on the landed layer.
  for (const child of children) {
    await must(git, ['config', `branch.${child}.${PARENT_KEY}`, into]);
  }
  const after = await readLocalLayers(runtime, cwd);
  const steps = computeLayerRestackPlan(after, { roots: children });
  const hints = new Map(children.map((c) => [c, [preTip, tip]]));
  const restack = await executeLayerRestack(runtime, cwd, steps, { push: opts.push, oldBaseHints: hints });

  let pushed = false;
  if (opts.push) {
    await must(git, ['push', 'origin', `refs/heads/${into}:refs/heads/${into}`]);
    pushed = true;
  }
  return { branch: opts.branch, into, mode, oldInto, newInto, pushed, reparented: children, restack };
};

/** Text tree of local branch-chain layers, bottom-up from each base branch. */
export const formatLayerTreeText = (
  layers: Array<BranchLayer & { threadCode?: string; status?: string; needsRestack?: boolean }>,
  colorize: boolean
): string => {
  const bold = (s: string) => (colorize ? pc.bold(s) : s);
  const dim = (s: string) => (colorize ? pc.dim(s) : s);
  const warn = (s: string) => (colorize ? pc.yellow(s) : s);
  const stacked = layers.filter((l) => l.parent);
  if (stacked.length === 0) return '';
  const byBranch = new Map(stacked.map((l) => [l.branch, l]));
  const kids = new Map<string, string[]>();
  for (const l of stacked) {
    const list = kids.get(l.parent!) ?? [];
    list.push(l.branch);
    kids.set(l.parent!, list);
  }
  for (const list of kids.values()) list.sort();
  const bases = [...new Set(stacked.filter((l) => !byBranch.has(l.parent!)).map((l) => l.parent!))].sort();

  const lines: string[] = [];
  const describe = (l: (typeof stacked)[number]): string => {
    const parts: string[] = [];
    if (l.landedInto) {
      parts.push(dim(`landed into ${l.landedInto}`));
    } else {
      parts.push(`${l.ahead} ahead`);
      const needs = l.needsRestack ?? l.behind > 0;
      parts.push(needs ? warn(`${l.behind} behind: needs restack`) : dim('up to date'));
    }
    if (l.threadCode) parts.push(l.threadCode + (l.status ? ` ${l.status}` : ''));
    return parts.join(dim(' · '));
  };
  const walk = (branch: string, depth: number, seen: Set<string>) => {
    for (const child of kids.get(branch) ?? []) {
      if (seen.has(child)) continue;
      seen.add(child);
      const l = byBranch.get(child)!;
      lines.push(`${'   '.repeat(depth)}└─ ${child}  ${describe(l)}`);
      walk(child, depth + 1, seen);
    }
  };
  for (const base of bases) {
    const count = (function countAll(b: string, seen: Set<string>): number {
      let n = 0;
      for (const c of kids.get(b) ?? []) {
        if (seen.has(c)) continue;
        seen.add(c);
        n += 1 + countAll(c, seen);
      }
      return n;
    })(base, new Set());
    lines.push(bold(`Branch stack on ${base}`) + dim(` (${count} layer${count === 1 ? '' : 's'}):`));
    lines.push(`  ${base}`);
    const before = lines.length;
    walk(base, 0, new Set());
    for (let i = before; i < lines.length; i += 1) lines[i] = `  ${lines[i]}`;
  }
  return lines.join('\n');
};
