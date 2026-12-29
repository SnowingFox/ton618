import { afterEach, describe, expect, test } from "bun:test";
import { renderToStaticMarkup } from "react-dom/server";
import { extendableList } from "../common/extendable-list";
import { ONBOARDING_STEPS, STEP_NAMES } from "./onboarding-model";
import { settlePosition, shownSteps, stepAfter, type StepPosition } from "./onboarding-step-position";
import { onboardingSteps, ownStepId, type OnboardingStep } from "./onboarding-steps";
import { OnboardingFooter, type OnboardingFooterProps } from "./onboarding-wizard-nav";
import { stepFromSearch } from "./use-onboarding-position";

interface Step { id: string; order?: number; replaces?: string }
const a: Step = { id: "a", order: 10 };
const b: Step = { id: "b", order: 20 };
const c: Step = { id: "c", order: 30 };
const x: Step = { id: "x", order: 15 };
const list = (...added: Step[]) => {
  const steps = extendableList<Step>([a, b, c]);
  added.forEach(steps.add);
  return steps;
};
const says = (answers: Record<string, boolean | undefined>) => (step: Step) => (step.id in answers ? answers[step.id] : true);
const ids = (steps: readonly Step[]) => steps.map((step) => step.id).join(" ");
const at = (step: Step, entered = true): StepPosition<Step> => ({ step, entered });

describe("which steps count", () => {
  test("one that isn't known yet, or isn't for this person, doesn't; the one a person is on does", () => {
    expect(ids(shownSteps(list(x), says({ x: true })))).toBe("a x b c");
    expect(ids(shownSteps(list(x), says({ x: undefined })))).toBe("a b c");
    expect(ids(shownSteps(list(x), says({ x: false })))).toBe("a b c");
    expect(ids(shownSteps(list(x), says({ x: false }), x))).toBe("a x b c");
  });

  test("what takes the place of the current step waits until the person has left it", () => {
    const y: Step = { id: "y", replaces: "b" };
    const steps = list(y);
    expect(ids(shownSteps(steps, says({ y: undefined })))).toBe("a b c");
    expect(ids(shownSteps(steps, says({ y: true }), b))).toBe("a b c");
    expect(ids(shownSteps(steps, says({ y: true }), a))).toBe("a y c");
  });

  test("Back and Continue go to the neighbours that count now", () => {
    expect(stepAfter(list(x), says({ x: undefined }), a, 1)).toBe(b);
    expect(stepAfter(list(x), says({ x: true }), a, 1)).toBe(x);
    expect(stepAfter(list(x), says({ x: true }), b, -1)).toBe(x);
    expect(stepAfter(list(x), says({}), c, 1)).toBeUndefined();
    expect(stepAfter(list(x), says({}), a, -1)).toBeUndefined();
  });
});

describe("where a link leads", () => {
  test("it waits while the answer is unknown, then stays or goes to the neighbour", () => {
    const steps = list(x);
    const linked = at(x, false);
    expect(settlePosition(steps, says({ x: undefined }), linked)).toBe(linked);
    expect(settlePosition(steps, says({ x: true }), linked)).toEqual(at(x));
    expect(settlePosition(steps, says({ x: false }), linked)).toEqual(at(b));
    const last: Step = { id: "z", order: 90 };
    expect(settlePosition(list(last), says({ z: false }), at(last, false))).toEqual(at(c));
  });

  test("to a step whose stand-in with the same id isn't known yet: it waits for that one", () => {
    const own: Step = { id: "b", order: 20 };
    const linked = at(own, false);
    const answer = (own: boolean | undefined) => (step: Step) => (step === linked.step ? own : true);
    expect(settlePosition(list(own), answer(undefined), linked)).toBe(linked);
    expect(settlePosition(list(own), answer(true), linked)).toEqual(at(own));
    expect(settlePosition(list(own), answer(false), linked).step).toBe(b);
  });

  test("an answer that comes later moves nobody", () => {
    const here = at(x);
    for (const answer of [undefined, false, true]) expect(settlePosition(list(x), says({ x: answer }), here)).toBe(here);
  });

  test("to a replaced step: to what stands in its place", () => {
    const y: Step = { id: "y", replaces: "b" };
    expect(settlePosition(list(y), says({}), at(b, false))).toEqual(at(y));
    expect(settlePosition(list(y), says({ y: false }), at(b, false))).toEqual(at(b));
    expect(settlePosition(list(y), says({ y: false }), at(y, false))).toEqual(at(b));
  });
});

describe("onboardingSteps", () => {
  const undo: (() => void)[] = [];
  afterEach(() => undo.splice(0).forEach((back) => back()));
  const added: OnboardingStep = { id: "acme", name: "Acme", order: 35, Step: () => null };

  test("the wizard's own six, with the numbers that links use", () => {
    expect(onboardingSteps.all().map((s) => [s.id, s.name])).toEqual(
      Object.keys(ONBOARDING_STEPS).map((id, i) => [id, STEP_NAMES[i]!]),
    );
  });

  test("a number keeps its step when one is added in between; every id works", () => {
    undo.push(onboardingSteps.add(added));
    for (const [id, n] of Object.entries(ONBOARDING_STEPS)) {
      expect(stepFromSearch(`?step=${n}`)?.id).toBe(id);
      expect(stepFromSearch(`?step=${id}`)?.id).toBe(id);
    }
    expect(stepFromSearch("?step=acme&acme=connected")).toBe(added);
    for (const search of ["", "?step=", "?step=0", "?step=7", "?step=1.5", "?step=nope", "?other=1"]) {
      expect(stepFromSearch(search)).toBeUndefined();
    }
  });

  test("a step that replaces an own one with its id isn't treated as the own one", () => {
    const github = onboardingSteps.find("github")!;
    expect(ownStepId(github)).toBe("github");
    expect(ownStepId({ ...github, name: "Forge" })).toBeNull();
  });
});

describe("the footer", () => {
  const footer = (over: Partial<OnboardingFooterProps>) =>
    renderToStaticMarkup(
      <OnboardingFooter step={2} stepId={null} done={undefined} isLast={false} canAdvance official={false} included={false}
        billingLoading={false} submittingPlan={null} onBack={() => undefined} onNext={() => undefined} {...over} />,
    ).replace(/<[^>]+>/g, "|").replace(/\|+/g, "|");

  test("an added step: Skip for now until it is done, then Continue", () => {
    expect(footer({})).toBe("|Back|Skip for now|");
    expect(footer({ done: false })).toBe("|Back|Skip for now|");
    expect(footer({ done: true })).toBe("|Back|Continue|");
  });

  test("the wizard's own steps have the buttons they always had", () => {
    expect(footer({ step: 1, stepId: "workspace", done: true })).toBe("|Continue|");
    expect(footer({ stepId: "profile", done: true })).toBe("|Back|Continue|");
    expect(footer({ stepId: "device", done: false })).toBe("|Back|Skip for now|");
    expect(footer({ stepId: "device", done: true })).toBe("|Back|Continue|");
    expect(footer({ stepId: "models", done: true, official: true })).toBe("|Back|Skip|, use TON 618 credits|Continue|");
    expect(footer({ stepId: "github", done: true })).toBe("|Back|Continue|");
    expect(footer({ stepId: "plan", done: true, isLast: true })).toBe("|Back|Skip for now|, stay on Free|");
  });

  test("as the last step it finishes; Plan before it doesn't say Finish", () => {
    expect(footer({ done: true, isLast: true })).toBe("|Back|Finish setup|");
    expect(footer({ done: undefined, isLast: true, submittingPlan: "free" })).toBe("|Back|Finishing…|");
    expect(footer({ stepId: "plan", done: true, isLast: true, included: true })).toBe("|Back|Finish setup|");
    expect(footer({ stepId: "plan", done: true, isLast: false, included: true })).toBe("|Back|Continue|");
  });
});
