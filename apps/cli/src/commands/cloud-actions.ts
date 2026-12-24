import type { CloudSandbox } from '@ton618/core/protocol';
import { writeJson, writeLine } from '../cli/ai-output';
import type { TonCommandRuntime } from '../runtime';
import { formatSandboxWhere } from './cloud';

type Client = ReturnType<TonCommandRuntime['createClient']>;

/** `ton cloud wake|pause|restart` (TON-430): by the sandbox's person, an admin, or the captain of the crew that works in it. */
export const runSandboxAction = async (
  action: 'wake' | 'resume' | 'pause' | 'restart',
  id: string,
  client: Client,
  runtime: TonCommandRuntime,
  json: boolean
): Promise<number> => {
  let s: CloudSandbox;
  let done = 'is awake';
  if (action === 'pause') {
    s = await client.pauseCloudSandbox(id);
    done = 'is paused; the next message wakes it';
  } else if (action === 'restart') {
    s = await client.restartCloudSandbox(id);
    done = 'has restarted';
  } else {
    s = await client.resumeCloudSandbox(id);
  }
  if (json) writeJson(runtime, s);
  else writeLine(runtime, `Sandbox ${s.id || id} ${done}. ${formatSandboxWhere({ ...s, id: s.id || id })}`);
  return 0;
};
