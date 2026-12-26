import { isJsonMode, shouldColorize } from '../../cli/ai-mode';
import { writeJson, writeLine } from '../../cli/ai-output';
import { SilentError } from '../../errors';
import { resolveThreadId, type TonCommandRuntime } from '../../runtime';
import { formatStatus, shortId, truncate } from '../../ui/format';
import { blockCount, getThreadWindow, turnCount } from './thread-window';
import type { ThreadsWatchOptions } from './types';

/**
 * Poll a thread until it leaves `running` state (e.g. becomes `idle`,
 * `awaiting_approval`, `awaiting_question`, `awaiting_plan`, or `error`),
 * or until `--wait-timeout` seconds elapse.
 */
export const runThreadsWatchCommand = async (
  rawId: string | undefined,
  options: ThreadsWatchOptions,
  runtime: TonCommandRuntime
): Promise<number> => {
  if (!rawId) {
    throw new SilentError('Usage: ton threads watch <threadId> [--interval 2] [--wait-timeout 300]');
  }

  const intervalSec =
    typeof options.interval === 'number' && options.interval > 0
      ? options.interval
      : 2;
  const timeoutSec =
    typeof options.waitTimeout === 'number' && options.waitTimeout > 0
      ? options.waitTimeout
      : 300;

  const client = runtime.createClient(options);
  const threadId = await resolveThreadId(client, rawId, runtime, options);
  const colorize = shouldColorize(options, runtime);
  const startedMs = runtime.now().getTime();
  const deadlineMs = startedMs + timeoutSec * 1000;

  let lastStatus = '';

  while (true) {
    const detail = await getThreadWindow(client, threadId, 6);
    const status = detail.thread.status;

    if (status !== lastStatus && !isJsonMode(options)) {
      const stale =
        status === 'running' && detail.liveActive === false ? ' [stale]' : '';
      writeLine(
        runtime,
        `[${shortId(threadId)}] status=${formatStatus(status, colorize)}${stale}  blocks=${blockCount(detail)}`
      );
      lastStatus = status;
    }

    const stopped = status !== 'running' || detail.liveActive === false;
    if (stopped) {
      const lastText = [...detail.blocks]
        .reverse()
        .find((b) => b.kind === 'text');
      const preview =
        lastText && lastText.kind === 'text'
          ? truncate(lastText.content, 240)
          : undefined;

      if (isJsonMode(options)) {
        writeJson(runtime, {
          timedOut: false,
          threadId,
          status,
          liveActive: detail.liveActive,
          stale: status === 'running' && detail.liveActive === false,
          turnsCount: turnCount(detail),
          blocksCount: blockCount(detail),
          lastTextPreview: preview,
        });
        return status === 'error' ? 1 : 0;
      }

      if (preview) {
        writeLine(runtime, `Last message: ${preview}`);
      }
      return status === 'error' ? 1 : 0;
    }

    if (runtime.now().getTime() >= deadlineMs) {
      if (isJsonMode(options)) {
        writeJson(runtime, {
          timedOut: true,
          threadId,
          status,
          liveActive: detail.liveActive,
        });
      } else {
        runtime.stderr(
          `Timed out after ${timeoutSec}s waiting for thread ${shortId(threadId)} (still ${status}).\n`
        );
      }
      return 1;
    }

    await runtime.sleep(intervalSec * 1000);
  }
};
