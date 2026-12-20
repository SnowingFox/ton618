import type { Ton618ApiClient } from '@ton618/core/api';
import type { CreateIssueLinkInput } from '@ton618/core/protocol';
import { isJsonMode } from '../cli/ai-mode';
import { writeJson, writeLine } from '../cli/ai-output';
import { oneOf, optInt, optString } from '../cli/args';
import { resolveIssueRef } from '../cli/resolve';
import { SilentError } from '../errors';
import {
  isThreadCode,
  resolveCaptainRef,
  resolveCurrentThreadId,
  resolveProjectId,
  resolveThreadId,
  resolveThreadRef,
  type TonCommandRuntime,
} from '../runtime';
import { shortId } from '../ui/format';
import { findIssueLink, parseGitHubPRUrl } from './issue-format';
import {
  GITHUB_STATES,
  parseNumberList,
  type IssuesCommandOptions,
} from './issues-options';
import { formatIssueListText } from './issues-render';

export const runIssuesLinkCommand = async (
  client: Ton618ApiClient,
  rest: string[],
  options: IssuesCommandOptions,
  runtime: TonCommandRuntime
): Promise<number> => {
  const rawRef = optString(rest[0]);
  if (!rawRef) {
    throw new SilentError(
      'Usage: ton issues link <code|id> [--thread <id>] [--pr <url>] [--repo <owner/repo>] [--pr-number <n>]'
    );
  }
  const threadRaw = optString(options.thread);
  const prRaw = optString(options.pr);
  const repoRaw = optString(options.repo);
  const prNumber = optInt(options.prNumber, '--pr-number', 1);
  const hasPR = Boolean(prRaw || repoRaw || prNumber !== undefined);

  if (threadRaw && hasPR) {
    throw new SilentError(
      'Pass either --thread <id> or --pr <url> / --repo + --pr-number, not both.'
    );
  }
  if (!threadRaw && !hasPR) {
    throw new SilentError(
      'Usage: ton issues link <code|id> [--thread <id>] [--pr <url>] [--repo <owner/repo>] [--pr-number <n>]'
    );
  }

  const ref = await resolveIssueRef(client, rawRef);
  let input: CreateIssueLinkInput;

  if (threadRaw) {
    const threadId = await resolveThreadRef(client, threadRaw, runtime, options);
    input = { kind: 'thread', threadId };
  } else {
    const parsed = prRaw ? parseGitHubPRUrl(prRaw) : {};
    const repo = repoRaw ?? parsed.repo;
    const resolvedPrNumber = prNumber ?? parsed.prNumber;
    const prUrl =
      prRaw ??
      (repo && resolvedPrNumber
        ? `https://github.com/${repo}/pull/${resolvedPrNumber}`
        : undefined);
    if (!prUrl) {
      throw new SilentError(
        'PR link requires --pr <url>, or both --repo <owner/repo> and --pr-number <n>.'
      );
    }
    input = {
      kind: 'pr',
      prUrl,
      repo,
      prNumber: resolvedPrNumber,
    };
  }

  const link = await client.addIssueLink(ref, input);
  if (isJsonMode(options)) {
    writeJson(runtime, link);
    return 0;
  }
  const target =
    link.kind === 'thread'
      ? `thread ${link.threadCode || shortId(link.threadId ?? '')}`
      : `PR ${link.prUrl || (link.prNumber ? `#${link.prNumber}` : '')}`;
  writeLine(runtime, `Linked ${target} to issue ${ref} (link ${link.id}).`);
  return 0;
};

export const runIssuesUnlinkCommand = async (
  client: Ton618ApiClient,
  rest: string[],
  options: IssuesCommandOptions,
  runtime: TonCommandRuntime
): Promise<number> => {
  const usage =
    'Usage: ton issues unlink <code|id> (<linkId> | --thread <TH-n|id|me> | --pr <url|#n>)';
  const rawRef = optString(rest[0]);
  const linkRaw = optString(rest[1]);
  const threadRaw = optString(options.thread);
  const prRaw = optString(options.pr);
  const given = [linkRaw, threadRaw, prRaw].filter(Boolean).length;
  if (!rawRef || given !== 1) {
    throw new SilentError(usage);
  }
  const ref = await resolveIssueRef(client, rawRef);
  let threadId: string | undefined;
  let threadCode: string | undefined;
  if (threadRaw) {
    if (isThreadCode(threadRaw)) threadCode = threadRaw.toUpperCase();
    else threadId = await resolveThreadId(client, threadRaw, runtime, options);
  }
  const detail = await client.getIssue(ref);
  const links = detail.links.length > 0 ? detail.links : (detail.issue.links ?? []);
  const link = findIssueLink(links, detail.issue.code || ref, {
    linkId: linkRaw,
    threadId,
    threadCode,
    pr: prRaw,
  });
  await client.removeIssueLink(ref, link.id);
  if (isJsonMode(options)) {
    writeJson(runtime, { ok: true, issue: ref, linkId: link.id, kind: link.kind, action: 'unlink' });
    return 0;
  }
  const what =
    link.kind === 'thread'
      ? `thread ${link.threadCode || shortId(link.threadId ?? '')}`
      : `PR ${link.prNumber ? `#${link.prNumber}` : link.prUrl}`;
  const note =
    link.kind === 'thread' && detail.issue.assignedThreadId && link.threadId === detail.issue.assignedThreadId
      ? ` It is still assigned; \`ton issues assign ${ref} none\` clears that.`
      : '';
  writeLine(runtime, `Removed link ${link.id} (${what}) from issue ${ref}.${note}`);
  return 0;
};

export const runIssuesCommentCommand = async (
  client: Ton618ApiClient,
  rest: string[],
  options: IssuesCommandOptions,
  runtime: TonCommandRuntime
): Promise<number> => {
  const rawRef = optString(rest[0]);
  const body = rest.slice(1).join(' ').trim();
  if (!rawRef || !body) {
    throw new SilentError('Usage: ton issues comment <code|id> "<body...>"');
  }
  const ref = await resolveIssueRef(client, rawRef);
  const threadId = resolveCurrentThreadId(runtime);
  const botId =
    runtime.env.TON618_BOT_ID?.trim() || runtime.resolveCaptainId(options);
  const author =
    botId && (!threadId || threadId === botId)
      ? { kind: 'bot', id: botId }
      : threadId
        ? { kind: 'thread', id: threadId }
        : undefined;

  const comment = await client.addIssueComment(ref, body, author);
  if (isJsonMode(options)) {
    writeJson(runtime, comment);
    return 0;
  }
  writeLine(
    runtime,
    `Added comment ${shortId(comment.id)} on issue ${ref}.`
  );
  return 0;
};

export const runIssuesImportGitHubCommand = async (
  client: Ton618ApiClient,
  options: IssuesCommandOptions,
  runtime: TonCommandRuntime,
  colorize: boolean
): Promise<number> => {
  const projectRaw =
    optString(options.project) || runtime.env.TON618_PROJECT_ID?.trim();
  if (!projectRaw) {
    throw new SilentError(
      'Usage: ton issues import-github --project <id> [--captain <id|me>] [--state open|closed|all] [--numbers 1,2,3]'
    );
  }
  const state = oneOf(
    optString(options.state)?.toLowerCase(),
    GITHUB_STATES,
    '--state'
  );
  const numbers = parseNumberList(options.numbers, '--numbers');

  const projectId = await resolveProjectId(client, projectRaw);

  const captainRaw = optString(options.captain);
  const captainId = captainRaw
    ? await resolveCaptainRef(client, captainRaw, runtime, options)
    : undefined;

  const imported = await client.importGitHubIssues({
    projectId,
    captainId,
    state,
    numbers,
  });

  if (isJsonMode(options)) {
    writeJson(runtime, imported);
    return 0;
  }
  if (imported.length === 0) {
    writeLine(runtime, 'Imported 0 GitHub issues (none matched or all already imported).');
    return 0;
  }
  writeLine(
    runtime,
    formatIssueListText(
      imported,
      colorize,
      `Imported ${imported.length} GitHub issue${imported.length === 1 ? '' : 's'}:`
    )
  );
  return 0;
};
