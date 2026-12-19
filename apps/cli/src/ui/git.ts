import type { GitHeadInfo, ThreadGitInfo } from '@galaxia/core/protocol';
import pc from 'picocolors';
import { visibleLength } from './format';

/** Strip trailing slashes (keeps `/`). */
export const normalizePath = (path: string): string =>
  path.length > 1 ? path.replace(/\/+$/, '') || '/' : path;

/** True when `child` is `parent` or a path below it. */
export const isPathInside = (child: string, parent: string): boolean => {
  const c = normalizePath(child);
  const p = normalizePath(parent);
  return c === p || c.startsWith(p === '/' ? '/' : `${p}/`);
};

/** Last path segment (`/a/b/wt-x/` -> `wt-x`). */
export const pathBasename = (path: string): string => {
  const norm = normalizePath(path);
  const idx = norm.lastIndexOf('/');
  return idx >= 0 ? norm.slice(idx + 1) || norm : norm;
};

/**
 * Shorten a path for tables: `$HOME` -> `~`, then keep the tail
 * (`…/apps/cli`) when still wider than `maxWidth`.
 */
export const compactPath = (
  path: string | undefined,
  home?: string,
  maxWidth = 0
): string => {
  if (!path) return '';
  let out = normalizePath(path);
  const h = home ? normalizePath(home) : '';
  if (h && h !== '/' && isPathInside(out, h)) {
    out = `~${out.slice(h.length)}`;
  }
  if (maxWidth > 1 && visibleLength(out) > maxWidth) {
    const tail = Array.from(out).slice(-(maxWidth - 1)).join('');
    const slash = tail.indexOf('/');
    out = `…${slash > 0 && tail.length - slash > 3 ? tail.slice(slash) : tail}`;
  }
  return out;
};

/** Where a thread works, for fleet/crew/list tables: `wt:<name> @branch` or `<cwd> @branch`. */
export const formatWhere = (
  loc: { branch?: string; worktreePath?: string; cwd?: string },
  home?: string,
  maxWidth = 40
): string => {
  const branch = loc.branch ? ` @${loc.branch}` : '';
  if (loc.worktreePath) {
    return truncateTail(`wt:${pathBasename(loc.worktreePath)}${branch}`, maxWidth);
  }
  if (loc.cwd) {
    const budget = Math.max(12, maxWidth - visibleLength(branch));
    return truncateTail(`${compactPath(loc.cwd, home, budget)}${branch}`, maxWidth);
  }
  return loc.branch ? truncateTail(`@${loc.branch}`, maxWidth) : '-';
};

const truncateTail = (value: string, maxWidth: number): string =>
  visibleLength(value) <= maxWidth || maxWidth <= 1
    ? value
    : `${Array.from(value).slice(0, maxWidth - 1).join('')}…`;

const label = (name: string, colorize: boolean): string => {
  const padded = `${name}:`.padEnd(12);
  return colorize ? pc.bold(padded) : padded;
};

/** Branch for display: `feat/x`, `(detached)`, or `-`. */
export const formatBranch = (head?: GitHeadInfo, fallback?: string): string => {
  if (head?.branch) return head.branch;
  if (head?.detached) return '(detached)';
  return fallback || '-';
};

/** Human summary of a cwd's git position (`galaxia worktree current` outside a thread). */
export const formatHeadText = (
  head: GitHeadInfo,
  colorize: boolean,
  home?: string
): string => {
  if (!head.isRepo) {
    return `Not a git repository (plain folder): ${head.cwd}`;
  }
  const lines = [
    `${label('Cwd', colorize)}${compactPath(head.cwd, home)}`,
    `${label('Branch', colorize)}${formatBranch(head)}`,
    `${label('HEAD', colorize)}${head.head ? head.head.slice(0, 7) : '(no commits)'}`,
    `${label('Worktree', colorize)}${
      head.isWorktree
        ? `yes (${compactPath(head.worktreeRoot, home)})`
        : `no (primary checkout)`
    }`,
    `${label('Repo root', colorize)}${compactPath(head.repoRoot || head.worktreeRoot, home) || '-'}`,
  ];
  return lines.join('\n');
};

/** Human summary of a thread's git state (`galaxia worktree current`, `galaxia threads git`). */
export const formatThreadGitText = (
  git: ThreadGitInfo,
  colorize: boolean,
  home?: string
): string => {
  const lines = [
    `${label('Thread', colorize)}${git.threadId}`,
    `${label('Cwd', colorize)}${compactPath(git.effectiveCwd, home) || '-'}`,
  ];
  if (git.head && !git.head.isRepo) {
    lines.push(`${label('Git', colorize)}not a git repository (plain folder)`);
    return lines.join('\n');
  }
  lines.push(`${label('Branch', colorize)}${formatBranch(git.head, git.branch)}`);
  lines.push(
    `${label('Worktree', colorize)}${
      git.worktreePath ? `yes (${compactPath(git.worktreePath, home)})` : 'no'
    }`
  );
  if (git.head?.repoRoot) {
    lines.push(`${label('Repo root', colorize)}${compactPath(git.head.repoRoot, home)}`);
  }
  if (git.status) {
    lines.push(`${label('Dirty', colorize)}${formatDirty(git.status)}`);
    const s = git.status;
    lines.push(
      `${label('Sync', colorize)}${
        s.upstream || s.ahead || s.behind
          ? `ahead ${s.ahead ?? 0}, behind ${s.behind ?? 0}${s.upstream ? ` (${s.upstream})` : ''}`
          : 'no upstream'
      }`
    );
  }
  return lines.join('\n');
};

export const formatDirty = (status: NonNullable<ThreadGitInfo['status']>): string =>
  status.dirty
    ? `yes (${status.files} files, ${status.staged} staged, ${status.untracked} untracked)`
    : 'no';
