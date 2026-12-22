import type {
  Issue,
  IssueAsk,
  IssueEvent,
  QuestionAnswers,
  QuestionBlock,
  QuestionItem,
} from "@ton618/core";
import type { QuestionLike } from "../../thread/question-model";
import { issueNeedsYou } from "../issue-model";

export const ISSUE_ASK_QUESTION_ID = "ask";

/**
 * Adapts a structured (or legacy comment-derived) `IssueAsk` into the shared
 * `QuestionBlock` shape consumed by `QuestionCard` / `QuestionTray`.
 */
export function issueAskToQuestionBlock(ask: IssueAsk): QuestionBlock {
  const questionId = ask.id?.trim() || `legacy-ask:${ask.issueId}`;
  const header = ask.for?.trim() ? `Needs ${ask.for.trim()}` : "Needs you";
  const item: QuestionLike = {
    id: ISSUE_ASK_QUESTION_ID,
    header,
    prompt: ask.question,
    context: ask.context?.trim() || undefined,
    // People can always answer in their own words. When the asker offered only its options, the
    // answer tells it so (TON-387).
    allowOther: true,
    options: (ask.options ?? []).map((o) => ({
      label: o.label,
      description: o.description?.trim() || undefined,
    })),
  };
  return {
    id: `issue-ask:${questionId}`,
    turnId: "",
    seq: 0,
    kind: "question",
    questionId,
    questions: [item as QuestionItem],
    status: ask.status === "answered" ? "answered" : "pending",
    answers: ask.answer ? { [ISSUE_ASK_QUESTION_ID]: ask.answer } : undefined,
    createdAt: ask.createdAt,
    updatedAt: ask.updatedAt,
  };
}

/**
 * Adapts an `answered` or `skipped` issue activity event into a resolved `QuestionBlock` for
 * `QuestionCard` (`ResolvedQuestionPill`) in the Activity timeline.
 */
export function answeredEventToQuestionBlock(ev: IssueEvent): QuestionBlock | null {
  const answer = typeof ev.data?.answer === "string" ? ev.data.answer.trim() : "";
  const skipped = ev.kind === "skipped";
  if (!answer && !skipped) return null;
  const question =
    typeof ev.data?.question === "string" && ev.data.question.trim()
      ? ev.data.question.trim()
      : "Question";
  const askId = typeof ev.data?.askId === "string" && ev.data.askId.trim() ? ev.data.askId.trim() : ev.id;
  return {
    id: `issue-ask-answered:${ev.id}`,
    turnId: "",
    seq: 0,
    kind: "question",
    questionId: askId,
    questions: [
      {
        id: ISSUE_ASK_QUESTION_ID,
        prompt: question,
        options: [],
      },
    ],
    status: skipped ? "skipped" : "answered",
    answers: skipped ? undefined : { [ISSUE_ASK_QUESTION_ID]: answer },
    createdAt: ev.createdAt,
  };
}

/** Extracts the single string answer submitted by `QuestionTray`. */
export function extractAnswerFromQuestionAnswers(answers: QuestionAnswers): string {
  const raw = answers[ISSUE_ASK_QUESTION_ID] ?? Object.values(answers)[0];
  if (Array.isArray(raw)) return raw.map((v) => v.trim()).filter(Boolean).join(", ");
  return typeof raw === "string" ? raw.trim() : "";
}

/**
 * The question text to surface in "Needs you" lists (Captain Overview, Issues page)
 * instead of only the issue title, or null when no active ask question exists.
 */
export function issueNeedsYouQuestion(
  issue: Pick<Issue, "status" | "needsYou" | "activeAsk">,
): string | null {
  if (!issueNeedsYou(issue)) return null;
  const q = issue.activeAsk?.question?.trim();
  return q ? q : null;
}

/** Haystack string for client-side search across issue lists (includes pending ask question). */
export function issueSearchText(issue: Issue): string {
  return `${issue.code} ${issue.title} ${(issue.labels ?? []).join(" ")} ${issue.activeAsk?.question ?? ""}`.toLowerCase();
}
