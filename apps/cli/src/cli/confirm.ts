import * as p from '@clack/prompts';
import { SilentError } from '../errors';
import type { GlobalCliOptions, TonCommandRuntime } from '../runtime';
import { canPrompt } from './ai-mode';

/** Default `runtime.confirm`: a Clack yes/no prompt that defaults to "no". */
export const defaultConfirm = async (message: string): Promise<boolean> => {
  const ok = await p.confirm({ message, initialValue: false });
  return !p.isCancel(ok) && ok === true;
};

/**
 * Gate a destructive action. `--yes` skips the prompt; an interactive TTY asks;
 * `--ai`, `--json`, captain sessions and non-TTY callers never prompt and must pass `--yes`.
 */
export const confirmDestructive = async (
  runtime: TonCommandRuntime,
  options: GlobalCliOptions & { yes?: boolean; y?: boolean },
  question: string,
  what: string
): Promise<void> => {
  if (options.yes === true || options.y === true) return;
  if (!canPrompt(options, runtime)) {
    throw new SilentError(
      `Refusing to ${what} without --yes in non-interactive mode. Re-run with --yes to confirm.`
    );
  }
  if (!(await runtime.confirm(question))) {
    throw new SilentError('Cancelled.');
  }
};
