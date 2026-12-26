import * as React from "react";

interface Question {
  ask: () => boolean | Promise<boolean>;
}

/** Leaves the open step: at once, or after its answer. */
export type Leave = (go: () => void) => void;

/** Lets a step have a say before the dialog leaves it. It belongs to one visit of the step and ends with it. */
export function useLeaveQuestion() {
  const current = React.useRef<Question | null>(null);
  const open = React.useRef<Question | null>(null); // its answer is awaited
  React.useEffect(
    () => () => {
      current.current = null;
      open.current = null;
    },
    [],
  );

  const askBeforeLeaving = React.useCallback((ask: Question["ask"]) => {
    const question = { ask };
    current.current = question;
    return () => {
      if (current.current === question) current.current = null;
    };
  }, []);

  const leave = React.useCallback<Leave>((go) => {
    const question = current.current;
    if (!question) return go();
    if (open.current === question) return; // not twice
    const answer = question.ask();
    if (typeof answer === "boolean") {
      if (answer) go();
      return;
    }
    open.current = question;
    const done = (yes: boolean) => {
      if (open.current !== question) return;
      open.current = null;
      // One that was taken back or replaced meanwhile doesn't speak for the step any more.
      if (yes && current.current === question) go();
    };
    answer.then(done, () => done(false));
  }, []);

  return { askBeforeLeaving, leave };
}
