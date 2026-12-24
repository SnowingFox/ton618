import { allThreadsWork, isSharedSandbox, type CloudSandbox } from '@ton618/core/protocol';
import { confirmDestructive } from '../cli/confirm';
import type { GlobalCliOptions, TonCommandRuntime } from '../runtime';

/**
 * Ends a sandbox after a confirmation. The decision is about the disk, the use and the state that the question is about: when
 * that has changed, the server refuses, and nothing is deleted (TON-362).
 */
export const endSandboxAsSeen = async (
  client: ReturnType<TonCommandRuntime['createClient']>,
  id: string,
  options: GlobalCliOptions & { yes?: boolean; y?: boolean },
  runtime: TonCommandRuntime
): Promise<CloudSandbox> => {
  const { sandbox } = await client.getCloudSandbox(id);
  const work = !sandbox.used
    ? 'Nothing ran in it yet.'
    : sandbox.savesFirst
      ? sandbox.state === 'running'
        ? "Its work is saved first. If something can't be saved, it is paused instead, and you can end it again."
        : "Its work is saved first, and it may have to wake up for that. If something can't be saved, it stays paused, and you can end it again."
      : "It is deleted with all work in it that isn't pushed.";
  const threads = allThreadsWork(sandbox);
  const stops = sandbox.busy && isSharedSandbox(sandbox) ? 'Every turn that runs in it stops. ' : '';
  await confirmDestructive(
    runtime,
    options,
    `End sandbox ${id}? ${threads && `${threads} `}${stops}${work} The next message starts a fresh sandbox.`,
    `end sandbox ${id}${threads && ` (${threads.slice(0, -1)})`}`
  );
  return client.killCloudSandbox(id, { id, use: sandbox.useCount ?? 0, failure: sandbox.failure ?? 0, noSave: !sandbox.savesFirst });
};
