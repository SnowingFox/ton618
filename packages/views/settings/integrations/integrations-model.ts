import type { GitHubInstallRequest, GitHubIntegrationInstallation, IntegrationStatus } from "@ton618/core";

/** Pill copy for an integration status. */
export function integrationStatusLabel(status: IntegrationStatus | undefined): string {
  switch (status) {
    case "connected":
      return "Connected";
    case "needs_reconnect":
      return "Reconnect needed";
    case "unavailable":
      return "Unavailable";
    default:
      return "Not connected";
  }
}

/** `?connected=1`, `?installed=1`, `?requested=1` or `?error=<code>` after returning from GitHub. */
export type GitHubReturn =
  | { kind: "connected"; installed: boolean }
  | { kind: "requested" }
  | { kind: "installed" }
  | { kind: "error"; message: string }
  | null;

export function parseGitHubReturn(search: string | URLSearchParams): GitHubReturn {
  const q = typeof search === "string" ? new URLSearchParams(search) : search;
  const error = q.get("error");
  if (error) return { kind: "error", message: gitHubErrorMessage(error) };
  if (q.get("requested") === "1") return { kind: "requested" };
  if (q.get("connected") === "1") return { kind: "connected", installed: q.get("installed") === "1" };
  if (q.get("installed") === "1") return { kind: "installed" };
  return null;
}

/** Error codes from /api/integrations/github/callback as sentences. */
export function gitHubErrorMessage(code: string): string {
  switch (code) {
    case "invalid_state":
      return "The GitHub link expired or was already used. Try again.";
    case "github_access_denied":
      return "GitHub authorization was cancelled.";
    case "exchange_failed":
      return "GitHub didn't accept the authorization. Try again.";
    case "installation_not_visible":
      return "That installation isn't visible to your GitHub account, so nothing changed here.";
    case "github_signin_required":
      return "Connect your GitHub account first, then install the app.";
    case "not_a_member":
      return "You're no longer a member of this workspace.";
    case "installations_failed":
      return "GitHub didn't list your installations. Try Refresh.";
    case "browser_mismatch":
      return "That GitHub link was opened in a different browser than the one that started it, so nothing was connected. Start again here.";
    case "session_mismatch":
      return "That GitHub link was started by a different TON 618 account than the one signed in, so nothing was connected. Start again here.";
    default:
      return `GitHub couldn't be connected (${code.replace(/_/g, " ")}).`;
  }
}

/** "User" is GitHub's word for a personal account. */
export function accountKind(type: string): string {
  return type === "Organization" ? "Organization" : "Personal account";
}

/** What is wrong with an installation, in one line ("" when nothing is). */
export function installationNote(inst: GitHubIntegrationInstallation): string {
  if (inst.suspended) return "Suspended on GitHub. Its repositories can't be used until an owner unsuspends it.";
  if (inst.pendingPermissions?.length) {
    return inst.accountType === "Organization"
      ? `Asks for new permissions. An owner of ${inst.account} has to accept them.`
      : "Asks for new permissions. Accept them on GitHub.";
  }
  return "";
}

/** Open requests by account; one for an account that has the app by now is over. */
export function openInstallRequests(
  requests: readonly GitHubInstallRequest[] | undefined,
  installations: readonly GitHubIntegrationInstallation[],
): GitHubInstallRequest[] {
  const installed = new Set(installations.map((i) => i.account.toLowerCase()));
  return [...(requests ?? [])]
    .filter((r) => !installed.has(r.account.toLowerCase()))
    .sort((a, b) => a.account.toLowerCase().localeCompare(b.account.toLowerCase()));
}

/** Stable order: account login, then id (never by activity). */
export function sortIntegrationInstallations(
  list: readonly GitHubIntegrationInstallation[],
): GitHubIntegrationInstallation[] {
  return [...list].sort(
    (a, b) => a.account.toLowerCase().localeCompare(b.account.toLowerCase()) || a.id - b.id,
  );
}

/** Removes the GitHub return params from a search string (keeps everything else). */
export function stripGitHubReturn(search: string): string {
  const q = new URLSearchParams(search);
  for (const k of ["connected", "installed", "requested", "error"]) q.delete(k);
  const s = q.toString();
  return s ? `?${s}` : "";
}
