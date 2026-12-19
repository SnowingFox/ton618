import assert from "node:assert/strict";
import { afterEach, beforeEach, describe, it } from "node:test";
import { mkdtempSync, rmSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import type { BrowserWindow } from "electron";
import { IPC_CHANNELS } from "../shared/ipc-types";
import {
  canSelfUpdate,
  configurePlatformUpdateChannel,
  extractReleaseNotesText,
  fetchLatestGitHubRelease,
  macBuildCanSelfUpdate,
  parseSha256Sums,
  releaseAssetName,
  setupAutoUpdater,
  verifyReleaseChecksum,
  windowsBuildCanSelfUpdate,
  type AutoUpdaterCheckResult,
  type AutoUpdaterLike,
  type UpdaterElectronRuntime,
} from "./updater";

type IpcHandler = (event: unknown, ...args: unknown[]) => unknown;
type AnyListener = (...args: never[]) => void;

function createFakeRuntime(userDataDir: string) {
  const ipcHandlers = new Map<string, IpcHandler>();
  const appListeners = new Map<string, Set<() => void>>();
  const powerListeners = new Map<string, Set<() => void>>();
  const nativeUpdaterListeners = new Map<string, Set<() => void>>();

  const runtime: UpdaterElectronRuntime = {
    app: {
      isPackaged: true,
      getVersion: () => "0.1.0",
      getPath: () => userDataDir,
      on: (event, listener) => {
        const set = appListeners.get(event) ?? new Set<() => void>();
        set.add(listener);
        appListeners.set(event, set);
      },
      removeListener: (event, listener) => {
        appListeners.get(event)?.delete(listener);
      },
    },
    ipcMain: {
      handle: (channel, handler) => {
        ipcHandlers.set(channel, handler);
      },
      removeHandler: (channel) => {
        ipcHandlers.delete(channel);
      },
    },
    powerMonitor: {
      on: (event, listener) => {
        const set = powerListeners.get(event) ?? new Set<() => void>();
        set.add(listener);
        powerListeners.set(event, set);
      },
      removeListener: (event, listener) => {
        powerListeners.get(event)?.delete(listener);
      },
    },
    nativeAutoUpdater: {
      on: (event, listener) => {
        const set = nativeUpdaterListeners.get(event) ?? new Set<() => void>();
        set.add(listener);
        nativeUpdaterListeners.set(event, set);
      },
      removeListener: (event, listener) => {
        nativeUpdaterListeners.get(event)?.delete(listener);
      },
    },
    fetch: globalThis.fetch,
  };

  async function invokeIpc<T>(channel: string, ...args: unknown[]): Promise<T> {
    const handler = ipcHandlers.get(channel);
    if (!handler) throw new Error(`Missing IPC handler: ${channel}`);
    return (await handler({}, ...args)) as T;
  }

  return { runtime, invokeIpc, ipcHandlers };
}

function createFakeAutoUpdater() {
  const listeners = new Map<string, Array<(...args: unknown[]) => void>>();
  let checkCalls = 0;
  let quitAndInstallCalls = 0;
  let checkImpl: () => Promise<AutoUpdaterCheckResult | null> = async () => ({
    updateInfo: { version: "0.1.0" },
    isUpdateAvailable: false,
  });

  const onImpl = (event: string, listener: AnyListener) => {
    const list = listeners.get(event) ?? [];
    list.push(listener as unknown as (...args: unknown[]) => void);
    listeners.set(event, list);
    return updater;
  };

  const updater: AutoUpdaterLike = {
    channel: null,
    allowDowngrade: false,
    autoDownload: false,
    autoInstallOnAppQuit: false,
    on: onImpl as AutoUpdaterLike["on"],
    checkForUpdates: async () => {
      checkCalls += 1;
      return checkImpl();
    },
    downloadUpdate: async () => {},
    quitAndInstall: () => {
      quitAndInstallCalls += 1;
    },
  };

  return {
    updater,
    get checkCalls() {
      return checkCalls;
    },
    get quitAndInstallCalls() {
      return quitAndInstallCalls;
    },
    setCheckImpl(fn: typeof checkImpl) {
      checkImpl = fn;
    },
    emit(event: string, ...args: unknown[]) {
      for (const listener of listeners.get(event) ?? []) {
        listener(...args);
      }
    },
  };
}

function makeFakeWindow() {
  const sent: Array<{ channel: string; payload: unknown }> = [];
  const win = {
    isDestroyed: () => false,
    webContents: {
      isDestroyed: () => false,
      send: (channel: string, payload: unknown) => {
        sent.push({ channel, payload });
      },
    },
  } as unknown as BrowserWindow;
  return { win, sent };
}

describe("configurePlatformUpdateChannel", () => {
  it("isolates darwin/x64 and win32/arm64 while preserving allowDowngrade=false", () => {
    const macX64 = { channel: null, allowDowngrade: true };
    configurePlatformUpdateChannel(macX64, "darwin", "x64");
    assert.deepEqual(macX64, { channel: "latest-x64", allowDowngrade: false });

    const winArm64 = { channel: null, allowDowngrade: true };
    configurePlatformUpdateChannel(winArm64, "win32", "arm64");
    assert.deepEqual(winArm64, {
      channel: "latest-arm64",
      allowDowngrade: false,
    });

    const macArm64 = { channel: null, allowDowngrade: false };
    configurePlatformUpdateChannel(macArm64, "darwin", "arm64");
    assert.deepEqual(macArm64, { channel: null, allowDowngrade: false });
  });
});

describe("extractReleaseNotesText", () => {
  it("normalizes string and structured release notes", () => {
    assert.equal(extractReleaseNotesText("  Hello world  "), "Hello world");
    assert.equal(
      extractReleaseNotesText([
        { version: "0.2.0", note: "Added updater" },
        { version: "0.1.9", note: "Bug fixes" },
      ]),
      "### 0.2.0\nAdded updater\n\n### 0.1.9\nBug fixes",
    );
    assert.equal(extractReleaseNotesText(null), undefined);
  });
});

describe("macBuildCanSelfUpdate", () => {
  it("only trusts Developer ID signatures", () => {
    assert.equal(
      macBuildCanSelfUpdate(
        "Executable=/x\nAuthority=Developer ID Application: Acme (ABCDE12345)\nAuthority=Apple Root CA\n",
      ),
      true,
    );
    assert.equal(
      macBuildCanSelfUpdate("Executable=/x\nSignature=adhoc\nTeamIdentifier=not set\n"),
      false,
    );
    assert.equal(
      macBuildCanSelfUpdate("Authority=Apple Development: someone (XYZ)\n"),
      false,
    );
    assert.equal(macBuildCanSelfUpdate(""), false);
    assert.equal(macBuildCanSelfUpdate(null), false);
  });
});

describe("canSelfUpdate (TON-115)", () => {
  it("lets only signed builds download and install updates themselves", () => {
    assert.equal(canSelfUpdate({ platform: "darwin", macCodesign: "Authority=Developer ID Application: X (T)\n" }), true);
    assert.equal(canSelfUpdate({ platform: "darwin", macCodesign: "Signature=adhoc\n" }), false);
    assert.equal(canSelfUpdate({ platform: "win32", windowsAppUpdateYml: "provider: github\npublisherName: Galaxia Inc\n" }), true);
    assert.equal(canSelfUpdate({ platform: "win32", windowsAppUpdateYml: "provider: github\nowner: SnowingFox\n" }), false);
    assert.equal(canSelfUpdate({ platform: "win32", windowsAppUpdateYml: null }), false);
    // Linux AppImage/deb updates carry no verified signature: never automatic.
    assert.equal(canSelfUpdate({ platform: "linux" }), false);
  });

  it("reads publisherName lists from app-update.yml", () => {
    assert.equal(windowsBuildCanSelfUpdate("publisherName:\n  - Galaxia Inc\n"), true);
    assert.equal(windowsBuildCanSelfUpdate("publisherName: \nupdaterCacheDirName: x\n"), false);
  });
});

describe("release checksums (TON-115)", () => {
  const sha = "d677a53aeb360bd50ab574114f97c0029dec7ce413425758e9fd8b6e79669d40";
  const other = "0".repeat(64);
  const sums = `${sha}  ton618-desktop-0.2.1-mac-arm64.dmg\n${other}  ton618-desktop-0.2.1-mac-x64.dmg\n`;

  it("names the platform asset like electron-builder.yml", () => {
    assert.equal(releaseAssetName("v0.2.1", "darwin", "arm64"), "ton618-desktop-0.2.1-mac-arm64.dmg");
    assert.equal(releaseAssetName("0.2.1", "linux", "x64", { appImage: true }), "ton618-desktop-0.2.1-linux-x86_64.AppImage");
    assert.equal(releaseAssetName("0.2.1", "linux", "arm64"), "ton618-desktop-0.2.1-linux-arm64.deb");
    assert.equal(releaseAssetName("0.2.1", "freebsd", "x64"), null);
    // TON-187: 0.3.0 and later are published as galaxia-desktop-*.
    assert.equal(releaseAssetName("v0.3.0", "darwin", "arm64"), "galaxia-desktop-0.3.0-mac-arm64.dmg");
    assert.equal(releaseAssetName("0.4.2", "linux", "x64"), "galaxia-desktop-0.4.2-linux-amd64.deb");
  });

  it("parses sha256sum output", () => {
    const parsed = parseSha256Sums(`${sums}garbage line\n`);
    assert.equal(parsed.get("ton618-desktop-0.2.1-mac-arm64.dmg"), sha);
    assert.equal(parsed.size, 2);
  });

  it("accepts an asset whose GitHub digest matches SHA256SUMS.txt", () => {
    const res = verifyReleaseChecksum(
      [{ name: "ton618-desktop-0.2.1-mac-arm64.dmg", digest: `sha256:${sha}` }],
      sums,
      "ton618-desktop-0.2.1-mac-arm64.dmg",
    );
    assert.deepEqual(res, { ok: true, checksum: { assetName: "ton618-desktop-0.2.1-mac-arm64.dmg", sha256: sha } });
  });

  it("flags a replaced asset or sums file as a mismatch", () => {
    const replaced = verifyReleaseChecksum(
      [{ name: "ton618-desktop-0.2.1-mac-arm64.dmg", digest: `sha256:${other}` }],
      sums,
      "ton618-desktop-0.2.1-mac-arm64.dmg",
    );
    assert.equal(replaced.ok, false);
    if (!replaced.ok) assert.equal(replaced.mismatch, true);
    const unlisted = verifyReleaseChecksum(
      [{ name: "ton618-desktop-0.2.1-mac-arm64.dmg", digest: `sha256:${sha}` }],
      `${other}  something-else.dmg\n`,
      "ton618-desktop-0.2.1-mac-arm64.dmg",
    );
    assert.equal(unlisted.ok, false);
    if (!unlisted.ok) assert.equal(unlisted.mismatch, true);
  });

  it("reports (but does not block on) releases without sums or assets", () => {
    const noSums = verifyReleaseChecksum([{ name: "ton618-desktop-0.2.1-mac-arm64.dmg" }], null, "ton618-desktop-0.2.1-mac-arm64.dmg");
    assert.equal(noSums.ok, false);
    if (!noSums.ok) assert.equal(noSums.mismatch, false);
  });

  function releaseFetch(digest: string) {
    return (async (input: string) => {
      if (input.endsWith("/releases/latest")) {
        return new Response(
          JSON.stringify({
            tag_name: "v0.2.1",
            html_url: "https://github.com/SnowingFox/ton618/releases/tag/v0.2.1",
            assets: [
              { name: "ton618-desktop-0.2.1-mac-arm64.dmg", digest: `sha256:${digest}`, browser_download_url: "https://github.com/x/y/releases/download/v0.2.1/ton618-desktop-0.2.1-mac-arm64.dmg" },
              { name: "SHA256SUMS.txt", browser_download_url: "https://github.com/SnowingFox/ton618/releases/download/v0.2.1/SHA256SUMS.txt" },
            ],
          }),
          { status: 200 },
        );
      }
      if (input.endsWith("/SHA256SUMS.txt")) return new Response(sums, { status: 200 });
      return new Response("nope", { status: 404 });
    }) as unknown as Parameters<typeof fetchLatestGitHubRelease>[1];
  }

  it("offers a verified release with its checksum", async () => {
    const res = await fetchLatestGitHubRelease("0.2.0", releaseFetch(sha), { platform: "darwin", arch: "arm64" });
    assert.equal(res.ok, true);
    if (res.ok) {
      assert.equal(res.available, true);
      assert.equal(res.latestVersion, "0.2.1");
      assert.deepEqual(res.checksum, { assetName: "ton618-desktop-0.2.1-mac-arm64.dmg", sha256: sha });
    }
  });

  it("does not offer a release whose asset fails the checksum", async () => {
    const res = await fetchLatestGitHubRelease("0.2.0", releaseFetch(other), { platform: "darwin", arch: "arm64" });
    assert.equal(res.ok, false);
    if (!res.ok) assert.match(res.error, /checksum/);
  });
});

describe("setupAutoUpdater", () => {
  let userDataDir = "";
  let disposeHandle: (() => void) | null = null;

  beforeEach(() => {
    userDataDir = mkdtempSync(join(tmpdir(), "galaxia-updater-test-"));
  });

  afterEach(() => {
    disposeHandle?.();
    disposeHandle = null;
    rmSync(userDataDir, { recursive: true, force: true });
  });

  it("broadcasts lifecycle states, coalesces checks, and runs pre-install teardown", async () => {
    const fake = createFakeAutoUpdater();
    const { runtime, invokeIpc } = createFakeRuntime(userDataDir);
    const { win, sent } = makeFakeWindow();
    let beforeInstallCalled = 0;

    const handle = setupAutoUpdater({
      getWindows: () => [win],
      platform: "darwin",
      arch: "arm64",
      isPackaged: true,
      userDataPath: userDataDir,
      currentVersion: "0.1.0",
      autoUpdater: fake.updater,
      runtime,
      startupDelayMs: 60_000,
      periodicIntervalMs: 60_000,
      installWatchdogMs: 5_000,
      onBeforeInstall: async () => {
        beforeInstallCalled += 1;
      },
    });
    disposeHandle = handle.dispose;

    assert.equal(fake.updater.autoDownload, true);
    assert.equal(fake.updater.autoInstallOnAppQuit, true);

    assert.deepEqual(await invokeIpc(IPC_CHANNELS.UPDATER_GET_PREFERENCES), {
      automaticUpdates: true,
    });
    assert.deepEqual(
      await invokeIpc(IPC_CHANNELS.UPDATER_SET_AUTOMATIC_UPDATES, false),
      { automaticUpdates: false },
    );

    fake.setCheckImpl(async () => {
      fake.emit("checking-for-update");
      fake.emit("update-available", {
        version: "0.2.0",
        releaseNotes: "New features",
      });
      return {
        updateInfo: { version: "0.2.0", releaseNotes: "New features" },
        isUpdateAvailable: true,
      };
    });

    const result = await invokeIpc<{
      ok: boolean;
      currentVersion: string;
      latestVersion: string;
      available: boolean;
    }>(IPC_CHANNELS.UPDATER_CHECK);
    assert.equal(result.ok, true);
    assert.equal(result.currentVersion, "0.1.0");
    assert.equal(result.latestVersion, "0.2.0");
    assert.equal(result.available, true);
    assert.equal(fake.checkCalls, 1);

    fake.emit("download-progress", { percent: 55.4 });
    fake.emit("update-downloaded", {
      version: "0.2.0",
      releaseNotes: "New features",
    });

    const status = handle.getStatus();
    assert.equal(status.state, "downloaded");
    if (status.state === "downloaded") {
      assert.equal(status.version, "0.2.0");
    }

    assert.equal(
      sent.some(
        (m) =>
          m.channel === IPC_CHANNELS.UPDATER_STATUS &&
          (m.payload as { state: string }).state === "downloading" &&
          (m.payload as { percent: number }).percent === 55,
      ),
      true,
    );

    await invokeIpc(IPC_CHANNELS.UPDATER_INSTALL);
    assert.equal(beforeInstallCalled, 1);
    assert.equal(fake.quitAndInstallCalls, 1);
    assert.equal(handle.isQuittingForUpdate(), true);
  });

  it("handles unpackaged dev checks cleanly via GitHub fallback", async () => {
    const { runtime, invokeIpc } = createFakeRuntime(userDataDir);
    const { win } = makeFakeWindow();
    const handle = setupAutoUpdater({
      getWindows: () => [win],
      platform: "darwin",
      arch: "arm64",
      isPackaged: false,
      userDataPath: userDataDir,
      currentVersion: "0.1.0",
      runtime,
      fetchDevLatestRelease: async () => ({
        ok: true,
        latestVersion: "0.2.5",
        available: true,
        releaseUrl: "https://github.com/SnowingFox/ton618/releases/tag/v0.2.5",
        releaseNotes: "Big release",
      }),
    });
    disposeHandle = handle.dispose;

    const result = await invokeIpc(IPC_CHANNELS.UPDATER_CHECK);
    assert.deepEqual(result, {
      ok: true,
      currentVersion: "0.1.0",
      latestVersion: "0.2.5",
      available: true,
      releaseUrl: "https://github.com/SnowingFox/ton618/releases/tag/v0.2.5",
      releaseNotes: "Big release",
      manualOnly: true,
    });
    const status = handle.getStatus();
    assert.equal(status.state, "available");
    if (status.state === "available") {
      assert.equal(status.version, "0.2.5");
      assert.equal(status.manualOnly, true);
    }
  });

  it("keeps packaged builds that cannot self-update on the release-page path", async () => {
    const { runtime, invokeIpc } = createFakeRuntime(userDataDir);
    const { win } = makeFakeWindow();
    let fetches = 0;
    const handle = setupAutoUpdater({
      getWindows: () => [win],
      platform: "darwin",
      arch: "arm64",
      isPackaged: true,
      manualUpdatesOnly: true,
      userDataPath: userDataDir,
      currentVersion: "0.2.0",
      runtime,
      startupDelayMs: 60_000,
      periodicIntervalMs: 60_000,
      fetchDevLatestRelease: async () => {
        fetches += 1;
        return {
          ok: true,
          latestVersion: "0.3.0",
          available: true,
          releaseUrl: "https://github.com/SnowingFox/ton618/releases/tag/v0.3.0",
        };
      },
    });
    disposeHandle = handle.dispose;

    const result = await invokeIpc<{ ok: boolean; manualOnly?: boolean }>(
      IPC_CHANNELS.UPDATER_CHECK,
    );
    assert.equal(result.ok, true);
    assert.equal(result.manualOnly, true);
    assert.equal(fetches, 1);
    const status = handle.getStatus();
    assert.equal(status.state, "available");
    if (status.state === "available") assert.equal(status.manualOnly, true);

    // Install is a no-op without a native updater (nothing to quit for).
    await invokeIpc(IPC_CHANNELS.UPDATER_INSTALL);
    assert.equal(handle.isQuittingForUpdate(), false);
  });

  it("never loads the native updater for unsigned packaged builds (TON-115)", async () => {
    const { runtime } = createFakeRuntime(userDataDir);
    const { win } = makeFakeWindow();
    for (const platform of ["linux", "win32", "darwin"] as const) {
      const prev = process.env.GALAXIA_FORCE_NATIVE_UPDATER;
      delete process.env.GALAXIA_FORCE_NATIVE_UPDATER;
      const handle = setupAutoUpdater({
        getWindows: () => [win],
        platform,
        arch: "x64",
        isPackaged: true,
        userDataPath: userDataDir,
        currentVersion: "0.2.0",
        runtime,
        startupDelayMs: 60_000,
        periodicIntervalMs: 60_000,
        fetchDevLatestRelease: async () => ({
          ok: true,
          latestVersion: "0.2.1",
          available: true,
          releaseUrl: "https://github.com/SnowingFox/ton618/releases/tag/v0.2.1",
        }),
      });
      const result = await handle.checkForUpdatesFromMenu();
      assert.equal(result.ok, true, platform);
      if (result.ok) assert.equal(result.manualOnly, true, platform);
      handle.dispose();
      if (prev !== undefined) process.env.GALAXIA_FORCE_NATIVE_UPDATER = prev;
    }
  });

  it("refuses updater IPC from untrusted senders", async () => {
    const fake = createFakeAutoUpdater();
    const { runtime, invokeIpc } = createFakeRuntime(userDataDir);
    const handle = setupAutoUpdater({
      getWindows: () => [],
      isPackaged: true,
      userDataPath: userDataDir,
      currentVersion: "0.1.0",
      autoUpdater: fake.updater,
      runtime,
      startupDelayMs: 60_000,
      periodicIntervalMs: 60_000,
      isTrustedSender: () => false,
    });
    disposeHandle = handle.dispose;
    await assert.rejects(invokeIpc(IPC_CHANNELS.UPDATER_INSTALL), /Not allowed/);
    assert.equal(fake.quitAndInstallCalls, 0);
  });

  it("ignores destroyed BrowserWindow instances when broadcasting", () => {
    const fake = createFakeAutoUpdater();
    const { runtime } = createFakeRuntime(userDataDir);
    const destroyedWin = {
      isDestroyed: () => true,
      get webContents() {
        throw new TypeError("Object has been destroyed");
      },
    } as unknown as BrowserWindow;

    const handle = setupAutoUpdater({
      getWindows: () => [destroyedWin],
      isPackaged: true,
      userDataPath: userDataDir,
      currentVersion: "0.1.0",
      autoUpdater: fake.updater,
      runtime,
      startupDelayMs: 60_000,
      periodicIntervalMs: 60_000,
    });
    disposeHandle = handle.dispose;

    assert.doesNotThrow(() => fake.emit("download-progress", { percent: 33 }));
  });
});
