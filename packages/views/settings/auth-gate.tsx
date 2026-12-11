import * as React from "react";
import { useAuthMe } from "@ton618/core";
import { useLocation } from "react-router-dom";
import { SignInPage } from "./signin-page";

/** True when an error is the server's 401 (no session on a remote server). */
export function isUnauthorized(error: unknown): boolean {
  if (!error || typeof error !== "object") return false;
  const e = error as { status?: number; code?: string };
  return e.status === 401 || e.code === "unauthorized";
}

/**
 * Renders /signin bare (outside the app shell) and sends a signed-out browser there. Local
 * mode never 401s (the loopback caller is the local owner), so nothing changes locally.
 */
export function AuthGate({ children }: { children: React.ReactNode }): React.JSX.Element {
  const location = useLocation();
  const onSignIn = location.pathname === "/signin";
  const me = useAuthMe({ enabled: !onSignIn });
  const signedOut = !onSignIn && isUnauthorized(me.error);

  React.useEffect(() => {
    if (signedOut) {
      const back = `${location.pathname}${location.search}`;
      window.location.replace(`/signin?return=${encodeURIComponent(back)}`);
    }
  }, [signedOut, location.pathname, location.search]);

  if (onSignIn) return <SignInPage />;
  if (signedOut) return <SignInPage />;
  return <>{children}</>;
}
