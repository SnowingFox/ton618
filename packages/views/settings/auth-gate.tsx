import * as React from "react";
import { useLocation, useNavigate } from "react-router-dom";
import { requestCacheClear, resetClientStateForAuthChange, useAuthMe, useAuthProviders, useCacheClearRetry, useCore, useSessionWatch } from "@ton618/core";
import { DotGridLoader, Ton618Mark } from "@ton618/ui";
import {
  DISMISSED_INVITES_STORAGE_KEY,
  InvitationsPage,
} from "../onboarding/invitations-page";
import { rememberForAfterOnboarding } from "../onboarding/after-onboarding";
import { captureInviteToken, INVITE_LINK_PATH } from "../onboarding/invite-link-model";
import { InviteLinkPage } from "../onboarding/invite-link-page";
import { OnboardingPage } from "../onboarding/onboarding-page";
import {
  matchStandalonePreviewId,
  StandalonePreviewPage,
} from "../previews/standalone-preview-page";
import { CliAuthPage } from "./cli-auth-page";
import { LarkBindPage } from "./lark-bind-page";
import { SignInPage } from "./signin-page";
import { signInPath } from "./use-sign-out";

/** True when an error is the server's 401 (no session on a remote server). */
export function isUnauthorized(error: unknown): boolean {
  if (!error || typeof error !== "object") return false;
  const e = error as { status?: number; code?: string };
  return e.status === 401 || e.code === "unauthorized";
}

function hasDismissedInvitations(): boolean {
  try {
    return sessionStorage.getItem(DISMISSED_INVITES_STORAGE_KEY) === "1";
  } catch {
    return false;
  }
}

function AuthCheckSplash(): React.JSX.Element {
  return (
    <div className="flex min-h-dvh w-full flex-col items-center justify-center gap-4 bg-bg text-foreground">
      <Ton618Mark size={32} className="text-foreground" />
      <DotGridLoader size={14} label="Checking session" />
    </div>
  );
}

/**
 * Renders bare full-screen auth/onboarding routes (/signin, /cli-auth, /invitations,
 * /onboarding, /lark/bind, /invite) outside the app shell and routes remote users through sign-in,
 * pending invitations, and onboarding. Local mode never interrupts normal app usage.
 */
export function AuthGate({
  children,
}: {
  children: React.ReactNode;
}): React.JSX.Element {
  const location = useLocation();
  const navigate = useNavigate();

  const pathname = location.pathname;
  const standalonePreviewId = matchStandalonePreviewId(pathname);
  const onSignIn = pathname === "/signin";
  const onCliAuth = pathname === "/cli-auth";
  const onInvitations = pathname === "/invitations";
  const onOnboarding = pathname === "/onboarding";
  const onLarkBind = pathname === "/lark/bind";
  const onInviteLink = pathname === INVITE_LINK_PATH;
  const onProtectedBareRoute = onCliAuth || onInvitations || onOnboarding || onLarkBind || onInviteLink;

  const providers = useAuthProviders({
    enabled: !onSignIn && !standalonePreviewId,
    retry: false,
  });
  const me = useAuthMe({
    enabled: !onSignIn,
  });

  const signedOut = !onSignIn && !standalonePreviewId && !me.isFetching && isUnauthorized(me.error);
  const isRemoteMode = Boolean(providers.data && !providers.data.localMode);

  const shouldRedirectToInvitations =
    !onSignIn &&
    !standalonePreviewId &&
    !onProtectedBareRoute &&
    isRemoteMode &&
    Boolean(me.data) &&
    (me.data?.pendingInvitationsCount ?? 0) > 0 &&
    !hasDismissedInvitations();

  const shouldRedirectToOnboarding =
    !onSignIn &&
    !standalonePreviewId &&
    !onProtectedBareRoute &&
    isRemoteMode &&
    Boolean(me.data) &&
    !shouldRedirectToInvitations &&
    !me.data?.onboardedAt;

  /** Who has onboarding still to do. */
  const newPerson = me.data && !me.data.onboardedAt ? me.data.userId : undefined;

  const { api, queryClient, workspaceWs } = useCore();
  useCacheClearRetry();
  const hadSession = Boolean(me.data);
  const goToSignIn = React.useCallback(() => {
    // An invite link's token rides in the fragment: keep it in this tab (sessionStorage)
    // before sign-in, so the return path below is just /invite (TON-197).
    if (location.pathname === INVITE_LINK_PATH) captureInviteToken();
    if (hadSession) {
      // The session ended while this tab was in use: nothing of it may show for the next person.
      requestCacheClear(api);
      resetClientStateForAuthChange({ queryClient, workspaceWs });
    }
    navigate(signInPath(location), { replace: true });
  }, [location, navigate, hadSession, api, queryClient, workspaceWs]);
  useSessionWatch(hadSession && !onSignIn && !standalonePreviewId, goToSignIn);

  React.useEffect(() => {
    if (signedOut) {
      goToSignIn();
      return;
    }
    if ((shouldRedirectToInvitations || shouldRedirectToOnboarding) && newPerson) rememberForAfterOnboarding(newPerson, pathname);
    if (shouldRedirectToInvitations) {
      navigate("/invitations", { replace: true });
      return;
    }
    if (shouldRedirectToOnboarding) {
      navigate("/onboarding", { replace: true });
    }
  }, [
    signedOut,
    goToSignIn,
    shouldRedirectToInvitations,
    shouldRedirectToOnboarding,
    newPerson,
    pathname,
    navigate,
  ]);

  if (standalonePreviewId) return <StandalonePreviewPage previewId={standalonePreviewId} />;
  if (onSignIn) return <SignInPage />;
  if (signedOut) return <SignInPage />;

  if (onProtectedBareRoute) {
    if (me.isLoading) return <AuthCheckSplash />;
    if (onCliAuth) return <CliAuthPage />;
    if (onLarkBind) return <LarkBindPage />;
    if (onInviteLink) return <InviteLinkPage />;
    if (onInvitations) return <InvitationsPage />;
    return <OnboardingPage />;
  }

  if (shouldRedirectToInvitations || shouldRedirectToOnboarding) {
    return <AuthCheckSplash />;
  }

  // The app shell (and its ~20 queries) mounts only once the session answered: a signed-out
  // visit no longer fires every shell query against 401s before the redirect (TON-130 F10).
  // Cached `me` (a revisit, the desktop app) renders straight away.
  if (!me.data && (me.isLoading || isUnauthorized(me.error))) {
    return <AuthCheckSplash />;
  }

  return <>{children}</>;
}
