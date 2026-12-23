import { mkdirSync, writeFileSync } from 'node:fs';
import { basename, join, resolve } from 'node:path';
import type { ChatMessage, ThreadChat, TurnAttachment } from '@ton618/core/protocol';
import { isJsonMode } from '../../cli/ai-mode';
import { writeJson, writeLine } from '../../cli/ai-output';
import { SilentError } from '../../errors';
import { resolveThreadId, type TonCommandRuntime } from '../../runtime';
import type { ThreadsChatOptions } from './types';

/** A long message (pasted HTML, a log) is cut in the list; `--ref` prints it in full. */
const LIST_CHARS = 1500;

const sender = (m: ChatMessage, chat: ThreadChat): string => {
  if (m.from === 'self') return `${chat.threadCode || 'this thread'} answered`;
  if (m.from === 'thread') return `${m.source?.threadCode || 'another thread'}${m.source?.title ? ` "${m.source.title}"` : ''}`;
  return m.from === 'person' ? 'person' : `ton618 (${m.source?.kind ?? 'system'})`;
};

const describe = (a: TurnAttachment): string =>
  a.token ? `@${a.token}` : `${a.kind} ${a.name}${a.drivePath ? ` (Drive: ${a.drivePath})` : ''}`;

const isStored = (a: TurnAttachment): boolean => a.kind === 'image' || (a.kind === 'file' && Boolean(a.blobId));

export const formatChat = (chat: ThreadChat, full: boolean): string => {
  const lines: string[] = [];
  for (const m of chat.messages) {
    const text = m.text.trim();
    const cut = !full && text.length > LIST_CHARS;
    lines.push(`[${m.turnIndex}] ${sender(m, chat)}  ${m.at ? m.at.slice(0, 16).replace('T', ' ') : ''}  ref=${m.ref}`);
    if (text) lines.push(cut ? `${text.slice(0, LIST_CHARS)} …\n(${text.length} characters, in full: --ref ${m.ref})` : text);
    if (m.attachments?.length) lines.push(`Attached: ${m.attachments.map(describe).join(', ')}`);
    lines.push('');
  }
  if (!lines.length) lines.push('(no messages)');
  if (chat.before) lines.push(`Older messages: --before ${chat.before}`);
  return lines.join('\n').trimEnd();
};

/** `ton threads chat <id>`: what was said in a thread, in full, without the work between (TON-428). */
export const runThreadsChatCommand = async (
  rawId: string | undefined,
  options: ThreadsChatOptions,
  runtime: TonCommandRuntime
): Promise<number> => {
  if (!rawId) throw new SilentError('Usage: ton threads chat <threadId> [--from person] [--ref <ref> [-o <dir>]] [--before <turn>]');
  const ref = options.ref === undefined ? '' : String(options.ref).trim();
  if (options.output && !ref) throw new SilentError('-o saves the files of one message: add --ref <ref>');
  const client = runtime.createClient(options);
  const threadId = await resolveThreadId(client, rawId, runtime, options);
  const chat = await client.getThreadChat(
    threadId,
    ref
      ? { turn: ref.split('/')[0] }
      : { turns: Number(options.limit) || undefined, before: Number(options.before) || undefined, from: options.from?.trim() || undefined }
  );
  if (ref) {
    chat.messages = chat.messages.filter((m) => m.ref === ref);
    if (!chat.messages.length) throw new SilentError(`No message ${ref} in ${chat.threadCode || rawId}. See: ton threads chat ${rawId}`);
  }
  const saved: string[] = [];
  if (options.output) {
    const dir = resolve(runtime.cwd, String(options.output));
    mkdirSync(dir, { recursive: true });
    const message = chat.messages[0]!;
    writeFileSync(join(dir, 'message.txt'), message.text);
    saved.push(join(dir, 'message.txt'));
    for (const [i, a] of (message.attachments ?? []).filter(isStored).entries()) {
      const path = join(dir, `${i + 1}-${basename(a.name.replaceAll('\\', '/')) || a.kind}`);
      writeFileSync(path, await client.fetchThreadAttachment(threadId, a.id));
      saved.push(path);
    }
  }
  if (isJsonMode(options)) {
    writeJson(runtime, saved.length ? { ...chat, saved } : chat);
    return 0;
  }
  writeLine(runtime, saved.length ? `Saved:\n${saved.map((p) => `  ${p}`).join('\n')}` : formatChat(chat, Boolean(ref)));
  return 0;
};
