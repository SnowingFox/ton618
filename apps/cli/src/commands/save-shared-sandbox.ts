import { sharedWorkUnsaved } from '@ton618/core/api';
import { canPrompt } from '../cli/ai-mode';
import { SilentError } from '../errors';
import type { TonCommandRuntime } from '../runtime';

/**
 * Runs a deletion. While work is only in a cloud sandbox that several threads share, the server refuses it. The decision to
 * save that first, from the prompt or from --save-sandbox, goes with the deletion: no other save permits it (TON-430).
 */
export const deleteSavingSharedWork = async (
  remove: (save: boolean) => Promise<void>,
  options: { saveSandbox?: boolean } & Parameters<typeof canPrompt>[0],
  runtime: TonCommandRuntime
): Promise<void> => {
  try {
    await remove(Boolean(options.saveSandbox));
  } catch (error) {
    const work = sharedWorkUnsaved(error);
    if (!work || options.saveSandbox) throw error;
    const whose = work.threads === 1 ? '1 thread' : `${work.threads} threads`;
    const text = `Work of ${whose} is only in a cloud sandbox that several threads share.`;
    if (!canPrompt(options, runtime)) {
      throw new SilentError(`${text} Nothing was deleted. Add --save-sandbox to save it first.`);
    }
    if (!(await runtime.confirm(`${text} Save it first, then delete?`))) throw new SilentError('Cancelled.');
    await remove(true);
  }
};
