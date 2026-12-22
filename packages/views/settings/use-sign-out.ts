import * as React from "react";
import { useLocation, useNavigate } from "react-router-dom";
import { isOffline, isSomebodyElseHere, useLogout, useWorkspaceStore } from "@ton618/core";
import { toast } from "@ton618/ui";

const TOAST_ID = "sign-out";
/** A sign-out that takes longer than this says that it is working. */
const SLOW_MS = 700;

/** The sign-in page, coming back to this page afterwards. */
export function signInPath(location: { pathname: string; search: string }): string {
  return `/signin?return=${encodeURIComponent(`${location.pathname}${location.search}`)}`;
}

/**
 * The one way out for every "Log out" (TON-383): ends the session on the server, then shows the
 * sign-in page. When the server could not end it, the person stays where they are and is told.
 */
export function useSignOut({ returnHere = true, onSignedOut }: { returnHere?: boolean; onSignedOut?: () => void } = {}): {
  signOut: () => void;
  pending: boolean;
} {
  const logout = useLogout();
  const navigate = useNavigate();
  const location = useLocation();
  const busy = React.useRef(false);

  const signOut = () => {
    if (busy.current) return;
    busy.current = true;
    const leaving = useWorkspaceStore.getState().lastUserId;
    const offline = isOffline();
    const slow = setTimeout(() => toast.loading("Logging out…", { id: TOAST_ID }), SLOW_MS);
    // A promise, not mutate() callbacks: those are dropped when the menu it came from unmounts.
    logout
      .mutateAsync()
      .then(
        () => {
          toast.dismiss(TOAST_ID);
          if (isSomebodyElseHere(leaving)) return; // a late answer: this page is theirs now
          onSignedOut?.();
          navigate(returnHere ? signInPath(location) : "/signin", { replace: true });
        },
        () =>
          offline
            ? toast.error("You're offline", { id: TOAST_ID, description: "You're still signed in. Log out again when you're back online." })
            : toast.error("Couldn't log out", {
                id: TOAST_ID,
                description: "The server didn't confirm that your session ended, so you may still be signed in. Try again.",
              }),
      )
      .finally(() => {
        clearTimeout(slow);
        busy.current = false;
      });
  };
  return { signOut, pending: logout.isPending };
}
