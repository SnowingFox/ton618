import { describe, expect, test } from "bun:test";
import { deviceOfflineHint, OFFLINE_HINT_AFTER_MS } from "./device-offline-hint";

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

  test("a CLI device says galaxia-daemon start", () => {
    const hint = deviceOfflineHint(
      { online: false, kind: "device", runsAs: "service", lastSeenAt: ago(2 * 3_600_000) },
      now,
    );
    expect(hint?.fix).toBe("galaxia-daemon start");
    expect(hint?.text.startsWith("Offline · last seen ")).toBe(true);
    expect(hint?.text.endsWith("run galaxia-daemon start on it")).toBe(true);
  });

  test("a desktop device says Open Galaxia; pool hosts never do", () => {
    const desk = deviceOfflineHint({ online: false, kind: "device", runsAs: "desktop", lastSeenAt: ago(86_400_000) }, now);
    expect(desk?.fix).toBe("Open Galaxia");
    expect(desk?.text.endsWith("Open Galaxia on it")).toBe(true);
    const pool = deviceOfflineHint({ online: false, kind: "pool", runsAs: "desktop", lastSeenAt: ago(86_400_000) }, now);
    expect(pool?.fix).toBe("galaxia-daemon start");
  });

  test("never seen: no last-seen part", () => {
    const hint = deviceOfflineHint({ online: false, kind: "device" }, now);
    expect(hint?.text).toBe("Offline · run galaxia-daemon start on it");
    expect(hint?.detail).toBe("run galaxia-daemon start on it");
  });
});
