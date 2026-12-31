import * as React from "react";
import { sameScope } from "@ton618/core";
import { useNavigation } from "./index";

/** The page that a click was made on, asked again when its answer comes. */
export interface PageAtClick {
  /** The address is still that page's, or again: the answer may take the person elsewhere. Another page, drawn or not, is left alone. */
  isOpen: () => boolean;
  /** It is open and drawn too, so what opens over it now stays: questions close when another page is drawn. */
  isShown: () => boolean;
}

/**
 * An answer can take seconds, and the person may have opened another page by then: it must not take them away from there
 * (TON-538, TON-643). Call the result in the click, and ask it in the answer. It holds after its component is gone too.
 */
export function usePageAtClick(): () => PageAtClick {
  const { pathname, pathnameNow } = useNavigation();
  const drawn = React.useRef<string | null>(null);
  React.useLayoutEffect(() => {
    drawn.current = pathname;
    return () => void (drawn.current = null);
  }, [pathname]);
  return React.useCallback(() => {
    const page = drawn.current;
    const sameReader = sameScope();
    const isOpen = () => page !== null && sameReader() && (pathnameNow ? pathnameNow() : drawn.current) === page;
    return { isOpen, isShown: () => isOpen() && drawn.current === page };
  }, [pathnameNow]);
}

/** What follows an answer. `onPage`: the person still has the page of the click open, so it may take them elsewhere. */
export interface AfterAnswer<T> {
  done: (onPage: boolean, result: T) => void;
  failed: (err: Error) => void;
}

/**
 * Follows the answer to a click that can end on another page. Callbacks of `mutate` are dropped with their component, and
 * with them the message that something failed; these are not. Nothing is said after a change of person or workspace.
 */
export function useAfterAnswer(): <T>(answer: Promise<T>, then: AfterAnswer<T>) => void {
  const pageAtClick = usePageAtClick();
  return React.useCallback((answer, { done, failed }) => {
    const page = pageAtClick();
    const sameReader = sameScope();
    answer.then(
      (result) => { if (sameReader()) done(page.isOpen(), result); },
      (err: Error) => { if (sameReader()) failed(err); },
    );
  }, [pageAtClick]);
}
