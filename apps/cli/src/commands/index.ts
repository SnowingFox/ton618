import type { CAC } from 'cac';
import type { TonCommandRuntime } from '../runtime';
import { registerAdminCommand } from './admin';
import { registerApiKeysCommands } from './api-keys';
import { registerBillingCommand } from './billing';
import { registerCaptainsCommand } from './captains';
import { registerDevicesCommand } from './devices';
import { registerEnvCommand } from './env';
import { registerAgentContextCommand } from './agent-context';
import { registerAutomationsCommands } from './automations';
import { registerBotCommand } from './bot';
import { registerBrowserCommand } from './browser';
import { registerConnectorsCommand } from './connectors';
import { registerFleetCommand } from './fleet';
import { registerFlowsCommand } from './flows';
import { registerOutcomesCommand } from './outcomes';
import { registerGitHubCommands } from './github';
import { registerGrantsCommands } from './grants';
import { registerHelpCommand } from './help';
import { registerIssuesCommand } from './issues';
import { registerJobsCommand } from './jobs';
import { registerLoginCommands } from './login';
import { registerTelemetryCommands } from './models';
import { registerNodesCommands } from './nodes';
import { registerPRsCommand } from './prs';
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
  registerLoginCommands(cli, runtime);
  registerStatusCommands(cli, runtime);
  registerUpdateCommand(cli, runtime);
  registerFleetCommand(cli, runtime);
  registerThreadsCommand(cli, runtime);
  registerWorktreeCommand(cli, runtime);
  registerIssuesCommand(cli, runtime);
  registerFlowsCommand(cli, runtime);
  registerAutomationsCommands(cli, runtime);
  registerOutcomesCommand(cli, runtime);
  registerPRsCommand(cli, runtime);
  registerCaptainsCommand(cli, runtime);
  registerBotCommand(cli, runtime);
  registerTasksCommand(cli, runtime);
  registerJobsCommand(cli, runtime);
  registerTargetsCommand(cli, runtime);
  registerProjectsCommand(cli, runtime);
  registerNodesCommands(cli, runtime);
  registerTelemetryCommands(cli, runtime);
  registerDevicesCommand(cli, runtime);
  registerEnvCommand(cli, runtime);
  registerBillingCommand(cli, runtime);
  registerApiKeysCommands(cli, runtime);
  registerGrantsCommands(cli, runtime);
  registerGitHubCommands(cli, runtime);
  registerAdminCommand(cli, runtime);
  registerConnectorsCommand(cli, runtime);
  registerAgentContextCommand(cli, runtime);
  registerBrowserCommand(cli, runtime);
};
