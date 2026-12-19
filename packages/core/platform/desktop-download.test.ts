import assert from "node:assert/strict";
import { describe, it as test } from "node:test";
import {
  detectDesktopPlatform,
  deviceInstallCommand,
  resolveDesktopDownload,
  shellQuote,
  type DesktopDownloadInfo,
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


const GH = "https://github.com/SnowingFox/ton618/releases";
const asset = (os: "macos" | "linux", arch: "arm64" | "x64", kind: "dmg" | "AppImage" | "deb", name: string) => ({
  os,
  arch,
  kind,
  name,
  url: `${GH}/download/v0.2.0/${name}`,
});
/** What a server without hosted builds answers (GET /api/desktop/download). */
const GITHUB: DesktopDownloadInfo = {
  source: "github",
  version: "0.2.0",
  productName: "Galaxia",
  assets: [
    asset("macos", "arm64", "dmg", "galaxia-desktop-0.2.0-mac-arm64.dmg"),
    asset("macos", "x64", "dmg", "galaxia-desktop-0.2.0-mac-x64.dmg"),
    asset("linux", "x64", "AppImage", "galaxia-desktop-0.2.0-linux-x86_64.AppImage"),
    asset("linux", "arm64", "AppImage", "galaxia-desktop-0.2.0-linux-arm64.AppImage"),
    asset("linux", "x64", "deb", "galaxia-desktop-0.2.0-linux-amd64.deb"),
    asset("linux", "arm64", "deb", "galaxia-desktop-0.2.0-linux-arm64.deb"),
  ],
  pageUrl: `${GH}/latest`,
  serverUrl: "https://galaxia.example",
  installScriptUrl: "https://galaxia.example/install.sh",
};
/** A server that hosts its own macOS build only. */
const HOSTED: DesktopDownloadInfo = {
  source: "server",
  version: "0.2.2",
  productName: "Acme Internal",
  assets: [
    { os: "macos", arch: "arm64", kind: "dmg", name: "acme-0.2.2-mac-arm64.dmg", url: "https://int.example/downloads/desktop/acme-0.2.2-mac-arm64.dmg" },
    { os: "macos", arch: "arm64", kind: "zip", name: "acme-0.2.2-mac-arm64.zip", url: "https://int.example/downloads/desktop/acme-0.2.2-mac-arm64.zip" },
  ],
  pageUrl: "https://int.example/downloads/desktop/",
  serverUrl: "https://int.example",
  installScriptUrl: "https://int.example/install.sh",
};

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

  test("macOS links the server's dmg for the arch and offers the other one", () => {
    const d = resolveDesktopDownload(GITHUB, "macos", "arm64");
    assert.equal(d.label, "Download for macOS");
    assert.equal(d.note, "Apple silicon · 0.2.0");
    assert.equal(d.url, `${GH}/download/v0.2.0/galaxia-desktop-0.2.0-mac-arm64.dmg`);
    assert.deepEqual(d.alternates, [{ label: "Intel Mac", url: `${GH}/download/v0.2.0/galaxia-desktop-0.2.0-mac-x64.dmg` }]);
  });

  test("Linux: AppImage first, .deb as the alternate", () => {
    const d = resolveDesktopDownload(GITHUB, "linux", "x64");
    assert.equal(d.url.endsWith("/galaxia-desktop-0.2.0-linux-x86_64.AppImage"), true);
    assert.equal(d.alternates[0]?.url.endsWith("/galaxia-desktop-0.2.0-linux-amd64.deb"), true);
    const arm = resolveDesktopDownload(GITHUB, "linux", "arm64");
    assert.equal(arm.url.endsWith("/galaxia-desktop-0.2.0-linux-arm64.AppImage"), true);
  });

  test("Windows has no build yet: the download page", () => {
    const d = resolveDesktopDownload(GITHUB, detectDesktopPlatform(WINDOWS).os, "x64");
    assert.equal(d.url, `${GH}/latest`);
    assert.equal(d.note, "macOS and Linux for now");
    assert.deepEqual(d.alternates, []);
  });

  test("a hosted build: links come from the server, a missing arch falls back to the other", () => {
    const d = resolveDesktopDownload(HOSTED, "macos", "x64");
    assert.equal(d.url, "https://int.example/downloads/desktop/acme-0.2.2-mac-arm64.dmg");
    assert.equal(d.note, "Apple silicon · 0.2.2");
    assert.deepEqual(d.alternates, []);
    const linux = resolveDesktopDownload(HOSTED, "linux", "x64");
    assert.equal(linux.url, "https://int.example/downloads/desktop/");
    assert.equal(linux.label, "Download Acme Internal Desktop");
  });

  test("the terminal command installs and pairs against this server with the key", () => {
    assert.equal(
      deviceInstallCommand(HOSTED, "tsk_abc123"),
      "curl -fsSL https://int.example/install.sh | sh -s -- --server https://int.example --key tsk_abc123",
    );
    assert.equal(shellQuote("it's"), `'it'\\''s'`);
  });
});
