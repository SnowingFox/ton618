import assert from "node:assert/strict";
import { describe, it as test } from "node:test";
import {
  DESKTOP_RELEASES_URL,
  detectDesktopPlatform,
  resolveDesktopDownload,
} from "./desktop-download";

const MAC_SAFARI =
  "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/18.0 Safari/605.1.15";
const LINUX_CHROME =
  "Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/140.0 Safari/537.36";
const LINUX_ARM =
  "Mozilla/5.0 (X11; Linux aarch64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/140.0 Safari/537.36";
const WINDOWS =
  "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/140.0 Safari/537.36";
const IPAD =
  "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/18.0 Mobile/15E148 Safari/604.1";

describe("desktop download", () => {
  test("a Mac defaults to Apple silicon (Safari reports Intel on every Mac)", () => {
    assert.deepEqual(detectDesktopPlatform(MAC_SAFARI), { os: "macos", arch: "arm64" });
  });

  test("an iPad posing as a Mac is not a desktop", () => {
    assert.equal(detectDesktopPlatform(IPAD, 5).os, "other");
  });

  test("Linux arch comes from the user agent", () => {
    assert.deepEqual(detectDesktopPlatform(LINUX_CHROME), { os: "linux", arch: "x64" });
    assert.deepEqual(detectDesktopPlatform(LINUX_ARM), { os: "linux", arch: "arm64" });
  });

  test("macOS links the dmg for the arch and offers the other one", () => {
    const d = resolveDesktopDownload("macos", "arm64", "0.2.0");
    assert.equal(d.label, "Download for macOS");
    assert.equal(d.url, 
      "https://github.com/SnowingFox/ton618/releases/download/v0.2.0/ton618-desktop-0.2.0-mac-arm64.dmg",
    );
    assert.deepEqual(d.alternates, [
      {
        label: "Intel Mac",
        url: "https://github.com/SnowingFox/ton618/releases/download/v0.2.0/ton618-desktop-0.2.0-mac-x64.dmg",
      },
    ]);
  });

  test("Linux uses electron-builder's arch names (x86_64 AppImage, amd64 deb)", () => {
    const d = resolveDesktopDownload("linux", "x64", "0.2.0");
    assert.equal(d.url.endsWith("/ton618-desktop-0.2.0-linux-x86_64.AppImage"), true);
    assert.equal(d.alternates[0]?.url.endsWith("/ton618-desktop-0.2.0-linux-amd64.deb"), true);
    const arm = resolveDesktopDownload("linux", "arm64", "0.2.0");
    assert.equal(arm.url.endsWith("/ton618-desktop-0.2.0-linux-arm64.AppImage"), true);
    assert.equal(arm.alternates[0]?.url.endsWith("/ton618-desktop-0.2.0-linux-arm64.deb"), true);
  });

  test("Windows has no build yet: the releases page", () => {
    const d = resolveDesktopDownload(detectDesktopPlatform(WINDOWS).os, "x64");
    assert.equal(d.url, DESKTOP_RELEASES_URL);
    assert.deepEqual(d.alternates, []);
  });
});
