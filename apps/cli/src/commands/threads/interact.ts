import type {
  ApprovalDecision,
  PlanDecision,
  QuestionAnswers,
} from '@galaxia/core/protocol';
import { isJsonMode } from '../../cli/ai-mode';
import { writeJson, writeLine } from '../../cli/ai-output';
import { SilentError } from '../../errors';
import { resolveThreadId, type GalaxiaCommandRuntime } from '../../runtime';
import { shortId } from '../../ui/format';
import type { ThreadsInteractOptions } from './types';

const VALID_APPROVAL_DECISIONS = new Set<ApprovalDecision>([
  'approve',
  'approve_for_session',
  'deny',
]);

const VALID_PLAN_DECISIONS = new Set<PlanDecision>([
  'approve',
  'request_changes',
  'edit_and_approve',
]);

export const runThreadsApproveCommand = async (
  rawThreadId: string | undefined,
  approvalId: string | undefined,
  decision: string | undefined,
  options: ThreadsInteractOptions,
  runtime: GalaxiaCommandRuntime
): Promise<number> => {
  if (!rawThreadId || !approvalId || !decision) {
    throw new SilentError(
      'Usage: galaxia threads approve <threadId> <approvalId> <approve|approve_for_session|deny>'
    );
  }
  if (!VALID_APPROVAL_DECISIONS.has(decision as ApprovalDecision)) {
    throw new SilentError(
      `Invalid approval decision "${decision}". Expected: approve, approve_for_session, or deny.`
    );
  }

  const client = runtime.createClient(options);
  const threadId = await resolveThreadId(client, rawThreadId, runtime, options);
  await client.decideApproval(
    threadId,
    approvalId,
    decision as ApprovalDecision
  );

  if (isJsonMode(options)) {
    writeJson(runtime, { ok: true, threadId, approvalId, decision });
    return 0;
  }

  writeLine(
    runtime,
    `Resolved approval ${approvalId} on thread ${shortId(threadId)} with "${decision}".`
  );
  return 0;
};

export const parseAnswerPairs = (
  raw: string | string[] | undefined
): QuestionAnswers => {
  const answers: QuestionAnswers = {};
  if (!raw) return answers;
  const list = Array.isArray(raw) ? raw : [raw];
  for (const item of list) {
    const eqIdx = item.indexOf('=');
    if (eqIdx <= 0) {
      throw new SilentError(
        `Invalid --answer "${item}". Expected format: <questionItemId>=<value>.`
      );
    }
    const key = item.slice(0, eqIdx).trim();
    const val = item.slice(eqIdx + 1).trim();
    const existing = answers[key];
    if (existing === undefined) {
      answers[key] = val;
    } else if (Array.isArray(existing)) {
      existing.push(val);
    } else {
      answers[key] = [existing, val];
    }
  }
  return answers;
};

export const runThreadsAnswerCommand = async (
  rawThreadId: string | undefined,
  questionId: string | undefined,
  options: ThreadsInteractOptions,
  runtime: GalaxiaCommandRuntime
): Promise<number> => {
  if (!rawThreadId || !questionId) {
    throw new SilentError(
      'Usage: galaxia threads answer <threadId> <questionId> (--answer <k=v> | --answers-json <json> | --skip)'
    );
  }

  let answers: QuestionAnswers | undefined;
  if (!options.skip) {
    if (options.answersJson) {
      try {
        answers = JSON.parse(options.answersJson) as QuestionAnswers;
      } catch (err) {
        throw new SilentError(
          `Invalid --answers-json: ${err instanceof Error ? err.message : String(err)}`
        );
      }
    } else if (options.answer) {
      answers = parseAnswerPairs(options.answer);
    } else {
      throw new SilentError(
        'Provide --answer <id>=<value>, --answers-json <json>, or --skip.'
      );
    }
  }

  const client = runtime.createClient(options);
  const threadId = await resolveThreadId(client, rawThreadId, runtime, options);
  await client.answerQuestion(threadId, questionId, {
    answers,
    skipped: options.skip ? true : undefined,
  });

  if (isJsonMode(options)) {
    writeJson(runtime, {
      ok: true,
      threadId,
      questionId,
      skipped: Boolean(options.skip),
      answers,
    });
    return 0;
  }

  writeLine(
    runtime,
    options.skip
      ? `Skipped question ${questionId} on thread ${shortId(threadId)}.`
      : `Answered question ${questionId} on thread ${shortId(threadId)}.`
  );
  return 0;
};

export const runThreadsPlanCommand = async (
  rawThreadId: string | undefined,
  planId: string | undefined,
  decision: string | undefined,
  options: ThreadsInteractOptions,
  runtime: GalaxiaCommandRuntime
): Promise<number> => {
  if (!rawThreadId || !planId || !decision) {
    throw new SilentError(
      'Usage: galaxia threads plan <threadId> <planId> <approve|request_changes|edit_and_approve> [--feedback <text>]'
    );
  }
  if (!VALID_PLAN_DECISIONS.has(decision as PlanDecision)) {
    throw new SilentError(
      `Invalid plan decision "${decision}". Expected: approve, request_changes, or edit_and_approve.`
    );
  }

  const client = runtime.createClient(options);
  const threadId = await resolveThreadId(client, rawThreadId, runtime, options);
  await client.decidePlan(threadId, planId, {
    decision: decision as PlanDecision,
    feedback: options.feedback,
    markdown: options.markdown,
    permissionMode: options.permission,
  });

  if (isJsonMode(options)) {
    writeJson(runtime, { ok: true, threadId, planId, decision });
    return 0;
  }

  writeLine(
    runtime,
    `Submitted plan decision "${decision}" for plan ${planId} on thread ${shortId(threadId)}.`
  );
  return 0;
};
