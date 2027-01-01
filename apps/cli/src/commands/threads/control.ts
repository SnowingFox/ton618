import * as p from '@clack/prompts';
import { disksInUse, isQueuedSendResponse, isSteeredTurnResponse, type UpdateThreadInput } from '@ton618/core/api';
import { canPrompt, isJsonMode, shouldColorize } from '../../cli/ai-mode';
import { writeJson, writeLine } from '../../cli/ai-output';
import { SilentError } from '../../errors';
import {
  resolveCaptainRef,
  resolveCurrentThreadId,
  resolveThreadId,
  type TonCommandRuntime,
} from '../../runtime';
import { formatStatus, shortId } from '../../ui/format';
import { deleteSavingSharedWork } from '../save-shared-sandbox';
import { hasShares, readShares } from './shares';
import type { ThreadsControlOptions } from './types';
import { notDelivered } from '../undelivered-messages';

/** An operator holds new turns (TON-386): the message is stored, so nobody has to send it again. */
const HELD_NOTE = 'Updates are being installed. The message is saved and will run afterwards.';

export const runThreadsSendCommand = async (
  rawId: string | undefined,
  messageParts: string[],
  options: ThreadsControlOptions,
  runtime: TonCommandRuntime
): Promise<number> => {
  const message =
    options.message?.trim() || messageParts.join(' ').trim();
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
    modelKey: options.model?.trim() || undefined,
    routeId: options.route?.trim() || undefined,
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
  if (isQueuedSendResponse(turn)) {
    if (turn.queued.held) {
      writeLine(runtime, `${HELD_NOTE}  id=${turn.queued.id}`);
      return 0;
    }
    writeLine(runtime, `Queued on thread ${shortId(threadId)}: it runs when the running turn ends  id=${turn.queued.id}`);
    return 0;
  }
  const colorize = shouldColorize(options, runtime);
  writeLine(
    runtime,
    `Sent turn ${turn.id} on thread ${shortId(threadId)}  status=${formatStatus(turn.status, colorize)}  harness=${turn.harness}`
  );
  return 0;
};

/**
 * `ton threads tell <id> <message>`: message another thread as the calling agent thread. The
 * recipient sees it as from this thread (not the owner). An issue dispatch gets its own turn.
 */
export const runThreadsTellCommand = async (
  rawId: string | undefined,
  messageParts: string[],
  options: ThreadsControlOptions,
  runtime: TonCommandRuntime
): Promise<number> => {
  const message = options.message?.trim() || messageParts.join(' ').trim();
  if (!rawId || (!message && !hasShares(options))) {
    throw new SilentError('Usage: ton threads tell <threadId> <message> [--issue <code|id>] [--attach <file>] [--drive <path>] [--quote <ref>]');
  }
  const noReply = options.reply === false;
  const issue = String(options.issue ?? '').trim();
  if (options.issue !== undefined && (!issue || Array.isArray(options.issue) || noReply || options.done)) {
    throw new SilentError('Pass one assigned --issue <code|id> without --no-reply or --done.');
  }
  if (noReply && (options.done || options.now)) {
    throw new SilentError('--no-reply is for messages that need no action, so it goes with neither --done nor --now.');
  }
  if (noReply && hasShares(options)) {
    throw new SilentError('--no-reply carries text only. Send files and quotes without it.');
  }
  const selfId = resolveCurrentThreadId(runtime);
  if (!selfId) {
    throw new SilentError(
      'ton threads tell only works inside a ton618 thread ($TON618_THREAD_ID is unset). To message a thread as the owner, use `ton threads send <threadId> <message>`.'
    );
  }

  const client = runtime.createClient(options);
  const threadId = await resolveThreadId(client, rawId, runtime, options);
  const canonicalSelfId = await resolveThreadId(client, selfId, runtime, options);
  if (threadId === canonicalSelfId) {
    throw new SilentError('Cannot tell your own thread; pass another thread id.');
  }
  const shares = await readShares(client, options, runtime);
  if (issue) {
    // This reference names the job. Ordinary issue mentions are just context.
    (shares.attachments ??= []).push({ id: 'dispatch-issue', kind: 'issue', name: issue, ref: issue });
  }
  const res = await client.tellThread(threadId, {
    message,
    ...(options.done ? { done: true } : {}),
    ...(noReply ? { noReply: true } : {}),
    ...(options.now ? { now: true } : {}),
    ...shares,
  });

  if (isJsonMode(options)) {
    writeJson(runtime, res);
    return 0;
  }
  if (isSteeredTurnResponse(res)) {
    writeLine(
      runtime,
      `Told thread ${shortId(threadId)} (steered running turn ${res.turnId}, status=${res.status}).`
    );
    return 0;
  }
  if (isQueuedSendResponse(res)) {
    if (res.queued.held) {
      writeLine(runtime, `Told thread ${shortId(threadId)}: ${HELD_NOTE}`);
      return 0;
    }
    if (res.queued.waits) {
      const when = res.queued.waits === 'window' ? 'it gets this within two minutes, together with what else comes in' : 'it reads this with its next turn';
      writeLine(runtime, `Told thread ${shortId(threadId)}: saved, ${when}.`);
      return 0;
    }
    writeLine(runtime, `Told thread ${shortId(threadId)}: queued until the running turn ends.`);
    return 0;
  }
  const colorize = shouldColorize(options, runtime);
  writeLine(
    runtime,
    `Told thread ${shortId(threadId)}: started turn ${res.id}  status=${formatStatus(res.status, colorize)}`
  );
  return 0;
};

export const runThreadsSteerCommand = async (
  rawId: string | undefined,
  textParts: string[],
  options: ThreadsControlOptions,
  runtime: TonCommandRuntime
): Promise<number> => {
  const text = options.message?.trim() || textParts.join(' ').trim();
  if (!rawId || !text) {
    throw new SilentError('Usage: ton threads steer <threadId> <text>');
  }

  const client = runtime.createClient(options);
  const threadId = await resolveThreadId(client, rawId, runtime, options);
  const res = await client.steerTurn(threadId, text);
  const queued = isQueuedSendResponse(res) ? res.queued : undefined;

  if (isJsonMode(options)) {
    writeJson(runtime, { ok: true, threadId, action: 'steer', text, ...(queued ? { queued } : {}) });
    return 0;
  }
  if (queued) {
    writeLine(runtime, `Queued on thread ${shortId(threadId)}: the running turn takes no messages, it runs next  id=${queued.id}`);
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
    `Updated thread ${shortId(updated.id)}  title=${JSON.stringify(updated.title)}  status=${updated.status}${notDelivered(updated)}`
  );
  return 0;
};

/**
 * Deletes a thread. While its cloud sandboxes have work, the server refuses and says which disks they are. The decision,
 * from the prompt or from --delete-sandbox, goes back for exactly these, so work that comes later is never part of it.
 */
const deleteWithSandboxes = async (
  client: ReturnType<TonCommandRuntime['createClient']>,
  threadId: string,
  options: ThreadsControlOptions,
  runtime: TonCommandRuntime
): Promise<void> => {
  let disks: ReturnType<typeof disksInUse> = null;
  for (let tries = 0; ; tries += 1) {
    try {
      const confirmed = disks ? { disks } : {};
      await deleteSavingSharedWork(async (save) => { await client.deleteThread(threadId, save ? { ...confirmed, save } : disks ? confirmed : undefined); }, options, runtime);
      return;
    } catch (error) {
      const used = disksInUse(error);
      if (!used) throw error;
      const many = used.length > 1;
      const loss = many
        ? `${used.length} cloud sandboxes are deleted too, with all work in them that is not pushed.`
        : 'Its cloud sandbox is deleted too, with all work in it that is not pushed.';
      if (tries > 2) throw new SilentError(`${loss} It is in use right now, and nothing was deleted. Try again when it is idle.`);
      disks = used;
      if (options.deleteSandbox && tries === 0) continue;
      const again = tries > 0 ? 'Something ran in it since. ' : '';
      if (!canPrompt(options, runtime)) {
        throw new SilentError(
          `${again}${loss} Nothing was deleted yet. ${again ? 'Run the command again to delete it as it is now.' : `Add --delete-sandbox to delete ${many ? 'them all' : 'both'}.`}`
        );
      }
      if (!(await runtime.confirm(`${again}${loss} Delete ${many ? 'all' : 'both'}?`))) throw new SilentError('Cancelled.');
    }
  }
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

  await deleteWithSandboxes(client, threadId, options, runtime);

  if (isJsonMode(options)) {
    writeJson(runtime, { ok: true, threadId, action: 'delete' });
    return 0;
  }

  writeLine(runtime, `Deleted thread ${shortId(threadId)}.`);
  return 0;
};
