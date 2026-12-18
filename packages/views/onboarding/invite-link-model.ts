import type { InviteLinkInfo } from "@galaxia/core";

/**
 * /invite#<token> (TON-197): someone opened a workspace invite link. The token lives only in
 * the URL fragment, which browsers never send to a server. On arrival it moves to this tab's
 * sessionStorage and the fragment is dropped from the address bar, so the sign-in round trip
 * (return=/invite) never carries it and a reload or an OAuth redirect still finds it.
 */
export const INVITE_LINK_PATH = "/invite";
export const INVITE_TOKEN_STORAGE_KEY = "galaxia.inviteLinkToken";
/** Pre-rename (TON-187) key: a sign-in round trip that started on the old build still finds its token. */
export const LEGACY_INVITE_TOKEN_STORAGE_KEY = "ton618.inviteLinkToken";

const TOKEN_RE = /^inv_[A-Za-z0-9_-]{32}$/;

/** The token in a location hash ("#inv_…"), or undefined when there is none. */
export function parseInviteToken(hash: string | undefined | null): string | undefined {
  const raw = (hash ?? "").replace(/^#/, "").trim();
  if (!raw) return undefined;
  // Tolerate "#token=inv_…" and a trailing "&…" from chat apps that mangle links.
  const value = raw.startsWith("token=") ? raw.slice("token=".length) : raw;
  const token = value.split(/[&?\s]/)[0] ?? "";
  return TOKEN_RE.test(token) ? token : undefined;
}

function storage(): Storage | undefined {
  try {
    return typeof window === "undefined" ? undefined : window.sessionStorage;
  } catch {
    return undefined;
  }
}

/**
 * On /invite: keep a token from the fragment in sessionStorage and drop the fragment from the
 * address bar. Returns the token to use (the fragment's, else the stored one). Elsewhere: no-op.
 */
export function captureInviteToken(): string | undefined {
  if (typeof window === "undefined" || window.location.pathname !== INVITE_LINK_PATH) return undefined;
  const fromHash = parseInviteToken(window.location.hash);
  const store = storage();
  if (fromHash) {
    try {
      store?.setItem(INVITE_TOKEN_STORAGE_KEY, fromHash);
    } catch {
      // Private mode: the fragment stays and is read again on the next render.
      return fromHash;
    }
    const { pathname, search } = window.location;
    window.history.replaceState(window.history.state, "", `${pathname}${search}`);
    return fromHash;
  }
  return readStoredInviteToken();
}

export function readStoredInviteToken(): string | undefined {
  try {
    const store = storage();
    const v = store?.getItem(INVITE_TOKEN_STORAGE_KEY) ?? store?.getItem(LEGACY_INVITE_TOKEN_STORAGE_KEY) ?? undefined;
    return v && TOKEN_RE.test(v) ? v : undefined;
  } catch {
    return undefined;
  }
}

export function clearStoredInviteToken(): void {
  try {
    storage()?.removeItem(INVITE_TOKEN_STORAGE_KEY);
    storage()?.removeItem(LEGACY_INVITE_TOKEN_STORAGE_KEY);
  } catch {
    // ignore
  }
}

/** What the invite page shows. */
export type InviteLinkView =
  | { kind: "missing" }
  | { kind: "invalid" }
  | { kind: "expired" }
  | { kind: "used_up" }
  | { kind: "removed"; message: string }
  | { kind: "rate_limited"; message: string }
  | { kind: "error"; message: string }
  | { kind: "member"; info: InviteLinkInfo }
  | { kind: "invite"; info: InviteLinkInfo }
  | { kind: "joined"; info: InviteLinkInfo };

type ApiErrorLike = { message: string; code?: string; status?: number };

/** The view for an API error from lookup or accept. */
export function inviteLinkErrorView(error: ApiErrorLike): InviteLinkView {
  switch (error.code) {
    case "invite_link_invalid":
      return { kind: "invalid" };
    case "invite_link_expired":
      return { kind: "expired" };
    case "invite_link_used_up":
      return { kind: "used_up" };
    case "invite_link_removed":
      return { kind: "removed", message: error.message };
    case "rate_limited":
      return { kind: "rate_limited", message: error.message };
  }
  if (error.status === 404) return { kind: "invalid" };
  return { kind: "error", message: error.message || "Something went wrong. Try again." };
}

export function inviteLinkView(params: {
  token: string | undefined;
  info: InviteLinkInfo | undefined;
  error: ApiErrorLike | null | undefined;
  /** The accept call's answer, once it succeeded. */
  accepted?: InviteLinkInfo;
}): InviteLinkView | undefined {
  const { token, info, error, accepted } = params;
  if (accepted) return accepted.joined ? { kind: "joined", info: accepted } : { kind: "member", info: accepted };
  if (!token) return { kind: "missing" };
  if (error && !info) return inviteLinkErrorView(error);
  if (!info) return undefined; // loading
  return info.alreadyMember ? { kind: "member", info } : { kind: "invite", info };
}

/** "a member" / "an admin". */
export function inviteRoleText(role: InviteLinkInfo["role"]): string {
  return role === "admin" ? "an admin" : "a member";
}

/** The one line under the title: who invited you and as what. */
export function inviteLine(info: Pick<InviteLinkInfo, "invitedByName" | "role">): string {
  const who = info.invitedByName?.trim();
  return who
    ? `${who} invited you to join as ${inviteRoleText(info.role)}.`
    : `You're invited to join as ${inviteRoleText(info.role)}.`;
}

/** "3 members" / "1 member". */
export function memberCountText(n: number): string {
  return `${n} ${n === 1 ? "member" : "members"}`;
}
