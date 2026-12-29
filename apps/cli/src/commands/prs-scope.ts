import type {
  BotPullRequestsResponse,
  ProjectPullRequestsResponse,
  PullRequestInfo,
  ThreadPullRequestsResponse,
} from '@ton618/core/protocol';
import type { Ton618ApiClient } from '@ton618/core/api';
import { optString } from '../cli/args';
import { SilentError } from '../errors';
import {
  resolveCaptainRef,
  resolveCurrentThreadId,
  resolveProjectId,
  resolveThreadId,
  type GlobalCliOptions,
  type TonCommandRuntime,
} from '../runtime';
import { isPathInside, normalizePath } from '../ui/git';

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
  stat?: boolean;
  file?: string | number;
};

export type PRScopeResult =
  | { kind: 'bot'; botId: string; raw: BotPullRequestsResponse; pullRequests: PullRequestInfo[] }
  | { kind: 'project'; projectId: string; raw: ProjectPullRequestsResponse; pullRequests: PullRequestInfo[] }
  | { kind: 'thread'; threadId: string; raw: ThreadPullRequestsResponse; pullRequests: PullRequestInfo[] };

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
