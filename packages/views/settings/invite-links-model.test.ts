import { describe, expect, test } from "bun:test";
import type { WorkspaceInviteLink } from "@galaxia/core";
import { inviteLinkMeta, maskInviteLinkUrl } from "./invite-links-model";

const link: WorkspaceInviteLink = {
  id: "l1",
  workspaceId: "w1",
  role: "member",
  url: "https://galaxia.example.com/invite#inv_AbCdEfGhIjKlMnOpQrStUvWxYz012345",
  expiresAt: "2026-12-25T12:00:00Z",
  useCount: 2,
  createdByName: "Ada",
  createdAt: "2026-12-18T12:00:00Z",
};

describe("maskInviteLinkUrl", () => {
  test("shows the host and only the start of the token", () => {
    const masked = maskInviteLinkUrl(link.url!);
    expect(masked).toBe("galaxia.example.com/invite#inv_AbCd…");
    expect(masked).not.toContain("Yz012345");
  });
});

describe("inviteLinkMeta", () => {
  const now = new Date("2026-12-18T12:00:00Z");
  test("no limit", () => {
    expect(inviteLinkMeta(link, now)).toMatch(/^Member · 2 joined · Expires .+ · Ada$/);
  });
  test("with max uses and admin role", () => {
    expect(inviteLinkMeta({ ...link, role: "admin", maxUses: 10, createdByName: undefined }, now)).toMatch(
      /^Admin · 2 of 10 used · Expires [^·]+$/,
    );
  });
});
