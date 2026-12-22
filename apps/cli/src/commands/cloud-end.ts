import type { CloudSandbox } from '@ton618/core/protocol';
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
  const savesFirst = sandbox.state === 'running' && sandbox.stateReason !== 'not_pushed';
  const work = !sandbox.used
    ? 'Nothing ran in it yet.'
    : savesFirst
      ? "Its thread's branch is pushed first; anything else in it is deleted. If the push fails, it is paused instead."
      : "It is deleted with all work in it that isn't pushed.";
  await confirmDestructive(
    runtime,
    options,
    `End sandbox ${id}? ${work} The next message starts a fresh sandbox.`,
    `end sandbox ${id}`
  );
  return client.killCloudSandbox(id, { ref: sandbox.providerRef ?? '', use: sandbox.useCount ?? 0, noSave: !savesFirst });
};
