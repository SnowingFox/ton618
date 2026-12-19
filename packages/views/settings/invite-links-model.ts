import type { WorkspaceInviteLink } from "@galaxia/core";

/** Expiry choices for a new invite link (the server allows 1–30 days; 7 is the default). */
export const INVITE_LINK_EXPIRY_OPTIONS = [
  { value: "1", label: "1 day" },
  { value: "7", label: "7 days" },
  { value: "30", label: "30 days" },
] as const;

/** Max-uses choices ("0" = no limit). */
export const INVITE_LINK_USES_OPTIONS = [
  { value: "0", label: "No limit" },
  { value: "1", label: "1 use" },
  { value: "5", label: "5 uses" },
  { value: "10", label: "10 uses" },
  { value: "25", label: "25 uses" },
  { value: "100", label: "100 uses" },
] as const;

/**
 * The link as shown in the list: host + the first few characters of the token, so a screen
 * share doesn't give it away. Copy gives the whole link.
 */
export function maskInviteLinkUrl(url: string): string {
  const [base, token = ""] = url.split("#");
  let host = base ?? "";
  try {
    const u = new URL(base ?? "");
    host = `${u.host}${u.pathname}`;
  } catch {
    // keep as is
  }
  return token ? `${host}#${token.slice(0, 8)}…` : host;
}

function shortDate(iso: string, now: Date): string {
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) return iso.slice(0, 10);
  return d.toLocaleDateString(undefined, {
    month: "short",
    day: "numeric",
    ...(d.getFullYear() !== now.getFullYear() ? { year: "numeric" } : {}),
  });
}

/** "Member · 2 of 10 used · Expires Dec 25 · Ada". */
export function inviteLinkMeta(link: WorkspaceInviteLink, now = new Date()): string {
  const parts = [link.role === "admin" ? "Admin" : "Member"];
  if (link.maxUses) parts.push(`${link.useCount} of ${link.maxUses} used`);
  else parts.push(`${link.useCount} joined`);
  parts.push(`Expires ${shortDate(link.expiresAt, now)}`);
  if (link.createdByName) parts.push(link.createdByName);
  return parts.join(" · ");
}
