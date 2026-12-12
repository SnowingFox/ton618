import * as p from '@clack/prompts';
import { isSteeredTurnResponse, type UpdateThreadInput } from '@ton618/core/api';
import { canPrompt, isJsonMode, shouldColorize } from '../../cli/ai-mode';
import { writeJson, writeLine } from '../../cli/ai-output';
import { optString } from '../../cli/args';
import { SilentError } from '../../errors';
import {
  resolveCaptainRef,
  resolveThreadId,
  type TonCommandRuntime,
} from '../../runtime';
import { formatStatus, shortId } from '../../ui/format';
import type { ThreadsControlOptions } from './types';

export const runThreadsSendCommand = async (
  rawId: string | undefined,
  messageParts: string[],
  options: ThreadsControlOptions,
  runtime: TonCommandRuntime
): Promise<number> => {
  const message =
    optString(options.message) || messageParts.join(' ').trim();
  if (!rawId || !message) {
    throw new SilentError(
      'Usage: ton threads send <threadId> <message> [options]'
    );
  }

  const client = runtime.createClient(options);
  const threadId = await resolveThreadId(client, rawId, runtime, options);

  const turn = await client.sendTurn(threadId, {
    message,
    harness: options.harness,
    modelKey: optString(options.model),
    routeId: optString(options.route),
    effort: options.effort,
    fastMode: options.fast,
    planMode: options.planMode,
    permissionMode: options.permission,
  });

  if (isJsonMode(options)) {
    writeJson(runtime, turn);
    return 0;
  }

  if (isSteeredTurnResponse(turn)) {
    writeLine(runtime, `Steered running turn ${turn.turnId} on thread ${shortId(threadId)}  status=${turn.status}`);
    return 0;
  }
  const colorize = shouldColorize(options, runtime);
  writeLine(
    runtime,
    `Sent turn ${turn.id} on thread ${shortId(threadId)}  status=${formatStatus(turn.status, colorize)}  harness=${turn.harness}`
  );
  return 0;
};

export const runThreadsSteerCommand = async (
  rawId: string | undefined,
  textParts: string[],
  options: ThreadsControlOptions,
  runtime: TonCommandRuntime
): Promise<number> => {
  const text = optString(options.message) || textParts.join(' ').trim();
  if (!rawId || !text) {
    throw new SilentError('Usage: ton threads steer <threadId> <text>');
  }

  const client = runtime.createClient(options);
  const threadId = await resolveThreadId(client, rawId, runtime, options);
  await client.steerTurn(threadId, text);

  if (isJsonMode(options)) {
    writeJson(runtime, { ok: true, threadId, action: 'steer', text });
    return 0;
  }

  writeLine(runtime, `Steered active turn on thread ${shortId(threadId)}.`);
  return 0;
};

export const runThreadsCancelCommand = async (
  rawId: string | undefined,
  options: ThreadsControlOptions,
  runtime: TonCommandRuntime
): Promise<number> => {
  if (!rawId) {
    throw new SilentError('Usage: ton threads cancel <threadId>');
  }

  const client = runtime.createClient(options);
  const threadId = await resolveThreadId(client, rawId, runtime, options);
  await client.cancelTurn(threadId);

  if (isJsonMode(options)) {
    writeJson(runtime, { ok: true, threadId, action: 'cancel' });
    return 0;
  }

  writeLine(runtime, `Cancelled active turn on thread ${shortId(threadId)}.`);
  return 0;
};

export const runThreadsCompactCommand = async (
  rawId: string | undefined,
  options: ThreadsControlOptions,
  runtime: TonCommandRuntime
): Promise<number> => {
  if (!rawId) {
    throw new SilentError('Usage: ton threads compact <threadId>');
  }

  const client = runtime.createClient(options);
  const threadId = await resolveThreadId(client, rawId, runtime, options);
  await client.compactThread(threadId);

  if (isJsonMode(options)) {
    writeJson(runtime, { ok: true, threadId, action: 'compact' });
    return 0;
  }

  writeLine(runtime, `Compacted thread ${shortId(threadId)}.`);
  return 0;
};

export const runThreadsUpdateCommand = async (
  rawId: string | undefined,
  options: ThreadsControlOptions,
  runtime: TonCommandRuntime
): Promise<number> => {
  if (!rawId) {
    throw new SilentError('Usage: ton threads update <threadId> [options]');
  }

  const client = runtime.createClient(options);
  const threadId = await resolveThreadId(client, rawId, runtime, options);

  const patch: UpdateThreadInput = {};
  if (options.title !== undefined) patch.title = options.title;
  if (options.harness !== undefined) patch.harness = options.harness;
  if (options.model !== undefined) patch.modelKey = options.model;
  if (options.route !== undefined) patch.routeId = options.route;
  if (options.effort !== undefined) patch.effort = options.effort;
  if (options.fast !== undefined) patch.fastMode = options.fast;
  if (options.planMode !== undefined) patch.planMode = options.planMode;
  if (options.permission !== undefined) patch.permissionMode = options.permission;
  if (options.pin !== undefined) patch.pinned = options.pin;
  if (options.archive !== undefined) patch.archived = options.archive;
  if (options.captain !== undefined) {
    patch.captainId =
      options.captain === ''
        ? ''
        : await resolveCaptainRef(client, options.captain, runtime, options);
  }

  if (Object.keys(patch).length === 0) {
    throw new SilentError(
      'No update fields specified (pass e.g. --title, --model, --effort, --permission, --pin, or --archive).'
    );
  }

  const updated = await client.updateThread(threadId, patch);

  if (isJsonMode(options)) {
    writeJson(runtime, updated);
    return 0;
  }

  writeLine(
    runtime,
    `Updated thread ${shortId(updated.id)}  title=${JSON.stringify(updated.title)}  status=${updated.status}`
  );
  return 0;
};

export const runThreadsDeleteCommand = async (
  rawId: string | undefined,
  options: ThreadsControlOptions,
  runtime: TonCommandRuntime
): Promise<number> => {
  if (!rawId) {
    throw new SilentError('Usage: ton threads delete <threadId> [--yes]');
  }

  const client = runtime.createClient(options);
  const threadId = await resolveThreadId(client, rawId, runtime, options);

  if (!options.yes) {
    if (!canPrompt(options, runtime)) {
      throw new SilentError(
        `Refusing to delete thread ${shortId(threadId)} in non-interactive mode without --yes.`
      );
    }
    const ok = await p.confirm({
      message: `Delete thread ${shortId(threadId)} permanently?`,
      initialValue: false,
    });
    if (p.isCancel(ok) || !ok) {
      throw new SilentError('Cancelled.');
    }
  }

  await client.deleteThread(threadId);

  if (isJsonMode(options)) {
    writeJson(runtime, { ok: true, threadId, action: 'delete' });
    return 0;
  }

  writeLine(runtime, `Deleted thread ${shortId(threadId)}.`);
  return 0;
};
