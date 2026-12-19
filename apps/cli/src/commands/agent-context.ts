import type { RelatedThreads } from '@galaxia/core/protocol';
import type { CAC } from 'cac';
import { buildAgentContext } from '../cli/agent-context';
import { writeJson } from '../cli/ai-output';
import {
  resolveCurrentThreadId,
  type GlobalCliOptions,
  type GalaxiaCommandRuntime,
} from '../runtime';

/** How long `galaxia agent-context` waits for the related-threads lookup before leaving it out. */
const RELATED_TIMEOUT_MS = 3000;
const RELATED_LIMIT = 8;

type AgentContextOptions = GlobalCliOptions & { offline?: boolean };

/** The calling thread's related threads, or undefined outside a thread, offline, or on any error. */
const loadRelated = async (
  options: AgentContextOptions,
  runtime: GalaxiaCommandRuntime
): Promise<RelatedThreads | undefined> => {
  const threadId = resolveCurrentThreadId(runtime);
  if (!threadId || options.offline === true) return undefined;
  try {
    return await runtime
      .createClient(options)
      .getRelatedThreads(threadId, { limit: RELATED_LIMIT }, AbortSignal.timeout(RELATED_TIMEOUT_MS));
  } catch {
    return undefined;
  }
};

/**
 * Register `galaxia agent-context`: the full command schema as JSON. It reads the cac
 * registry at run time, so commands registered after this one are included. Inside a bot
 * it adds a one-line `setup` summary from $GALAXIA_BOT_ID / $GALAXIA_PROJECT_ID. Inside a
 * thread ($GALAXIA_THREAD_ID) it adds the related threads (one API call, skipped on error or
 * with --offline); otherwise it is offline.
 */
export const registerAgentContextCommand = (
  cli: CAC,
  runtime: GalaxiaCommandRuntime
) => {
  cli
    .command(
      'agent-context',
      'Print every command, alias, flag, subcommand and description as JSON (for agents); inside a thread, also its related threads'
    )
    .option('--offline', 'Skip the related-threads lookup inside a thread')
    .action(async (options: AgentContextOptions) => {
      const related = await loadRelated(options, runtime);
      writeJson(runtime, buildAgentContext(cli, runtime.env, related));
      return 0;
    });
};
