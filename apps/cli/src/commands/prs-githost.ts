import type { Ton618ApiClient } from '@ton618/core/api';
import { SilentError } from '../errors';
import type { TonCommandRuntime } from '../runtime';

/** Raw origin remote URL (if configured). */
export const originRemoteUrl = async (runtime: TonCommandRuntime): Promise<string | undefined> => {
  const res = await runtime.runGit(['remote', 'get-url', 'origin'], runtime.cwd);
  if (res.exitCode !== 0) return undefined;
  return res.stdout.trim() || undefined;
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
