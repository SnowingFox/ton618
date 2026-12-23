import { existsSync, readFileSync, statSync } from 'node:fs';
import { basename, resolve } from 'node:path';
import type { Ton618ApiClient } from '@ton618/core/api';
import type { TurnAttachment } from '@ton618/core/protocol';
import { SilentError } from '../../errors';
import type { TonCommandRuntime } from '../../runtime';
import type { ThreadsShareOptions } from './types';

const list = (value: unknown): string[] =>
  (Array.isArray(value) ? value : [value]).flatMap((v) => (v === undefined || v === true ? [] : [String(v).trim()])).filter(Boolean);

export const hasShares = (options: ThreadsShareOptions): boolean =>
  [options.attach, options.drive, options.quote].some((v) => list(v).length > 0);

const IMAGE_TYPES: Record<string, string> = { png: 'image/png', jpg: 'image/jpeg', jpeg: 'image/jpeg', gif: 'image/gif', webp: 'image/webp' };

/** `--attach` files are uploaded here; `--drive` and `--quote` are names the server looks up. */
export const readShares = async (
  client: Pick<Ton618ApiClient, 'uploadAttachment'>,
  options: ThreadsShareOptions,
  runtime: Pick<TonCommandRuntime, 'cwd'>
): Promise<{ attachments?: TurnAttachment[]; drive?: string[]; quotes?: string[] }> => {
  const files = list(options.attach).map((name) => ({ name, path: resolve(runtime.cwd, name) }));
  for (const { name, path } of files) {
    if (!existsSync(path) || !statSync(path).isFile()) throw new SilentError(`No such file: ${name}`);
  }
  const attachments: TurnAttachment[] = [];
  for (const { path } of files) {
    const name = basename(path);
    const mimeType = IMAGE_TYPES[name.split('.').pop()?.toLowerCase() ?? ''];
    const up = await client.uploadAttachment(new Blob([readFileSync(path)], mimeType ? { type: mimeType } : undefined), { name, mimeType });
    attachments.push({ id: up.id, blobId: up.id, kind: up.kind === 'image' ? 'image' : 'file', name: up.name || name, mimeType: up.mimeType, size: up.size });
  }
  const drive = list(options.drive);
  const quotes = list(options.quote);
  return { ...(attachments.length ? { attachments } : {}), ...(drive.length ? { drive } : {}), ...(quotes.length ? { quotes } : {}) };
};
