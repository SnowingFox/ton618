import type { CloudSandboxEvent } from '@ton618/core';
import { keptInPulls } from '@ton618/core/protocol';
import { summarizeEventData } from './cloud';
import { truncate } from './format';

/**
 * The details of one timeline event: service, reason, data and the provider's request id. Cut to
 * one short line, except for saved work.
 */
export const sandboxEventLine = (
  e: CloudSandboxEvent,
  reasonLabel: (reason: string) => string
): string => {
  const parts: string[] = [];
  if (e.serviceName) parts.push(e.serviceName);
  if (e.reason) parts.push(reasonLabel(e.reason) || e.reason);
  const saved = savedWorkDetail(e);
  const opener = e.type === 'shell_joined' ? e.data?.opened_by_name : undefined;
  const data = saved ?? (typeof opener === 'string' && opener ? `opened by ${opener}` : summarizeEventData({ data: e.data }, 60));
  if (data !== '-') parts.push(data);
  if (e.providerRequestId) parts.push(`provider ${e.providerRequestId}`);
  const line = parts.join(' · ') || '-';
  return saved ? line : truncate(line, 70);
};

/**
 * The timeline text for work saved before a sandbox ended ("ton/fix @ 5d1e9a0 · not saved: .env"),
 * undefined for other events. Secret files are never saved, so their names must not be cut off.
 */
export const savedWorkDetail = (e: Pick<CloudSandboxEvent, 'type' | 'data'>): string | undefined => {
  if (e.type !== 'wip_pushed' && e.type !== 'wip_failed') return undefined;
  const data = e.data ?? {};
  const text = (key: string): string => (typeof data[key] === 'string' ? data[key].trim() : '');
  const names = Array.isArray(data.not_saved)
    ? data.not_saved.filter((n): n is string => typeof n === 'string')
    : [];
  const parts = [[text('branch'), text('commit').slice(0, 7)].filter(Boolean).join(' @ '), text('error')];
  const kept = keptInPulls(data.pulls);
  if (kept) parts.push(kept);
  if (names.length > 0) {
    const count = typeof data.not_saved_count === 'number' ? data.not_saved_count : names.length;
    // A name can hold a newline or an escape sequence: quote it instead of printing it.
    const list = names.map((n) => (/[\p{Cc}\p{Cf}]/u.test(n) ? JSON.stringify(n) : n)).join(', ');
    parts.push(`not saved: ${list}${count > names.length ? ` and ${count - names.length} more` : ''}`);
  }
  // A failure whose error already is the list of names says it once.
  if (parts.length === 3 && parts[1]?.startsWith('not saved: ')) parts.splice(1, 1);
  return parts.filter(Boolean).join(' · ') || undefined;
};
