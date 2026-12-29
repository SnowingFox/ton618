import { tallySteps, type SetupProgress, type SetupStep } from "./setup-progress";

export interface SetupCardInput {
  /** The card's own steps. */
  progress: SetupProgress;
  /** Every request behind them has an answer or has failed. */
  settled: boolean;
  /** The added items this person has. */
  items: readonly SetupStep[];
  /** Whether it is known which cards the person closed. */
  closedKnown: boolean;
  /** The person closed "Finish setting up". */
  closed: boolean;
  /** Opened from the avatar menu. */
  forced?: boolean;
  /** "Connect your GitHub" stands there instead of the card's own steps. */
  ownGitHub?: boolean;
}

export interface SetupCard {
  /** Every step this person has, closed card or not; what the avatar menu counts. null = not known yet. */
  all: SetupProgress | null;
  /** What the card shows; null = no card. */
  shown: SetupProgress | null;
  closable: boolean;
  /** The Magpie card has to wait: these steps come first. */
  first: boolean;
}

/** Required ones first, then by their place. */
function inOrder(steps: readonly SetupStep[]): SetupStep[] {
  const place = (step: SetupStep) => step.order ?? Number.POSITIVE_INFINITY;
  const byPlace = (a: SetupStep, b: SetupStep) => (place(a) === place(b) ? 0 : place(a) - place(b)); // stable
  return [...steps.filter((s) => s.required).sort(byPlace), ...steps.filter((s) => !s.required).sort(byPlace)];
}

export function resolveSetupCard({ progress, settled, items, closedKnown, closed, forced = false, ownGitHub = false }: SetupCardInput): SetupCard {
  const required = items.filter((item) => item.required);
  const open = required.some((item) => !item.done);
  // A failed request behind the card's own steps doesn't hide what is required.
  const onlyRequired = !progress.ready && settled && open;
  const all = progress.ready ? tallySteps(inOrder([...progress.steps, ...items])) : onlyRequired ? tallySteps(inOrder(required)) : null;
  if (!all || !closedKnown) return { all, shown: null, closable: false, first: true };
  if (open) {
    const rest = !ownGitHub && (forced || !closed);
    return { all, shown: rest ? all : tallySteps(inOrder(required)), closable: false, first: true };
  }
  const first = !all.complete && !closed;
  return { all, shown: !ownGitHub && (forced || first) ? all : null, closable: true, first };
}
