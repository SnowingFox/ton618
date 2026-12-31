import * as React from "react";
import { useLocation, useNavigate } from "react-router-dom";
import { NavigationProvider, type NavigationAdapter } from "./index";
import { usePathnameNow } from "./router-address";

/** NavigationAdapter over react-router (BrowserRouter), for the web hosts of the app. */
export function WebNavigationProvider({
  children,
}: {
  children: React.ReactNode;
}): React.JSX.Element {
  const location = useLocation();
  const navigate = useNavigate();
  const pathnameNow = usePathnameNow(location.pathname);

  const searchParams = React.useMemo(
    () => new URLSearchParams(location.search),
    [location.search],
  );

  const adapter = React.useMemo<NavigationAdapter>(
    () => ({
      pathname: location.pathname,
      pathnameNow,
      searchParams,
      hash: location.hash,
      push: (to: string) => {
        navigate(to);
      },
      replace: (to: string) => {
        navigate(to, { replace: true });
      },
      back: () => {
        navigate(-1);
      },
      forward: () => {
        navigate(1);
      },
      canGoBack:
        typeof window !== "undefined" ? window.history.length > 1 : false,
      openInNewTab: (to: string) => {
        if (typeof window !== "undefined") {
          window.open(to, "_blank", "noopener,noreferrer");
        }
      },
    }),
    [location.pathname, pathnameNow, location.hash, searchParams, navigate],
  );

  return <NavigationProvider adapter={adapter}>{children}</NavigationProvider>;
}
