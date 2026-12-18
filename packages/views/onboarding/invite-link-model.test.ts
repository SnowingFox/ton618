import { describe, expect, test } from "bun:test";
import type { InviteLinkInfo } from "@galaxia/core";
import {
  clearStoredInviteToken,
  INVITE_TOKEN_STORAGE_KEY,
  inviteLine,
  inviteLinkErrorView,
  inviteLinkView,
  LEGACY_INVITE_TOKEN_STORAGE_KEY,
  memberCountText,
  parseInviteToken,
  readStoredInviteToken,
} from "./invite-link-model";

const TOKEN = "inv_" + "A".repeat(30) + "b_";
const info: InviteLinkInfo = {
  workspaceId: "w1",
  workspaceName: "Acme",
  workspaceSlug: "acme",
  role: "member",
  invitedByName: "Ada",
  expiresAt: "2026-12-25T00:00:00Z",
  memberCount: 3,
  alreadyMember: false,
};

describe("parseInviteToken", () => {
  test("reads the token from the fragment", () => {
    expect(parseInviteToken(`#${TOKEN}`)).toBe(TOKEN);
    expect(parseInviteToken(`#token=${TOKEN}`)).toBe(TOKEN);
    expect(parseInviteToken(`#${TOKEN}&utm=chat`)).toBe(TOKEN);
  });
  test("ignores anything that isn't a token", () => {
    for (const h of ["", "#", "#inv_short", "#abc", `#${TOKEN}x`, undefined, null]) {
      expect(parseInviteToken(h)).toBeUndefined();
    }
  });
});

describe("inviteLinkView", () => {
  test("no token, loading, invite, already a member", () => {
    expect(inviteLinkView({ token: undefined, info: undefined, error: null })).toEqual({ kind: "missing" });
    expect(inviteLinkView({ token: TOKEN, info: undefined, error: null })).toBeUndefined();
    expect(inviteLinkView({ token: TOKEN, info, error: null })).toEqual({ kind: "invite", info });
    const member = { ...info, alreadyMember: true };
    expect(inviteLinkView({ token: TOKEN, info: member, error: null })).toEqual({ kind: "member", info: member });
  });
  test("after accepting: joined, or it was already a member", () => {
    const joined = { ...info, joined: true };
    expect(inviteLinkView({ token: undefined, info: undefined, error: null, accepted: joined })).toEqual({ kind: "joined", info: joined });
    const again = { ...info, alreadyMember: true };
    expect(inviteLinkView({ token: TOKEN, info, error: null, accepted: again })?.kind).toBe("member");
  });
  test("server refusals map to one calm state each", () => {
    expect(inviteLinkErrorView({ code: "invite_link_invalid", status: 404, message: "x" })).toEqual({ kind: "invalid" });
    expect(inviteLinkErrorView({ code: "invite_link_expired", status: 410, message: "x" })).toEqual({ kind: "expired" });
    expect(inviteLinkErrorView({ code: "invite_link_used_up", status: 410, message: "x" })).toEqual({ kind: "used_up" });
    expect(inviteLinkErrorView({ code: "invite_link_removed", status: 403, message: "Ask an admin" })).toEqual({
      kind: "removed",
      message: "Ask an admin",
    });
    expect(inviteLinkErrorView({ code: "rate_limited", status: 429, message: "Wait" })).toEqual({ kind: "rate_limited", message: "Wait" });
    expect(inviteLinkErrorView({ code: "not_found", status: 404, message: "x" })).toEqual({ kind: "invalid" });
    expect(inviteLinkErrorView({ status: 500, message: "boom" })).toEqual({ kind: "error", message: "boom" });
    expect(inviteLinkView({ token: TOKEN, info: undefined, error: { code: "invite_link_expired", message: "x" } })).toEqual({ kind: "expired" });
  });
});

describe("copy", () => {
  test("invite line names the inviter and role", () => {
    expect(inviteLine(info)).toBe("Ada invited you to join as a member.");
    expect(inviteLine({ role: "admin" })).toBe("You're invited to join as an admin.");
  });
  test("member count", () => {
    expect(memberCountText(1)).toBe("1 member");
    expect(memberCountText(3)).toBe("3 members");
  });
});

// TON-187: a sign-in round trip that started on the pre-rename build stored the token under
// ton618.inviteLinkToken; the renamed build still finds (and clears) it.
describe("stored invite token across the rename", () => {
  test("reads the legacy key when the new one is unset, and clears both", () => {
    const data = new Map<string, string>();
    const session = {
      getItem: (k: string) => (data.has(k) ? data.get(k)! : null),
      setItem: (k: string, v: string) => void data.set(k, v),
      removeItem: (k: string) => void data.delete(k),
    };
    const g = globalThis as { window?: unknown };
    const had = "window" in g;
    const prev = g.window;
    g.window = { sessionStorage: session };
    try {
      expect(INVITE_TOKEN_STORAGE_KEY).toBe("galaxia.inviteLinkToken");
      expect(LEGACY_INVITE_TOKEN_STORAGE_KEY).toBe("ton618.inviteLinkToken");
      const legacy = "inv_" + "B".repeat(32);
      data.set(LEGACY_INVITE_TOKEN_STORAGE_KEY, legacy);
      expect(readStoredInviteToken()).toBe(legacy);
      data.set(INVITE_TOKEN_STORAGE_KEY, "inv_" + "C".repeat(32));
      expect(readStoredInviteToken()).toBe("inv_" + "C".repeat(32));
      clearStoredInviteToken();
      expect(data.size).toBe(0);
    } finally {
      if (had) g.window = prev;
      else delete g.window;
    }
  });
});
