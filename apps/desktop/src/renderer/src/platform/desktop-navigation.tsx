import * as React from "react";
import {
  useLocation,
  useNavigate,
  useNavigationType,
} from "react-router-dom";
import { NavigationProvider, usePathnameNow, type NavigationAdapter } from "@ton618/views";
import { useTabStore } from "./tab-store";

export interface DesktopNavigationProviderProps {
  tabId: string;
  navigateRef?: React.MutableRefObject<((to: string) => void) | null>;
  children: React.ReactNode;
}

/**
 * Bridges a per-tab `MemoryRouter` into `@ton618/views`'s `NavigationAdapter`,
 * syncing route changes back into `useTabStore` and wiring Cmd/middle-click
 * `openInNewTab` directly to `useTabStore.openTab`.
 */
export function DesktopNavigationProvider({
  tabId,
  navigateRef,
  children,
}: DesktopNavigationProviderProps): React.JSX.Element {
  const location = useLocation();
  const navigate = useNavigate();
  const pathnameNow = usePathnameNow(location.pathname);
  const navigationType = useNavigationType();

  const pendingPopDeltaRef = React.useRef<number | undefined>(undefined);
  const lastSyncedKeyRef = React.useRef<string>(location.key);

  const canGoBack = useTabStore((state) => {
    const tab = state.tabs.find((item) => item.id === tabId);
    return (tab?.historyIndex ?? 0) > 0;
  });

  React.useEffect(() => {
    if (!navigateRef) return;
    navigateRef.current = (to: string) => {
      navigate(to);
    };
    return () => {
      navigateRef.current = null;
    };
  }, [navigate, navigateRef]);

  React.useEffect(() => {
    if (location.key === lastSyncedKeyRef.current) {
      return;
    }
    lastSyncedKeyRef.current = location.key;
    const fullPath = `${location.pathname}${location.search}${location.hash}`;
    const popDelta = pendingPopDeltaRef.current;
    pendingPopDeltaRef.current = undefined;
    useTabStore
      .getState()
      .syncTabNavigation(tabId, fullPath, navigationType, popDelta);
  }, [
    location.hash,
    location.key,
    location.pathname,
    location.search,
    navigationType,
    tabId,
  ]);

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
        pendingPopDeltaRef.current = -1;
        navigate(-1);
      },
      forward: () => {
        pendingPopDeltaRef.current = 1;
        navigate(1);
      },
      canGoBack,
      openInNewTab: (to: string) => {
        useTabStore
          .getState()
          .openTab(to, undefined, { dedupe: true, activate: true });
      },
    }),
    [canGoBack, location.hash, location.pathname, pathnameNow, navigate, searchParams],
  );

  return <NavigationProvider adapter={adapter}>{children}</NavigationProvider>;
}
