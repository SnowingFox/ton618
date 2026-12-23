import { isJsonMode } from '../../cli/ai-mode';
import { writeJson, writeLine } from '../../cli/ai-output';
import { SilentError } from '../../errors';
import { resolveCurrentThreadId, resolveThreadId, type TonCommandRuntime } from '../../runtime';
import type { ThreadsCommandOptions } from './types';

/**
 * `ton threads for-owner`: a captain marks its running turn as one its owner should read. The owner's chat
 * then shows the captain's last message, whoever opened the turn (TON-357).
 */
export const runThreadsForOwnerCommand = async (
  rest: string[],
  options: ThreadsCommandOptions,
  runtime: TonCommandRuntime
): Promise<number> => {
  if (rest.length > 0) {
    throw new SilentError('Usage: ton threads for-owner. It takes no text: write what your owner must know as your last message.');
  }
  const selfId = resolveCurrentThreadId(runtime);
  if (!selfId) {
    throw new SilentError('ton threads for-owner only works inside a captain turn ($TON618_THREAD_ID is unset).');
  }
  const client = runtime.createClient(options);
  const threadId = await resolveThreadId(client, selfId, runtime, options);
  await client.markTurnForOwner(threadId);
  if (isJsonMode(options)) {
    writeJson(runtime, { marked: true, threadId });
    return 0;
  }
  writeLine(runtime, 'Marked for your owner: your last message in this turn shows in their chat.');
  return 0;
};
