import * as React from "react";

export interface NavigationAdapter {
  /** The path of the page that is drawn. A new page is drawn a moment after its address is there, on a slow computer much later. */
  pathname: string;
  /** The path in the address at this moment. Ask it when an answer comes late: `pathname` can still be the page that was left. */
  pathnameNow?: () => string;
  searchParams: URLSearchParams;
  hash: string;
  push: (to: string) => void;
  replace: (to: string) => void;
  back: () => void;
  forward: () => void;
  canGoBack?: boolean;
  openInNewTab?: (to: string) => void;
}

const NavigationContext = React.createContext<NavigationAdapter | null>(null);

export interface NavigationProviderProps {
  adapter: NavigationAdapter;
  children: React.ReactNode;
}

export function NavigationProvider({
  adapter,
  children,
}: NavigationProviderProps): React.JSX.Element {
  return (
    <NavigationContext.Provider value={adapter}>
      {children}
    </NavigationContext.Provider>
  );
}

export function useNavigation(): NavigationAdapter {
  const ctx = React.useContext(NavigationContext);
  if (!ctx) {
    throw new Error("useNavigation must be used within a <NavigationProvider>");
  }
  return ctx;
}

/** Like `useNavigation`, but returns `null` outside a provider (error fallbacks). */
export function useOptionalNavigation(): NavigationAdapter | null {
  return React.useContext(NavigationContext);
}

export interface AppLinkProps
  extends Omit<React.AnchorHTMLAttributes<HTMLAnchorElement>, "href"> {
  to: string;
  replace?: boolean;
}

export const AppLink = React.forwardRef<HTMLAnchorElement, AppLinkProps>(
  function AppLink(
    { to, replace = false, onClick, target, ...props },
    ref,
  ) {
    const nav = useNavigation();

    const handleClick = (event: React.MouseEvent<HTMLAnchorElement>) => {
      onClick?.(event);
      if (event.defaultPrevented) return;
      if (target && target !== "_self") return;

      const isModified =
        event.metaKey || event.ctrlKey || event.shiftKey || event.altKey;

      if (isModified || event.button === 1) {
        if (nav.openInNewTab) {
          event.preventDefault();
          nav.openInNewTab(to);
        }
        return;
      }

      if (event.button !== 0) return;

      event.preventDefault();
      if (replace) {
        nav.replace(to);
      } else {
        nav.push(to);
      }
    };

    const handleAuxClick = (event: React.MouseEvent<HTMLAnchorElement>) => {
      props.onAuxClick?.(event);
      if (event.defaultPrevented) return;
      if (event.button === 1 && nav.openInNewTab) {
        event.preventDefault();
        nav.openInNewTab(to);
      }
    };

    return (
      <a
        ref={ref}
        href={to}
        target={target}
        onClick={handleClick}
        onAuxClick={handleAuxClick}
        {...props}
      />
    );
  },
);

export {
  CAPTAINS_STATIC_SEGMENTS,
  botIdFromPathname,
  captainRoutePath,
  chatRouteKindFromPathname,
  isPathnameForThread,
  resolveThreadRouteRedirect,
  threadRoutePath,
  workstreamRoutePath,
  type ThreadRouteKind,
  type ThreadRouteTarget,
} from "./thread-route";

