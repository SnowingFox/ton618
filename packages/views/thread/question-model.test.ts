import { describe, expect, test } from "bun:test";
import type { QuestionBlock } from "@ton618/core";
import {
  EMPTY_DRAFT,
  INITIAL_FLOW,
  advanceAfterPick,
  allowsOther,
  applyComposerAnswer,
  applyPick,
  buildQuestionAnswers,
  canSubmit,
  confirmShownText,
  draftAnswer,
  formatAnswer,
  getComposerQuestionRouting,
  getQuestionRows,
  getQuestions,
  goToStep,
  isImeComposing,
  isReviewStep,
  lastStep,
  moveHighlight,
  trayHandlesKey,
  questionFlowStore,
  questionSubmission,
  reviewAnswer,
  rowIndexForDigit,
  setOtherOpen,
  setOtherText,
  shouldSubmitOnPick,
  skipCurrent,
  summarizeQuestionBlock,
  updateDraft,
  type QuestionDraft,
  type QuestionLike,
} from "./question-model";

function block(questions: QuestionLike[], extra: Partial<QuestionBlock> = {}): QuestionBlock {
  return {
    kind: "question",
    id: "question-q_1",
    turnId: "t1",
    seq: 1,
    questionId: "q_1",
    questions,
    status: "pending",
    ...extra,
  } as QuestionBlock;
}

// Same shape as the store-test fixture (claude-code AskUserQuestion, one question)
const DB: QuestionLike = {
  id: "db",
  prompt: "Which database?",
  options: [{ label: "PostgreSQL" }, { label: "SQLite" }],
};
const FEATURES: QuestionLike = {
  id: "features",
  header: "Features",
  prompt: "Which features?",
  multiSelect: true,
  options: [{ label: "Auth" }, { label: "Billing" }, { label: "Search" }],
};
const TOKEN: QuestionLike = { id: "token", header: "Token", prompt: "API token?", secret: true, options: [] };
const NAME: QuestionLike = { id: "name", prompt: "Project name?", options: [] };
const STRICT: QuestionLike = {
  id: "mode",
  prompt: "Mode?",
  allowOther: false,
  options: [{ label: "Fast" }, { label: "Safe" }],
};

describe("rows and keyboard mapping", () => {
  test("options then Other; Other only when allowed (absent flag = allowed)", () => {
    expect(getQuestionRows(DB).map((r) => r.kind)).toEqual(["option", "option", "other"]);
    expect(getQuestionRows(STRICT).map((r) => r.kind)).toEqual(["option", "option"]);
    expect(allowsOther(DB, "claude-code")).toBe(true);
    expect(allowsOther(DB)).toBe(true);
    expect(allowsOther(STRICT, "codex")).toBe(false);
  });

  test("secret and option-less questions are a single free-text row", () => {
    expect(getQuestionRows(TOKEN)).toEqual([{ kind: "other" }]);
    expect(getQuestionRows(NAME)).toEqual([{ kind: "other" }]);
  });

  test("digits 1-9 map to rows in range only", () => {
    expect(rowIndexForDigit("1", 3)).toBe(0);
    expect(rowIndexForDigit("3", 3)).toBe(2);
    expect(rowIndexForDigit("4", 3)).toBeNull();
    expect(rowIndexForDigit("0", 3)).toBeNull();
    expect(rowIndexForDigit("a", 3)).toBeNull();
    expect(rowIndexForDigit("12", 20)).toBeNull();
  });

  test("arrow movement wraps", () => {
    expect(moveHighlight(0, 1, 3)).toBe(1);
    expect(moveHighlight(2, 1, 3)).toBe(0);
    expect(moveHighlight(0, -1, 3)).toBe(2);
    expect(moveHighlight(-1, 1, 3)).toBe(0);
    expect(moveHighlight(0, 1, 0)).toBe(0);
  });
});

describe("answer assembly", () => {
  test("single-select pick replaces; Other text wins when open", () => {
    let d = applyPick(DB, EMPTY_DRAFT, "PostgreSQL");
    d = applyPick(DB, d, "SQLite");
    expect(draftAnswer(DB, d)).toBe("SQLite");
    d = setOtherText(setOtherOpen(DB, d, true), "  DuckDB ");
    expect(d.selected).toEqual([]);
    expect(draftAnswer(DB, d)).toBe("DuckDB");
    // Picking an option again closes Other
    d = applyPick(DB, d, "PostgreSQL");
    expect(draftAnswer(DB, d)).toBe("PostgreSQL");
  });

  test("multi-select toggles and appends Other", () => {
    let d = applyPick(FEATURES, EMPTY_DRAFT, "Auth");
    d = applyPick(FEATURES, d, "Search");
    d = applyPick(FEATURES, d, "Auth");
    d = setOtherText(setOtherOpen(FEATURES, d, true), "Export");
    expect(draftAnswer(FEATURES, d)).toEqual(["Search", "Export"]);
  });

  test("Other text is ignored when Other isn't allowed", () => {
    const d = setOtherText({ ...EMPTY_DRAFT, otherOpen: true }, "x");
    expect(draftAnswer(STRICT, d)).toBeUndefined();
  });

  test("payload omits unanswered and skipped questions", () => {
    const drafts = {
      db: applyPick(DB, EMPTY_DRAFT, "PostgreSQL"),
      features: { ...EMPTY_DRAFT, skipped: true },
      token: setOtherText(EMPTY_DRAFT, "s3cret"),
    };
    expect(buildQuestionAnswers([DB, FEATURES, TOKEN, NAME], drafts)).toEqual({
      db: "PostgreSQL",
      token: "s3cret",
    });
  });
});

describe("stepper", () => {
  const questions = [DB, FEATURES, NAME];

  test("multi-question flows end on a review step", () => {
    expect(lastStep(questions)).toBe(3);
    expect(lastStep([DB])).toBe(0);
    expect(isReviewStep(questions, 3)).toBe(true);
    expect(isReviewStep([DB], 0)).toBe(false);
    const flow = goToStep(INITIAL_FLOW, questions, 9);
    expect(flow.step).toBe(3);
    expect(flow.reached).toBe(3);
    expect(goToStep(flow, questions, 1).reached).toBe(3);
  });

  test("a lone single-select question submits on pick", () => {
    expect(shouldSubmitOnPick([DB], DB)).toBe(true);
    expect(shouldSubmitOnPick([FEATURES], FEATURES)).toBe(false);
    expect(shouldSubmitOnPick(questions, DB)).toBe(false);
    expect(shouldSubmitOnPick([NAME], NAME)).toBe(false);
  });

  test("Esc skips: lone question skips all, otherwise marks skipped and advances", () => {
    expect(skipCurrent([DB], INITIAL_FLOW)).toEqual({ kind: "skip-all" });
    const outcome = skipCurrent(questions, INITIAL_FLOW);
    expect(outcome.kind).toBe("advance");
    if (outcome.kind !== "advance") return;
    expect(outcome.flow.step).toBe(1);
    expect(outcome.flow.drafts.db?.skipped).toBe(true);

    // On review: nothing answered → skip all; something answered → submit it
    const atReview = goToStep(outcome.flow, questions, 3);
    expect(skipCurrent(questions, atReview)).toEqual({ kind: "skip-all" });
    const answered = updateDraft(atReview, "features", (d) => applyPick(FEATURES, d, "Auth"));
    expect(skipCurrent(questions, answered)).toEqual({
      kind: "submit",
      answers: { features: ["Auth"] },
    });
    expect(canSubmit(questions, answered)).toBe(true);
  });
});

describe("questions that may stay open (TON-387)", () => {
  const questions = [DB, FEATURES, NAME];
  const flowWith = (drafts: Record<string, QuestionDraft>) => ({ ...INITIAL_FLOW, drafts });

  test("a submission says what is answered and what is skipped; the rest is in neither", () => {
    const flow = flowWith({
      db: applyPick(DB, EMPTY_DRAFT, "SQLite"),
      features: { ...EMPTY_DRAFT, skipped: true },
    });
    expect(questionSubmission(questions, flow.drafts)).toEqual({ answers: { db: "SQLite" }, skipped: ["features"] });
    expect(questionSubmission(questions, {})).toEqual({ answers: {}, skipped: [] });
  });

  test("the review names what each question will do", () => {
    const text = (draft?: QuestionDraft, optional = true) => reviewAnswer(DB, draft, { optional });
    expect(text(applyPick(DB, EMPTY_DRAFT, "SQLite"))).toEqual({ text: "SQLite", answered: true });
    expect(text({ ...EMPTY_DRAFT, skipped: true })).toEqual({ text: "Skipped", answered: false });
    expect(text(undefined)).toEqual({ text: "Stays open", answered: false });
    // An agent's question can't stay open: it is waiting for the whole answer.
    expect(text(undefined, false)).toEqual({ text: "Skipped", answered: false });
  });

  test("typed text survives an option pick and a skip", () => {
    const typed = setOtherText(setOtherOpen(DB, EMPTY_DRAFT, true), "DuckDB");
    const picked = applyPick(DB, typed, "SQLite");
    expect(draftAnswer(DB, picked)).toBe("SQLite");
    expect(draftAnswer(DB, setOtherOpen(DB, picked, true))).toBe("DuckDB");

    const outcome = skipCurrent(questions, flowWith({ db: typed }));
    if (outcome.kind !== "advance") throw new Error("a skipped question moves on");
    const skipped = outcome.flow.drafts.db!;
    expect(draftAnswer(DB, skipped)).toBeUndefined();
    expect(draftAnswer(DB, setOtherOpen(DB, skipped, true))).toBe("DuckDB");
  });

  test("Next on a skipped question that shows its text takes the text again", () => {
    const skipped: QuestionDraft = { ...EMPTY_DRAFT, otherText: "ton618", skipped: true };
    expect(draftAnswer(NAME, confirmShownText(NAME, skipped))).toBe("ton618");
    // An option question shows no answer after a skip, so it stays skipped.
    expect(confirmShownText(DB, skipped)).toBe(skipped);
  });

  test("text held over from a changed question is no answer until someone confirms or edits it", () => {
    const held: QuestionDraft = { ...EMPTY_DRAFT, otherText: "ton618", held: true };
    expect(draftAnswer(NAME, held)).toBeUndefined();
    expect(questionSubmission([NAME], { name: held })).toEqual({ answers: {}, skipped: [] });
    expect(draftAnswer(NAME, confirmShownText(NAME, held))).toBe("ton618");
    expect(draftAnswer(NAME, setOtherText(held, "ton619"))).toBe("ton619");
    expect(draftAnswer(DB, applyPick(DB, held, "SQLite"))).toBe("SQLite");
    expect(draftAnswer(DB, setOtherOpen(DB, held, true))).toBe("ton618");
  });

  test("a skipped secret is not kept", () => {
    const outcome = skipCurrent([TOKEN, NAME], flowWith({ token: setOtherText(EMPTY_DRAFT, "s3cret") }));
    expect(outcome.kind === "advance" && outcome.flow.drafts.token?.otherText).toBe("");
  });
});

describe("composer routing", () => {
  test("free text answers the current question when it accepts Other", () => {
    expect(getComposerQuestionRouting(null).answerAsOther).toBe(false);
    expect(getComposerQuestionRouting(block([DB])).answerAsOther).toBe(true);
    expect(getComposerQuestionRouting(block([DB])).questionKey).toBe("db");
    expect(getComposerQuestionRouting(block([NAME])).answerAsOther).toBe(true);
    // No Other → the composer steers instead
    expect(getComposerQuestionRouting(block([STRICT])).answerAsOther).toBe(false);
    // Secrets never go through the composer
    expect(getComposerQuestionRouting(block([TOKEN])).answerAsOther).toBe(false);
    // Resolved blocks don't route
    expect(getComposerQuestionRouting(block([DB], { status: "answered" })).answerAsOther).toBe(false);
    // The review step doesn't route
    const b = block([DB, NAME]);
    expect(getComposerQuestionRouting(b, goToStep(INITIAL_FLOW, getQuestions(b), 2)).answerAsOther).toBe(false);
  });

  test("a single question completes from composer text", () => {
    const result = applyComposerAnswer(block([DB]), INITIAL_FLOW, " MySQL ");
    expect(result?.complete).toBe(true);
    expect(result?.answers).toEqual({ db: "MySQL" });
    expect(applyComposerAnswer(block([DB]), INITIAL_FLOW, "   ")).toBeNull();
    expect(applyComposerAnswer(block([STRICT]), INITIAL_FLOW, "x")).toBeNull();
  });

  test("multi-select keeps picked options alongside the typed answer", () => {
    const flow = updateDraft(INITIAL_FLOW, "features", (d) => applyPick(FEATURES, d, "Billing"));
    const result = applyComposerAnswer(block([FEATURES]), flow, "Export");
    expect(result?.answers).toEqual({ features: ["Billing", "Export"] });
    expect(result?.complete).toBe(true);
  });

  test("multi-question flows advance until every question is answered", () => {
    const b = block([DB, NAME]);
    const first = applyComposerAnswer(b, INITIAL_FLOW, "MySQL");
    expect(first?.complete).toBe(false);
    expect(first?.flow.step).toBe(1);
    const second = applyComposerAnswer(b, first!.flow, "ton618");
    expect(second?.complete).toBe(true);
    expect(second?.answers).toEqual({ db: "MySQL", name: "ton618" });
  });
});

describe("transcript summary", () => {
  test("Asked: <header or prompt> → <answers>", () => {
    expect(summarizeQuestionBlock(block([DB], { status: "answered", answers: { db: "PostgreSQL" } }))).toEqual({
      action: "Asked",
      details: "Which database? → PostgreSQL",
    });
    expect(
      summarizeQuestionBlock(
        block([FEATURES, TOKEN], { status: "answered", answers: { features: ["Auth", "Search"], token: "x" } }),
      ).details,
    ).toBe("2 questions → Auth, Search · ••••••");
    expect(summarizeQuestionBlock(block([DB], { status: "skipped" })).details).toBe("Which database? → Skipped");
    expect(summarizeQuestionBlock(block([DB])).action).toBe("Asking");
  });

  test("secret answers are masked", () => {
    expect(formatAnswer(TOKEN, "hunter2")).toBe("••••••");
    expect(formatAnswer(DB, undefined)).toBe("");
  });
});

describe("tray key routing (TON-341 review M1)", () => {
  test("a focused tray handles its own keys; body keys go only to the owning dock tray", () => {
    // Focus inside this tray: it handles the key, whoever owns the body shortcuts.
    expect(trayHandlesKey({ inTray: true, onBody: false, bodyShortcuts: false, owner: false })).toBe(true);
    expect(trayHandlesKey({ inTray: true, onBody: false, bodyShortcuts: true, owner: false })).toBe(true);
    // Keys on the page body: only the latest dock tray with body shortcuts.
    expect(trayHandlesKey({ inTray: false, onBody: true, bodyShortcuts: true, owner: true })).toBe(true);
    expect(trayHandlesKey({ inTray: false, onBody: true, bodyShortcuts: true, owner: false })).toBe(false);
    // Inline cards (no body shortcuts) never react to body keys.
    expect(trayHandlesKey({ inTray: false, onBody: true, bodyShortcuts: false, owner: true })).toBe(false);
    // Focus elsewhere (another card, the composer): never.
    expect(trayHandlesKey({ inTray: false, onBody: false, bodyShortcuts: true, owner: true })).toBe(false);
  });

  test("Enter or Escape while an IME composes is never a command", () => {
    expect(isImeComposing({ isComposing: true, keyCode: 13 })).toBe(true);
    expect(isImeComposing({ isComposing: false, keyCode: 229 })).toBe(true);
    expect(isImeComposing({ isComposing: false, keyCode: 13 })).toBe(false);
  });
});

describe("shared flow store", () => {
  test("set/get/clear notify subscribers", () => {
    let calls = 0;
    const unsubscribe = questionFlowStore.subscribe(() => calls++);
    questionFlowStore.set("q_store", (prev) => goToStep(prev, [DB, NAME], 1));
    expect(questionFlowStore.get("q_store").step).toBe(1);
    questionFlowStore.clear("q_store");
    expect(questionFlowStore.get("q_store")).toBe(INITIAL_FLOW);
    unsubscribe();
    expect(calls).toBe(2);
  });
});

describe("auto-advance after a pick (TON-45)", () => {
  const questions = [DB, STRICT, NAME];

  test("moves on from the step the pick was made on", () => {
    expect(advanceAfterPick(INITIAL_FLOW, questions, 0).step).toBe(1);
  });

  test("does nothing when the user already went to another step", () => {
    const jumped = goToStep(INITIAL_FLOW, questions, 2);
    expect(advanceAfterPick(jumped, questions, 0)).toBe(jumped);
    const back = goToStep(goToStep(INITIAL_FLOW, questions, 1), questions, 0);
    expect(advanceAfterPick(back, questions, 1)).toBe(back);
  });
});
