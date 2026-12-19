import type { GlobalCliOptions, GalaxiaCommandRuntime } from '../runtime';

/**
 * True when running in strict non-interactive AI/automation mode.
 *
 * Activated explicitly via `--ai`, or implicitly when running inside a Captain
 * session (`$GALAXIA_CAPTAIN_ID` set) or when stdout is not a TTY.
 */
export const isAICommand = (
  options: GlobalCliOptions,
  runtime?: GalaxiaCommandRuntime
): boolean => {
  if (options.ai === true) return true;
  if (options.json === true) return true;
  if (runtime?.env.GALAXIA_CAPTAIN_ID) return true;
  if (runtime && !runtime.isTTY) return true;
  return false;
};

/** True when `--json` machine-readable output is requested. */
export const isJsonMode = (options: GlobalCliOptions): boolean =>
  options.json === true;

/** True when interactive TTY prompts and decorative ANSI output are allowed. */
export const canPrompt = (
  options: GlobalCliOptions,
  runtime?: GalaxiaCommandRuntime
): boolean => !isAICommand(options, runtime) && (runtime ? runtime.isTTY : process.stdin.isTTY === true);

/** True when ANSI colorization should be applied to human output. */
export const shouldColorize = (
  options: GlobalCliOptions,
  runtime: GalaxiaCommandRuntime
): boolean =>
  !isJsonMode(options) &&
  options.ai !== true &&
  runtime.isTTY &&
  runtime.env.NO_COLOR === undefined;
