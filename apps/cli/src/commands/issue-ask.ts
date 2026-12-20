import type { AskIssueInput, Issue, IssueAsk } from '@ton618/core/protocol';
import pc from 'picocolors';
import { isJsonMode } from '../cli/ai-mode';
import { writeJson, writeLine } from '../cli/ai-output';
import { optString } from '../cli/args';
import { resolveIssueRef } from '../cli/resolve';
import { SilentError } from '../errors';
import type { GlobalCliOptions, TonCommandRuntime } from '../runtime';
import { shortId } from '../ui/format';

export type IssueAskCliOptions = GlobalCliOptions & {
  question?: string | number;
  option?: string | number | Array<string | number>;
  context?: string | number;
  for?: string | number;
  confirm?: boolean;
  /** cac maps `--no-other` to `other: false` (default true). */
  other?: boolean;
};

const MAX_OPTIONS = 4;

export const ISSUE_ASK_USAGE =
  'Usage: ton issues ask <code|id> --question "..." [--option "..."]... [--context "..."] [--for "<who>"] [--confirm] [--no-other]';

/**
 * Collect repeated flag values (`--option "A" --option "B"`) WITHOUT splitting on commas,
 * so options like `"Done, saved it"` stay intact.
 */
export const collectRepeatedStrings = (value: unknown): string[] => {
  if (value === undefined || value === null || value === false || value === true) {
    return [];
  }
  const items = Array.isArray(value) ? value : [value];
  const out: string[] = [];
  for (const item of items) {
    const text = optString(item);
    if (text) out.push(text);
  }
  return out;
};

export const buildIssueAskInput = (
  rest: string[],
  options: IssueAskCliOptions
): { rawRef: string; input: AskIssueInput } => {
  const rawRef = optString(rest[0]);
  const question =
    optString(options.question) ??
    (rest.length > 1 ? rest.slice(1).join(' ').trim() : undefined);
  if (!rawRef || !question) {
    throw new SilentError(ISSUE_ASK_USAGE);
  }

  const rawOptions = collectRepeatedStrings(options.option);
  if (options.confirm && rawOptions.length === 0) {
    rawOptions.push('Done');
  }
  if (rawOptions.length > MAX_OPTIONS) {
    throw new SilentError(
      `At most ${MAX_OPTIONS} --option choices are allowed (got ${rawOptions.length}).`
    );
  }
  const seen = new Set<string>();
  const parsedOptions = rawOptions.map((label) => {
    const key = label.toLowerCase();
    if (seen.has(key)) {
      throw new SilentError(`Duplicate --option "${label}".`);
    }
    seen.add(key);
    return { label };
  });

  const allowOther = options.other === false ? false : undefined;
  if (allowOther === false && parsedOptions.length === 0) {
    throw new SilentError('--no-other requires at least one --option.');
  }

  return {
    rawRef,
    input: {
      question,
      context: optString(options.context),
      options: parsedOptions.length > 0 ? parsedOptions : undefined,
      allowOther,
      for: optString(options.for),
    },
  };
};

export const formatIssueAskResultLine = (issue: Issue, colorize: boolean): string => {
  const ask = issue.activeAsk;
  const optCount = ask?.options?.length ?? 0;
  const optHint =
    optCount > 0 ? ` [${optCount} option${optCount === 1 ? '' : 's'}]` : ' [free-text]';
  const status = colorize ? pc.bold(pc.magenta(issue.status)) : issue.status;
  const q = ask?.question ? JSON.stringify(ask.question) : '';
  return `Asked on ${issue.code || shortId(issue.id)} (status=${status})${q ? `: ${q}` : ''}${optHint}`;
};

export const formatIssueAskDetailLines = (
  ask: IssueAsk,
  label: (name: string) => string,
  colorize: boolean
): string[] => {
  const lines: string[] = [];
  const qText = colorize ? pc.bold(ask.question) : ask.question;
  lines.push(`${label('Question')}${qText}`);
  if (ask.for) {
    lines.push(`${label('For')}${ask.for}`);
  }
  if (ask.context?.trim()) {
    lines.push(`${label('Context')}${ask.context.trim()}`);
  }
  if (ask.options && ask.options.length > 0) {
    const formatted = ask.options.map((o, i) => `${i + 1}. ${o.label}`).join(' | ');
    lines.push(`${label('Options')}${formatted}`);
  }
  return lines;
};

export const runIssueAskCommand = async (
  rest: string[],
  options: IssueAskCliOptions,
  runtime: TonCommandRuntime,
  colorize: boolean
): Promise<number> => {
  const { rawRef, input } = buildIssueAskInput(rest, options);
  const client = runtime.createClient(options);
  const ref = await resolveIssueRef(client, rawRef);
  const updated = await client.askIssue(ref, input);
  if (isJsonMode(options)) {
    writeJson(runtime, updated);
    return 0;
  }
  writeLine(runtime, formatIssueAskResultLine(updated, colorize));
  return 0;
};
