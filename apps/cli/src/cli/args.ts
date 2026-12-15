import { SilentError } from '../errors';

/**
 * cac parses all-digit values (`--project 0123`, `--name 42`) as numbers.
 * Read an id/name flag back as a trimmed string; undefined when absent or empty.
 */
export const optString = (value: unknown): string | undefined => {
  if (value === undefined || value === null || value === true || value === false) {
    return undefined;
  }
  const text = String(value).trim();
  return text || undefined;
};

/**
 * A comma-separated and/or repeated flag (`--scope a,b --scope c`) as a de-duplicated list.
 */
export const optList = (value: unknown): string[] => {
  const raw = Array.isArray(value) ? value : value === undefined ? [] : [value];
  const out: string[] = [];
  for (const item of raw) {
    const text = optString(item);
    if (!text) continue;
    for (const part of text.split(',')) {
      const trimmed = part.trim();
      if (trimmed && !out.includes(trimmed)) out.push(trimmed);
    }
  }
  return out;
};

/**
 * An integer flag within [min, max]; undefined when absent. Rejects fractions and junk
 * with a usage error naming the flag.
 */
export const optInt = (
  value: unknown,
  flag: string,
  min: number,
  max = Number.MAX_SAFE_INTEGER
): number | undefined => {
  if (value === undefined || value === null) return undefined;
  const n = typeof value === 'number' ? value : Number(String(value).trim());
  if (!Number.isInteger(n) || n < min || n > max) {
    const range = max === Number.MAX_SAFE_INTEGER ? `>= ${min}` : `${min}..${max}`;
    throw new SilentError(`${flag} must be a whole number ${range} (got "${String(value)}").`);
  }
  return n;
};

/** Validate a value against a fixed set of choices, with a usage error listing them. */
export const oneOf = <T extends string>(
  value: string | undefined,
  choices: readonly T[],
  flag: string
): T | undefined => {
  if (value === undefined) return undefined;
  if ((choices as readonly string[]).includes(value)) return value as T;
  throw new SilentError(`${flag} must be one of ${choices.join(', ')} (got "${value}").`);
};

/**
 * Value placeholders of flags that really take a number (`--limit <n>`, `--timeout <sec>`).
 * Every other value flag keeps the text the user typed (see {@link keepStringFlagValues}).
 */
const NUMERIC_PLACEHOLDERS = new Set(['n', 'sec', 'minutes']);

type ParsedFlagOption = { names: string[]; rawName: string; isBoolean?: boolean };

/**
 * cac turns every all-digit flag value into a number (`--captain 54060114` -> 54060114,
 * `--thread 00123456` -> 123456), so ids that happen to be all digits crash `.trim()` calls
 * or lose their leading zeros (TON-23). After parsing, put the exact text from argv back for
 * every value flag whose placeholder is not numeric. Repeated flags keep their order.
 */
export const keepStringFlagValues = (
  argv: string[],
  declared: ParsedFlagOption[],
  options: Record<string, unknown>
): void => {
  const byName = new Map<string, ParsedFlagOption>();
  for (const option of declared) {
    if (option.isBoolean) continue;
    const placeholder = /[<[]([^>\]]+)[>\]]/.exec(option.rawName)?.[1];
    if (placeholder === undefined || NUMERIC_PLACEHOLDERS.has(placeholder)) continue;
    for (const name of option.names) byName.set(name, option);
  }
  if (byName.size === 0) return;

  const raw = new Map<ParsedFlagOption, string[]>();
  const end = argv.indexOf('--');
  const args = end === -1 ? argv : argv.slice(0, end);
  for (let i = 0; i < args.length; i++) {
    const arg = args[i]!;
    if (!arg.startsWith('-') || arg === '-') continue;
    const body = arg.replace(/^--?/, '');
    const eq = body.indexOf('=');
    const name = camelFlag(eq === -1 ? body : body.slice(0, eq));
    const option = byName.get(name);
    if (!option) continue;
    let value: string | undefined;
    if (eq !== -1) value = body.slice(eq + 1);
    else if (i + 1 < args.length && !args[i + 1]!.startsWith('-')) value = args[++i];
    if (value === undefined) continue;
    const list = raw.get(option) ?? [];
    list.push(value);
    raw.set(option, list);
  }

  for (const [option, values] of raw) {
    for (const name of option.names) {
      if (!(name in options)) continue;
      const parsed = options[name];
      if (Array.isArray(parsed)) {
        if (parsed.length === values.length) options[name] = values;
      } else if (typeof parsed === 'number') {
        options[name] = values[values.length - 1];
      }
    }
  }
};

const camelFlag = (name: string): string =>
  name.replaceAll(/([a-z])-([a-z])/g, (_, a: string, b: string) => a + b.toUpperCase());
