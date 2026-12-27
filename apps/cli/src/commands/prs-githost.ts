import type { Ton618ApiClient } from '@ton618/core/api';
import { SilentError } from '../errors';
import type { TonCommandRuntime } from '../runtime';

/** Host and path of a Git address. "gh:owner/name" names no host: it looks like an ssh address, but a real host has a dot. */
const hostAndPath = (address: string): { host: string; path: string } | undefined => {
  const m =
    /^(?:https?|ssh|git|git\+ssh|ssh\+git):\/\/(?:[^/@]*@)?([^/:]+)(?::\d+)?\/(.*)$/i.exec(address) ??
    /^(?:[^/:@]+@)?([^/:@]+\.[^/:@]+):(.*)$/.exec(address);
  return m ? { host: m[1]!.toLowerCase(), path: m[2]!.replace(/^\/+|\/+$/g, '').replace(/\.git$/, '').toLowerCase() } : undefined;
};

/**
 * The address of the repository that the checkout belongs to: the one in its config. `git remote get-url` says where git goes
 * after the insteadOf rules of the computer, which can be another server. That one counts only when the plain address is a
 * short form, or when the rule leads to GitHub or to another path on the same host. The server has the same rule in
 * target/repository_address.go (TON-572).
 */
export const originRemoteUrl = async (runtime: TonCommandRuntime): Promise<string | undefined> => {
  const [config, used] = await Promise.all([
    runtime.runGit(['config', '--get-all', 'remote.origin.url'], runtime.cwd),
    runtime.runGit(['remote', 'get-url', 'origin'], runtime.cwd),
  ]);
  const plain = config.exitCode === 0 ? (config.stdout.split('\n')[0] ?? '').trim() : '';
  const rewritten = used.exitCode === 0 ? used.stdout.trim() : '';
  if (!plain) return /[/:]/.test(rewritten) ? rewritten : undefined; // git says "origin" for an origin without an address
  const from = hostAndPath(plain);
  const to = hostAndPath(rewritten);
  const names = !from || (from.host === to?.host ? from.path !== to.path : to?.host === 'github.com');
  return rewritten && names ? rewritten : plain;
};

/** owner/name of the origin remote when it is on github.com. */
export const originRepoSlug = async (runtime: TonCommandRuntime): Promise<string | undefined> => {
  const raw = await originRemoteUrl(runtime);
  const m = raw ? /github\.com[:/]([\w.-]+)\/([\w.-]+?)(?:\.git)?\/?$/i.exec(raw) : null;
  return m ? `${m[1]}/${m[2]}` : undefined;
};

/** origin's default branch (origin/HEAD), when known. */
export const defaultBaseOf = async (runtime: TonCommandRuntime): Promise<string | undefined> => {
  const res = await runtime.runGit(['symbolic-ref', '--short', 'refs/remotes/origin/HEAD'], runtime.cwd);
  if (res.exitCode !== 0) return undefined;
  return res.stdout.trim().replace(/^origin\//, '') || undefined;
};

export const currentBranchOf = async (runtime: TonCommandRuntime): Promise<string | undefined> => {
  const res = await runtime.runGit(['symbolic-ref', '-q', '--short', 'HEAD'], runtime.cwd);
  return res.exitCode === 0 ? res.stdout.trim() || undefined : undefined;
};

/** Opens a Merge Request on a non-GitHub git host (GitLab.com / self-hosted GitLab-compatible). */
export const createNonGitHubChangeRequest = async (
  client: Ton618ApiClient,
  input: {
    repoUrl: string;
    threadId?: string;
    head?: string;
    base: string;
    title: string;
    body: string;
    draft: boolean;
  },
): Promise<{ prUrl: string | undefined; via: string }> => {
  if (!input.head) {
    throw new SilentError('Could not determine the current git branch for creating a merge request.');
  }
  try {
    const res = await client.gitHosts.createPull({
      repoUrl: input.repoUrl,
      threadId: input.threadId,
      head: input.head,
      base: input.base,
      title: input.title,
      body: input.body,
      draft: input.draft,
    });
    return { prUrl: res.pullRequest.htmlUrl, via: res.via };
  } catch (err) {
    const code = (err as { code?: string }).code;
    const details = (err as { details?: { pullRequest?: { htmlUrl?: string } } }).details;
    if (code === 'pr_exists' && details?.pullRequest?.htmlUrl) {
      return { prUrl: details.pullRequest.htmlUrl, via: 'existing' };
    }
    throw new SilentError(`Creating the merge request failed: ${(err as Error).message}`);
  }
};
