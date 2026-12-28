import { describe, expect, test } from "bun:test";
import { deviceOfflineGuidance, deviceOfflineHint, OFFLINE_HINT_AFTER_MS } from "./device-offline-hint";

const now = Date.parse("2026-12-15T12:00:00Z");
const ago = (ms: number) => new Date(now - ms).toISOString();

describe("deviceOfflineHint (TON-143)", () => {
  test("nothing while online, revoked, or only just offline", () => {
    expect(deviceOfflineHint({ online: true, kind: "device" }, now)).toBeNull();
    expect(
      deviceOfflineHint({ online: false, kind: "device", revokedAt: ago(1), lastSeenAt: ago(3_600_000) }, now),
    ).toBeNull();
    expect(
      deviceOfflineHint({ online: false, kind: "device", lastSeenAt: ago(OFFLINE_HINT_AFTER_MS - 1000) }, now),
    ).toBeNull();
  });

  test("a CLI device says ton618-daemon start", () => {
    const hint = deviceOfflineHint(
      { online: false, kind: "device", runsAs: "service", lastSeenAt: ago(2 * 3_600_000) },
      now,
    );
    expect(hint?.fix).toBe("ton618-daemon start");
    expect(hint?.text.startsWith("Offline · last seen ")).toBe(true);
    expect(hint?.text.endsWith("run ton618-daemon start on it")).toBe(true);
  });

  test("a desktop device says Open Ton618; pool hosts never do", () => {
    const desk = deviceOfflineHint({ online: false, kind: "device", runsAs: "desktop", lastSeenAt: ago(86_400_000) }, now);
    expect(desk?.fix).toBe("Open Ton618");
    expect(desk?.text.endsWith("Open Ton618 on it")).toBe(true);
    const pool = deviceOfflineHint({ online: false, kind: "pool", runsAs: "desktop", lastSeenAt: ago(86_400_000) }, now);
    expect(pool?.fix).toBe("ton618-daemon start");
  });

  test("never seen: no last-seen part", () => {
    const hint = deviceOfflineHint({ online: false, kind: "device" }, now);
    expect(hint?.text).toBe("Offline · run ton618-daemon start on it");
    expect(hint?.detail).toBe("run ton618-daemon start on it");
  });
});

describe("deviceOfflineGuidance (TON-595)", () => {
  test("returns null for online, revoked, and ssh devices", () => {
    expect(deviceOfflineGuidance({ online: true, kind: "device" })).toBeNull();
    expect(deviceOfflineGuidance({ online: false, kind: "device", revokedAt: ago(1) })).toBeNull();
    expect(deviceOfflineGuidance({ online: false, kind: "ssh" })).toBeNull();
  });

  test("distinguishes desktop vs CLI offline devices immediately (no 5-minute delay)", () => {
    const desktop = deviceOfflineGuidance({
      online: false,
      kind: "device",
      runsAs: "desktop",
      lastSeenAt: ago(30_000),
    });
    expect(desktop?.mode).toBe("desktop");
    expect(desktop?.lastSeen).not.toBe("");

    const cli = deviceOfflineGuidance({
      online: false,
      kind: "device",
      runsAs: "service",
      lastSeenAt: ago(30_000),
    });
    expect(cli?.mode).toBe("cli");
    expect(cli?.startCommand).toBe("ton618-daemon start");
    expect(cli?.statusCommand).toBe("ton618-daemon status");

    const pool = deviceOfflineGuidance({ online: false, kind: "pool", runsAs: "desktop" });
    expect(pool?.mode).toBe("cli");
    expect(pool?.lastSeen).toBe("");
  });
});
