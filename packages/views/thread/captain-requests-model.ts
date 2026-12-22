import type { Issue, IssueAnswerItem, IssueAnswerResult, IssueAsk, QuestionBlock, QuestionItem } from "@ton618/core";
import { issueAskToQuestionBlock } from "../workspace-panel/issue-detail/issue-ask-model";
import {
  EMPTY_DRAFT, getQuestions, lastStep,
  type QuestionDraft, type QuestionFlowState, type QuestionLike, type QuestionSubmission,
} from "./question-model";

/** One open request on a captain's issues, answered from the chat (TON-387). */
export interface CaptainRequest {
  /** The issue and the exact question: a replaced question is a new request with an empty draft. */
  key: string;
  issue: Issue;
  askId: string;
  askedAt: string;
  question: QuestionLike;
  /** Why an answer did not go through. A closed question keeps its text here until the tray closes. */
  note?: string;
}

/** An issue set to needs_you without a question asks its title. The id matches the server's. */
function askOf(issue: Issue): IssueAsk {
  return issue.activeAsk ?? {
    id: `legacy:${issue.updatedAt}`, issueId: issue.id, question: issue.title,
    allowOther: true, status: "pending", legacy: true, createdAt: issue.updatedAt,
  };
}

const oldestFirst = (a: CaptainRequest, b: CaptainRequest) => a.askedAt.localeCompare(b.askedAt) || a.issue.number - b.issue.number;

/** The requests to list, oldest first, so a new one never moves the one being answered. */
export function captainRequests(issues: readonly Issue[]): CaptainRequest[] {
  return issues
    .filter((issue) => issue.status === "needs_you")
    .map((issue) => ({ issue, ask: askOf(issue) }))
    .filter(({ ask }) => ask.status === "pending" && Boolean(ask.id?.trim()))
    .map(({ issue, ask }) => {
      const key = `${issue.id}:${ask.id}`;
      return {
        key,
        issue,
        askId: ask.id!,
        askedAt: ask.createdAt,
        question: { ...getQuestions(issueAskToQuestionBlock(ask))[0]!, id: key, header: issue.code },
      };
    })
    .sort(oldestFirst);
}

export const CAPTAIN_REQUESTS_BLOCK_PREFIX = "captain-requests:";

export function captainRequestsBlockId(captainId: string): string {
  return CAPTAIN_REQUESTS_BLOCK_PREFIX + captainId;
}

/** All open requests as one ask, so the agent's own question tray shows them. */
export function captainRequestsBlock(captainId: string, requests: readonly CaptainRequest[]): QuestionBlock {
  const id = captainRequestsBlockId(captainId);
  return {
    id, turnId: "", seq: 0, kind: "question", questionId: id, status: "pending",
    questions: requests.map((r) => r.question as QuestionItem),
  };
}

type Drafts = Record<string, QuestionDraft>;

const hasAnswer = (d: QuestionDraft | undefined) => Boolean(d && !d.skipped && (d.selected.length > 0 || d.otherText.trim()));

const sameQuestion = (a: QuestionLike, b: QuestionLike) =>
  a.prompt === b.prompt && a.options.map((o) => o.label).join("\n") === b.options.map((o) => o.label).join("\n");

const closedRequest = (request: CaptainRequest, note: string): CaptainRequest => ({
  ...request, note, question: { ...request.question, closed: true },
});

/** Requests come and go while the tray is open: stay on the issue on screen, or on the review. */
export function keepStep(
  flow: QuestionFlowState,
  before: readonly CaptainRequest[],
  after: readonly CaptainRequest[],
): QuestionFlowState {
  const current = before[flow.step];
  const moved = after.findIndex((r) => r.issue.id === current?.issue.id);
  const last = Math.max(0, after.length - 1);
  const step = !current && before.length > 1 ? lastStep(after.map((r) => r.question)) : moved >= 0 ? moved : Math.min(flow.step, last);
  return step === flow.step ? flow : { ...flow, step, reached: Math.max(flow.reached, step) };
}

/**
 * Drafts after the list changed. A replaced question takes over the typed text, but as `held`: it
 * was written for other words, so it waits until someone confirms it. The same question under a new
 * id (its issue was edited) keeps its whole draft. A question that closed elsewhere while its answer
 * was on screen stays, closed, with the text.
 */
export function reconcileRequests(
  drafts: Readonly<Drafts>,
  before: readonly CaptainRequest[],
  open: readonly CaptainRequest[],
  { onScreen, unsure }: { onScreen: boolean; /** Keys sent without a reply. */ unsure?: ReadonlySet<string> },
): { drafts: Drafts; shown: CaptainRequest[] } {
  const next: Drafts = {};
  const closed = onScreen ? before.filter((r) => r.question.closed && !open.some((o) => o.key === r.key)) : [];
  for (const [key, draft] of Object.entries(drafts)) {
    if (open.some((r) => r.key === key)) {
      next[key] = draft;
      continue;
    }
    const old = before.find((r) => r.key === key);
    if (old?.question.closed) {
      if (onScreen) next[key] = draft;
      continue;
    }
    const successor = open.find((r) => key.startsWith(`${r.issue.id}:`));
    if (successor) {
      if (drafts[successor.key]) continue;
      if (old && sameQuestion(old.question, successor.question)) next[successor.key] = draft;
      else if (draft.otherText.trim()) next[successor.key] = { ...EMPTY_DRAFT, otherText: draft.otherText, held: true };
    } else if (onScreen && old && hasAnswer(draft)) {
      next[key] = draft;
      closed.push(closedRequest(old, unsure?.has(key)
        ? "The connection broke while sending. This question is closed now, so check the issue."
        : "This question was closed in the meantime. Your answer was not sent."));
    }
  }
  return { drafts: next, shown: [...open, ...closed].sort(oldestFirst) };
}

export function answerItems(requests: readonly CaptainRequest[], { answers, skipped }: QuestionSubmission): IssueAnswerItem[] {
  return requests.flatMap((r): IssueAnswerItem[] => {
    const at = { issueId: r.issue.id, askId: r.askId };
    if (skipped.includes(r.key)) return [{ ...at, skipped: true }];
    const answer = answers[r.key];
    const text = Array.isArray(answer) ? answer.join(", ") : answer;
    return text ? [{ ...at, answer: text }] : [];
  });
}

export interface SettledRequests {
  drafts: Drafts;
  /** Questions that can't be answered any more, with the text that was not sent. */
  closed: CaptainRequest[];
  /** What to say at questions that are still open, by request key. */
  notes: Record<string, string>;
  /** Issues with an answer that did not go through, for the tray to show. */
  problems: Set<string>;
}

/** After a submission: what went through is gone, everything else keeps its text and says why. */
export function settleAnswers(
  sent: readonly CaptainRequest[],
  results: readonly IssueAnswerResult[],
  drafts: Readonly<Drafts>,
): SettledRequests {
  const out: SettledRequests = { drafts: { ...drafts }, closed: [], notes: {}, problems: new Set() };
  for (const result of results) {
    const request = sent.find((r) => r.issue.id === result.issueId && r.askId === result.askId);
    if (!request) continue;
    const draft = out.drafts[request.key];
    if (result.status !== "sent" && hasAnswer(draft)) out.problems.add(request.issue.id);
    const close = (note: string) => {
      if (hasAnswer(draft)) out.closed.push(closedRequest(request, note));
      else delete out.drafts[request.key]; // a skip has no text to keep
    };
    switch (result.status) {
      case "sent":
        delete out.drafts[request.key];
        break;
      case "taken":
        close(`${result.by || "Someone else"} ${result.skipped ? "skipped" : "answered"} this first. Your answer was not sent.`);
        break;
      case "changed":
        // With a new question on the issue the text moves there (`reconcileRequests`).
        if (result.issue?.status !== "needs_you") close("This question was withdrawn. Your answer was not sent.");
        break;
      case "failed":
        if (result.code === "not_found" || result.code === "forbidden") close(result.error || "You can't answer this question any more.");
        else {
          out.notes[request.key] = result.error || "Couldn't send this answer. Try again.";
          out.problems.add(request.issue.id);
        }
    }
  }
  return out;
}
