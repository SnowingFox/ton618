import type { ExtendableList, ListEntry } from "../common/extendable-list";

/** What a step's `useShown` says: undefined while it isn't known yet. */
export type StepAnswer<T> = (step: T) => boolean | undefined;

/**
 * One visit to a step: each time the person comes to it, there is a new one. A step they have seen (`entered`) stays until
 * they leave it, whatever its `useShown` says later.
 */
export interface StepPosition<T> {
  step: T;
  entered: boolean;
}

/**
 * The steps that count, in their order: those known to be shown, and `held`. A step that takes the place of `held` waits
 * until the person has left it.
 */
export function shownSteps<T extends ListEntry>(steps: ExtendableList<T>, answer: StepAnswer<T>, held?: T): readonly T[] {
  const waiting = new Set<T>();
  for (;;) {
    const view = steps.without((step) => step !== held && (answer(step) !== true || waiting.has(step)));
    const all = view.all();
    const taker = held && !all.includes(held) ? all.find((step) => view.replacedBy(step.id).includes(held)) : undefined;
    if (!taker) return all;
    waiting.add(taker);
  }
}

/** The step `by` places further among those that count, seen from `from`. */
export function stepAfter<T extends ListEntry>(steps: ExtendableList<T>, answer: StepAnswer<T>, from: T, by: 1 | -1): T | undefined {
  const all = shownSteps(steps, answer, from);
  return all[all.indexOf(from) + by];
}

/** The entry with this id, also one that isn't shown. */
export function stepWithId<T extends ListEntry>(steps: ExtendableList<T>, id: string): T | undefined {
  return steps.find(id) ?? steps.every().findLast((step) => step.id === id);
}

/** Follows a position once the answers are there: to what took the step's place, or to its neighbour when it isn't shown. */
export function settlePosition<T extends ListEntry>(steps: ExtendableList<T>, answer: StepAnswer<T>, at: StepPosition<T>): StepPosition<T> {
  if (at.entered) return at;
  const { step } = at;
  // An entry may stand in for another one with the same id: until that is known, neither of them is shown.
  const named = steps.without((other) => answer(other) === false).find(step.id);
  if (named && answer(named) === undefined) return at;
  const view = steps.without((other) => answer(other) !== true);
  const now = view.find(step.id) ?? view.all().find((other) => view.replacedBy(other.id).some(({ id }) => id === step.id));
  if (now) return { step: now, entered: true };
  if (answer(step) === undefined) return at;
  const instead =
    (step.replaces ? view.find(step.replaces) : undefined) ?? stepAfter(steps, answer, step, 1) ?? stepAfter(steps, answer, step, -1);
  return instead ? { step: instead, entered: true } : at;
}
