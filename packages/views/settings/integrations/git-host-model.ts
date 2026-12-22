import type { GitHostToken } from "@ton618/core";
import { detectGitHostFromUrl } from "../../projects/new-project-model";

export function looksLikeGitUrl(raw: string): boolean {
  const s = raw.trim();
  return s.includes("://") || /^[\w.-]+@[\w.-]+:/.test(s);
}

/** The host a person typed, as a bare name or inside a repository address. */
export function detectTypedHost(raw: string) {
  const s = raw.trim();
  if (!s) return null;
  return detectGitHostFromUrl(looksLikeGitUrl(s) ? s : `https://${s.replace(/^\/+|\/+$/g, "")}/org/repo.git`);
}

/** The server refused to talk to the host; allowlistEligible: its operator can allow it. */
export function blockedHost(err: unknown): { allowlistEligible: boolean } | null {
  if (!err || typeof err !== "object") return null;
  const { code, message = "", details } = err as {
    code?: string;
    message?: string;
    details?: { allowlistEligible?: boolean };
  };
  const names = /TON618_GIT_HOST_ALLOW_PRIVATE_HOSTS/.test(message);
  if (code !== "blocked_host" && !names && !/blocked by network policy/i.test(message)) return null;
  return { allowlistEligible: details?.allowlistEligible ?? names };
}

/** What a token's scopes let agents do ("" when the host doesn't report scopes). */
export function tokenReach(token: Pick<GitHostToken, "scopes">): string {
  const has = (s: string) => token.scopes.includes(s);
  if (!token.scopes.length) return "";
  const push = has("api") || has("write_repository");
  const read = push || has("read_api") || has("read_repository");
  if (!read) return `Can't clone: needs read_repository (has ${token.scopes.join(", ")})`;
  if (!push) return "Clone only";
  return has("api") ? "Clone, push and merge requests" : "Clone and push. Merge requests need the api scope";
}

export type TokenExpiry = { state: "none" | "ok" | "soon" | "expired"; label: string };

const DAY = 86_400_000;

/** When a token stops working. Hosts that report no date get no guess. */
export function tokenExpiry(expiresAt: string | undefined, now = Date.now()): TokenExpiry {
  const at = expiresAt ? Date.parse(expiresAt) : Number.NaN;
  if (Number.isNaN(at)) return { state: "none", label: "" };
  if (at <= now) return { state: "expired", label: "Expired" };
  const date = new Date(at).toLocaleDateString("en-US", { month: "short", day: "numeric", year: "numeric", timeZone: "UTC" });
  if (at - now > 14 * DAY) return { state: "ok", label: `Expires ${date}` };
  const days = Math.ceil((at - now) / DAY);
  return { state: "soon", label: `Expires in ${days} ${days === 1 ? "day" : "days"}` };
}
