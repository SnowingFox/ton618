import type { Ton618ApiClient } from '@ton618/core/api';
import type { GitHostChangedFile, GitHostCheck, ReadGitHostPullResult } from '@ton618/core/protocol';
import { isJsonMode } from '../cli/ai-mode';
import { writeJson, writeLine } from '../cli/ai-output';
import { optString } from '../cli/args';
import { SilentError } from '../errors';
import { resolveCurrentThreadId, resolveProjectId, type TonCommandRuntime } from '../runtime';
import { originRemoteUrl } from './prs-githost';
import type { PRsCommandOptions } from './prs-scope';

const USAGE = 'Usage: ton prs diff <number|url|owner/name#number> [--stat] [--file <path>] [--project <id>]';

/** How long the files, the checks and the diff may be together, in characters. The programs that agents run cut a longer output in its middle. */
export const MAX_DIFF_CHARS = 24_000;
/** How many files are listed above a diff, and how long that list may be. `--stat` lists all of them. */
export const MAX_LISTED_FILES = 200;
const MAX_LIST_CHARS = 10_000;
const MAX_NAMED_FILES = 20;

/** The number, and the repository when it is named. Which forms an address has depends on the Git host. */
export const parsePullArgument = (raw: string): { number: number; repo?: string } | undefined => {
  const text = raw.trim();
  const m =
    /^()#?(\d+)$/.exec(text) ??
    /^([\w.-]+(?:\/[\w.-]+)+)#(\d+)$/.exec(text) ??
    /^(https?:\/\/[^/\s]+\/\S+?)(?:\/-)?\/(?:pull|pulls|merge_requests)\/(\d+)(?:[/?#]\S*)?$/i.exec(text) ??
    /^(https?:\/\/[^/\s]+\/[^\s?#]+?)(?:\/-)?\/[^/\s?#]+\/(\d+)(?:[?#]\S*)?$/i.exec(text);
  const number = Number(m?.[2]);
  if (!m || !Number.isSafeInteger(number) || number <= 0) return undefined;
  const repo = m[1]?.replace(/^https?:\/\/(?:www\.(?=github\.com\/))?/i, 'https://');
  return { number, ...(repo ? { repo } : {}) };
};

/** What a terminal would act on, or what hides text from a reader, is written out. */
const HIDDEN = /(?![\t\n])[\p{Cc}\p{Cf}\u2028\u2029\u034f\u115f\u1160\u17b4\u17b5\u180b-\u180f\u3164\uffa0\ufe00-\ufe0f\u{e0100}-\u{e01ef}]/gu;
const visible = (text: string): string =>
  text.replace(HIDDEN, (c) => {
    if (c === '\r') return '\\r';
    const code = c.codePointAt(0)!;
    const hex = code.toString(16);
    return code < 256 ? `\\x${hex.padStart(2, '0')}` : code > 0xffff ? `\\u{${hex}}` : `\\u${hex.padStart(4, '0')}`;
  });

const line = (text: string): string => visible(text).replace(/[\n\t]+/g, ' ');

const plural = (n: number, one: string): string => `${n} ${one}${n === 1 ? '' : 's'}`;

const nameOf = (f: GitHostChangedFile): string => line(f.oldPath && f.oldPath !== f.path ? `${f.oldPath} => ${f.path}` : f.path);

const NO_PATCH: Record<string, string> = {
  no_text: 'no text to show: a binary file, or only its name or mode changed',
  too_large: "the Git host doesn't show a diff of this size",
};

const fileLine = (f: GitHostChangedFile): string => {
  const notes = [f.status === 'modified' ? '' : f.status, f.noPatch === 'no_text' ? 'no text' : ''].filter(Boolean);
  return `  +${f.additions} -${f.deletions}  ${nameOf(f)}${notes.length > 0 ? ` (${notes.join(', ')})` : ''}`;
};

const RESULT_ORDER = ['failed', 'cancelled', 'unknown', 'running', 'queued'];

const checkLines = (checks: GitHostCheck[], unknown: boolean): string[] => {
  const rank = (c: GitHostCheck) => (RESULT_ORDER.indexOf(c.result) + RESULT_ORDER.length + 1) % (RESULT_ORDER.length + 1);
  const counts = new Map<string, number>();
  for (const c of checks) counts.set(c.result, (counts.get(c.result) ?? 0) + 1);
  const summary = [...counts].map(([result, n]) => `${n} ${result}`).join(', ');
  const lines = [`Checks: ${summary || (unknown ? 'not known' : 'none')}`];
  if (unknown) lines.push("  The Git host didn't tell all checks. Look at the pull request there, or ask again.");
  for (const c of [...checks].sort((a, b) => rank(a) - rank(b))) lines.push(`  ${c.result}  ${line(c.name)}${c.url ? `  ${line(c.url)}` : ''}`);
  return lines;
};

const patchText = (f: GitHostChangedFile): string => {
  const body = f.patch ? visible(f.patch) : `(${NO_PATCH[f.noPatch ?? ''] ?? 'no diff'})`;
  return `=== ${nameOf(f)} (${f.status}, +${f.additions} -${f.deletions})\n${body}`;
};

const quote = (text: string): string => (/^[\w@%+=:,./-]+$/.test(text) ? text : `'${text.replaceAll("'", "'\\''")}'`);

const headLines = ({ pullRequest: pr, repo }: ReadGitHostPullResult): string[] => [
  `${repo}#${pr.number} ${line(pr.title)}`,
  `${pr.draft && pr.state === 'open' ? 'open, draft' : pr.state} · ${line(pr.headRef)} -> ${line(pr.baseRef)}${pr.headSha ? ` · ${pr.headSha.slice(0, 8)}` : ''}${pr.author ? ` · by ${line(pr.author)}` : ''}`,
  line(pr.htmlUrl),
];

/** The files first, then the checks, then as much of the diff as fits. A file is shown whole or not at all. */
export const formatPullDiff = (res: ReadGitHostPullResult, opts: { stat?: boolean; again: string }): string => {
  const { files } = res;
  const sum = (key: 'additions' | 'deletions') => files.reduce((n, f) => n + f[key], 0);
  const out = [...headLines(res), '', `Files: ${res.fileCount} changed, +${sum('additions')} -${sum('deletions')}`];
  let listed = files.map(fileLine);
  if (!opts.stat) {
    let chars = 0;
    listed = listed.filter((text, i) => i < MAX_LISTED_FILES && (chars += text.length + 1) <= MAX_LIST_CHARS);
  }
  out.push(...listed);
  if (listed.length < files.length) out.push(`  … and ${files.length - listed.length} more: ${opts.again} --stat`);
  if (files.length < res.fileCount) out.push(`  The Git host lists only ${files.length} of ${res.fileCount} files. The totals are of those.`);
  out.push('', ...checkLines(res.checks, res.checksUnknown));
  if (opts.stat) return out.join('\n');

  const shown: string[] = [];
  const left: GitHostChangedFile[] = [];
  let room = MAX_DIFF_CHARS - out.join('\n').length;
  for (const f of files) {
    const text = f.noPatch === 'left_out' ? undefined : patchText(f);
    if (text === undefined || text.length + 2 > room) {
      left.push(f);
    } else {
      shown.push(text);
      room -= text.length + 2;
    }
  }
  const cut = `The diff is cut: ${plural(left.length, 'file')} of ${files.length} not shown`;
  out.push('', left.length > 0 ? `Diff (${cut.toLowerCase()}, named at the end)` : 'Diff', '', shown.join('\n\n'));
  if (left.length > 0) {
    out.push('', `${cut}. Read each one with:`);
    out.push(...left.slice(0, MAX_NAMED_FILES).map((f) => `  ${opts.again} --file ${quote(line(f.path))}`));
    if (left.length > MAX_NAMED_FILES) out.push(`  … and ${left.length - MAX_NAMED_FILES} more: every file without a "===" part`);
  }
  return out.join('\n');
};

/** `ton prs diff`: a pull request, read on the server as the person the turn works for (TON-631). */
export const runDiffPRCommand = async (
  client: Ton618ApiClient,
  rest: string[],
  options: PRsCommandOptions,
  runtime: TonCommandRuntime
): Promise<number> => {
  const asked = rest.length === 1 ? parsePullArgument(rest[0]!) : undefined;
  if (!asked) throw new SilentError(USAGE);
  const file = optString(options.file);
  if (file && options.stat === true) throw new SilentError('Pass either --stat or --file <path>, not both.');
  const projectFlag = optString(options.project);
  const projectId = projectFlag ? await resolveProjectId(client, projectFlag) : undefined;
  // An agent's repositories are known to the server. A person in a checkout means that one.
  const repo = asked.repo ?? (projectId || resolveCurrentThreadId(runtime) ? undefined : await originRemoteUrl(runtime));

  let res: ReadGitHostPullResult;
  try {
    res = await client.gitHosts.readPull(asked.number, { repo, projectId, stat: options.stat === true, file });
  } catch (err) {
    const { message, details } = err as { message: string; details?: { hostFallback?: unknown } };
    const own = details?.hostFallback === true && runtime.env.TON618_GIT_IDENTITY?.trim() !== 'app';
    throw new SilentError(`Reading the pull request failed: ${message}${own ? '\nOn this computer `gh pr diff` and `gh pr checks` can read it too.' : ''}`);
  }
  if (file) {
    const found = res.files.find((f) => f.path === file) ?? res.files.find((f) => f.oldPath === file);
    if (!found) {
      const some = res.files.length < res.fileCount ? ` The Git host lists only ${res.files.length} of its ${res.fileCount} files.` : '';
      throw new SilentError(`${res.repo}#${asked.number} doesn't change ${file}.${some} \`ton prs diff ${rest[0]} --stat\` lists what it changes.`);
    }
    res = { ...res, files: [found] };
    if (!isJsonMode(options)) {
      writeLine(runtime, [...headLines(res), '', patchText(found)].join('\n'));
      return 0;
    }
  }
  if (isJsonMode(options)) {
    writeJson(runtime, res);
    return 0;
  }
  const again = `ton prs diff ${quote(rest[0]!)}${projectFlag ? ` --project ${quote(projectFlag)}` : ''}`;
  writeLine(runtime, formatPullDiff(res, { stat: options.stat === true, again }));
  return 0;
};
