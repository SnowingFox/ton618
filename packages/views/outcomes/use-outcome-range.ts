import * as React from "react";
import { readStoredRange, storeRange, type OutcomeRange } from "./outcome-model";

const listeners = new Set<(r: OutcomeRange) => void>();

/** The date range for outcome charts and deltas, remembered per browser (localStorage). */
export function useOutcomeRange(): [OutcomeRange, (r: OutcomeRange) => void] {
  const [range, setRange] = React.useState<OutcomeRange>(() => readStoredRange());
  React.useEffect(() => {
    const on = (r: OutcomeRange) => setRange(r);
    listeners.add(on);
    return () => {
      listeners.delete(on);
    };
  }, []);
  const set = React.useCallback((r: OutcomeRange) => {
    storeRange(r);
    for (const l of listeners) l(r);
  }, []);
  return [range, set];
}
