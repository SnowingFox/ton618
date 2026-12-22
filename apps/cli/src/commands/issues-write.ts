import type { Ton618ApiClient } from '@ton618/core/api';
import type { CreateIssueInput, Issue, UpdateIssueInput } from '@ton618/core/protocol';
import { isJsonMode } from '../cli/ai-mode';
import { writeJson, writeLine } from '../cli/ai-output';
import { optList, optString } from '../cli/args';
import { resolveIssueRef, resolveIssueUuid } from '../cli/resolve';
import { SilentError } from '../errors';
import {
  resolveCaptainRef,
  resolveProjectId,
  resolveThreadRef,
  type TonCommandRuntime,
} from '../runtime';
import { parseDue } from './issue-format';
import {
  NONE_VALUES,
  parseIssuePriority,
  parseIssueStatus,
  type IssuesCommandOptions,
} from './issues-options';
import { formatIssueWriteLine } from './issues-render';

/** A bare needs_you status asks the owner nothing: point to `ton issues ask` (TON-361). */
const warnNeedsYouWithoutAsk = (runtime: TonCommandRuntime, status: string | undefined, issue: Issue): void => {
  if (status !== 'needs_you' || (issue.activeAsk && !issue.activeAsk.legacy)) return;
  runtime.stderr(
    `Warning: ${issue.code} is needs_you without a question. Ask it: ton issues ask ${issue.code} --question "..." [--option "..."]...\n`
  );
};

export const runIssuesStatusCommand = async (
  client: Ton618ApiClient,
  rest: string[],
  options: IssuesCommandOptions,
  runtime: TonCommandRuntime,
  colorize: boolean
): Promise<number> => {
  const rawRef = optString(rest[0]);
  const rawStatus = optString(rest[1]) ?? optString(options.status);
  if (!rawRef || !rawStatus) {
    throw new SilentError(
      'Usage: ton issues status <code|id> <needs_you|todo|in_progress|in_review|done|cancelled>'
    );
  }
  const status = parseIssueStatus(rawStatus);
  const ref = await resolveIssueRef(client, rawRef);
  const updated = await client.updateIssue(ref, { status });
  warnNeedsYouWithoutAsk(runtime, status, updated);
  if (isJsonMode(options)) {
    writeJson(runtime, updated);
    return 0;
  }
  writeLine(runtime, formatIssueWriteLine('Updated', updated, colorize));
  return 0;
};

export const runIssuesAssignCommand = async (
  client: Ton618ApiClient,
  rest: string[],
  options: IssuesCommandOptions,
  runtime: TonCommandRuntime,
  colorize: boolean
): Promise<number> => {
  const rawRef = optString(rest[0]);
  const rawThread = optString(rest[1]) ?? optString(options.thread) ?? optString(options.assign);
  if (!rawRef || !rawThread) {
    throw new SilentError('Usage: ton issues assign <code|id> <TH-n|threadId|me|none>');
  }
  const ref = await resolveIssueRef(client, rawRef);
  const assignedThreadId = NONE_VALUES.has(rawThread.toLowerCase())
    ? null
    : await resolveThreadRef(client, rawThread, runtime, options);
  const patch: UpdateIssueInput = { assignedThreadId };
  if (options.status !== undefined) patch.status = parseIssueStatus(options.status);
  const updated = await client.updateIssue(ref, patch);
  warnNeedsYouWithoutAsk(runtime, patch.status, updated);
  if (isJsonMode(options)) {
    writeJson(runtime, updated);
    return 0;
  }
  writeLine(
    runtime,
    formatIssueWriteLine(assignedThreadId === null ? 'Unassigned' : 'Assigned', updated, colorize)
  );
  return 0;
};

export const runIssuesCreateCommand = async (
  client: Ton618ApiClient,
  rest: string[],
  options: IssuesCommandOptions,
  runtime: TonCommandRuntime,
  colorize: boolean
): Promise<number> => {
  const title =
    optString(options.title) ??
    (rest.length > 0 ? rest.join(' ').trim() : undefined);
  if (!title) {
    throw new SilentError(
      'Usage: ton issues create --title "..." [--project <id>] [--captain <id|me>] [--description "..."] [--status <s>] [--priority urgent|high|normal|low] [--parent <code|id>] [--assign <threadId|me>] [--due YYYY-MM-DD] [--labels a,b]'
    );
  }

  const status = parseIssueStatus(options.status);
  const priority = parseIssuePriority(options.priority);
  const dueAt = parseDue(options.due) ?? undefined;

  const explicitProject = optString(options.project);
  const projectId = explicitProject
    ? await resolveProjectId(client, explicitProject)
    : runtime.env.TON618_PROJECT_ID?.trim() || undefined;

  const explicitCaptain = optString(options.captain);
  const captainId = explicitCaptain
    ? await resolveCaptainRef(client, explicitCaptain, runtime, options)
    : runtime.env.TON618_BOT_ID?.trim() ||
      runtime.env.TON618_CAPTAIN_ID?.trim() ||
      runtime.resolveCaptainId(options);

  const parentRaw = optString(options.parent);
  const parentIssueId = parentRaw
    ? await resolveIssueUuid(client, parentRaw)
    : undefined;

  const assignRaw = optString(options.assign);
  const assignedThreadId = assignRaw
    ? await resolveThreadRef(client, assignRaw, runtime, options)
    : undefined;

  const labels =
    options.labels !== undefined ? optList(options.labels) : undefined;

  const input: CreateIssueInput = {
    title,
    projectId,
    captainId,
    description: optString(options.description),
    status,
    priority,
    parentIssueId,
    assignedThreadId,
    labels: labels && labels.length > 0 ? labels : undefined,
    dueAt,
  };

  const created = await client.createIssue(input);
  warnNeedsYouWithoutAsk(runtime, status, created);
  if (isJsonMode(options)) {
    writeJson(runtime, created);
    return 0;
  }
  writeLine(runtime, formatIssueWriteLine('Created', created, colorize));
  return 0;
};

export const runIssuesUpdateCommand = async (
  client: Ton618ApiClient,
  rest: string[],
  options: IssuesCommandOptions,
  runtime: TonCommandRuntime,
  colorize: boolean
): Promise<number> => {
  const rawRef = optString(rest[0]);
  if (!rawRef) {
    throw new SilentError(
      'Usage: ton issues update <code|id> [--title "..."] [--description "..."] [--status needs_you|todo|in_progress|in_review|done|cancelled] [--priority urgent|high|normal|low] [--parent <code|id|none>] [--assign <threadId|me|none>] [--due <YYYY-MM-DD|none>] [--labels a,b]'
    );
  }
  const ref = await resolveIssueRef(client, rawRef);
  const patch: UpdateIssueInput = {};

  if (options.title !== undefined) {
    const title = optString(options.title);
    if (!title) {
      throw new SilentError('--title cannot be empty.');
    }
    patch.title = title;
  }
  if (options.description !== undefined) {
    patch.description = String(options.description);
  }
  if (options.status !== undefined) {
    patch.status = parseIssueStatus(options.status);
  }
  if (options.priority !== undefined) {
    patch.priority = parseIssuePriority(options.priority);
  }
  if (options.parent !== undefined) {
    const rawParent = String(options.parent).trim();
    patch.parentIssueId =
      rawParent === '' || rawParent.toLowerCase() === 'none'
        ? null
        : await resolveIssueUuid(client, rawParent);
  }
  if (options.assign !== undefined) {
    const rawAssign = String(options.assign).trim();
    patch.assignedThreadId =
      rawAssign === '' || rawAssign.toLowerCase() === 'none'
        ? null
        : await resolveThreadRef(client, rawAssign, runtime, options);
  }
  if (options.captain !== undefined) {
    const rawCaptain = String(options.captain).trim();
    patch.captainId =
      rawCaptain === '' || rawCaptain.toLowerCase() === 'none'
        ? null
        : await resolveCaptainRef(client, rawCaptain, runtime, options);
  }
  if (options.due !== undefined) {
    patch.dueAt = parseDue(options.due) ?? null;
  }
  if (options.labels !== undefined) {
    const rawLabels = Array.isArray(options.labels)
      ? options.labels.join(',')
      : String(options.labels);
    patch.labels =
      rawLabels.trim() === '' || rawLabels.trim().toLowerCase() === 'none'
        ? []
        : optList(options.labels);
  }

  if (Object.keys(patch).length === 0) {
    throw new SilentError(
      'No update fields specified (pass e.g. --title, --description, --status, --priority, --parent, --assign, --due, or --labels).'
    );
  }

  const updated = await client.updateIssue(ref, patch);
  warnNeedsYouWithoutAsk(runtime, patch.status, updated);
  if (isJsonMode(options)) {
    writeJson(runtime, updated);
    return 0;
  }
  writeLine(runtime, formatIssueWriteLine('Updated', updated, colorize));
  return 0;
};

export const runIssuesDeleteCommand = async (
  client: Ton618ApiClient,
  rest: string[],
  options: IssuesCommandOptions,
  runtime: TonCommandRuntime
): Promise<number> => {
  const rawRef = optString(rest[0]);
  if (!rawRef) {
    throw new SilentError('Usage: ton issues delete <code|id>');
  }
  const ref = await resolveIssueRef(client, rawRef);
  await client.deleteIssue(ref);
  if (isJsonMode(options)) {
    writeJson(runtime, { ok: true, issue: ref, action: 'delete' });
    return 0;
  }
  writeLine(runtime, `Deleted issue ${ref}.`);
  return 0;
};
