import { afterEach, describe, expect, test } from 'bun:test';
import { spawnSync } from 'node:child_process';
import { mkdtempSync, realpathSync, rmSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { runCli } from '../cli/app';
import type { RunGit } from '../runtime';
import { stripAnsi } from '../ui/format';
import { createTestRuntime } from '../../tests/unit/helpers';
import {
  computeLayerRestackPlan,
  formatLayerTreeText,
  parseLayerConfig,
  type LocalLayer,
} from './prs-layers';

// A real git repository per test, isolated from the user's git config.
const GIT_ENV = {
  ...process.env,
  GIT_CONFIG_NOSYSTEM: '1',
  GIT_CONFIG_GLOBAL: '/dev/null',
  GIT_AUTHOR_NAME: 'T',
  GIT_AUTHOR_EMAIL: 't@example.com',
  GIT_COMMITTER_NAME: 'T',
  GIT_COMMITTER_EMAIL: 't@example.com',
  GIT_TERMINAL_PROMPT: '0',
};
const realGit: RunGit = async (args, cwd) => {
  const r = spawnSync('git', args, { cwd, encoding: 'utf8', env: GIT_ENV });
  return { stdout: r.stdout ?? '', stderr: r.stderr ?? '', exitCode: r.status ?? 1 };
};
const git = (cwd: string, ...args: string[]): string => {
  const r = spawnSync('git', args, { cwd, encoding: 'utf8', env: GIT_ENV });
  if (r.status !== 0) throw new Error(`git ${args.join(' ')}: ${r.stderr}`);
  return (r.stdout ?? '').trim();
};
const commit = (cwd: string, file: string, text: string, msg: string) => {
  writeFileSync(join(cwd, file), text);
  git(cwd, 'add', file);
  git(cwd, 'commit', '-q', '-m', msg);
};

const dirs: string[] = [];
afterEach(() => {
  for (const d of dirs.splice(0)) rmSync(d, { recursive: true, force: true });
});

/** main <- batch <- l1 <- l2 <- l3, each layer in its own worktree, parents recorded via `galaxia prs track`. */
const makeStack = async () => {
  const base = realpathSync(mkdtempSync(join(tmpdir(), 'ton-layers-')));
  dirs.push(base);
  const repo = join(base, 'repo');
  spawnSync('mkdir', ['-p', repo]);
  git(repo, 'init', '-q', '-b', 'main');
  commit(repo, 'README', 'hi\n', 'init');
  git(repo, 'branch', 'batch/x');

  const run = async (cwd: string, ...args: string[]) => {
    const ctx = createTestRuntime(() => ({ status: 404, body: {} }), { cwd, runGit: realGit });
    const code = await runCli(['node', 'galaxia', ...args], cwd, ctx.runtime);
    return { code, out: stripAnsi(ctx.output.stdout), err: stripAnsi(ctx.output.stderr) };
  };

  const wt: Record<string, string> = {};
  let parent = 'batch/x';
  for (const layer of ['l1', 'l2', 'l3']) {
    wt[layer] = join(base, layer);
    git(repo, 'worktree', 'add', '-q', '-b', layer, wt[layer]!, parent);
    commit(wt[layer]!, `${layer}.ts`, `export const ${layer} = 1;\n`, `${layer}: interface`);
    const tracked = await run(wt[layer]!, 'prs', 'track', '--base', parent);
    expect(tracked.code).toBe(0);
    parent = layer;
  }
  return { base, repo, wt, run };
};

// These run dozens of real git subprocesses each (about 15 s for the file on a laptop), well over
// bun's 5 s default (TON-130 F7).
const GIT_TEST_TIMEOUT_MS = 60_000;

describe('galaxia prs branch-chain layers', () => {
  test('parseLayerConfig reads parent, parent sha and landed keys', () => {
    const m = parseLayerConfig(
      'branch.feat/a.galaxia-parent main\nbranch.feat/a.galaxia-parent-sha abc\nbranch.feat/b.galaxia-landed feat/a\nbranch.x.remote origin\n'
    );
    expect(m.get('feat/a')).toEqual({ parent: 'main', parentSha: 'abc' });
    expect(m.get('feat/b')).toEqual({ landedInto: 'feat/a' });
    expect(m.has('x')).toBe(false);
  });

  test('parseLayerConfig still reads pre-rename ton-* keys, and the galaxia-* key wins', () => {
    // TON-187: branches stacked before the rename only carry the ton-* keys.
    const legacy = parseLayerConfig(
      'branch.old/a.ton-parent main\nbranch.old/a.ton-parent-sha abc\nbranch.old/b.ton-landed old/a\n'
    );
    expect(legacy.get('old/a')).toEqual({ parent: 'main', parentSha: 'abc' });
    expect(legacy.get('old/b')).toEqual({ landedInto: 'old/a' });
    const both = parseLayerConfig(
      'branch.mix.ton-parent main\nbranch.mix.galaxia-parent batch\nbranch.mix.ton-landed old\nbranch.mix.galaxia-landed new\n'
    );
    expect(both.get('mix')).toEqual({ parent: 'batch', landedInto: 'new' });
  });

  test('computeLayerRestackPlan walks the chain bottom-up and skips landed layers', () => {
    const L = (branch: string, parent: string, extra: Partial<LocalLayer> = {}): LocalLayer => ({
      branch,
      parent,
      ahead: 1,
      behind: 0,
      ...extra,
    });
    const layers = [L('l2', 'l1'), L('l1', 'batch'), L('l3', 'l2'), L('l2b', 'l1'), L('old', 'l1', { landedInto: 'l1' })];
    const fromMiddle = computeLayerRestackPlan(layers, { currentBranch: 'l3' });
    expect(fromMiddle.map((s) => `${s.branch}>${s.onto}`)).toEqual(['l1>batch', 'l2>l1', 'l2b>l1', 'l3>l2']);
    expect(computeLayerRestackPlan(layers, { currentBranch: 'batch' }).map((s) => s.branch)).toEqual(['l1', 'l2', 'l2b', 'l3']);
    expect(computeLayerRestackPlan(layers, { baseRef: 'l1' }).map((s) => s.branch)).toEqual(['l2', 'l2b', 'l3']);
    expect(computeLayerRestackPlan(layers, { roots: ['l2'] }).map((s) => s.branch)).toEqual(['l2', 'l3']);
    expect(computeLayerRestackPlan(layers, { currentBranch: 'unrelated' })).toEqual([]);
  });

  test('a bare restack on trunk never sweeps every branch made from trunk', () => {
    const L = (branch: string, parent: string): LocalLayer => ({ branch, parent, ahead: 1, behind: 1 });
    const layers = [L('feat/a', 'main'), L('feat/b', 'main'), L('feat/b2', 'feat/b'), L('x', 'prod')];
    expect(computeLayerRestackPlan(layers, { currentBranch: 'main' })).toEqual([]);
    expect(computeLayerRestackPlan(layers, { currentBranch: 'prod', trunk: 'prod' })).toEqual([]);
    // On purpose: --base main restacks the layers on trunk.
    expect(computeLayerRestackPlan(layers, { baseRef: 'main' }).map((s) => s.branch)).toEqual(['feat/a', 'feat/b', 'feat/b2']);
    // From inside a stack, only that chain.
    expect(computeLayerRestackPlan(layers, { currentBranch: 'feat/b2' }).map((s) => s.branch)).toEqual(['feat/b', 'feat/b2']);
  });

  test('formatLayerTreeText shows the shape, ahead/behind and restack need', () => {
    const text = formatLayerTreeText(
      [
        { branch: 'l1', parent: 'batch', ahead: 2, behind: 0, threadCode: 'TH-1', status: 'running' },
        { branch: 'l2', parent: 'l1', ahead: 1, behind: 3 },
      ],
      false
    );
    expect(text).toContain('Branch stack on batch (2 layers):');
    expect(text).toContain('└─ l1  2 ahead · up to date · TH-1 running');
    expect(text).toContain('   └─ l2  1 ahead · 3 behind: needs restack');
  });

  test('3-layer stack: parent moves, stack shows it, restack replays only each layer, land into the batch branch', async () => {
    const { repo, wt, run } = await makeStack();

    // Interface-first: l2 and l3 were built on l1's early commit; l1 keeps going.
    commit(wt.l1!, 'l1.ts', 'export const l1 = 2; // finished\n', 'l1: implementation');

    const stack = await run(wt.l3!, 'prs', 'stack');
    expect(stack.code).toBe(0);
    expect(stack.out).toContain('Branch stack on batch/x (3 layers):');
    expect(stack.out).toMatch(/└─ l2 {2}1 ahead · 1 behind: needs restack/);
    expect(stack.out).toMatch(/└─ l3 {2}1 ahead · up to date/);

    const plan = await run(wt.l3!, 'prs', 'restack', '--dry-run');
    expect(plan.out).toContain('1. l1 -> onto batch/x');
    expect(plan.out).toContain('2. l2 -> onto l1');
    expect(plan.out).toContain('3. l3 -> onto l2');

    const restack = await run(wt.l3!, 'prs', 'restack');
    expect(restack.code).toBe(0);
    expect(restack.out).toContain('l1: already on batch/x');
    expect(restack.out).toContain('l2: rebased onto l1');
    expect(restack.out).toContain('l3: rebased onto l2');
    // Each layer keeps exactly its own commit on top of its parent.
    expect(git(repo, 'rev-list', '--count', 'l1..l2')).toBe('1');
    expect(git(repo, 'rev-list', '--count', 'l2..l3')).toBe('1');
    expect(git(repo, 'merge-base', '--is-ancestor', 'l1', 'l3')).toBe('');
    // The rebase ran in each layer's own worktree, which now has the parent's later work.
    expect(git(wt.l3!, 'show', 'HEAD:l1.ts')).toContain('finished');

    // Land bottom-up into the batch branch (one PR for the whole batch later).
    const land1 = await run(wt.l1!, 'prs', 'land', 'l1');
    expect(land1.code).toBe(0);
    expect(land1.out).toContain('Landed l1 into batch/x (fast-forward)');
    expect(land1.out).toContain('Re-parented onto batch/x and restacked:');
    expect(git(repo, 'config', '--get', 'branch.l2.galaxia-parent')).toBe('batch/x');
    expect(git(repo, 'config', '--get', 'branch.l1.galaxia-landed')).toBe('batch/x');

    const land2 = await run(wt.l2!, 'prs', 'land', '--squash', '--message', 'Layer 2');
    expect(land2.code).toBe(0);
    expect(land2.out).toContain('Landed l2 into batch/x (squash)');
    expect(git(repo, 'log', '-1', '--format=%s', 'batch/x')).toBe('Layer 2');
    // l3 was restacked past l2's original commit onto the squash commit: still exactly 1 commit.
    expect(git(repo, 'rev-list', '--count', 'batch/x..l3')).toBe('1');

    const land3 = await run(wt.l3!, 'prs', 'land', 'l3');
    expect(land3.code).toBe(0);
    for (const f of ['l1.ts', 'l2.ts', 'l3.ts']) {
      expect(git(repo, 'cat-file', '-e', `batch/x:${f}`)).toBe('');
    }
    expect(git(repo, 'show', 'batch/x:l1.ts')).toContain('finished');

    const after = await run(repo, 'prs', 'stack');
    expect(after.out).toContain('landed into batch/x');
  }, GIT_TEST_TIMEOUT_MS);

  test('restack skips a layer with uncommitted changes and everything above it', async () => {
    const { wt, run } = await makeStack();
    commit(wt.l1!, 'l1.ts', 'export const l1 = 3;\n', 'l1: more');
    writeFileSync(join(wt.l2!, 'l2.ts'), 'dirty\n');
    const res = await run(wt.l1!, 'prs', 'restack');
    expect(res.code).toBe(1);
    expect(res.out).toContain('l2: skipped: uncommitted changes');
    expect(res.out).toContain('l3: skipped: parent l2 was skipped');
  }, GIT_TEST_TIMEOUT_MS);

  test('land refuses without a parent and supports --dry-run', async () => {
    const { repo, run } = await makeStack();
    git(repo, 'branch', 'solo', 'main');
    const none = await run(repo, 'prs', 'land', 'solo');
    expect(none.code).toBe(1);
    expect(none.err).toContain('No parent recorded for solo');
    const dry = await run(repo, 'prs', 'land', 'l1', '--dry-run');
    expect(dry.out).toBe('Would land l1 into batch/x (fast-forward). Then re-parent and restack: l2.\n');
  }, GIT_TEST_TIMEOUT_MS);

  test('`galaxia prs stack --bot` shows crew layers from the server', async () => {
    const BOT = '22222222-2222-4222-8222-222222222222';
    const ctx = createTestRuntime(({ path }) => {
      if (path === `/api/bots/${BOT}/prs`) return { body: { botId: BOT, pullRequests: [] } };
      if (path === `/api/bots/${BOT}/stack`) {
        return {
          body: {
            botId: BOT,
            layers: [
              { branch: 'feat/api', parent: 'batch/x', ahead: 3, behind: 0, threadCode: 'TH-7', status: 'running', children: ['feat/ui'] },
              { branch: 'feat/ui', parent: 'feat/api', ahead: 1, behind: 2, needsRestack: true, threadCode: 'TH-8', status: 'idle' },
            ],
          },
        };
      }
      return { status: 404, body: {} };
    });
    expect(await runCli(['node', 'galaxia', 'prs', 'stack', '--bot', BOT], '/repo', ctx.runtime)).toBe(0);
    const out = stripAnsi(ctx.output.stdout);
    expect(out).toContain('Branch stack on batch/x (2 layers):');
    expect(out).toContain('└─ feat/api  3 ahead · up to date · TH-7 running');
    expect(out).toContain('└─ feat/ui  1 ahead · 2 behind: needs restack · TH-8 idle');
  });
});
