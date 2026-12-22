import { getCoreStorageAdapter, newId, type IssueAnswerItem, type IssueAnswerSubmission } from "@ton618/core";
import { requestKey } from "./captain-requests-model";
import {
  EMPTY_DRAFT, INITIAL_FLOW, applyPick, goToStep, setOtherOpen, setOtherText,
  type QuestionDraft, type QuestionFlowState, type QuestionLike,
} from "./question-model";

/** What was sent, with the questions as the person saw them, so it can be shown exactly as it is. */
export interface RequestSubmission extends IssueAnswerSubmission {
  questions: QuestionLike[];
}

/**
 * Submissions whose outcome is unknown (TON-387): one storage key each, stored before the first request
 * and removed on a clear answer from the server or when the person gives them up. Sending one again
 * uses the same id, so the server answers and wakes only once. Signing out removes them.
 */
export const REQUEST_SUBMISSION_PREFIX = "needs-you-submission:";

const keyOf = (captainId: string, id: string) => `${REQUEST_SUBMISSION_PREFIX}${captainId}:${id}`;

export function startSubmission(captainId: string, items: IssueAnswerItem[], asked: readonly QuestionLike[]): RequestSubmission {
  const questions = items.flatMap((i) => asked.find((q) => q.id === requestKey(i.issueId, i.askId)) ?? []);
  const submission = { id: newId(), items, questions };
  getCoreStorageAdapter().setItem(keyOf(captainId, submission.id), JSON.stringify({ items, questions }));
  return submission;
}

export function forgetSubmission(captainId: string, id: string): void {
  getCoreStorageAdapter().removeItem(keyOf(captainId, id));
}

export function unknownSubmissions(captainId: string): RequestSubmission[] {
  const prefix = keyOf(captainId, "");
  return getCoreStorageAdapter().keys().filter((key) => key.startsWith(prefix)).sort().flatMap((key) => {
    try {
      const { items, questions } = JSON.parse(getCoreStorageAdapter().getItem(key) ?? "{}") as Partial<RequestSubmission>;
      if (!Array.isArray(items) || !Array.isArray(questions) || items.length === 0 || items.length !== questions.length) return [];
      return items.every((i, n) => questions[n]?.id === requestKey(i.issueId, i.askId)) ? [{ id: key.slice(prefix.length), items, questions }] : [];
    } catch {
      return [];
    }
  });
}

/** The tray's state that shows a submission: its own answers, never the drafts, opened on the overview. */
export function submissionFlow({ items, questions }: RequestSubmission): QuestionFlowState {
  const drafts: Record<string, QuestionDraft> = {};
  items.forEach((item, n) => {
    const question = questions[n]!;
    if ("skipped" in item) drafts[question.id] = { ...EMPTY_DRAFT, skipped: true };
    else if (question.options.some((o) => o.label === item.answer)) drafts[question.id] = applyPick(question, EMPTY_DRAFT, item.answer);
    else drafts[question.id] = setOtherText(setOtherOpen(question, EMPTY_DRAFT, true), item.answer);
  });
  return goToStep({ ...INITIAL_FLOW, drafts }, questions, questions.length);
}
