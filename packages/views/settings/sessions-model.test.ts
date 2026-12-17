import { describe, expect, test } from "bun:test";
import type { AuthSession } from "@galaxia/core";
import { sessionDeviceLabel, sortSessions } from "./sessions-model";

const UA = {
  chromeMac:
    "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36",
  safariMac:
    "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/18.1 Safari/605.1.15",
  edgeWin:
    "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36 Edg/131.0.0.0",
  firefoxLinux: "Mozilla/5.0 (X11; Linux x86_64; rv:133.0) Gecko/20100101 Firefox/133.0",
  safariIOS:
    "Mozilla/5.0 (iPhone; CPU iPhone OS 18_1 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/18.1 Mobile/15E148 Safari/604.1",
};

describe("sessionDeviceLabel", () => {
  test("names the browser and OS of web sessions", () => {
    expect(sessionDeviceLabel({ clientKind: "web", userAgent: UA.chromeMac })).toBe("Chrome on macOS");
    expect(sessionDeviceLabel({ clientKind: "web", userAgent: UA.safariMac })).toBe("Safari on macOS");
    expect(sessionDeviceLabel({ clientKind: "web", userAgent: UA.edgeWin })).toBe("Edge on Windows");
    expect(sessionDeviceLabel({ clientKind: "web", userAgent: UA.firefoxLinux })).toBe("Firefox on Linux");
    expect(sessionDeviceLabel({ clientKind: "web", userAgent: UA.safariIOS })).toBe("Safari on iOS");
    expect(sessionDeviceLabel({ clientKind: "web", userAgent: "curl/8.7.1" })).toBe("Browser");
    expect(sessionDeviceLabel({ clientKind: "web" })).toBe("Browser");
  });

  test("names the desktop app and the CLI by kind", () => {
    expect(sessionDeviceLabel({ clientKind: "desktop", userAgent: "galaxia-desktop" })).toBe("Desktop app");
    expect(sessionDeviceLabel({ clientKind: "cli", userAgent: "galaxia-cli" })).toBe("Command line (galaxia)");
  });
});

describe("sortSessions", () => {
  const s = (id: string, lastSeenAt: string, current = false): AuthSession => ({
    id, clientKind: "web", createdAt: lastSeenAt, lastSeenAt, expiresAt: lastSeenAt, current,
  });
  test("current first, then most recently used", () => {
    const out = sortSessions([
      s("old", "2026-12-01T00:00:00Z"),
      s("new", "2026-12-14T00:00:00Z"),
      s("me", "2026-11-01T00:00:00Z", true),
    ]);
    expect(out.map((x) => x.id)).toEqual(["me", "new", "old"]);
  });
});
