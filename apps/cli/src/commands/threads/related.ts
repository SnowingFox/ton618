import type { RelatedThreads } from '@galaxia/core/protocol';
import pc from 'picocolors';
import { isJsonMode, shouldColorize } from '../../cli/ai-mode';
import { writeJson, writeLine } from '../../cli/ai-output';
import { withApiHints } from '../../cli/api-errors';
import { optInt } from '../../cli/args';
import { SilentError } from '../../errors';
import { resolveCurrentThreadId, resolveThreadRef, type GalaxiaCommandRuntime } from '../../runtime';
import { formatRelativeTime, formatStatus, truncate } from '../../ui/format';
import { describeThreadState } from './peek';
import type { ThreadsRelatedOptions } from './types';

const NOT_IN_THREAD =
  'Not inside a galaxia thread: $GALAXIA_THREAD_ID is unset. Pass a thread: `galaxia threads related <id|TH-n>`.';

/**
 * Plain-text `galaxia threads related`: one line per thread, running first, with why it is related
 * and what it is doing now.
 */
export const formatRelatedThreadsText = (
  related: RelatedThreads,
  colorize: boolean,
  now: Date
): string => {
  const bold = (s: string) => (colorize ? pc.bold(s) : s);
  const dim = (s: string) => (colorize ? pc.dim(s) : s);
  const self = related.code || related.threadId.slice(0, 8);
  if (related.items.length === 0) {
    return `${bold(`Related to ${self} (0):`)} none (no captain, fellow crew, shared issue or branch)`;
  }
  const lines = [
    bold(`Related to ${self} (${related.items.length}${related.truncated ? '+' : ''}), running first:`),
  ];
  for (const t of related.items) {
    const code = t.code || t.threadId.slice(0, 8);
    const state = describeThreadState(t.status, t.needsYou);
    const shownState = colorize ? formatStatus(t.status, true).replace(t.status, state) : state;
    const facts = [t.relations.join(', ')];
    if (t.issueCode && !t.relations.some((r) => r.endsWith(` ${t.issueCode}`))) facts.push(t.issueCode);
    if (t.branch && !['main', 'master'].includes(t.branch)) facts.push(t.branch);
    const head = `${code} [${shownState}] ${truncate(t.title || 'untitled', 48)} (${facts.join('; ')})`;
    const doing = t.nowDoing
      ? ` - ${truncate(t.nowDoing, 100)}`
      : t.status === 'running'
        ? ''
        : ` ${dim(`- active ${formatRelativeTime(t.lastActivityAt, now)}`)}`;
    lines.push(`  ${head}${doing}`);
  }
  lines.push(dim('Peek at one with `galaxia threads peek <code>`; message it with `galaxia threads tell <code> "..."`.'));
  return lines.join('\n');
};

/** `galaxia threads related [id|TH-n]`: the threads that matter to this one (default $GALAXIA_THREAD_ID). */
export const runThreadsRelatedCommand = async (
  rawId: string | undefined,
  options: ThreadsRelatedOptions,
  runtime: GalaxiaCommandRuntime
): Promise<number> => {
  const ref = rawId?.trim() || options.thread?.toString().trim() || resolveCurrentThreadId(runtime);
  if (!ref) throw new SilentError(NOT_IN_THREAD);
  const limit = optInt(options.limit, '--limit', 1, 50);
  const client = runtime.createClient(options);
  return withApiHints(
    { feature: 'related threads', noun: 'thread', ref, listCommand: 'galaxia threads list' },
    async () => {
      const id = await resolveThreadRef(client, ref, runtime, options);
      const related = await client.getRelatedThreads(id, { limit });
      if (isJsonMode(options)) {
        writeJson(runtime, related);
        return 0;
      }
      writeLine(
        runtime,
        formatRelatedThreadsText(related, shouldColorize(options, runtime), runtime.now())
      );
      return 0;
    }
  );
};
