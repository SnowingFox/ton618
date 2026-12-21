import type { GitHubAppManifestForm, GitHubInstallation } from "@ton618/core";

/**
 * GitHub's manifest flow is a browser form POST to github.com with a `manifest` field
 * (docs: registering-a-github-app-from-a-manifest). Build that form in the page and submit
 * it; nothing is sent from ton618's server.
 */
export function submitManifestForm(form: GitHubAppManifestForm, doc: Document = document): HTMLFormElement {
  const el = doc.createElement("form");
  el.method = "post";
  el.action = form.postUrl;
  el.style.display = "none";
  const input = doc.createElement("input");
  input.type = "hidden";
  input.name = "manifest";
  input.value = form.manifest;
  el.appendChild(input);
  doc.body.appendChild(el);
  el.submit();
  return el;
}

/** Reads `code` and `state` from the manifest callback URL (`?code=…&state=…`). */
export function parseManifestCallback(search: string): { code: string; state: string } | { error: string } {
  const q = new URLSearchParams(search);
  const code = q.get("code")?.trim() ?? "";
  const state = q.get("state")?.trim() ?? "";
  if (!code || !state) {
    return { error: "This page is opened by GitHub after you create the app. The link is missing its code or state." };
  }
  return { code, state };
}

/** Sign-in error codes (`/signin?error=…`) as sentences. */
export function signInErrorMessage(code: string | null | undefined): string | null {
  switch (code) {
    case null:
    case undefined:
    case "":
      return null;
    case "not_invited":
      return "Your GitHub account isn't invited to this workspace. Ask the owner to add you to TON618_GITHUB_ALLOWED.";
    case "invalid_state":
      return "The sign-in link expired. Try again.";
    case "github_access_denied":
      return "GitHub sign-in was cancelled.";
    case "github_signin_off":
      return "GitHub sign-in is turned off on this server. Use another sign-in method.";
    case "browser_mismatch":
      return "That sign-in link was started in a different browser, so it can't sign you in here. Try again.";
    default:
      return `Sign-in failed (${code.replace(/_/g, " ")}). Try again.`;
  }
}

/** "all repositories" or "3 repositories" for an installation. */
export function installationScope(inst: GitHubInstallation): string {
  if (inst.suspendedAt) return "suspended";
  if (inst.repositorySelection === "all") return "all repositories";
  const n = inst.repositories.length;
  return `${n} ${n === 1 ? "repository" : "repositories"}`;
}

/** Stable order: account login, then id (never by activity). */
export function sortInstallations(list: readonly GitHubInstallation[]): GitHubInstallation[] {
  return [...list].sort((a, b) => a.account.toLowerCase().localeCompare(b.account.toLowerCase()) || a.id - b.id);
}

/** The page the manifest's redirect lands on, for the browser-facing origin. */
export function defaultManifestBaseUrl(origin: string): string {
  return origin.replace(/\/+$/, "");
}
