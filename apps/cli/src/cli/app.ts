import { updateSettings } from '@clack/core';
import cac, { type CAC } from 'cac';
import { registerCoreCommands } from '../commands';
import {
  createTonCommandRuntime,
  type TonCommandRuntime,
  type TonCommandRuntimeOverrides,
} from '../runtime';
import { setupHelpOverride } from './help';
import { formatCliError, resolveCliResult, runParsedCli } from './runtime';

/**
 * CLI application entrypoint. Applies Clack settings, builds the `ton`
 * command parser, and executes the matched command with unified error policy.
 */
export const runCli = async (
  argv = process.argv,
  cwd = process.cwd(),
  runtimeOverrides: TonCommandRuntimeOverrides = {}
): Promise<number> => {
  updateSettings({
    messages: {
      cancel: 'Operation cancelled',
      error: 'Operation failed',
    },
  });

  const runtime = createTonCommandRuntime(cwd, runtimeOverrides);
  const cli = buildCli(runtime);
  return runParsedCli(cli, argv, runtime);
};

/** Build the configured `cac('ton')` CLI parser with all core commands. */
export const buildCli = (runtime: TonCommandRuntime): CAC => {
  const cli = cac('ton');
  cli.usage('<command> [...args]');
  setupHelpOverride(cli);
  registerCoreCommands(cli, runtime);
  return cli;
};

export { formatCliError, resolveCliResult };
