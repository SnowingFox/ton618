import * as React from "react";
import { sameScope } from "@ton618/core";
import { projectNotice } from "./project-notices";

/** One request that a step started. Nothing of it reaches another person or workspace. */
export interface StepWork {
  /** The person and the workspace are still those who started it. */
  sameReader: () => boolean;
  /** It ended well: `say` hears whether its step is still open, and `then` runs if it is. If not, what is open now must stay as it is. */
  done: (say: (here: boolean) => void, then: () => void) => void;
  /** It failed: the step says why, or a note does if the step was left. */
  failed: (what: string, err: unknown) => void;
}

/**
 * What the steps of the New project dialog do on the server. A person can go back, or close the dialog and open it again,
 * while a request still runs. `pending` and `error` belong to the visit of the step that is open. `step` says which one is.
 */
export function useStepWork(step: string) {
  const [pending, setPending] = React.useState(false);
  const [error, setError] = React.useState<string | null>(null);
  const visit = React.useRef({});
  React.useEffect(
    () => () => {
      visit.current = {};
      setPending(false);
    },
    [step],
  );

  const start = (): StepWork => {
    const mine = visit.current;
    const here = () => visit.current === mine;
    const sameReader = sameScope();
    setPending(true);
    setError(null);
    return {
      sameReader,
      done: (say, then) => {
        if (here()) setPending(false);
        if (!sameReader()) return;
        say(here());
        if (here()) then();
      },
      failed: (what, err) => {
        if (here()) setPending(false);
        if (!sameReader()) return;
        const why = err instanceof Error ? err.message : "Something went wrong";
        if (here()) setError(why);
        else projectNotice("error", what, why);
      },
    };
  };

  return { pending, error, clearError: React.useCallback(() => setError(null), []), start };
}
