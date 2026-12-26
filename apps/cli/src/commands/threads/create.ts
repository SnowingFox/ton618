import type { CreateThreadInput } from '@ton618/core/api';
import { firstMessageStored } from '@ton618/core/protocol';
import { isJsonMode, shouldColorize } from '../../cli/ai-mode';
import { writeJson, writeLine } from '../../cli/ai-output';
import { optString } from '../../cli/args';
import { resolveIssueUuid, resolveMachineId } from '../../cli/resolve';
import { SilentError } from '../../errors';
import {
  resolveCaptainRef,
  resolveProjectId,
  resolveTargetId,
  targetPlace,
  type TonCommandRuntime,
} from '../../runtime';
import { runningText } from '../../ui/cloud';
import { formatStatus, shortId } from '../../ui/format';
import { readShares } from './shares';
import type { ThreadsCreateOptions } from './types';

/**
 * An id/name flag value, or undefined when absent or empty. cac turns an empty value
 * (`--project ""`, e.g. an unset `$TON618_PROJECT_ID`) into the number 0, which no
 * project, target, machine or issue is: treat it as absent so the server applies its
 * defaults (for `--crew`, the issue's project, else the bot's) instead of looking up "0".
 */
const optRef = (value: unknown): string | undefined =>
  value === 0 ? undefined : optString(value);

export const runThreadsCreateCommand = async (
  positionalMessage: string | undefined,
  options: ThreadsCreateOptions,
  runtime: TonCommandRuntime
): Promise<number> => {
  const client = runtime.createClient(options);

  let captainId: string | undefined;
  if (options.captain) {
    captainId = await resolveCaptainRef(
      client,
      optString(options.captain),
      runtime,
      options
    );
  } else if (options.crew) {
    const active = runtime.resolveCaptainId(options);
    if (!active) {
      throw new SilentError(
        '--crew requires --captain <botId> or $TON618_BOT_ID / $TON618_CAPTAIN_ID to be set.'
      );
    }
    captainId = await resolveCaptainRef(client, undefined, runtime, options);
  }

  const targetRaw = optRef(options.target);
  const targetId = targetRaw
    ? await resolveTargetId(client, targetRaw)
    : undefined;

  const machineRaw = optRef(options.machine);
  const machineId = machineRaw
    ? await resolveMachineId(client, machineRaw)
    : undefined;

  const projectRaw = optRef(options.project);
  const runsOn = machineId ? { machineId } : targetId ? targetPlace(targetId) : undefined;
  const projectId = projectRaw
    ? await resolveProjectId(client, projectRaw, runsOn)
    : undefined;

  const issueRaw = optRef(options.issue);
  const issueId = issueRaw
    ? await resolveIssueUuid(client, issueRaw)
    : undefined;

  const outcomeRef = (raw: string | undefined) => (raw ? (/^\d+$/.test(raw) ? `OC-${raw}` : raw) : undefined);
  const flowRaw = optRef(options.flow);
  const flowRef = flowRaw ? (/^\d+$/.test(flowRaw) ? `FL-${flowRaw}` : flowRaw) : undefined;
  const initialMessage = options.message?.trim() || positionalMessage?.trim();

  const sandbox = optRef(options.sandbox);
  if (sandbox && !captainId) {
    throw new SilentError('--sandbox is for crew: add --crew.');
  }

  const payload: CreateThreadInput = {
    title: options.title?.trim() || undefined,
    projectId,
    targetId,
    machineId,
    cwd: options.cwd?.trim() || undefined,
    branch: optString(options.branch),
    baseBranch: optString(options.base),
    createWorktree: options.worktree ? true : undefined,
    sandbox: sandbox && /^\d+$/.test(sandbox) ? `TH-${sandbox}` : sandbox,
    issueId,
    flowId: flowRef,
    flowStep: flowRef ? optString(options.step)?.toLowerCase() : undefined,
    outcomeId: outcomeRef(optRef(options.outcome)),
    harness: options.harness,
    modelKey: options.model?.trim() || undefined,
    routeId: options.route?.trim() || undefined,
    effort: options.effort,
    fastMode: options.fast ? true : undefined,
    planMode: options.planMode ? true : undefined,
    permissionMode: options.permission,
    captainId,
    initialMessage: initialMessage || undefined,
    ...(await readShares(client, options, runtime)),
  };

  const created = await client.createThread(payload);

  if (isJsonMode(options)) {
    writeJson(runtime, created);
    return 0;
  }

  const colorize = shouldColorize(options, runtime);
  const parts = [`Created thread ${created.id} (${shortId(created.id)})`];
  if (created.code) {
    parts.push(`code=${created.code}`);
  }
  parts.push(
    `title=${JSON.stringify(created.title || 'New Thread')}`,
    `status=${formatStatus(created.status, colorize)}`,
    `harness=${created.harness}`
  );
  if (created.captainId) {
    parts.push(`bot=${shortId(created.captainId)}`);
  }
  writeLine(runtime, parts.join('  '));
  const place = created.crewSandbox;
  if (place) {
    writeLine(runtime, place.shared ? `Shares the sandbox of ${place.with || 'another crew'}.` : `Gets a sandbox of its own: ${place.why}.`);
  }
  const running = created.ownRunning;
  if (running) {
    const full = running.running >= running.allowed;
    writeLine(
      runtime,
      `Before this one: ${runningText(running)}.${full ? ' It starts when one of them is idle or done. Share a sandbox (--sandbox share) or wait instead of starting more.' : ''}`
    );
  }
  if (initialMessage && !firstMessageStored(created)) {
    writeLine(runtime, `This server didn't confirm that it has the first message. Look before you send it again: ton threads show ${created.code || created.id}`);
  }
  if (created.firstMessage?.waits) writeLine(runtime, `Its first message waits: ${created.firstMessage.waits}.`);
  return 0;
};
