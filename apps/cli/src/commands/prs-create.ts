import type { Ton618ApiClient } from '@ton618/core/api';
import { isJsonMode } from '../cli/ai-mode';
import { writeJson, writeLine } from '../cli/ai-output';
import { optString } from '../cli/args';
import { resolveIssueRef } from '../cli/resolve';
import { SilentError } from '../errors';
import type { TonCommandRuntime } from '../runtime';
import { parseGitHubPRUrl } from './issues';
import {
  createNonGitHubChangeRequest,
  currentBranchOf,
  defaultBaseOf,
  originRemoteUrl,
  originRepoSlug,
} from './prs-githost';
import { appOnlyMessage, gitIdentityMode, hostFallbackAllowed } from './prs-identity';
import { trackLayer } from './prs-layers';
import { resolveStackOnBase, type PRsCommandOptions } from './prs-scope';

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

export const runCreatePRCommand = async (
  client: Ton618ApiClient,
  rest: string[],
  options: PRsCommandOptions,
  runtime: TonCommandRuntime
): Promise<number> => {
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
    // In an App-identity turn (TON-348) the environment already routes this repository's push
    // through `ton git-credential` (a short-lived App token for it only).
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
  // Cloud-first (TON-74): the server opens the PR through the ton618 GitHub App, so no gh login
  // is needed. A repository the app doesn't cover falls back to the local gh CLI, except in a
  // turn whose workspace pushes as the App (TON-348), which never uses the host's gh login.
  let prUrl: string | undefined;
  let via = 'app';
  const head = await currentBranchOf(runtime);
  const originUrl = await originRemoteUrl(runtime);
  const repoSlug = await originRepoSlug(runtime);
  const threadId = runtime.env.TON618_THREAD_ID?.trim() || undefined;
  const isNonGitHubOrigin = Boolean(originUrl && !repoSlug);
  const appOnly = gitIdentityMode(runtime) === 'app';
  let fallbackToGh = !isNonGitHubOrigin && !appOnly && (!head || (!repoSlug && !threadId));
  if (isNonGitHubOrigin) {
    ({ prUrl, via } = await createNonGitHubChangeRequest(client, {
      repoUrl: originUrl!, threadId, head, title, body, draft: options.draft === true,
      base: baseBranch || (await defaultBaseOf(runtime)) || 'main',
    }));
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
        if (!hostFallbackAllowed(runtime, err)) throw new SilentError(appOnlyMessage(err));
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
    const headBranch = await currentBranchOf(runtime);
    if (headBranch && headBranch !== baseBranch) {
      await trackLayer(runtime, runtime.cwd, headBranch, baseBranch).catch(() => undefined);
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
};
