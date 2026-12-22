/**
 * Pure model for the agent's structured questions (Claude Code
 * `AskUserQuestion`, Codex `requestUserInput`, OpenCode `question`), all
 * normalized by the server to `QuestionBlock.questions: QuestionItem[]`.
 *
 * Holds the stepper / draft state machine shared by the floating tray, the
 * composer ("type your answer") routing and the transcript summary row, plus a
 * tiny external store so every mounted tray (dock + subagent side view) and
 * the composer see the same in-progress answers. No React rendering here —
 * unit tested in `question-model.test.ts`.
 */
import * as React from "react";
import type {
  QuestionAnswers,
  QuestionBlock,
  QuestionItem,
  QuestionOption,
} from "@ton618/core";

// ---------------------------------------------------------------------------
// Shapes (server may add `secret` / `preview`; both optional)
// ---------------------------------------------------------------------------

export type QuestionOptionLike = QuestionOption & {
  /** Markdown preview shown beside the list while this option is focused. */
  preview?: string;
};

export type QuestionLike = Omit<QuestionItem, "options"> & {
  /** Collect the answer with a password field (never echoed back). */
  secret?: boolean;
  /** Optional short background shown quietly beneath the prompt. */
  context?: string;
  /** Markdown preview for the question (fallback when options have none). */
  preview?: string;
  /** Can't be answered any more (someone else did): shown with what was typed, never sent. */
  closed?: boolean;
  options: QuestionOptionLike[];
};

export function asQuestionLike(question: QuestionItem): QuestionLike {
  return question as QuestionLike;
}

export function getQuestions(block: Pick<QuestionBlock, "questions">): QuestionLike[] {
  return Array.isArray(block.questions)
    ? block.questions.filter(Boolean).map(asQuestionLike)
    : [];
}

// ---------------------------------------------------------------------------
// Per-question draft
// ---------------------------------------------------------------------------

export interface QuestionDraft {
  /** Picked option labels (single-select keeps at most one). */
  selected: string[];
  /** The free-text "Other" row is expanded. */
  otherOpen: boolean;
  otherText: string;
  /** Explicitly skipped in a multi-question flow. */
  skipped?: boolean;
  /** Text written for an earlier wording of the question: shown, but no answer until confirmed. */
  held?: boolean;
}

export const EMPTY_DRAFT: QuestionDraft = Object.freeze({
  selected: [],
  otherOpen: false,
  otherText: "",
}) as QuestionDraft;

/**
 * Whether the free-text "Other" row is offered. The server defaults
 * `allowOther` to true for every harness, so an absent flag means "allowed".
 */
export function allowsOther(question: QuestionLike, _harness?: string): boolean {
  return typeof question.allowOther === "boolean" ? question.allowOther : true;
}

/** Questions answered by typing only: secrets and option-less prompts. */
export function isFreeTextQuestion(question: QuestionLike): boolean {
  return Boolean(question.secret) || (question.options?.length ?? 0) === 0;
}

export type QuestionRow =
  | { kind: "option"; index: number; option: QuestionOptionLike }
  | { kind: "other" };

/** Rows in keyboard order: options first, then "Other" when allowed. */
export function getQuestionRows(question: QuestionLike, harness?: string): QuestionRow[] {
  if (isFreeTextQuestion(question)) return [{ kind: "other" }];
  const rows: QuestionRow[] = (question.options ?? []).map((option, index) => ({
    kind: "option",
    index,
    option,
  }));
  if (allowsOther(question, harness)) rows.push({ kind: "other" });
  return rows;
}

/** Digit key "1".."9" → row index, or null when out of range. */
export function rowIndexForDigit(key: string, rowCount: number): number | null {
  if (key.length !== 1 || key < "1" || key > "9") return null;
  const index = Number(key) - 1;
  return index < rowCount ? index : null;
}

/** ↑/↓ highlight movement, wrapping at both ends. */
export function moveHighlight(current: number, delta: number, rowCount: number): number {
  if (rowCount <= 0) return 0;
  const start = current < 0 || current >= rowCount ? (delta > 0 ? -1 : rowCount) : current;
  return (((start + delta) % rowCount) + rowCount) % rowCount;
}

/** Pick (single-select) or toggle (multi-select) an option. */
export function applyPick(
  question: QuestionLike,
  draft: QuestionDraft,
  label: string,
): QuestionDraft {
  if (question.multiSelect) {
    const has = draft.selected.includes(label);
    return {
      ...draft,
      skipped: false,
      held: false,
      selected: has
        ? draft.selected.filter((value) => value !== label)
        : [...draft.selected, label],
    };
  }
  return { ...draft, skipped: false, held: false, selected: [label], otherOpen: false };
}

/** Open/close the "Other" row; for single-select it replaces the picked option. */
export function setOtherOpen(
  question: QuestionLike,
  draft: QuestionDraft,
  open: boolean,
): QuestionDraft {
  if (!open) return { ...draft, otherOpen: false };
  return {
    ...draft,
    skipped: false,
    held: false,
    otherOpen: true,
    selected: question.multiSelect ? draft.selected : [],
  };
}

export function setOtherText(draft: QuestionDraft, text: string): QuestionDraft {
  return { ...draft, otherText: text, skipped: false, held: false };
}

/**
 * Going on from a question whose field still shows text takes that text as the answer again,
 * after a skip or when the question changed under it. Without visible text nothing changes.
 */
export function confirmShownText(question: QuestionLike, draft: QuestionDraft): QuestionDraft {
  const shown = (draft.otherOpen || isFreeTextQuestion(question)) && Boolean(draft.otherText.trim());
  return shown && (draft.skipped || draft.held) ? setOtherText(draft, draft.otherText) : draft;
}

/** The answer a draft currently represents, or undefined when unanswered. */
export function draftAnswer(
  question: QuestionLike,
  draft: QuestionDraft | undefined,
  harness?: string,
): string | string[] | undefined {
  if (!draft || question.closed || draft.skipped || draft.held) return undefined;
  const other =
    (draft.otherOpen || isFreeTextQuestion(question)) &&
    (allowsOther(question, harness) || isFreeTextQuestion(question))
      ? draft.otherText.trim()
      : "";
  if (question.multiSelect && !isFreeTextQuestion(question)) {
    const picked = other ? [...draft.selected, other] : [...draft.selected];
    return picked.length > 0 ? picked : undefined;
  }
  if (other) return other;
  return draft.selected[0];
}

export function isDraftAnswered(
  question: QuestionLike,
  draft: QuestionDraft | undefined,
  harness?: string,
): boolean {
  return draftAnswer(question, draft, harness) !== undefined;
}

/** Answers payload for `POST …/questions/{id}/answer` (unanswered omitted). */
export function buildQuestionAnswers(
  questions: readonly QuestionLike[],
  drafts: Readonly<Record<string, QuestionDraft>>,
  harness?: string,
): QuestionAnswers {
  const answers: QuestionAnswers = {};
  for (const question of questions) {
    const answer = draftAnswer(question, drafts[question.id], harness);
    if (answer !== undefined) answers[question.id] = answer;
  }
  return answers;
}

export interface QuestionSubmission {
  answers: QuestionAnswers;
  /** Ids of the questions given up on. A question in neither list has no decision yet. */
  skipped: string[];
}

export function questionSubmission(
  questions: readonly QuestionLike[],
  drafts: Readonly<Record<string, QuestionDraft>>,
  harness?: string,
): QuestionSubmission {
  return {
    answers: buildQuestionAnswers(questions, drafts, harness),
    skipped: questions.filter((q) => !q.closed && drafts[q.id]?.skipped).map((q) => q.id),
  };
}

/** What the review step says a question will do. `optional`: without an answer it stays open. */
export function reviewAnswer(
  question: QuestionLike,
  draft: QuestionDraft | undefined,
  { optional, harness }: { optional?: boolean; harness?: string } = {},
): { text: string; answered: boolean } {
  const answer = draftAnswer(question, draft, harness);
  if (answer !== undefined) return { text: formatAnswer(question, answer), answered: true };
  if (question.closed) return { text: "Not sent", answered: false };
  return { text: optional && !draft?.skipped ? "Stays open" : "Skipped", answered: false };
}

// ---------------------------------------------------------------------------
// Stepper
// ---------------------------------------------------------------------------

export interface QuestionFlowState {
  /** Current step; `questions.length` is the review/submit step (multi only). */
  step: number;
  /** Furthest step reached (header chips can jump back up to here). */
  reached: number;
  drafts: Record<string, QuestionDraft>;
}

export const INITIAL_FLOW: QuestionFlowState = Object.freeze({
  step: 0,
  reached: 0,
  drafts: {},
}) as QuestionFlowState;

/** Multi-question flows end on a review step with Submit. */
export function hasReviewStep(questions: readonly QuestionLike[]): boolean {
  return questions.length > 1;
}

export function lastStep(questions: readonly QuestionLike[]): number {
  return hasReviewStep(questions) ? questions.length : Math.max(0, questions.length - 1);
}

export function isReviewStep(questions: readonly QuestionLike[], step: number): boolean {
  return hasReviewStep(questions) && step >= questions.length;
}

export function goToStep(
  flow: QuestionFlowState,
  questions: readonly QuestionLike[],
  step: number,
): QuestionFlowState {
  const clamped = Math.max(0, Math.min(lastStep(questions), step));
  return { ...flow, step: clamped, reached: Math.max(flow.reached, clamped) };
}

/**
 * The delayed step forward after a single-choice pick. It moves on from `pickedOnStep` only if
 * the tray is still on that step; if the user went to another step meanwhile, their choice wins
 * (TON-45).
 */
export function advanceAfterPick(
  flow: QuestionFlowState,
  questions: readonly QuestionLike[],
  pickedOnStep: number,
): QuestionFlowState {
  return flow.step === pickedOnStep ? goToStep(flow, questions, pickedOnStep + 1) : flow;
}

export function updateDraft(
  flow: QuestionFlowState,
  questionId: string,
  update: (draft: QuestionDraft) => QuestionDraft,
): QuestionFlowState {
  const current = flow.drafts[questionId] ?? EMPTY_DRAFT;
  return { ...flow, drafts: { ...flow.drafts, [questionId]: update(current) } };
}

/** Everything that can be submitted right now (at least one answer). */
export function canSubmit(
  questions: readonly QuestionLike[],
  flow: QuestionFlowState,
  harness?: string,
): boolean {
  return questions.some((question) =>
    isDraftAnswered(question, flow.drafts[question.id], harness),
  );
}

/**
 * Single-question, single-select, option pick submits immediately; everything
 * else uses an explicit review/submit step.
 */
export function shouldSubmitOnPick(questions: readonly QuestionLike[], question: QuestionLike): boolean {
  return questions.length === 1 && !question.multiSelect && !isFreeTextQuestion(question);
}

export type SkipOutcome =
  | { kind: "skip-all" }
  | { kind: "advance"; flow: QuestionFlowState }
  | { kind: "submit"; answers: QuestionAnswers };

/**
 * Esc / Skip: a lone question (or a flow with nothing answered once the last
 * one is skipped) skips the whole block; otherwise the current question is
 * marked skipped and the flow moves on, submitting what was answered at the end.
 */
export function skipCurrent(
  questions: readonly QuestionLike[],
  flow: QuestionFlowState,
  harness?: string,
): SkipOutcome {
  if (questions.length <= 1) return { kind: "skip-all" };
  if (isReviewStep(questions, flow.step)) {
    return canSubmit(questions, flow, harness)
      ? { kind: "submit", answers: buildQuestionAnswers(questions, flow.drafts, harness) }
      : { kind: "skip-all" };
  }
  const question = questions[flow.step];
  if (!question) return { kind: "skip-all" };
  // Typed text stays with the skipped question, so opening "Other" brings it back.
  const skipped = updateDraft(flow, question.id, (d) => ({
    ...EMPTY_DRAFT, otherText: question.secret ? "" : d.otherText, skipped: true,
  }));
  const next = goToStep(skipped, questions, flow.step + 1);
  return { kind: "advance", flow: next };
}

// ---------------------------------------------------------------------------
// Composer routing ("type your answer" while a question is pending)
// ---------------------------------------------------------------------------

export interface ComposerQuestionRouting {
  /** Composer text should answer the question (as "Other") instead of steering. */
  answerAsOther: boolean;
  questionId?: string;
  /** The question item the text fills. */
  questionKey?: string;
  /** Suggested composer placeholder while routing applies. */
  placeholder?: string;
}

export function getComposerQuestionRouting(
  block: QuestionBlock | null | undefined,
  flow: QuestionFlowState = INITIAL_FLOW,
  harness?: string,
): ComposerQuestionRouting {
  if (!block || block.status !== "pending") return { answerAsOther: false };
  const questions = getQuestions(block);
  if (questions.length === 0 || isReviewStep(questions, flow.step)) {
    return { answerAsOther: false, questionId: block.questionId };
  }
  const question = questions[Math.min(flow.step, questions.length - 1)];
  if (!question) return { answerAsOther: false, questionId: block.questionId };
  const free = isFreeTextQuestion(question);
  if (!free && !allowsOther(question, harness)) {
    return { answerAsOther: false, questionId: block.questionId };
  }
  if (question.secret) {
    // Never route a secret through the composer (it would echo into history)
    return { answerAsOther: false, questionId: block.questionId };
  }
  return {
    answerAsOther: true,
    questionId: block.questionId,
    questionKey: question.id,
    placeholder: "Type your answer…",
  };
}

export interface ComposerAnswerResult {
  flow: QuestionFlowState;
  /** Every question is answered or skipped: submit `answers` now. */
  complete: boolean;
  answers: QuestionAnswers;
}

/** Fill the current question's "Other" with composer text and advance. */
export function applyComposerAnswer(
  block: QuestionBlock,
  flow: QuestionFlowState,
  text: string,
  harness?: string,
): ComposerAnswerResult | null {
  const routing = getComposerQuestionRouting(block, flow, harness);
  const trimmed = text.trim();
  if (!routing.answerAsOther || !routing.questionKey || !trimmed) return null;
  const questions = getQuestions(block);
  const index = questions.findIndex((q) => q.id === routing.questionKey);
  const question = questions[index];
  if (!question) return null;

  let next = updateDraft(flow, question.id, (draft) =>
    setOtherText(setOtherOpen(question, draft, true), trimmed),
  );
  const complete = questions.every((q) => {
    const draft = next.drafts[q.id];
    return Boolean(draft?.skipped) || isDraftAnswered(q, draft, harness);
  });
  if (!complete) next = goToStep(next, questions, index + 1);
  return {
    flow: next,
    complete,
    answers: buildQuestionAnswers(questions, next.drafts, harness),
  };
}

// ---------------------------------------------------------------------------
// Display helpers (transcript summary row)
// ---------------------------------------------------------------------------

export const SECRET_MASK = "••••••";

export function formatAnswer(question: QuestionLike | undefined, answer: string | string[] | undefined): string {
  if (answer === undefined || (Array.isArray(answer) && answer.length === 0)) return "";
  if (question?.secret) return SECRET_MASK;
  return Array.isArray(answer) ? answer.join(", ") : answer;
}

/** The tray footer's quiet keyboard hint for the current step. */
export function trayKeyHint({
  review,
  freeText,
  multi,
  multiSelect,
}: {
  review: boolean;
  freeText: boolean;
  multi: boolean;
  multiSelect?: boolean;
}): string {
  if (review) return "⏎ submit";
  if (freeText) return multi ? "⏎ continue" : "⏎ submit";
  return multiSelect ? "Space toggle · ⏎ continue" : "↑↓ move · ⏎ select";
}

export function questionTitle(question: QuestionLike): string {
  return (question.header?.trim() || question.prompt?.trim() || "Question").replace(/\s+/g, " ");
}

export interface QuestionSummary {
  action: string;
  details: string;
}

/** "Asked: <header or prompt> → <answer(s)>" for the transcript row. */
export function summarizeQuestionBlock(block: QuestionBlock): QuestionSummary {
  const questions = getQuestions(block);
  const first = questions[0];
  const subject =
    questions.length > 1
      ? `${questions.length} questions`
      : first
        ? questionTitle(first)
        : "a question";
  if (block.status === "pending") {
    return { action: "Asking", details: subject };
  }
  if (block.status === "skipped") {
    return { action: "Asked", details: `${subject} → Skipped` };
  }
  const answered = questions
    .map((question) => formatAnswer(question, block.answers?.[question.id]))
    .filter(Boolean);
  const answerText = answered.length > 0 ? answered.join(" · ") : "No answer";
  return { action: "Asked", details: `${subject} → ${answerText}` };
}

// ---------------------------------------------------------------------------
// Shared flow store (tray ↔ composer ↔ side view), keyed by questionId
// ---------------------------------------------------------------------------

type Listener = (questionId: string) => void;
const flows = new Map<string, QuestionFlowState>();
const listeners = new Set<Listener>();

export const questionFlowStore = {
  get(questionId: string): QuestionFlowState {
    return flows.get(questionId) ?? INITIAL_FLOW;
  },
  set(
    questionId: string,
    next: QuestionFlowState | ((prev: QuestionFlowState) => QuestionFlowState),
  ): void {
    const prev = questionFlowStore.get(questionId);
    const value = typeof next === "function" ? next(prev) : next;
    if (value === prev) return;
    flows.set(questionId, value);
    listeners.forEach((listener) => listener(questionId));
  },
  clear(questionId: string): void {
    if (!flows.delete(questionId)) return;
    listeners.forEach((listener) => listener(questionId));
  },
  /** Sign-out: the next person on this browser must not see half-written answers. */
  clearAll(): void {
    const ids = [...flows.keys()];
    flows.clear();
    for (const id of ids) listeners.forEach((listener) => listener(id));
  },
  subscribe(listener: Listener): () => void {
    listeners.add(listener);
    return () => listeners.delete(listener);
  },
};

export function useQuestionFlow(
  questionId: string | undefined,
): [QuestionFlowState, (next: QuestionFlowState | ((prev: QuestionFlowState) => QuestionFlowState)) => void] {
  const flow = React.useSyncExternalStore(
    questionFlowStore.subscribe,
    () => (questionId ? questionFlowStore.get(questionId) : INITIAL_FLOW),
    () => INITIAL_FLOW,
  );
  const setFlow = React.useCallback(
    (next: QuestionFlowState | ((prev: QuestionFlowState) => QuestionFlowState)) => {
      if (questionId) questionFlowStore.set(questionId, next);
    },
    [questionId],
  );
  return [flow, setFlow];
}

// ---------------------------------------------------------------------------
// Keyboard ownership (only one mounted tray reacts to global keys)
// ---------------------------------------------------------------------------

const keyboardOwners: string[] = [];

export function claimQuestionKeyboard(id: string): () => void {
  keyboardOwners.push(id);
  return () => {
    const index = keyboardOwners.lastIndexOf(id);
    if (index >= 0) keyboardOwners.splice(index, 1);
  };
}

export function ownsQuestionKeyboard(id: string): boolean {
  return keyboardOwners[keyboardOwners.length - 1] === id;
}

/**
 * Whether a tray handles a keydown (TON-341 review M1): a tray with focus inside it always
 * does, so several inline cards on one page each answer their own keys; keys on the page body
 * go only to the latest tray that takes body shortcuts (the thread dock), never to inline cards.
 */
export function trayHandlesKey({
  inTray,
  onBody,
  bodyShortcuts,
  owner,
}: {
  inTray: boolean;
  onBody: boolean;
  bodyShortcuts: boolean;
  owner: boolean;
}): boolean {
  if (inTray) return true;
  return onBody && bodyShortcuts && owner;
}

/** Enter / Escape that confirms an IME composition (Chinese, Japanese…), never a command. */
export function isImeComposing(event: { isComposing?: boolean; keyCode?: number }): boolean {
  return Boolean(event.isComposing) || event.keyCode === 229;
}
