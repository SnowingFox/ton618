import type { GalaxiaApiClient } from '@galaxia/core/api';
import { SilentError } from '../errors';

const UUID_RE =
  /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i;

/** One resolvable row: its id plus any names that also identify it. */
export type PrefixCandidate = {
  id: string;
  names?: Array<string | undefined>;
  /** Shown when a prefix is ambiguous. */
  label?: string;
};

export type PrefixOptions = {
  /** Singular noun for messages, e.g. "machine". */
  noun: string;
  /** Command that lists valid ids, e.g. "galaxia devices list". */
  listCommand: string;
  /**
   * Strict (default): no match is an error. Non-strict returns the input unchanged so a
   * filter can still name something the list no longer shows (deleted machines in events).
   */
  strict?: boolean;
};

/**
 * Resolve `input` against `candidates`: exact id, then a unique exact name, then a unique
 * id prefix (all case-insensitive). Ambiguous prefixes are always an error.
 */
export const matchByPrefix = (
  candidates: PrefixCandidate[],
  input: string,
  options: PrefixOptions
): string => {
  const trimmed = input.trim();
  if (!trimmed) {
    throw new SilentError(`A ${options.noun} id is required.`);
  }
  const lower = trimmed.toLowerCase();

  const exact = candidates.find((c) => c.id.toLowerCase() === lower);
  if (exact) return exact.id;

  const byName = candidates.filter((c) =>
    (c.names ?? []).some((n) => n !== undefined && n.trim().toLowerCase() === lower)
  );
  if (byName.length === 1) return byName[0]!.id;

  const byPrefix = candidates.filter((c) => c.id.toLowerCase().startsWith(lower));
  if (byPrefix.length === 1) return byPrefix[0]!.id;
  if (byPrefix.length > 1 || byName.length > 1) {
    const matches = byPrefix.length > 1 ? byPrefix : byName;
    const sample = matches
      .slice(0, 5)
      .map((c) => (c.label ? `${c.id} (${c.label})` : c.id))
      .join(', ');
    throw new SilentError(
      `Ambiguous ${options.noun} "${trimmed}" matches ${matches.length}: ${sample}. Use a longer prefix.`
    );
  }

  if (options.strict === false) return trimmed;
  throw new SilentError(
    `No ${options.noun} matches "${trimmed}". Run \`${options.listCommand}\` to see valid ids.`
  );
};

/** Skip the list call when the input is already a full UUID; the server answers 404 itself. */
export const isFullId = (input: string): boolean => UUID_RE.test(input.trim());

/** Resolve a machine id, unique id prefix, or exact name. */
export const resolveMachineId = async (
  client: GalaxiaApiClient,
  input: string,
  strict = true
): Promise<string> => {
  if (isFullId(input)) return input.trim();
  const machines = await client.listMachines();
  return matchByPrefix(
    machines.map((m) => ({ id: m.id, names: [m.name], label: m.name })),
    input,
    { noun: 'machine', listCommand: 'galaxia devices list', strict }
  );
};

/** Resolve an API key id, unique id prefix, exact name, or display prefix (`ton_sk_ab12cd`). */
export const resolveApiKeyId = async (
  client: GalaxiaApiClient,
  input: string
): Promise<string> => {
  if (isFullId(input)) return input.trim();
  const keys = await client.listApiKeys();
  return matchByPrefix(
    keys.map((k) => ({ id: k.id, names: [k.name, k.prefix], label: k.name })),
    input,
    { noun: 'API key', listCommand: 'galaxia api-keys list' }
  );
};

/** Resolve a permission grant id or unique id prefix. */
export const resolveGrantId = async (
  client: GalaxiaApiClient,
  input: string
): Promise<string> => {
  if (isFullId(input)) return input.trim();
  const grants = await client.listGrants();
  return matchByPrefix(
    grants.map((g) => ({ id: g.id, label: `${g.connector} ${g.resource}` })),
    input,
    { noun: 'grant', listCommand: 'galaxia grants list' }
  );
};

/** Resolve a paired device node id, unique prefix, device name, or hostname. */
export const resolveDeviceNodeId = async (
  client: GalaxiaApiClient,
  input: string
): Promise<string> => {
  const devices = await client.listDevices();
  return matchByPrefix(
    devices.map((d) => ({ id: d.nodeId, names: [d.name, d.hostname], label: d.name })),
    input,
    { noun: 'device', listCommand: 'galaxia devices list' }
  );
};

const ISSUE_CODE_RE = /^[A-Za-z][A-Za-z0-9]*-\d+$/;

/** True when `input` looks like an issue short code such as `TON-12` or `ISS-3`. */
export const isIssueCode = (input: string): boolean => ISSUE_CODE_RE.test(input.trim());

/**
 * Resolve an issue reference for `/api/issues/{idOrCode}` endpoints:
 * - full UUIDs and issue codes (`TON-12`) are returned directly without a list call;
 * - short UUID prefixes resolve via `listIssues`, returning the input unchanged if unmatched
 *   so the server answers 404.
 */
export const resolveIssueRef = async (
  client: GalaxiaApiClient,
  input: string
): Promise<string> => {
  const trimmed = input.trim();
  if (!trimmed) {
    throw new SilentError('An issue code or id is required.');
  }
  if (isFullId(trimmed)) return trimmed;
  if (isIssueCode(trimmed)) return trimmed.toUpperCase();

  const issues = await client.listIssues({ limit: 500 });
  return matchByPrefix(
    issues.map((i) => ({ id: i.id, names: [i.code], label: `${i.code} ${i.title}` })),
    trimmed,
    { noun: 'issue', listCommand: 'galaxia issues list', strict: false }
  );
};

/**
 * Resolve an issue code, full UUID, or unique short prefix down to the issue's UUID
 * (needed for FK fields such as `parentIssueId` or `CreateThreadInput.issueId`).
 */
export const resolveIssueUuid = async (
  client: GalaxiaApiClient,
  input: string
): Promise<string> => {
  const trimmed = input.trim();
  if (!trimmed) {
    throw new SilentError('An issue code or id is required.');
  }
  if (isFullId(trimmed)) return trimmed;
  if (isIssueCode(trimmed)) {
    const detail = await client.getIssue(trimmed.toUpperCase());
    return detail.issue.id;
  }

  const issues = await client.listIssues({ limit: 500 });
  return matchByPrefix(
    issues.map((i) => ({ id: i.id, names: [i.code], label: `${i.code} ${i.title}` })),
    trimmed,
    { noun: 'issue', listCommand: 'galaxia issues list', strict: false }
  );
};
