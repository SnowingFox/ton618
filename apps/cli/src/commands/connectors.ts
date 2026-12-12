import { readFileSync } from 'node:fs';
import { isAbsolute, resolve } from 'node:path';
import type { Connector, ExternalConversation } from '@ton618/core/protocol';
import type { CAC } from 'cac';
import pc from 'picocolors';
import { isJsonMode, shouldColorize } from '../cli/ai-mode';
import { writeJson, writeLine } from '../cli/ai-output';
import { optString } from '../cli/args';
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
  bot?: string;
  connector?: string;
  limit?: number;
};

const USAGE =
  'ton connectors <list|reply> [...args]  (reply: ton connectors reply <conversationId> "<text>" | --file <path>)';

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
    lines.push(`${bold('Connectors (0):')}\n  (no connectors configured; add one in Settings → Connectors)`);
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
  const file = optString(options.file);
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
          botId: optString(options.bot),
          connectorId: optString(options.connector),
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
      if (!text) {
        throw new SilentError(
          'Reply text is required: ton connectors reply <conversationId> "<text>" (or --file <path> for long replies).'
        );
      }
      const result = await client.replyExternalConversation(conversationId, text);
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
      'List Lark/GitHub connectors and reply to external conversations'
    )
    .alias('connector')
    .alias('conn')
    .usage('ton connectors <list|reply> [...args]')
    .option('--file <path>', 'Read the reply text from a file (reply)')
    .option('--bot <id>', 'Only conversations of this bot (list)')
    .option('--connector <id>', 'Only conversations of this connector (list)')
    .option('--limit <n>', 'Max conversations to list (default 20)')
    .action((args: string[] | undefined, options: ConnectorsCommandOptions) =>
      runConnectorsCommand((args ?? []).map(String), options, runtime)
    );
};
