import type { GlobalCliOptions, TonCommandRuntime } from '../runtime';

/**
 * True when running in strict non-interactive AI/automation mode.
 *
 * Activated explicitly via `--ai`, or implicitly when running inside a Captain
 * session (`$TON618_CAPTAIN_ID` set) or when stdout is not a TTY.
 */
export const isAICommand = (
  options: GlobalCliOptions,
  runtime?: TonCommandRuntime
): boolean => {
  if (options.ai === true) return true;
  if (options.json === true) return true;
  if (runtime?.env.TON618_CAPTAIN_ID) return true;
  if (runtime && !runtime.isTTY) return true;
  return false;
};

/** True when `--json` machine-readable output is requested. */
export const isJsonMode = (options: GlobalCliOptions): boolean =>
  options.json === true;

/** True when interactive TTY prompts and decorative ANSI output are allowed. */
export const canPrompt = (
  options: GlobalCliOptions,
  runtime?: TonCommandRuntime
): boolean => !isAICommand(options, runtime) && (runtime ? runtime.isTTY : process.stdin.isTTY === true);

/** True when ANSI colorization should be applied to human output. */
export const shouldColorize = (
  options: GlobalCliOptions,
  runtime: TonCommandRuntime
): boolean =>
  !isJsonMode(options) &&
  options.ai !== true &&
  runtime.isTTY &&
  runtime.env.NO_COLOR === undefined;
