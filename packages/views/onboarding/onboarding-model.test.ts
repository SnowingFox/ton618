import { describe, expect, test } from "bun:test";
import { ONBOARDING_STEPS as S, nextStep, onboardingSteps } from "./onboarding-model";

describe("the steps of the onboarding (TON-535)", () => {
  const all = onboardingSteps({ skills: true, plan: true });
  const few = onboardingSteps({ skills: false, plan: false });

  test("a step where nothing can be done isn't one", () => {
    expect(all).toEqual([1, 2, 3, 4, 5, 6, 7]);
    expect(few).toEqual([S.workspace, S.profile, S.device, S.models, S.github]);
  });

  test("forward and back leave out what isn't there, and stay at the ends", () => {
    expect([nextStep(few, S.models, 1), nextStep(few, S.github, -1)]).toEqual([S.github, S.models]);
    expect([nextStep(few, S.github, 1), nextStep(few, S.workspace, -1)]).toEqual([S.github, S.workspace]);
  });

  test("an older address of a step that is gone leads to the next one, or to the last", () => {
    expect([nextStep(few, S.skills, 1), nextStep(few, S.plan, 1)]).toEqual([S.github, S.github]);
  });
});
