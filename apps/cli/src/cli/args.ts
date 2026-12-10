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
