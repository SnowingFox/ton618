import type { CAC } from 'cac';
import type { TonCommandRuntime } from '../runtime';
import { registerAgentContextCommand } from './agent-context';
import { registerBotCommand } from './bot';
import { registerBrowserCommand } from './browser';
import { registerCaptainsCommand } from './captains';
import { registerConnectorsCommand } from './connectors';
import { registerFleetCommand } from './fleet';
import { registerHelpCommand } from './help';
import { registerJobsCommand } from './jobs';
import { registerTelemetryCommands } from './models';
import { registerNodesCommands } from './nodes';
import { registerProjectsCommand } from './projects';
import { registerStatusCommands } from './status';
import { registerTargetsCommand } from './targets';
import { registerTasksCommand } from './tasks';
import { registerThreadsCommand } from './threads';
import { registerUpdateCommand } from './update';
import { registerWorktreeCommand } from './worktree';

/** Register all top-level `ton` CLI commands on the cac instance. */
export const registerCoreCommands = (
  cli: CAC,
  runtime: TonCommandRuntime
): void => {
  registerHelpCommand(cli, runtime);
  registerStatusCommands(cli, runtime);
  registerUpdateCommand(cli, runtime);
  registerFleetCommand(cli, runtime);
  registerThreadsCommand(cli, runtime);
  registerWorktreeCommand(cli, runtime);
  registerCaptainsCommand(cli, runtime);
  registerBotCommand(cli, runtime);
  registerTasksCommand(cli, runtime);
  registerJobsCommand(cli, runtime);
  registerTargetsCommand(cli, runtime);
  registerProjectsCommand(cli, runtime);
  registerNodesCommands(cli, runtime);
  registerTelemetryCommands(cli, runtime);
  registerConnectorsCommand(cli, runtime);
  registerAgentContextCommand(cli, runtime);
  registerBrowserCommand(cli, runtime);
};
