import * as React from "react";
import { registerClientStateResetListener } from "@ton618/core";
import { useNavigation } from "../navigation";

/**
 * One click on Delete. Its answer can take seconds, or minutes when work is saved first, and the questions it leads to don't
 * name what they delete. So an answer may only ask when this is still the last deletion that the person started, and when they
 * are still on the page where they did (TON-430). The sidebar stays mounted on every page, so being mounted says neither.
 */
export interface DeletionAttempt {
  /** No other deletion was started or asked about since. */
  isLatest: () => boolean;
  /** The place that started it is there, and the address is still that page's: the person has not opened another one, drawn or not. */
  isOnPage: () => boolean;
  /** The place that started it is there. */
  isMounted: () => boolean;
}

let latest = 0;
const listeners = new Set<() => void>();

/**
 * The person now deals with another deletion, asked or started: questions about earlier ones close, and a late answer to one
 * of those asks nothing any more. Returns the number of this one.
 */
export function supersedeDeletions(): number {
  const attempt = ++latest;
  for (const listener of [...listeners]) listener();
  return attempt;
}

registerClientStateResetListener(() => void supersedeDeletions()); // another person or workspace: every question closes

/** Hears every new deletion, also one that is only asked about: a question about an earlier one closes. */
export function onDeletionStart(listener: () => void): () => void {
  listeners.add(listener);
  return () => void listeners.delete(listener);
}

/** Starts an attempt. Call it in the click. */
export function useStartDeletion(): () => DeletionAttempt {
  const { pathname, pathnameNow } = useNavigation();
  const here = React.useRef<string | null>(null);
  React.useLayoutEffect(() => {
    here.current = pathname;
    return () => void (here.current = null);
  }, [pathname]);
  return React.useCallback(() => {
    const attempt = supersedeDeletions();
    const page = here.current;
    return {
      isLatest: () => attempt === latest,
      isOnPage: () => page !== null && here.current === page && (pathnameNow?.() ?? page) === page,
      isMounted: () => here.current !== null,
    };
  }, [pathnameNow]);
}
