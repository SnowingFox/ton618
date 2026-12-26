import * as React from "react";
import { toast } from "@ton618/ui";

/** One request that a step started. */
export interface StepWork {
  /** It ended well: `then` runs if its step is still open. If not, what is open now must stay as it is. */
  done: (then: () => void) => void;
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
    setPending(true);
    setError(null);
    return {
      done: (then) => {
        if (!here()) return;
        setPending(false);
        then();
      },
      failed: (what, err) => {
        const why = err instanceof Error ? err.message : "Something went wrong";
        if (!here()) {
          toast.error(what, { description: why });
          return;
        }
        setPending(false);
        setError(why);
      },
    };
  };

  return { pending, error, clearError: React.useCallback(() => setError(null), []), start };
}
