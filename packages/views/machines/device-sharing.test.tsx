import { describe, expect, test } from "bun:test";
import * as React from "react";
import { renderToStaticMarkup } from "react-dom/server";
import {
  CoreProvider,
  createDefaultQueryClient,
  queryKeys,
  workspaceKeys,
  type PairedDevice,
  type PlatformAdapter,
} from "@ton618/core";
import { DeviceConfigDrawer } from "./device-config-drawer";
import { deviceScopeLabel } from "./device-row";
import { currentSharingDraft } from "./device-access-controls";
import { observePairing } from "./pairing-watch";

const platform: PlatformAdapter = {
  isDesktop: false,
  os: "macos",
  apiBaseUrl: "https://fixture.invalid",
  wsBaseUrl: "wss://fixture.invalid",
  openExternal: () => undefined,
};

const device: PairedDevice = {
  nodeId: "studio",
  name: "Studio",
  hostname: "studio.local",
  os: "darwin",
  arch: "arm64",
  kind: "device",
  access: "selected",
  memberCount: 2,
  ownerUserId: "owner",
  online: true,
  createdAt: "2026-12-18T00:00:00Z",
};

function drawer(role: "admin" | "member", overrides: Partial<PairedDevice> = {}) {
  const queryClient = createDefaultQueryClient();
  queryClient.setQueryData(queryKeys.auth.me(), {
    kind: "user",
    userId: "me",
    activeWorkspaceId: "team",
    workspaces: [{ id: "team", role }],
  });
  queryClient.setQueryData(workspaceKeys.members("team"), [
    { userId: "one", name: "Sam", email: "sam@example.com", role: "member" },
    { userId: "two", name: "Alex", email: "alex@example.com", role: "member" },
    { userId: "owner", name: "Jess", email: "jess@example.com", role: "owner" },
  ]);
  const children = <DeviceConfigDrawer device={{ ...device, ...overrides }} onClose={() => undefined} />;
  return renderToStaticMarkup(
    React.createElement(CoreProvider, { platform, queryClient, autoConnectWorkspaceEvents: false, children }),
  );
}

describe("Device connection (TON-374)", () => {
  test("shows how often and why the connection dropped, and nothing without drops", () => {
    const html = drawer("member", { drops: { last24h: 3, lastAt: new Date().toISOString(), lastReason: "the server is restarting" } });
    expect(html).toContain("3 in the last 24 hours");
    expect(html).toContain("just now · the server is restarting");
    expect(drawer("member")).not.toContain("Connection drops");
  });
});

describe("Device access", () => {
  test("invited members get a summary without configuration controls", () => {
    const html = drawer("member");
    expect(html).toContain("Shared with you + 1 other");
    expect(html).not.toContain("Search workspace members");
    expect(html).not.toContain("Device name");
    expect(html).not.toContain("Remove device");
    expect(drawer("member", { access: "shared" })).toContain("Shared with workspace");
  });

  test("members can manage their own personal devices without sharing controls", () => {
    const html = drawer("member", { access: "personal", ownerUserId: "me" });
    expect(html).toContain("Only you");
    expect(html).toContain("Device name");
    expect(html).toContain("Remove device");
    expect(html).not.toContain("Device scope");
  });

  test("admins edit invitations, but only the owner can switch back to Personal", () => {
    const html = drawer("admin", { memberUserIds: ["one"] });
    expect(html).toContain("Everyone in workspace");
    expect(html).toContain("Specific people");
    expect(html).toContain("Search workspace members");
    expect(html).toContain("Remove Sam");
    expect(html).toContain("Add Alex");
    expect(html).not.toContain("Add Jess");
    expect(html).not.toContain("Device scope");
    expect(drawer("admin", { ownerUserId: "me" })).toContain("Device scope");
  });

  test("the row badge counts explicit invites even with a redacted roster", () => {
    expect(deviceScopeLabel(device)).toBe("2 people");
    expect(deviceScopeLabel({ ...device, memberCount: 1 })).toBe("1 person");
    expect(deviceScopeLabel({ ...device, memberCount: 0 })).toBe("Admins only");
  });
});

describe("Mounted device state", () => {
  test("a refreshed roster discards the old access draft instead of restoring a removed invitation", () => {
    const draft = { access: "selected" as const, sharingVersion: 5, memberUserIds: ["removed", "new"] };
    expect(currentSharingDraft({ sharingVersion: 5 }, draft)).toBe(draft);
    expect(currentSharingDraft({ sharingVersion: 6 }, draft)).toBeUndefined();
    expect(
      currentSharingDraft({ sharingVersion: 6 }, { ...draft, sharingVersion: 6, memberUserIds: ["new"] })
        ?.memberUserIds,
    ).toEqual(["new"]);
  });

  test("a successful empty refresh clears the connected card while loading preserves the watch", () => {
    const kinds = ["device"];
    const baseline = observePairing(null, "team", "owner", [], kinds);
    const connected = observePairing(baseline, "team", "owner", [device], kinds);
    expect(connected?.freshId).toBe(device.nodeId);
    expect(observePairing(connected, "team", "owner", undefined, kinds)).toBe(connected);
    expect(observePairing(connected, "team", "owner", [], kinds)?.freshId).toBeUndefined();
    expect(
      observePairing(connected, "team", "owner", [{ ...device, revokedAt: "now" }], kinds)?.freshId,
    ).toBeUndefined();
  });

  test("a mounted watcher forgets the old workspace and treats the first new list as its baseline", () => {
    const kinds = ["device"];
    const first = observePairing(null, "owner/w1", "owner", [], kinds);
    const connected = observePairing(first, "owner/w1", "owner", [device], kinds);
    expect(observePairing(connected, "owner/w2", "owner", undefined, kinds)).toBeNull();
    expect(observePairing(connected, "owner/w2", "owner", [], kinds)?.freshId).toBeUndefined();
    expect(observePairing(connected, "owner/w2", "owner", [device], kinds)?.freshId).toBeUndefined();
    expect(
      observePairing(connected, "other/w1", "other", [{ ...device, ownerUserId: "other" }], kinds)?.freshId,
    ).toBeUndefined();
  });
});
