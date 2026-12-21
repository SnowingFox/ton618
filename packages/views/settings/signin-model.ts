import type { AuthProviders } from "@ton618/core";

/** Docs page that explains how a server turns sign-in methods on (Account > Teams & sign-in). */
export const SIGNIN_DOCS_URL = "https://docs-ton618.ai-skills.sh/docs/account/teams#sign-in-methods";

/** What the /signin page shows for the server's GET /api/auth/providers. */
export interface SignInLayout {
  /** GitHub button (always first). */
  github: boolean;
  /** Google button (second, same weight as GitHub). */
  google: boolean;
  /** Generic OIDC / OAuth2 SSO button (configured via TON618_SSO_*). */
  sso: boolean;
  /** Display label for the SSO provider (default "SSO"). */
  ssoName: string;
  /** The 6-digit email code form. Only when the server offers it (TON618_EMAIL_SIGNIN). */
  email: boolean;
  /** Username + password form (TON618_PASSWORD_SIGNIN, a testing convenience). */
  password: boolean;
  /** "or" between the OAuth buttons and the email/password form: only when both are shown. */
  divider: boolean;
  /** "Local dev mode: the code is in the server log": email on through dev_log. */
  devLogNote: boolean;
  /** No method at all: the "No sign-in methods" card. */
  empty: boolean;
}

export function signInLayout(providers: AuthProviders | undefined): SignInLayout {
  const github = providers?.github === true;
  const google = providers?.google === true;
  const sso = providers?.sso === true;
  const ssoName = providers?.ssoName?.trim() || "SSO";
  // Email shows only when the server says so; a missing field (older server) means off.
  const email = providers?.email === true;
  const password = providers?.password === true;
  const oauth = github || google || sso;
  return {
    github,
    google,
    sso,
    ssoName,
    email,
    password,
    divider: oauth && (email || password),
    devLogNote: email && providers?.emailProvider === "dev_log",
    empty: !oauth && !email && !password,
  };
}

/** Sign-in error codes (`/signin?error=…`) from the Google, SSO, and shared provisioning paths. */
export function providerSignInError(code: string | null | undefined): string | null | undefined {
  switch (code) {
    case "google_access_denied":
      return "Google sign-in was cancelled.";
    case "google_exchange_failed":
      return "Google sign-in could not be completed. Your Google account needs a verified email. Try again.";
    case "google_not_configured":
      return "Google sign-in is not configured on this server.";
    case "sso_access_denied":
      return "SSO sign-in was cancelled.";
    case "sso_exchange_failed":
      return "SSO sign-in could not be completed. Try again.";
    case "sso_not_configured":
      return "SSO sign-in is not configured on this server.";
    case "sso_not_allowed":
      return "Your account isn’t on the SSO allowlist for this server. Ask an administrator for access.";
    case "email_in_use":
      return "That email already belongs to an account that hasn't verified it. Sign in the way you first did, or ask the workspace owner for help.";
    case "provision_failed":
      return "Could not create your workspace account. Try again.";
    case "session_failed":
      return "Could not start a session. Try again.";
    default:
      return undefined; // not ours: fall through to the GitHub messages
  }
}
