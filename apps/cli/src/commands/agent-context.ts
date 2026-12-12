import type { CAC } from 'cac';
import { buildAgentContext } from '../cli/agent-context';
import { writeJson } from '../cli/ai-output';
import type { TonCommandRuntime } from '../runtime';

/**
 * Register `ton agent-context`: the full command schema as JSON. It reads the cac
 * registry at run time, so commands registered after this one are included. Inside a bot
 * it adds a one-line `setup` summary from $TON618_BOT_ID / $TON618_PROJECT_ID. Offline.
 */
export const registerAgentContextCommand = (
  cli: CAC,
  runtime: TonCommandRuntime
) => {
  cli
    .command(
      'agent-context',
      'Print every command, alias, flag, subcommand and description as JSON (for agents)'
    )
    .action(() => {
      writeJson(runtime, buildAgentContext(cli, runtime.env));
      return 0;
    });
};
