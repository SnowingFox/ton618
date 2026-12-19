import { isAbsolute, join, resolve } from 'node:path';
import type { GalaxiaApiClient } from '@galaxia/core/api';
import type {
  GitHeadInfo,
  Thread,
  ThreadGitInfo,
  WorktreeInfo,
  WorktreeList,
} from '@galaxia/core/protocol';
import type { CAC } from 'cac';
import pc from 'picocolors';
import { isJsonMode, shouldColorize } from '../cli/ai-mode';
import { writeJson, writeLine } from '../cli/ai-output';
import { SilentError } from '../errors';
import {
  resolveCurrentThreadId,
  resolveProjectId,
  resolveTargetId,
  resolveThreadId,
  type GlobalCliOptions,
  type RunGit,
  type GalaxiaCommandRuntime,
} from '../runtime';
import { renderTable, shortId, truncate } from '../ui/format';
import {
  compactPath,
  formatHeadText,
  formatThreadGitText,
  isPathInside,
  normalizePath,
  pathBasename,
} from '../ui/git';

export type WorktreeCommandOptions = GlobalCliOptions & {
  thread?: string;
  project?: string;
  target?: string;
  cwd?: string;
  branch?: string;
  base?: string;
  new?: boolean;
  /** cac maps `--no-switch` to `switch: false` (default true). */
  switch?: boolean;
  force?: boolean;
};

const USAGE =
  'galaxia worktree <list|current|create|switch|rm> [...args] [--thread <id|me>] [--project <id>] [--target <id> --cwd <path>]';

const NO_CONTEXT_MESSAGE =
  'No worktree context: run inside a galaxia thread ($GALAXIA_THREAD_ID), or pass --thread <id|me>, --project <id|slug|name>, or --target <id|name> --cwd <path>.';

/** A thread whose effective cwd decides target + repository. */
export type ThreadScope = { kind: 'thread'; threadId: string };

/** An explicit target + directory (from `--project` or `--target/--cwd`). */
export type LocationScope = {
  kind: 'location';
  targetId: string;
  cwd: string;
  projectId?: string;
};

export type WorktreeScope = ThreadScope | LocationScope;

/** A scope resolved down to a target + directory (thread scopes carry their git info). */
export type ResolvedLocation = LocationScope & {
  threadId?: string;
  git?: ThreadGitInfo;
};

/** cac coerces numeric-looking values (`--base 1234567`) to numbers; normalise to trimmed strings. */
const optStr = (value: unknown): string | undefined => {
  if (value === undefined || value === null || typeof value === 'boolean') {
    return undefined;
  }
  const raw = (Array.isArray(value) ? value[value.length - 1] : value) as unknown;
  const text = String(raw ?? '').trim();
  return text || undefined;
};

/** Resolve a user-supplied `--cwd` against the shell cwd (keeps `~` and absolute paths). */
const resolveCwdOption = (cwd: string, runtime: GalaxiaCommandRuntime): string =>
  cwd.startsWith('~') || isAbsolute(cwd) ? cwd : resolve(runtime.cwd, cwd);

const homeOf = (runtime: GalaxiaCommandRuntime): string | undefined =>
  runtime.env.HOME?.trim() || undefined;

/** Expand a leading `~` for paths used on this machine (local git). */
const expandHome = (path: string, home: string | undefined): string =>
  home && (path === '~' || path.startsWith('~/'))
    ? join(home, path.slice(1))
    : path;

/** Quote a path for a copy-pasteable shell command. */
export const shellQuote = (value: string): string =>
  /^[\w@%+=:,./~-]+$/.test(value) ? value : `'${value.replace(/'/g, `'\\''`)}'`;

const defaultTargetId = async (client: GalaxiaApiClient): Promise<string> => {
  const targets = await client.listTargets();
  const target =
    targets.find((t) => t.isDefault) ?? targets.find((t) => t.kind === 'local');
  if (!target) {
    throw new SilentError(
      'No default execution target configured; pass --target <id|name>.'
    );
  }
  return target.id;
};

/**
 * Work out which repository a worktree command operates on.
 * Precedence: `--thread` > `--project` > `--target/--cwd` > `$GALAXIA_THREAD_ID`.
 * `--cwd` alone uses `$GALAXIA_TARGET_ID` (inside a thread) or the default target.
 * Returns undefined when nothing identifies a context.
 */
export const resolveWorktreeScope = async (
  client: GalaxiaApiClient,
  options: WorktreeCommandOptions,
  runtime: GalaxiaCommandRuntime
): Promise<WorktreeScope | undefined> => {
  const threadRef = optStr(options.thread);
  if (threadRef) {
    return {
      kind: 'thread',
      threadId: await resolveThreadId(client, threadRef, runtime, options),
    };
  }

  const rawCwd = optStr(options.cwd);
  const cwd = rawCwd ? resolveCwdOption(rawCwd, runtime) : undefined;

  const projectRef = optStr(options.project);
  if (projectRef) {
    const project = await client.getProject(
      await resolveProjectId(client, projectRef)
    );
    return {
      kind: 'location',
      targetId: project.targetId,
      cwd: cwd || project.cwd,
      projectId: project.id,
    };
  }

  const targetRef = optStr(options.target);
  if (targetRef) {
    if (!cwd) {
      throw new SilentError(
        '--cwd <path> is required with --target (or use --project <id|slug|name>).'
      );
    }
    return {
      kind: 'location',
      targetId: await resolveTargetId(client, targetRef),
      cwd,
    };
  }

  if (cwd) {
    const envTarget = runtime.env.GALAXIA_TARGET_ID?.trim();
    return {
      kind: 'location',
      targetId: envTarget || (await defaultTargetId(client)),
      cwd,
    };
  }

  const envThread = resolveCurrentThreadId(runtime);
  if (envThread) {
    return { kind: 'thread', threadId: envThread };
  }
  return undefined;
};

const requireScope = async (
  client: GalaxiaApiClient,
  options: WorktreeCommandOptions,
  runtime: GalaxiaCommandRuntime
): Promise<WorktreeScope> => {
  const scope = await resolveWorktreeScope(client, options, runtime);
  if (!scope) {
    throw new SilentError(NO_CONTEXT_MESSAGE);
  }
  return scope;
};

/** Turn a scope into target + cwd (a thread scope costs one `GET /api/threads/{id}/git`). */
export const loadLocation = async (
  client: GalaxiaApiClient,
  scope: WorktreeScope
): Promise<ResolvedLocation> => {
  if (scope.kind === 'location') {
    return scope;
  }
  const git = await client.getThreadGit(scope.threadId);
  return {
    kind: 'location',
    targetId: git.targetId,
    cwd: git.effectiveCwd,
    projectId: git.projectId,
    threadId: scope.threadId,
    git,
  };
};

/** The worktree with the longest path containing `path` (nested worktrees win over the primary). */
export const findContainingWorktree = (
  worktrees: WorktreeInfo[],
  path: string | undefined
): WorktreeInfo | undefined => {
  if (!path) return undefined;
  let best: WorktreeInfo | undefined;
  for (const wt of worktrees) {
    if (!wt.path || !isPathInside(path, wt.path)) continue;
    if (!best || normalizePath(wt.path).length > normalizePath(best.path).length) {
      best = wt;
    }
  }
  return best;
};

/**
 * Group threads by the worktree they run in (`worktreePath`, else `cwd`),
 * keyed by normalised worktree path. Threads outside every worktree are dropped.
 */
export const groupThreadsByWorktree = (
  worktrees: WorktreeInfo[],
  threads: Thread[]
): Map<string, Thread[]> => {
  const groups = new Map<string, Thread[]>();
  for (const thread of threads) {
    const wt = findContainingWorktree(worktrees, thread.worktreePath || thread.cwd);
    if (!wt) continue;
    const key = normalizePath(wt.path);
    groups.set(key, [...(groups.get(key) ?? []), thread]);
  }
  return groups;
};

const worktreeFlags = (wt: WorktreeInfo, isCurrent: boolean): string => {
  const flags: string[] = [];
  if (isCurrent) flags.push('current');
  if (wt.isMain) flags.push('main');
  if (wt.locked) flags.push('locked');
  if (wt.prunable) flags.push('prunable');
  if (wt.bare) flags.push('bare');
  return flags.join(',') || '-';
};

const formatThreadsCell = (threads: Thread[] | undefined, selfId?: string): string => {
  if (!threads || threads.length === 0) return '-';
  if (threads.length > 2) {
    const self = selfId && threads.some((t) => t.id === selfId) ? ' (incl. you)' : '';
    return `${threads.length} threads${self}`;
  }
  return threads
    .map((t) => {
      const name = truncate(t.title || shortId(t.id), 22);
      return t.id === selfId ? `${name} (you)` : name;
    })
    .join(', ');
};

export const formatWorktreeListText = (
  list: WorktreeList,
  threads: Thread[],
  colorize: boolean,
  opts: { cwd: string; home?: string; currentPath?: string; selfThreadId?: string }
): string => {
  const bold = (s: string) => (colorize ? pc.bold(s) : s);
  if (!list.isRepo) {
    return `Not a git repository (plain folder): ${opts.cwd}`;
  }
  const repo = list.mainWorktree ?? list.worktrees.find((w) => w.isMain)?.path;
  const header = bold(
    `Worktrees (${list.worktrees.length})${repo ? ` in ${compactPath(repo, opts.home)}` : ''}:`
  );
  if (list.worktrees.length === 0) {
    return `${header}\n  (no worktrees)`;
  }

  const groups = groupThreadsByWorktree(list.worktrees, threads);
  const current = findContainingWorktree(list.worktrees, opts.currentPath);
  const rows = list.worktrees.map((wt) => [
    truncate(wt.branch || (wt.bare ? '(bare)' : '(detached)'), 32),
    compactPath(wt.path, opts.home, 48),
    wt.head ? wt.head.slice(0, 7) : '-',
    worktreeFlags(wt, wt === current),
    formatThreadsCell(groups.get(normalizePath(wt.path)), opts.selfThreadId),
  ]);
  return [
    header,
    renderTable(['BRANCH', 'PATH', 'HEAD', 'FLAGS', 'THREADS'], rows, colorize),
  ].join('\n');
};

/**
 * Inspect `cwd` with the local `git` binary and return a {@link GitHeadInfo}
 * (same shape as `GET /api/targets/{id}/head`). Plain folders yield `isRepo: false`.
 */
export const resolveLocalHead = async (
  runGit: RunGit,
  cwd: string
): Promise<GitHeadInfo> => {
  const probe = await runGit(
    [
      'rev-parse',
      '--is-inside-work-tree',
      '--show-toplevel',
      '--git-common-dir',
      '--git-dir',
      '--show-prefix',
    ],
    cwd
  );
  const lines = probe.stdout.replace(/\r/g, '').split('\n');
  if (probe.exitCode !== 0 || lines[0]?.trim() !== 'true') {
    return { cwd, isRepo: false };
  }

  const worktreeRoot = lines[1]?.trim() ?? '';
  const prefix = (lines[4]?.trim() ?? '').replace(/\/+$/, '');
  // rev-parse prints relative git dirs relative to cwd; anchor them on the
  // real toplevel + prefix so symlinked shells ($PWD under /tmp) resolve correctly.
  const anchor = prefix ? join(worktreeRoot, prefix) : worktreeRoot;
  const absolutize = (p: string | undefined): string | undefined => {
    const v = p?.trim();
    if (!v) return undefined;
    return normalizePath(isAbsolute(v) ? v : resolve(anchor || cwd, v));
  };
  const commonDir = absolutize(lines[2]);
  const gitDir = absolutize(lines[3]);

  const [symbolic, verify] = await Promise.all([
    runGit(['symbolic-ref', '-q', '--short', 'HEAD'], cwd),
    runGit(['rev-parse', '-q', '--verify', 'HEAD'], cwd),
  ]);
  const branch = symbolic.exitCode === 0 ? symbolic.stdout.trim() : '';
  const head = verify.exitCode === 0 ? verify.stdout.trim() : '';

  const isWorktree = !!commonDir && !!gitDir && commonDir !== gitDir;
  let repoRoot = worktreeRoot || undefined;
  if (isWorktree && commonDir) {
    // A linked worktree: the primary checkout owns `<repo>/.git`.
    repoRoot = pathBasename(commonDir) === '.git' ? resolve(commonDir, '..') : commonDir;
  }

  const info: GitHeadInfo = {
    cwd,
    isRepo: true,
    repoRoot,
    worktreeRoot: worktreeRoot || undefined,
    commonDir,
    gitDir,
    prefix,
    branch: branch || undefined,
    head: head || undefined,
    detached: !branch,
    isWorktree,
  };
  return info;
};

/** Pick the worktree `ref` names: exact path, then directory basename, then branch. */
export const matchWorktree = (
  worktrees: WorktreeInfo[],
  ref: string,
  baseCwd: string,
  home?: string
): WorktreeInfo => {
  // Relative refs resolve against the target-side cwd (the thread/project dir), not this shell.
  const asPath =
    ref.startsWith('~/') && home
      ? expandHome(ref, home)
      : isAbsolute(ref)
        ? ref
        : ref.startsWith('.')
          ? isAbsolute(baseCwd)
            ? resolve(baseCwd, ref)
            : join(baseCwd, ref)
          : undefined;
  const branchRef = ref.replace(/^refs\/heads\//, '');

  const passes: Array<(wt: WorktreeInfo) => boolean> = [
    (wt) => !!asPath && normalizePath(wt.path) === normalizePath(asPath),
    (wt) => pathBasename(wt.path) === ref,
    (wt) => !!wt.branch && wt.branch === branchRef,
  ];
  for (const pass of passes) {
    const hits = worktrees.filter(pass);
    if (hits.length === 1) return hits[0]!;
    if (hits.length > 1) {
      throw new SilentError(
        `Ambiguous worktree "${ref}": ${hits.map((w) => w.path).join(', ')}. Pass the full path.`
      );
    }
  }
  const known = worktrees
    .map((w) => `${w.branch || '(detached)'} ${w.path}`)
    .join('; ');
  throw new SilentError(`No worktree matches "${ref}". Known worktrees: ${known || '(none)'}`);
};

const cdHint = (
  path: string,
  threadId: string,
  runtime: GalaxiaCommandRuntime
): string =>
  threadId === resolveCurrentThreadId(runtime)
    ? `You are this thread: run \`cd ${shellQuote(path)}\` for the rest of this turn; your next turn starts there automatically.`
    : 'Its next turn starts there automatically (a turn already running keeps its old cwd).';

export const runWorktreeCommand = async (
  args: string[],
  options: WorktreeCommandOptions,
  runtime: GalaxiaCommandRuntime
): Promise<number> => {
  const [subcommand, ...rest] = args;
  const client = runtime.createClient(options);
  const colorize = shouldColorize(options, runtime);
  const home = homeOf(runtime);

  switch (subcommand) {
    case undefined:
    case 'list':
    case 'ls':
    case 'ps': {
      const location = await loadLocation(
        client,
        await requireScope(client, options, runtime)
      );
      const list = await client.listTargetWorktrees(location.targetId, location.cwd);
      if (isJsonMode(options)) {
        writeJson(runtime, list);
        return 0;
      }
      const threads = list.isRepo
        ? await client.listThreads({ targetId: location.targetId, limit: 500 })
        : [];
      writeLine(
        runtime,
        formatWorktreeListText(list, threads, colorize, {
          cwd: location.cwd,
          home,
          currentPath: location.cwd,
          selfThreadId: resolveCurrentThreadId(runtime),
        })
      );
      return 0;
    }

    case 'current':
    case 'where':
    case 'head': {
      const explicitRemote =
        optStr(options.thread) || optStr(options.project) || optStr(options.target);
      const scope =
        explicitRemote || !optStr(options.cwd)
          ? await resolveWorktreeScope(client, options, runtime)
          : undefined;

      if (scope?.kind === 'thread') {
        const git = await client.getThreadGit(scope.threadId);
        if (isJsonMode(options)) {
          writeJson(runtime, git);
          return 0;
        }
        writeLine(runtime, formatThreadGitText(git, colorize, home));
        return 0;
      }

      const head =
        scope?.kind === 'location'
          ? await client.getTargetHead(scope.targetId, scope.cwd)
          : await resolveLocalHead(
              runtime.runGit,
              expandHome(
                resolveCwdOption(optStr(options.cwd) ?? runtime.cwd, runtime),
                home
              )
            );
      if (isJsonMode(options)) {
        writeJson(runtime, head);
        return 0;
      }
      writeLine(runtime, formatHeadText(head, colorize, home));
      return 0;
    }

    case 'create':
    case 'new':
    case 'add': {
      const branch = optStr(options.branch) ?? optStr(rest[0]);
      if (!branch) {
        throw new SilentError(
          'Usage: galaxia worktree create <branch> [--base <ref>] [--new] [--thread <id|me>] [--no-switch]'
        );
      }
      const base = optStr(options.base);
      const newBranch = options.new === true ? true : undefined;
      const scope = await requireScope(client, options, runtime);

      if (scope.kind === 'thread' && options.switch !== false) {
        const result = await client.setThreadWorktree(scope.threadId, {
          branch,
          base,
          newBranch,
          mode: 'worktree',
        });
        if (isJsonMode(options)) {
          writeJson(runtime, result);
          return 0;
        }
        const path =
          result.worktree?.path ||
          result.thread.worktreePath ||
          result.head?.worktreeRoot ||
          '';
        const br = result.worktree?.branch || result.thread.branch || branch;
        writeLine(
          runtime,
          [
            `${result.created ? 'Created' : 'Reusing'} worktree ${path} (branch ${br})`,
            `Thread ${shortId(scope.threadId)} now runs in ${path} (branch ${br}).`,
            cdHint(path, scope.threadId, runtime),
          ].join('\n')
        );
        return 0;
      }

      const location = await loadLocation(client, scope);
      const created = await client.createTargetWorktree(location.targetId, {
        cwd: location.cwd,
        branch,
        base,
        newBranch,
      });
      if (isJsonMode(options)) {
        writeJson(runtime, created);
        return 0;
      }
      writeLine(
        runtime,
        [
          `Worktree ready: ${created.path} (branch ${created.branch || branch})`,
          location.threadId
            ? `Thread ${shortId(location.threadId)} was not moved (--no-switch).`
            : '',
        ]
          .filter(Boolean)
          .join('\n')
      );
      return 0;
    }

    case 'switch':
    case 'checkout':
    case 'co': {
      const branch = optStr(rest[0]) ?? optStr(options.branch);
      if (!branch) {
        throw new SilentError(
          'Usage: galaxia worktree switch <branch> [--thread <id|me>] [--new] [--base <ref>]'
        );
      }
      // Switch always acts on a thread: --thread, else the calling thread.
      const threadRef = optStr(options.thread);
      const switchThreadId = threadRef
        ? await resolveThreadId(client, threadRef, runtime, options)
        : resolveCurrentThreadId(runtime);
      if (!switchThreadId) {
        throw new SilentError(
          '`galaxia worktree switch` moves a thread: run it inside a galaxia thread ($GALAXIA_THREAD_ID) or pass --thread <id|me>. To add a worktree without a thread, use `galaxia worktree create --no-switch`.'
        );
      }
      const scope: ThreadScope = { kind: 'thread', threadId: switchThreadId };
      const before = await client
        .getThreadGit(scope.threadId)
        .then((g) => g.effectiveCwd)
        .catch(() => undefined);
      const result = await client.setThreadWorktree(scope.threadId, {
        branch,
        base: optStr(options.base),
        newBranch: options.new === true ? true : undefined,
        mode: 'checkout',
      });
      if (isJsonMode(options)) {
        writeJson(runtime, result);
        return 0;
      }
      const after =
        result.thread.worktreePath ||
        result.thread.cwd ||
        result.head?.cwd ||
        result.head?.worktreeRoot ||
        '';
      const br = result.head?.branch || result.thread.branch || branch;
      const moved =
        before !== undefined && normalizePath(before) !== normalizePath(after);
      const lines = moved
        ? [
            `Branch ${br} already lives in worktree ${after}; re-pointed thread ${shortId(scope.threadId)} there (was ${before}).`,
            cdHint(after, scope.threadId, runtime),
          ]
        : before !== undefined
          ? [
              `Switched ${after} to branch ${br} in place${result.created ? ' (new branch)' : ''}; thread ${shortId(scope.threadId)} stays there.`,
            ]
          : [`Thread ${shortId(scope.threadId)} now runs in ${after} (branch ${br}).`];
      writeLine(runtime, lines.join('\n'));
      return 0;
    }

    case 'rm':
    case 'remove':
    case 'delete': {
      const ref = optStr(rest[0]) ?? optStr(options.branch);
      if (!ref) {
        throw new SilentError('Usage: galaxia worktree rm <path|branch> [--force]');
      }
      const location = await loadLocation(
        client,
        await requireScope(client, options, runtime)
      );
      const list = await client.listTargetWorktrees(location.targetId, location.cwd);
      if (!list.isRepo) {
        throw new SilentError(
          `Not a git repository (plain folder): ${location.cwd}`
        );
      }
      const match = matchWorktree(list.worktrees, ref, location.cwd, home);
      if (match.isMain) {
        throw new SilentError(
          `Refusing to remove the main worktree ${match.path}.`
        );
      }
      if (location.threadId && isPathInside(location.cwd, match.path)) {
        throw new SilentError(
          `Thread ${shortId(location.threadId)} runs in ${match.path}; move it first (galaxia worktree switch <branch> / galaxia worktree create <branch>).`
        );
      }
      const force = options.force === true ? true : undefined;
      await client.removeTargetWorktree(location.targetId, {
        cwd: list.mainWorktree || location.cwd,
        path: match.path,
        force,
      });
      if (isJsonMode(options)) {
        writeJson(runtime, {
          ok: true,
          targetId: location.targetId,
          path: match.path,
          branch: match.branch,
          force: force === true,
        });
        return 0;
      }
      writeLine(
        runtime,
        `Removed worktree ${match.path}${match.branch ? ` (branch ${match.branch} kept)` : ''}`
      );
      return 0;
    }

    default:
      throw new SilentError(
        `Unknown worktree subcommand "${subcommand}". Usage: ${USAGE}`
      );
  }
};

export const registerWorktreeCommand = (
  cli: CAC,
  runtime: GalaxiaCommandRuntime
) => {
  cli
    .command(
      'worktree [...args]',
      'List, create, switch, and remove git worktrees for threads and projects'
    )
    .alias('wt')
    .alias('worktrees')
    .usage(USAGE)
    .option('--thread <id>', 'Thread ID, prefix, or "me" (default: $GALAXIA_THREAD_ID)')
    .option('--project <id>', 'Project ID, slug, or name (uses project target + cwd)')
    .option('--target <id>', 'Execution target ID or name (with --cwd)')
    .option('--cwd <path>', 'Repository directory on the target')
    .option('--branch <name>', 'Branch (create; same as the positional)')
    .option('--base <ref>', 'Start point for a new branch (create, switch)')
    .option('--new', 'Require a new branch; fail if it exists (create, switch)')
    .option('--no-switch', 'Create the worktree without moving the thread (create)')
    .option('--force', 'Remove even with local changes (rm)')
    .action((args: string[] | undefined, options: WorktreeCommandOptions) =>
      runWorktreeCommand(args ?? [], options, runtime)
    );
};
