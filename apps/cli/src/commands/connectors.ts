import { existsSync, readFileSync, statSync, writeFileSync } from 'node:fs';
import { basename, isAbsolute, join, resolve } from 'node:path';
import type { Connector, ExternalConversation } from '@ton618/core/protocol';
import type { CAC } from 'cac';
import pc from 'picocolors';
import { isJsonMode, shouldColorize } from '../cli/ai-mode';
import { writeJson, writeLine } from '../cli/ai-output';
import { SilentError } from '../errors';
import type { GlobalCliOptions, TonCommandRuntime } from '../runtime';
import {
  formatRelativeTime,
  formatStatus,
  renderTable,
  shortId,
  truncate,
} from '../ui/format';

export type ConnectorsCommandOptions = GlobalCliOptions & {
  file?: string;
  attach?: string | string[];
  retry?: string;
  output?: string;
  message?: string;
  bot?: string;
  connector?: string;
  limit?: number;
};

const USAGE =
  'ton connectors <list|reply|file> [...args]  (reply: ton connectors reply <conversationId> "<text>" | --file <path> [--attach <path>]; file: ton connectors file <conversationId> <key> [-o <path>])';

/** Lark accepts files up to 30 MB. */
const MAX_ATTACH_BYTES = 30 * 1024 * 1024;
/**
 * The server reads JSON bodies up to 150 MiB; base64 grows files by 4/3, so keep the raw total
 * under ~100 MiB (room for the text and JSON framing).
 */
export const MAX_ATTACH_TOTAL_BYTES = 100 * 1024 * 1024;

const resolvePath = (p: string, runtime: TonCommandRuntime): string =>
  isAbsolute(p) ? p : resolve(runtime.cwd, p);

/** Reads --attach paths (repeatable) as base64 reply files. */
export const readAttachments = (
  attach: string | string[] | undefined,
  runtime: TonCommandRuntime
): Array<{ name: string; data: string }> => {
  const paths = (Array.isArray(attach) ? attach : attach ? [attach] : []).map(String).filter((p) => p.trim());
  if (paths.length > 10) throw new SilentError('At most 10 --attach files per reply.');
  let total = 0;
  return paths.map((p) => {
    const path = resolvePath(p.trim(), runtime);
    let size: number;
    try {
      size = statSync(path).size;
    } catch (error) {
      throw new SilentError(`Cannot read --attach ${p}: ${error instanceof Error ? error.message : String(error)}`);
    }
    if (size > MAX_ATTACH_BYTES) throw new SilentError(`--attach ${p} is larger than the 30 MB Lark limit.`);
    total += size;
    if (total > MAX_ATTACH_TOTAL_BYTES) {
      throw new SilentError('The --attach files add up to more than 100 MB, more than one reply can carry. Send them in several replies.');
    }
    return { name: basename(path), data: readFileSync(path).toString('base64') };
  });
};

/** Human-readable connectors and recent conversations. */
export const formatConnectorsText = (
  connectors: Connector[],
  conversations: ExternalConversation[],
  colorize: boolean,
  now: Date
): string => {
  const bold = (s: string) => (colorize ? pc.bold(s) : s);
  const dim = (s: string) => (colorize ? pc.dim(s) : s);
  const lines: string[] = [];

  if (connectors.length === 0) {
    lines.push(`${bold('Connectors (0):')}\n  (no connectors configured; add one under Captains → Connectors)`);
  } else {
    lines.push(bold(`Connectors (${connectors.length}):`));
    lines.push(
      renderTable(
        ['ID', 'KIND', 'NAME', 'BOT', 'STATUS'],
        connectors.map((c) => [
          shortId(c.id),
          c.kind,
          truncate(c.name, 28),
          truncate(c.botName || shortId(c.botId), 24),
          formatStatus(c.enabled ? c.status : 'disabled', colorize),
        ]),
        colorize
      )
    );
    // Errors and notices are what the user acts on: print them in full.
    for (const c of connectors) {
      if (c.lastError) {
        const msg = `${shortId(c.id)} error: ${c.lastError}`;
        lines.push(`  ${colorize ? pc.red(msg) : msg}`);
      } else if (c.notice) {
        lines.push(`  ${dim(`${shortId(c.id)}: ${c.notice}`)}`);
      }
    }
  }

  lines.push('');
  if (conversations.length === 0) {
    lines.push(`${bold('Conversations (0):')}\n  ${dim('(none yet)')}`);
  } else {
    lines.push(bold(`Conversations (${conversations.length}):`));
    lines.push(
      renderTable(
        ['CONVERSATION', 'VIA', 'WHERE', 'FROM', 'ACTIVE', 'LAST MESSAGE'],
        conversations.map((e) => [
          e.id,
          e.connectorKind ?? '',
          truncate(e.meta.where || e.externalKey, 28),
          truncate(e.meta.sender || '', 18),
          formatRelativeTime(e.meta.lastMessageAt || e.updatedAt, now),
          truncate(e.meta.lastMessageText || e.meta.title || '', 40),
        ]),
        colorize
      )
    );
    lines.push(dim('Reply with: ton connectors reply <conversation> "<text>"'));
  }
  return lines.join('\n');
};

const readReplyText = (
  args: string[],
  options: ConnectorsCommandOptions,
  runtime: TonCommandRuntime
): string => {
  const file = options.file?.trim();
  if (file) {
    const path = isAbsolute(file) ? file : resolve(runtime.cwd, file);
    try {
      return readFileSync(path, 'utf-8');
    } catch (error) {
      throw new SilentError(
        `Cannot read --file ${file}: ${error instanceof Error ? error.message : String(error)}`
      );
    }
  }
  return args.join(' ');
};

export const runConnectorsCommand = async (
  args: string[],
  options: ConnectorsCommandOptions,
  runtime: TonCommandRuntime
): Promise<number> => {
  const [subcommand, ...rest] = args;
  const client = runtime.createClient(options);

  switch (subcommand) {
    case undefined:
    case 'list':
    case 'ls': {
      const [connectors, conversations] = await Promise.all([
        client.listConnectors(),
        client.listExternalConversations({
          botId: options.bot?.trim() || undefined,
          connectorId: options.connector?.trim() || undefined,
          limit: typeof options.limit === 'number' && options.limit > 0 ? options.limit : 20,
        }),
      ]);
      if (isJsonMode(options)) {
        writeJson(runtime, { connectors, conversations });
        return 0;
      }
      writeLine(
        runtime,
        formatConnectorsText(
          connectors,
          conversations,
          shouldColorize(options, runtime),
          runtime.now()
        )
      );
      return 0;
    }

    case 'reply': {
      const conversationId = rest[0]?.trim();
      if (!conversationId) {
        throw new SilentError(`Usage: ${USAGE}`);
      }
      const text = readReplyText(rest.slice(1), options, runtime).trim();
      const files = readAttachments(options.attach, runtime);
      const retry = options.retry?.trim();
      if (retry && (text || files.length > 0)) {
        throw new SilentError('--retry sends the stored reply: leave out the text, --file and --attach.');
      }
      if (!retry && !text && files.length === 0) {
        throw new SilentError(
          'Reply text is required: ton connectors reply <conversationId> "<text>" (or --file <path> for long replies, --attach <path> for images and files).'
        );
      }
      const result = retry
        ? await client.retryExternalConversationReply(conversationId, retry)
        : await client.replyExternalConversation(conversationId, text, files);
      if (isJsonMode(options)) {
        writeJson(runtime, result);
        return 0;
      }
      const where = result.url ? ` ${result.url}` : '';
      writeLine(
        runtime,
        `Replied to conversation ${conversationId}${where}${result.externalIds && result.externalIds.length > 1 ? ` (${result.externalIds.length} messages)` : ''}.`
      );
      return 0;
    }

    case 'file': {
      const conversationId = rest[0]?.trim();
      const key = rest[1]?.trim();
      if (!conversationId || !key) {
        throw new SilentError('Usage: ton connectors file <conversationId> <key> [-o <path>] [--message <messageId>]');
      }
      const file = await client.getConversationFile(conversationId, key, options.message?.trim() || undefined);
      let target = options.output?.trim() ? resolvePath(options.output.trim(), runtime) : join(runtime.cwd, basename(file.name) || key);
      if (existsSync(target) && statSync(target).isDirectory()) target = join(target, basename(file.name) || key);
      writeFileSync(target, file.data);
      if (isJsonMode(options)) {
        writeJson(runtime, { path: target, name: file.name, mimeType: file.mimeType, size: file.data.byteLength });
        return 0;
      }
      writeLine(runtime, `Saved ${file.name} (${file.mimeType}, ${file.data.byteLength} bytes) to ${target}`);
      return 0;
    }

    default:
      throw new SilentError(
        `Unknown connectors subcommand "${subcommand}". Usage: ${USAGE}`
      );
  }
};

export const registerConnectorsCommand = (
  cli: CAC,
  runtime: TonCommandRuntime
) => {
  cli
    .command(
      'connectors [...args]',
      'List Lark/GitHub connectors, reply to external conversations and fetch their files'
    )
    .alias('connector')
    .alias('conn')
    .usage('ton connectors <list|reply|file> [...args]')
    .option('--file <path>', 'Read the reply text from a file (reply)')
    .option('--attach <path>', 'Send an image or file with the reply (Lark; repeatable)')
    .option('--retry <replyId>', 'Send what is missing of a reply that failed half-way (reply; the error names the id)')
    .option('-o, --output <path>', 'Where to save a downloaded file (file)')
    .option('--message <messageId>', 'Lark message that carries the file (file; default: latest)')
    .option('--bot <id>', 'Only conversations of this bot (list)')
    .option('--connector <id>', 'Only conversations of this connector (list)')
    .option('--limit <n>', 'Max conversations to list (default 20)')
    .action((args: string[] | undefined, options: ConnectorsCommandOptions) =>
      runConnectorsCommand((args ?? []).map(String), options, runtime)
    );
};
