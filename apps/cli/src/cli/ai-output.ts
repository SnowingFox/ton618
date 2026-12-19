import pc from 'picocolors';
import type { GalaxiaCommandRuntime } from '../runtime';

/** Format a progress line for `--ai` output using Clack-style box drawing. */
export const renderAiStep = (message: string): string =>
  `${pc.gray('│')}\n${pc.green('◇')}  ${message}\n`;

/** Format a completion/done line for `--ai` output using Clack-style box drawing. */
export const renderAiDone = (message: string): string =>
  `${pc.gray('│')}\n${pc.green('◆')}  ${message}\n`;

/** Write pretty-printed JSON with a trailing newline to runtime stdout. */
export const writeJson = (runtime: GalaxiaCommandRuntime, data: unknown): void => {
  runtime.stdout(`${JSON.stringify(data, null, 2)}\n`);
};

/** Write text ensuring a single trailing newline. */
export const writeLine = (runtime: GalaxiaCommandRuntime, text: string): void => {
  if (!text) return;
  runtime.stdout(text.endsWith('\n') ? text : `${text}\n`);
};
