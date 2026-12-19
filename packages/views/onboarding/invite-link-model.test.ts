import { describe, expect, test } from "bun:test";
import type { InviteLinkInfo } from "@galaxia/core";
import {
  inviteLine,
  inviteLinkErrorView,
  inviteLinkView,
  memberCountText,
  parseInviteToken,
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
