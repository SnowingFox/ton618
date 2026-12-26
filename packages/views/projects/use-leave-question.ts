import * as React from "react";

type Ask = () => boolean | Promise<boolean>;

/** Lets the open step have a say before the dialog leaves it. `step` says which one is open. */
export function useLeaveQuestion(step: string) {
  const current = React.useRef<Ask | null>(null);
  const waiting = React.useRef(false);
  // An answer counts only for the step that was asked, and only while the dialog is open.
  const visit = React.useRef({});
  React.useEffect(() => {
    visit.current = {};
    waiting.current = false;
    return () => void (visit.current = {});
  }, [step]);

  const askBeforeLeaving = React.useCallback((ask: Ask) => {
    current.current = ask;
    return () => {
      if (current.current === ask) current.current = null;
    };
  }, []);

  /** Leaves at once, or after the answer. While one question is open, there is no second one. */
  const leave = React.useCallback((go: () => void) => {
    if (!current.current) return go();
    if (waiting.current) return;
    const answer = current.current();
    if (typeof answer === "boolean") {
      if (answer) go();
      return;
    }
    waiting.current = true;
    const asked = visit.current;
    const done = (yes: boolean) => {
      if (asked !== visit.current) return;
      waiting.current = false;
      if (yes) go();
    };
    answer.then(done, () => done(false));
  }, []);

  return { askBeforeLeaving, leave };
}
