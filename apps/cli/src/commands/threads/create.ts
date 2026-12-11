import type { CreateThreadInput } from '@ton618/core/api';
import { isJsonMode, shouldColorize } from '../../cli/ai-mode';
import { writeJson, writeLine } from '../../cli/ai-output';
import { optString } from '../../cli/args';
import { resolveIssueUuid } from '../../cli/resolve';
import { SilentError } from '../../errors';
import {
  resolveCaptainRef,
  resolveProjectId,
  resolveTargetId,
  type TonCommandRuntime,
} from '../../runtime';
import { formatStatus, shortId } from '../../ui/format';
import type { ThreadsCreateOptions } from './types';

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
    captainId = active;
  }

  const projectRaw = optString(options.project);
  const projectId = projectRaw
    ? await resolveProjectId(client, projectRaw)
    : undefined;

  const targetRaw = optString(options.target);
  const targetId = targetRaw
    ? await resolveTargetId(client, targetRaw)
    : undefined;

  if (options.machine !== undefined) {
    throw new SilentError(
      '--machine is no longer supported: every cloud thread gets its own sandbox. Use --cloud [--size <id>].'
    );
  }
  const cloud = options.cloud === true;
  if (cloud && targetId) {
    throw new SilentError('--cloud runs the thread on its own sandbox; drop --target.');
  }

  const issueRaw = optString(options.issue);
  const issueId = issueRaw
    ? await resolveIssueUuid(client, issueRaw)
    : undefined;

  const initialMessage = options.message?.trim() || positionalMessage?.trim();

  const payload: CreateThreadInput = {
    title: options.title?.trim() || undefined,
    projectId,
    targetId,
    runOn: cloud ? 'cloud' : undefined,
    machineSize: cloud ? optString(options.size) : undefined,
    cwd: options.cwd?.trim() || undefined,
    branch: optString(options.branch),
    baseBranch: optString(options.base),
    createWorktree: options.worktree ? true : undefined,
    issueId,
    harness: options.harness,
    modelKey: options.model?.trim() || undefined,
    routeId: options.route?.trim() || undefined,
    effort: options.effort,
    fastMode: options.fast ? true : undefined,
    planMode: options.planMode ? true : undefined,
    permissionMode: options.permission,
    captainId,
    initialMessage: initialMessage || undefined,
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
  return 0;
};
