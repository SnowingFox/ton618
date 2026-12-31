import * as React from "react";
import { UNSAFE_NavigationContext as RouterContext } from "react-router-dom";

/**
 * Reads the path that the router is at now. `useLocation` says which page is drawn, and the router draws a new page as a
 * transition, so it lags behind (TON-538). The router's history knows at once, in a browser and in a tab of the desktop app.
 * Empty once the router is gone: the desktop app has one for the open tab only, and another tab is another page.
 */
export function usePathnameNow(drawn: string): () => string {
  const history = React.useContext(RouterContext).navigator as { location?: { pathname: string } };
  const last = React.useRef<string | null>(drawn);
  React.useLayoutEffect(() => {
    last.current = drawn;
    return () => void (last.current = null);
  }, [drawn]);
  return React.useCallback(() => (last.current === null ? "" : (history.location?.pathname ?? last.current)), [history]);
}
