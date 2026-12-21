import { isJsonMode } from '../../cli/ai-mode';
import { writeJson, writeLine } from '../../cli/ai-output';
import { SilentError } from '../../errors';
import {
  resolveCurrentThreadId,
  resolveThreadId,
  type TonCommandRuntime,
} from '../../runtime';
import type { ThreadsReactOptions } from './types';

const NOT_IN_THREAD =
  'Not inside a ton618 thread: $TON618_THREAD_ID is unset. Pass --thread <id> to react on another thread.';

const USAGE =
  'Usage: ton threads react <emoji> [--turn <id>] [--message-key user|assistant] [--thread <id>] [--toggle|--clear]';

const DEFAULT_REACT_MESSAGE_KEY = 'user';

/**
 * `ton threads react <emoji>`: set, toggle, or clear an emoji reaction on a thread turn.
 * Defaults to `$TON618_THREAD_ID`, current/latest turn (`$TON618_TURN_ID` when targeting the
 * calling thread, else `activeTurnId` / newest turn), and `messageKey: 'user'`.
 */
export const runThreadsReactCommand = async (
  rest: string[],
  options: ThreadsReactOptions,
  runtime: TonCommandRuntime
): Promise<number> => {
  const clear = Boolean(options.clear);
  const toggle = Boolean(options.toggle);
  if (clear && toggle) {
    throw new SilentError('Cannot combine --clear and --toggle.');
  }

  let threadRef = options.thread?.trim() || undefined;
  let rawEmoji: string | undefined;

  if (clear) {
    if (!threadRef && rest.length === 1) {
      threadRef = rest[0]?.trim() || undefined;
    } else if (rest.length > (threadRef ? 0 : 1)) {
      throw new SilentError(USAGE);
    }
  } else if (rest.length === 1) {
    rawEmoji = rest[0];
  } else if (rest.length === 2 && !threadRef) {
    threadRef = rest[0]?.trim() || undefined;
    rawEmoji = rest[1];
  } else {
    throw new SilentError(USAGE);
  }

  const emoji = clear ? '' : (rawEmoji?.trim() ?? '');
  if (!clear && !emoji) {
    throw new SilentError(USAGE);
  }

  const messageKey = options.messageKey?.trim() || DEFAULT_REACT_MESSAGE_KEY;
  const client = runtime.createClient(options);
  const currentThreadId = resolveCurrentThreadId(runtime);

  let threadId: string;
  if (threadRef) {
    threadId = await resolveThreadId(client, threadRef, runtime, options);
  } else if (currentThreadId) {
    threadId = currentThreadId;
  } else {
    throw new SilentError(NOT_IN_THREAD);
  }

  let turnId = options.turn?.trim() || '';
  if (!turnId && currentThreadId && threadId === currentThreadId) {
    turnId = runtime.env.TON618_TURN_ID?.trim() || '';
  }
  if (!turnId) {
    const detail = await client.getThread(threadId, undefined, { limitTurns: 1 });
    turnId =
      detail.activeTurnId?.trim() ||
      detail.turns[detail.turns.length - 1]?.id?.trim() ||
      '';
    if (!turnId) {
      throw new SilentError(`Thread ${threadId} has no turns to react to.`);
    }
  }

  const res = await client.setTurnReaction(threadId, turnId, emoji, {
    messageKey,
    toggle,
  });

  if (isJsonMode(options)) {
    writeJson(runtime, {
      threadId,
      turnId,
      messageKey,
      emoji: emoji || null,
      ...res,
    });
    return 0;
  }

  if (!emoji) {
    writeLine(runtime, `Cleared reaction on ${turnId} (${messageKey})`);
    return 0;
  }

  const normalized = emoji === '\u2764' ? '❤️' : emoji;
  if (toggle) {
    const hasViewerList =
      res.viewerEmojis !== undefined || res.viewerEmoji !== undefined;
    const stillActive = hasViewerList
      ? (res.viewerEmojis?.includes(normalized) ?? false) ||
        res.viewerEmoji === normalized
      : (res.reactions ?? []).some(
          (r) =>
            r.emoji === normalized &&
            (r.messageKey || 'assistant') === messageKey
        );
    if (!stillActive) {
      writeLine(runtime, `Removed ${normalized} on ${turnId} (${messageKey})`);
      return 0;
    }
  }

  writeLine(runtime, `Reacted ${normalized} on ${turnId} (${messageKey})`);
  return 0;
};
