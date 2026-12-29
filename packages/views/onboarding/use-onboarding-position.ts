import * as React from "react";
import { useLocation } from "react-router-dom";
import { ONBOARDING_STEPS } from "./onboarding-model";
import { settlePosition, shownSteps, stepAfter, stepWithId, type StepPosition } from "./onboarding-step-position";
import { onboardingSteps, type OnboardingStep } from "./onboarding-steps";

const stepParam = (search: string) => new URLSearchParams(search).get("step");

/** The step that `?step=` names: 1 to 6 are the wizard's own steps, wherever they stand now, and any id is its step. */
export function stepFromSearch(search: string): OnboardingStep | undefined {
  const raw = stepParam(search);
  if (!raw) return undefined;
  const own = Object.entries(ONBOARDING_STEPS).find(([, n]) => n === Number(raw));
  return stepWithId(onboardingSteps, own ? own[0] : raw);
}

/** One visit to a step; coming back to the step is another one. */
export type OnboardingVisit = StepPosition<OnboardingStep>;

export interface OnboardingPosition {
  visit: OnboardingVisit;
  /** Its place among the steps that count, from 1. */
  number: number;
  total: number;
  /** `?step=` named it, and it isn't known yet whether this person gets it. */
  pending: boolean;
  /** Read when it is called, so a callback that a step kept still finds the right neighbour. */
  neighbour: (from: OnboardingStep, by: 1 | -1) => OnboardingStep | undefined;
  /** Whether this visit still lasts. */
  isAt: (visit: OnboardingVisit) => boolean;
  goTo: (step: OnboardingStep) => void;
  goToNumber: (n: number) => void;
}

export function useOnboardingPosition(): OnboardingPosition {
  const { search } = useLocation();
  const [steps] = React.useState(onboardingSteps.every); // kept: each may bring a hook
  const answers = new Map<OnboardingStep, boolean | undefined>();
  for (const step of steps) answers.set(step, step.useShown ? step.useShown() : true);
  const answer = (step: OnboardingStep) => answers.get(step);

  const [at, setAt] = React.useState<OnboardingVisit>(() => ({
    step: stepFromSearch(search) ?? shownSteps(onboardingSteps, answer)[0]!,
    entered: false,
  }));
  const settled = settlePosition(onboardingSteps, answer, at);
  if (settled !== at) setAt(settled);

  const latest = React.useRef({ answer, visit: settled });
  latest.current = { answer, visit: settled };
  // At once, not with the next render: a second call before it counts from here.
  const enter = React.useCallback((visit: OnboardingVisit) => {
    const { visit: now } = latest.current;
    if (now.entered && now.step === visit.step) return; // there already
    latest.current.visit = visit;
    setAt(visit);
  }, []);

  // Only `step` moves the person: a step that signs in elsewhere takes its own parameters off the address when it is back.
  const named = stepParam(search);
  const prevNamed = React.useRef(named);
  React.useEffect(() => {
    if (prevNamed.current === named) return;
    prevNamed.current = named;
    const step = stepFromSearch(search);
    if (step) enter({ step, entered: false });
  }, [named, search, enter]);

  const all = shownSteps(onboardingSteps, answer, settled.step);
  const goTo = React.useCallback((step: OnboardingStep) => enter({ step, entered: true }), [enter]);
  const neighbour = React.useCallback(
    (from: OnboardingStep, by: 1 | -1) => stepAfter(onboardingSteps, latest.current.answer, from, by),
    [],
  );
  const isAt = React.useCallback((visit: OnboardingVisit) => latest.current.visit === visit, []);

  return {
    visit: settled,
    number: all.indexOf(settled.step) + 1,
    total: all.length,
    pending: !settled.entered,
    neighbour,
    isAt,
    goTo,
    goToNumber: (n) => {
      const step = all[n - 1];
      if (step) goTo(step);
    },
  };
}
