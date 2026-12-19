import type { BrowserWindow } from "electron";
import {
  DEFAULT_RELEASE_REPO,
  getReleaseNotesUrl,
  isNewerVersion,
  normalizeVersion,
} from "../shared/version";
import {
  IPC_CHANNELS,
  type DesktopUpdateStatus,
  type ManualUpdateCheckResult,
  type UpdaterPreferences,
} from "../shared/ipc-types";
import {
  DEFAULT_UPDATER_PREFERENCES,
  loadUpdaterPreferences,
  saveUpdaterPreferences,
  updaterPreferencesPath,
} from "./updater-preferences";
import { DESKTOP_PROFILE, updateFeedUrl } from "../shared/profile";

export const STARTUP_CHECK_DELAY_MS = 5_000;
export const PERIODIC_CHECK_INTERVAL_MS = 60 * 60 * 1000; // 1 hour
export const INSTALL_QUIT_WATCHDOG_MS = 10_000;
const DEV_GITHUB_FETCH_TIMEOUT_MS = 5_000;

export interface ChannelConfigurableUpdater {
  channel: string | null | undefined;
  allowDowngrade: boolean;
}

export interface AutoUpdaterUpdateInfo {
  version: string;
  releaseNotes?: string | Array<{ version?: string; note?: string | null }> | null;
}

export interface AutoUpdaterProgressInfo {
  percent: number;
}

export interface AutoUpdaterCheckResult {
  updateInfo: AutoUpdaterUpdateInfo;
  isUpdateAvailable?: boolean;
  downloadPromise?: Promise<unknown> | null;
}

export interface AutoUpdaterLike extends ChannelConfigurableUpdater {
  autoDownload: boolean;
  autoInstallOnAppQuit: boolean;
  on(event: "checking-for-update", listener: () => void): unknown;
  on(
    event: "update-available",
    listener: (info: AutoUpdaterUpdateInfo) => void,
  ): unknown;
  on(
    event: "update-not-available",
    listener: (info: AutoUpdaterUpdateInfo) => void,
  ): unknown;
  on(
    event: "download-progress",
    listener: (progress: AutoUpdaterProgressInfo) => void,
  ): unknown;
  on(
    event: "update-downloaded",
    listener: (info: AutoUpdaterUpdateInfo) => void,
  ): unknown;
  on(event: "error", listener: (err: Error) => void): unknown;
  removeAllListeners?(event?: string): unknown;
  checkForUpdates(): Promise<AutoUpdaterCheckResult | null>;
  downloadUpdate(): Promise<unknown>;
  quitAndInstall(isSilent?: boolean, isForceRunAfter?: boolean): void;
}

export interface ReleaseChecksum {
  /** Release asset this build should download (e.g. `galaxia-desktop-0.2.1-mac-arm64.dmg`). */
  assetName: string;
  /** Lowercase hex SHA-256, listed in SHA256SUMS.txt and matching GitHub's own asset digest. */
  sha256: string;
}

export interface GitHubReleaseCheckResult {
  ok: true;
  latestVersion: string;
  available: boolean;
  releaseUrl: string;
  releaseNotes?: string;
  publishedAt?: string;
  checksum?: ReleaseChecksum;
}

export type DevReleaseCheckOutcome =
  | GitHubReleaseCheckResult
  | { ok: false; error: string };

export type UpdaterFetchFn = (
  input: string,
  init?: RequestInit,
) => Promise<Response>;

export interface UpdaterElectronRuntime {
  ipcMain?: {
    handle(
      channel: string,
      listener: (event: unknown, ...args: unknown[]) => unknown,
    ): void;
    removeHandler(channel: string): void;
  };
  app?: {
    isPackaged: boolean;
    getVersion(): string;
    getPath(name: "userData"): string;
    on(event: "will-quit", listener: () => void): unknown;
    removeListener?(event: "will-quit", listener: () => void): unknown;
  };
  powerMonitor?: {
    on(event: "resume", listener: () => void): unknown;
    removeListener?(event: "resume", listener: () => void): unknown;
  };
  nativeAutoUpdater?: {
    on(event: "before-quit-for-update", listener: () => void): unknown;
    removeListener?(
      event: "before-quit-for-update",
      listener: () => void,
    ): unknown;
  };
  fetch?: UpdaterFetchFn;
}

export interface SetupAutoUpdaterOptions {
  getWindows: () => readonly BrowserWindow[];
  platform?: NodeJS.Platform;
  arch?: string;
  isPackaged?: boolean;
  userDataPath?: string;
  currentVersion?: string;
  autoUpdater?: AutoUpdaterLike;
  runtime?: UpdaterElectronRuntime;
  fetchDevLatestRelease?: (currentVersion: string) => Promise<DevReleaseCheckOutcome>;
  /**
   * Skip electron-updater and only point at the GitHub release (the "View
   * release" path). Defaults to true for every packaged build that is not
   * signed (see `canSelfUpdate`): unsigned builds never download or install
   * updates by themselves.
   */
  manualUpdatesOnly?: boolean;
  /** Sender check for the updater IPC channels (main passes the app-frame guard). */
  isTrustedSender?: (event: unknown) => boolean;
  onBeforeInstall?: () => void | Promise<void>;
  onInstallAborted?: () => void | Promise<void>;
  onBeforeQuitForUpdate?: () => void;
  startupDelayMs?: number;
  periodicIntervalMs?: number;
  installWatchdogMs?: number;
}

export interface AutoUpdaterHandle {
  checkForUpdatesFromMenu: () => Promise<ManualUpdateCheckResult>;
  getStatus: () => DesktopUpdateStatus;
  isQuittingForUpdate: () => boolean;
  dispose: () => void;
}

/**
 * Isolate architecture-specific update metadata channels where electron-builder
 * does not append arch suffixes automatically (`latest-x64-mac.yml` on Intel
 * macOS, `latest-arm64.yml` on Windows ARM64). Preserves `allowDowngrade = false`
 * because assigning `updater.channel` enables downgrades as a side effect.
 */
export function configurePlatformUpdateChannel(
  updater: ChannelConfigurableUpdater,
  platform: NodeJS.Platform = process.platform,
  arch: string = process.arch,
): void {
  if (platform === "darwin" && arch === "x64") {
    updater.channel = "latest-x64";
    updater.allowDowngrade = false;
    return;
  }
  if (platform === "win32" && arch === "arm64") {
    updater.channel = "latest-arm64";
    updater.allowDowngrade = false;
  }
}

export function extractReleaseNotesText(
  raw: AutoUpdaterUpdateInfo["releaseNotes"],
): string | undefined {
  if (!raw) return undefined;
  if (typeof raw === "string") {
    const trimmed = raw.trim();
    return trimmed || undefined;
  }
  if (Array.isArray(raw)) {
    const parts = raw
      .map((entry) => {
        const note = typeof entry?.note === "string" ? entry.note.trim() : "";
        if (!note) return "";
        return entry.version ? `### ${entry.version}\n${note}` : note;
      })
      .filter(Boolean);
    return parts.length > 0 ? parts.join("\n\n") : undefined;
  }
  return undefined;
}

function isDestroyedObjectError(err: unknown): boolean {
  return (
    err instanceof Error && err.message.includes("Object has been destroyed")
  );
}

function sendToLiveRenderer(
  win: BrowserWindow | null | undefined,
  channel: string,
  payload: unknown,
): void {
  if (!win || win.isDestroyed()) return;
  try {
    const { webContents } = win;
    if (webContents.isDestroyed()) return;
    webContents.send(channel, payload);
  } catch (err) {
    if (isDestroyedObjectError(err)) return;
    throw err;
  }
}

function loadElectronRuntime(): Required<UpdaterElectronRuntime> {
  // Loaded lazily so pure Node/Bun unit tests can import updater helpers
  // without triggering Electron's binary-path stub.
  // eslint-disable-next-line @typescript-eslint/no-require-imports
  const electron = require("electron") as typeof import("electron");
  const fetchImpl: UpdaterFetchFn = electron.net?.fetch
    ? (input, init) => electron.net.fetch(input, init)
    : (input, init) => globalThis.fetch(input, init);
  return {
    app: electron.app,
    ipcMain: electron.ipcMain,
    powerMonitor: electron.powerMonitor,
    nativeAutoUpdater: electron.autoUpdater,
    fetch: fetchImpl,
  };
}

/**
 * Squirrel.Mac only installs an update whose signature satisfies the running
 * app's designated requirement. Ad-hoc and unsigned builds (no Developer ID)
 * have a cdhash-pinned requirement that no new build can meet, so the update
 * would download in the background and then fail. Those builds stay on the
 * manual "View release" path instead.
 */
export function macBuildCanSelfUpdate(
  codesignOutput: string | null,
): boolean {
  if (!codesignOutput) return false;
  return /^Authority=Developer ID Application:/m.test(codesignOutput);
}

/**
 * Whether electron-updater on Windows would verify a downloaded installer: it checks the
 * Authenticode signature against `publisherName` from app-update.yml, which electron-builder
 * only writes for signed builds. Without it, updates would install unverified.
 */
export function windowsBuildCanSelfUpdate(appUpdateYml: string | null): boolean {
  if (!appUpdateYml) return false;
  const lines = appUpdateYml.split(/\r?\n/);
  const at = lines.findIndex((line) => /^publisherName:/.test(line));
  if (at < 0) return false;
  // `publisherName: Name` or a YAML list on the following lines (`  - Name`).
  if (lines[at]!.replace(/^publisherName:/, "").trim()) return true;
  return /^\s+-\s*\S/.test(lines[at + 1] ?? "");
}

/**
 * Whether this packaged build may download and install updates by itself (TON-115).
 * - macOS: only Developer ID builds (Squirrel.Mac checks the update's signature against the
 *   running app's designated requirement; ad-hoc builds cannot pass it anyway).
 * - Windows: only builds whose app-update.yml names a signing publisher.
 * - Linux: never. AppImage and deb updates carry no signature electron-updater checks, so a
 *   compromised release would install silently.
 * Everything else stays on the manual "View release" path.
 */
export function canSelfUpdate(input: {
  platform: NodeJS.Platform;
  macCodesign?: string | null;
  windowsAppUpdateYml?: string | null;
}): boolean {
  switch (input.platform) {
    case "darwin":
      return macBuildCanSelfUpdate(input.macCodesign ?? null);
    case "win32":
      return windowsBuildCanSelfUpdate(input.windowsAppUpdateYml ?? null);
    default:
      return false;
  }
}

function readWindowsAppUpdateYml(): string | null {
  try {
    // eslint-disable-next-line @typescript-eslint/no-require-imports
    const { readFileSync } = require("node:fs") as typeof import("node:fs");
    // eslint-disable-next-line @typescript-eslint/no-require-imports
    const { join } = require("node:path") as typeof import("node:path");
    return readFileSync(join(process.resourcesPath, "app-update.yml"), "utf8");
  } catch {
    return null;
  }
}

/**
 * The release asset a user of this platform/arch downloads, as electron-builder names it
 * (electron-builder.yml `artifactName`). Linux AppImage runs set `APPIMAGE`.
 */
/**
 * File-name prefix of the desktop packages of release `v` (TON-187): releases before 0.3.0 were
 * published as `ton618-desktop-*`, 0.3.0 and later as `galaxia-desktop-*`.
 */
export function desktopArtifactPrefix(version: string): string {
  const m = /^(\d+)\.(\d+)\./.exec(normalizeVersion(version));
  if (m && Number(m[1]) === 0 && Number(m[2]) < 3) return "ton618-desktop";
  return "galaxia-desktop";
}

export function releaseAssetName(
  version: string,
  platform: NodeJS.Platform,
  arch: string,
  opts: { appImage?: boolean } = {},
): string | null {
  const v = normalizeVersion(version);
  const prefix = desktopArtifactPrefix(v);
  switch (platform) {
    case "darwin":
      return arch === "arm64" || arch === "x64" ? `${prefix}-${v}-mac-${arch}.dmg` : null;
    case "linux":
      if (opts.appImage) {
        if (arch === "x64") return `${prefix}-${v}-linux-x86_64.AppImage`;
        if (arch === "arm64") return `${prefix}-${v}-linux-arm64.AppImage`;
        return null;
      }
      if (arch === "x64") return `${prefix}-${v}-linux-amd64.deb`;
      if (arch === "arm64") return `${prefix}-${v}-linux-arm64.deb`;
      return null;
    case "win32":
      return arch === "x64" || arch === "arm64" ? `${prefix}-${v}-windows-${arch}.exe` : null;
    default:
      return null;
  }
}

/** Parse `sha256sum` output (`<hex>  <name>` per line) into name -> lowercase hex. */
export function parseSha256Sums(text: string): Map<string, string> {
  const out = new Map<string, string>();
  for (const line of text.split(/\r?\n/)) {
    const m = /^([0-9a-fA-F]{64})\s+\*?(\S.*?)\s*$/.exec(line);
    if (m) out.set(m[2]!, m[1]!.toLowerCase());
  }
  return out;
}

export interface GitHubReleaseAsset {
  name?: string;
  browser_download_url?: string;
  /** `sha256:<hex>`, computed by GitHub when the asset was uploaded. */
  digest?: string | null;
}

export type ReleaseChecksumOutcome =
  | { ok: true; checksum: ReleaseChecksum }
  | { ok: false; mismatch: boolean; reason: string };

/**
 * Cross-check the platform asset's SHA-256 between the release's SHA256SUMS.txt and GitHub's
 * server-side asset digest. A mismatch means the asset or the sums file was replaced after the
 * release was cut, so the update is not offered. Note: both live in the same GitHub release;
 * this catches partial tampering and corruption, not a full release takeover (that needs signed
 * builds or signed checksums).
 */
export function verifyReleaseChecksum(
  assets: readonly GitHubReleaseAsset[],
  sumsText: string | null,
  assetName: string | null,
): ReleaseChecksumOutcome {
  if (!assetName) return { ok: false, mismatch: false, reason: "no release asset for this platform" };
  const asset = assets.find((a) => a?.name === assetName);
  if (!asset) return { ok: false, mismatch: false, reason: `release has no ${assetName}` };
  if (sumsText == null) return { ok: false, mismatch: false, reason: "release has no SHA256SUMS.txt" };
  const listed = parseSha256Sums(sumsText).get(assetName);
  if (!listed) return { ok: false, mismatch: true, reason: `SHA256SUMS.txt does not list ${assetName}` };
  const digest = typeof asset.digest === "string" ? asset.digest.trim().toLowerCase() : "";
  if (digest) {
    const m = /^sha256:([0-9a-f]{64})$/.exec(digest);
    if (!m || m[1] !== listed) {
      return { ok: false, mismatch: true, reason: `${assetName} does not match SHA256SUMS.txt` };
    }
  }
  return { ok: true, checksum: { assetName, sha256: listed } };
}

const MAX_SUMS_BYTES = 64 * 1024;

function readMacCodesignInfo(execPath: string): string | null {
  try {
    // eslint-disable-next-line @typescript-eslint/no-require-imports
    const { spawnSync } = require("node:child_process") as typeof import("node:child_process");
    // eslint-disable-next-line @typescript-eslint/no-require-imports
    const { resolve } = require("node:path") as typeof import("node:path");
    // <App>.app/Contents/MacOS/<exe> -> <App>.app
    const bundle = resolve(execPath, "..", "..", "..");
    const res = spawnSync("/usr/bin/codesign", ["-dv", "--verbose=2", bundle], {
      encoding: "utf8",
      timeout: 3_000,
    });
    // codesign -d prints its report on stderr.
    return `${res.stdout ?? ""}${res.stderr ?? ""}`;
  } catch {
    return null;
  }
}

function loadElectronAutoUpdater(): AutoUpdaterLike {
  // Defer loading until packaged runtime needs it so unit tests & dev boots stay light.
  // eslint-disable-next-line @typescript-eslint/no-require-imports
  return (require("electron-updater") as { autoUpdater: AutoUpdaterLike })
    .autoUpdater;
}

export interface ReleaseCheckContext {
  platform: NodeJS.Platform;
  arch: string;
  /** Linux AppImage run (electron sets `APPIMAGE`). */
  appImage?: boolean;
}

async function readLimitedText(res: Response, maxBytes: number): Promise<string | null> {
  const declared = Number(res.headers.get("content-length") ?? "");
  if (Number.isFinite(declared) && declared > maxBytes) return null;
  const buf = await res.arrayBuffer();
  if (buf.byteLength > maxBytes) return null;
  return new TextDecoder().decode(buf);
}

/**
 * Check GitHub Releases for a newer version (the manual "View release" path). When a newer
 * release exists, its platform asset is cross-checked against SHA256SUMS.txt and GitHub's asset
 * digest; on a mismatch the update is not offered and the check reports an error instead.
 */
export async function fetchLatestGitHubRelease(
  currentVersion: string,
  fetchFn: UpdaterFetchFn,
  context: ReleaseCheckContext = { platform: process.platform, arch: process.arch },
): Promise<DevReleaseCheckOutcome> {
  const repo =
    process.env.GALAXIA_RELEASE_REPO?.trim().replace(/^\/+|\/+$/g, "") ||
    DEFAULT_RELEASE_REPO;
  const apiBase =
    process.env.GALAXIA_RELEASE_API_BASE_URL?.trim().replace(/\/+$/, "") ||
    "https://api.github.com";
  const url = `${apiBase}/repos/${repo}/releases/latest`;
  const headers: Record<string, string> = {
    Accept: "application/vnd.github+json",
    "User-Agent": `galaxia-desktop/${normalizeVersion(currentVersion)}`,
  };
  const token = process.env.GALAXIA_GITHUB_TOKEN?.trim();
  if (token) {
    headers.Authorization = `Bearer ${token}`;
  }

  try {
    const res = await fetchFn(url, {
      headers,
      signal: AbortSignal.timeout(DEV_GITHUB_FETCH_TIMEOUT_MS),
    });
    if (res.status === 404) {
      return {
        ok: true,
        latestVersion: normalizeVersion(currentVersion),
        available: false,
        releaseUrl: getReleaseNotesUrl(undefined, repo),
      };
    }
    if (!res.ok) {
      const msg =
        res.status === 403 || res.status === 429
          ? "GitHub API rate limit reached; try again later."
          : `Release check failed (HTTP ${res.status}).`;
      return { ok: false, error: msg };
    }
    const data = (await res.json()) as {
      tag_name?: string;
      html_url?: string;
      body?: string;
      published_at?: string;
      draft?: boolean;
      prerelease?: boolean;
      assets?: GitHubReleaseAsset[];
    };
    if (data.draft || data.prerelease || !data.tag_name) {
      return {
        ok: true,
        latestVersion: normalizeVersion(currentVersion),
        available: false,
        releaseUrl: getReleaseNotesUrl(undefined, repo),
      };
    }
    const latestVersion = normalizeVersion(data.tag_name);
    const available = isNewerVersion(latestVersion, currentVersion);
    const base = {
      ok: true as const,
      latestVersion,
      available,
      releaseUrl: getReleaseNotesUrl(latestVersion, repo),
      releaseNotes: data.body?.trim() || undefined,
      publishedAt: data.published_at?.trim() || undefined,
    };
    if (!available) return base;

    // Verify the release before pointing the user at it.
    const assets = Array.isArray(data.assets) ? data.assets : [];
    const sumsAsset = assets.find((a) => a?.name === "SHA256SUMS.txt");
    let sumsText: string | null = null;
    const sumsUrl = sumsAsset?.browser_download_url;
    if (sumsUrl && /^https:\/\/github\.com\//.test(sumsUrl)) {
      try {
        const sumsRes = await fetchFn(sumsUrl, {
          headers: { "User-Agent": headers["User-Agent"]! },
          signal: AbortSignal.timeout(DEV_GITHUB_FETCH_TIMEOUT_MS),
        });
        sumsText = sumsRes.ok ? await readLimitedText(sumsRes, MAX_SUMS_BYTES) : null;
      } catch {
        sumsText = null;
      }
    }
    const verified = verifyReleaseChecksum(
      assets,
      sumsText,
      releaseAssetName(latestVersion, context.platform, context.arch, { appImage: context.appImage }),
    );
    if (verified.ok) return { ...base, checksum: verified.checksum };
    if (verified.mismatch) {
      return {
        ok: false,
        error: `Release v${latestVersion} failed its checksum check (${verified.reason}). Not offering it; please report this.`,
      };
    }
    // Missing asset or sums file (older or partial release): still point at the release page.
    console.warn(`[galaxia:updater] release v${latestVersion} not checksum-verified: ${verified.reason}`);
    return base;
  } catch (err) {
    return {
      ok: false,
      error: err instanceof Error ? err.message : String(err),
    };
  }
}

/** Where "View release" points: the GitHub release, or the server's download page (TON-190). */
function releasePageUrl(version?: string): string {
  const feed = updateFeedUrl();
  return feed ? `${feed}/` : getReleaseNotesUrl(version);
}

/** What GET /api/desktop/download answers (the server's desktop download source, TON-190). */
interface ServerDesktopDownload {
  version?: string;
  pageUrl?: string;
  notesUrl?: string;
  publishedAt?: string;
}

/**
 * Check this build's own server for a newer desktop version (builds whose profile says
 * `updates.provider: "server"`): GET <server>/api/desktop/download, the same answer the web's
 * download buttons use. A newer version points the user at the server's download page.
 */
export async function fetchLatestServerRelease(
  currentVersion: string,
  fetchFn: UpdaterFetchFn,
  serverUrl: string = DESKTOP_PROFILE.serverUrl,
): Promise<DevReleaseCheckOutcome> {
  const base = serverUrl.replace(/\/+$/, "");
  try {
    const res = await fetchFn(`${base}/api/desktop/download`, {
      headers: { Accept: "application/json", "User-Agent": `galaxia-desktop/${normalizeVersion(currentVersion)}` },
      signal: AbortSignal.timeout(DEV_GITHUB_FETCH_TIMEOUT_MS),
    });
    if (!res.ok) return { ok: false, error: `Update check failed (HTTP ${res.status}).` };
    const data = (await res.json()) as ServerDesktopDownload;
    const latestVersion = normalizeVersion(typeof data.version === "string" ? data.version : "");
    const pageUrl = typeof data.pageUrl === "string" && /^https?:\/\//.test(data.pageUrl) ? data.pageUrl : `${base}/downloads/desktop/`;
    if (!latestVersion) {
      return { ok: true, latestVersion: normalizeVersion(currentVersion), available: false, releaseUrl: pageUrl };
    }
    return {
      ok: true,
      latestVersion,
      available: isNewerVersion(latestVersion, currentVersion),
      releaseUrl: typeof data.notesUrl === "string" && /^https?:\/\//.test(data.notesUrl) ? data.notesUrl : pageUrl,
      publishedAt: typeof data.publishedAt === "string" ? data.publishedAt : undefined,
    };
  } catch (err) {
    return { ok: false, error: err instanceof Error ? err.message : String(err) };
  }
}

export function setupAutoUpdater(
  options: SetupAutoUpdaterOptions,
): AutoUpdaterHandle {
  const needsElectronRuntime =
    !options.runtime?.app ||
    !options.runtime?.ipcMain ||
    (!options.fetchDevLatestRelease && !options.runtime?.fetch);
  const lazyRuntime = needsElectronRuntime ? loadElectronRuntime() : null;

  const electronApp = options.runtime?.app ?? lazyRuntime!.app;
  const electronIpc = options.runtime?.ipcMain ?? lazyRuntime!.ipcMain;
  const electronPower =
    options.runtime?.powerMonitor ?? lazyRuntime?.powerMonitor;
  const electronNativeUpdater =
    options.runtime?.nativeAutoUpdater ?? lazyRuntime?.nativeAutoUpdater;
  const fetchFn: UpdaterFetchFn =
    options.runtime?.fetch ??
    lazyRuntime?.fetch ??
    ((input, init) => globalThis.fetch(input, init));

  const platform = options.platform ?? process.platform;
  const arch = options.arch ?? process.arch;
  const isPackaged =
    options.isPackaged ??
    (electronApp.isPackaged || process.env.GALAXIA_FORCE_DEV_UPDATER === "1");
  const currentVersion = normalizeVersion(
    options.currentVersion ?? electronApp.getVersion(),
  );
  const startupDelayMs = options.startupDelayMs ?? STARTUP_CHECK_DELAY_MS;
  const periodicIntervalMs =
    options.periodicIntervalMs ?? PERIODIC_CHECK_INTERVAL_MS;
  const installWatchdogMs =
    options.installWatchdogMs ?? INSTALL_QUIT_WATCHDOG_MS;
  // Unsigned builds never download or install updates by themselves (TON-115): they only
  // check GitHub Releases and offer "View release". GALAXIA_FORCE_NATIVE_UPDATER=1 is a
  // developer override for testing the native path.
  const manualUpdatesOnly =
    options.manualUpdatesOnly ??
    (isPackaged &&
      !options.autoUpdater &&
      process.env.GALAXIA_FORCE_NATIVE_UPDATER !== "1" &&
      !canSelfUpdate({
        platform,
        macCodesign: platform === "darwin" ? readMacCodesignInfo(process.execPath) : null,
        windowsAppUpdateYml: platform === "win32" ? readWindowsAppUpdateYml() : null,
      }));
  const fetchDevLatestRelease =
    options.fetchDevLatestRelease ??
    ((version: string) =>
      updateFeedUrl()
        ? fetchLatestServerRelease(version, fetchFn)
        : fetchLatestGitHubRelease(version, fetchFn, {
        platform,
        arch,
        appImage: Boolean(process.env.APPIMAGE),
      }));
  const ipcGuard = options.isTrustedSender;

  const preferencesFilePath = updaterPreferencesPath(
    options.userDataPath ?? electronApp.getPath("userData"),
  );

  let currentStatus: DesktopUpdateStatus = { state: "idle" };
  let automaticUpdatesEnabled = DEFAULT_UPDATER_PREFERENCES.automaticUpdates;
  let startupCheckElapsed = false;
  let startupTimer: ReturnType<typeof setTimeout> | null = null;
  let periodicTimer: ReturnType<typeof setInterval> | null = null;
  let installWatchdogTimer: ReturnType<typeof setTimeout> | null = null;
  let lastCheckAt = 0;

  let activeTargetVersion: string | null = null;
  let activeReleaseUrl: string | undefined;
  let activeReleaseNotes: string | undefined;
  let pendingUserInitiated = false;

  let inFlightCheck: Promise<AutoUpdaterCheckResult | null> | null = null;
  let installFlow: Promise<void> | null = null;
  let quittingForUpdate = false;
  let appQuitting = false;
  let disposed = false;

  const preferencesReady = loadUpdaterPreferences(preferencesFilePath).then(
    (preferences) => {
      automaticUpdatesEnabled = preferences.automaticUpdates;
      return preferences;
    },
  );

  const broadcastStatus = (next: DesktopUpdateStatus): void => {
    currentStatus = next;
    for (const win of options.getWindows()) {
      sendToLiveRenderer(win, IPC_CHANNELS.UPDATER_STATUS, next);
    }
  };

  let updater: AutoUpdaterLike | null = null;
  if (isPackaged && !manualUpdatesOnly) {
    updater = options.autoUpdater ?? loadElectronAutoUpdater();
    // Only signed builds reach this point (see manualUpdatesOnly). Their updates are verified
    // by the OS updater (Squirrel.Mac designated requirement, Authenticode publisherName):
    // download in the background and apply on next quit or when the user clicks Restart.
    updater.autoDownload = true;
    updater.autoInstallOnAppQuit = true;
    configurePlatformUpdateChannel(updater, platform, arch);

    updater.on("checking-for-update", () => {
      broadcastStatus({
        state: "checking",
        ...(pendingUserInitiated ? { userInitiated: true } : {}),
      });
    });

    updater.on("update-available", (info) => {
      lastCheckAt = Date.now();
      const version = normalizeVersion(info.version);
      const releaseUrl = releasePageUrl(version);
      const releaseNotes = extractReleaseNotesText(info.releaseNotes);
      const userInitiated = pendingUserInitiated;
      pendingUserInitiated = false;

      activeTargetVersion = version;
      activeReleaseUrl = releaseUrl;
      activeReleaseNotes = releaseNotes;

      broadcastStatus({
        state: "available",
        version,
        releaseUrl,
        releaseNotes,
        ...(userInitiated ? { userInitiated: true } : {}),
      });
    });

    updater.on("update-not-available", (info) => {
      lastCheckAt = Date.now();
      const userInitiated = pendingUserInitiated;
      pendingUserInitiated = false;

      broadcastStatus({
        state: "not-available",
        currentVersion,
        latestVersion: info?.version
          ? normalizeVersion(info.version)
          : currentVersion,
        checkedAt: new Date().toISOString(),
        ...(userInitiated ? { userInitiated: true } : {}),
      });
    });

    updater.on("download-progress", (progress) => {
      const version = activeTargetVersion ?? currentVersion;
      const percent = Math.max(
        0,
        Math.min(100, Math.round(Number(progress.percent) || 0)),
      );
      broadcastStatus({
        state: "downloading",
        version,
        percent,
        releaseUrl: activeReleaseUrl,
        releaseNotes: activeReleaseNotes,
      });
    });

    updater.on("update-downloaded", (info) => {
      const version = normalizeVersion(info.version);
      const releaseUrl = releasePageUrl(version);
      const releaseNotes =
        extractReleaseNotesText(info.releaseNotes) ?? activeReleaseNotes;
      activeTargetVersion = version;
      activeReleaseUrl = releaseUrl;
      activeReleaseNotes = releaseNotes;
      pendingUserInitiated = false;

      broadcastStatus({
        state: "downloaded",
        version,
        releaseUrl,
        releaseNotes,
      });
    });

    updater.on("error", (err) => {
      const message = err instanceof Error ? err.message : String(err);
      const userInitiated = pendingUserInitiated;
      pendingUserInitiated = false;
      console.error("[galaxia:updater] auto-updater error:", message);
      broadcastStatus({
        state: "error",
        message,
        ...(activeTargetVersion ? { version: activeTargetVersion } : {}),
        ...(userInitiated ? { userInitiated: true } : {}),
      });
    });
  }

  // Single-flight guard around checkForUpdates(). Coalesces concurrent startup,
  // periodic, resume, and manual checks and catches downloadPromise rejections.
  const checkForUpdatesOnce = (): Promise<AutoUpdaterCheckResult | null> => {
    if (!updater) return Promise.resolve(null);
    if (inFlightCheck) return inFlightCheck;

    const p = updater
      .checkForUpdates()
      .then((result) => {
        void result?.downloadPromise?.catch((err: unknown) => {
          const message = err instanceof Error ? err.message : String(err);
          console.error("[galaxia:updater] failed to download update:", message);
          broadcastStatus({
            state: "error",
            message,
            ...(activeTargetVersion ? { version: activeTargetVersion } : {}),
          });
        });
        return result;
      })
      .finally(() => {
        if (inFlightCheck === p) {
          inFlightCheck = null;
        }
      });

    inFlightCheck = p;
    return p;
  };

  const runAutomaticCheck = (errorPrefix: string): void => {
    if (disposed || !isPackaged) return;
    if (
      currentStatus.state === "downloading" ||
      currentStatus.state === "downloaded" ||
      quittingForUpdate
    ) {
      return;
    }
    void preferencesReady
      .then(async (): Promise<void> => {
        if (disposed || !automaticUpdatesEnabled) return;
        if (!updater) {
          await checkGitHubRelease(false);
          return;
        }
        await checkForUpdatesOnce();
      })
      .catch((err) => {
        console.error(errorPrefix, err);
      });
  };

  const scheduleBackgroundChecks = (): void => {
    if (disposed || !isPackaged) return;
    if (startupTimer === null && !startupCheckElapsed) {
      startupTimer = setTimeout(() => {
        startupTimer = null;
        startupCheckElapsed = true;
        runAutomaticCheck("[galaxia:updater] startup check failed:");
      }, startupDelayMs);
    }
    if (periodicTimer === null) {
      periodicTimer = setInterval(() => {
        runAutomaticCheck("[galaxia:updater] periodic check failed:");
      }, periodicIntervalMs);
    }
  };

  const cancelBackgroundChecks = (): void => {
    if (startupTimer !== null) {
      clearTimeout(startupTimer);
      startupTimer = null;
    }
    if (periodicTimer !== null) {
      clearInterval(periodicTimer);
      periodicTimer = null;
    }
  };

  const handlePowerResume = (): void => {
    if (disposed || !isPackaged || !automaticUpdatesEnabled) return;
    if (Date.now() - lastCheckAt >= periodicIntervalMs) {
      runAutomaticCheck("[galaxia:updater] resume check failed:");
    }
  };

  // Unpackaged dev builds and macOS builds that cannot self-update: check
  // GitHub Releases metadata without invoking Squirrel/electron-updater and
  // offer the release page ("manualOnly").
  const checkGitHubRelease = async (
    userInitiated: boolean,
  ): Promise<ManualUpdateCheckResult> => {
    const flag = userInitiated ? { userInitiated: true } : {};
    broadcastStatus({ state: "checking", ...flag });
    const outcome = await fetchDevLatestRelease(currentVersion);
    lastCheckAt = Date.now();
    if (!outcome.ok) {
      broadcastStatus({ state: "error", message: outcome.error, ...flag });
      return { ok: false, error: outcome.error };
    }
    if (outcome.available) {
      broadcastStatus({
        state: "available",
        version: outcome.latestVersion,
        releaseUrl: outcome.releaseUrl,
        releaseNotes: outcome.releaseNotes,
        publishedAt: outcome.publishedAt,
        manualOnly: true,
        ...flag,
      });
    } else {
      broadcastStatus({
        state: "not-available",
        currentVersion,
        latestVersion: outcome.latestVersion,
        checkedAt: new Date().toISOString(),
        ...flag,
      });
    }
    return {
      ok: true,
      currentVersion,
      latestVersion: outcome.latestVersion,
      available: outcome.available,
      releaseUrl: outcome.releaseUrl,
      releaseNotes: outcome.releaseNotes,
      manualOnly: true,
    };
  };

  const performManualCheck = async (): Promise<ManualUpdateCheckResult> => {
    if (currentStatus.state === "downloaded") {
      return {
        ok: true,
        currentVersion,
        latestVersion: currentStatus.version,
        available: true,
        releaseUrl: currentStatus.releaseUrl,
        releaseNotes: currentStatus.releaseNotes,
      };
    }

    if (!updater) return checkGitHubRelease(true);

    pendingUserInitiated = true;
    broadcastStatus({ state: "checking", userInitiated: true });
    try {
      const result = await checkForUpdatesOnce();
      lastCheckAt = Date.now();
      const latestVersion = result?.updateInfo?.version
        ? normalizeVersion(result.updateInfo.version)
        : currentVersion;
      // Trust electron-updater's own availability decision (honors staged
      // rollouts, channels, and minimumSystemVersion gates).
      const available = result?.isUpdateAvailable ?? false;
      const releaseUrl = releasePageUrl(latestVersion);
      const releaseNotes = extractReleaseNotesText(
        result?.updateInfo?.releaseNotes,
      );

      if (!available && currentStatus.state === "checking") {
        pendingUserInitiated = false;
        broadcastStatus({
          state: "not-available",
          currentVersion,
          latestVersion,
          checkedAt: new Date().toISOString(),
          userInitiated: true,
        });
      }

      return {
        ok: true,
        currentVersion,
        latestVersion,
        available,
        releaseUrl,
        releaseNotes,
      };
    } catch (err) {
      pendingUserInitiated = false;
      const message = err instanceof Error ? err.message : String(err);
      broadcastStatus({
        state: "error",
        message,
        userInitiated: true,
      });
      return { ok: false, error: message };
    }
  };

  const performInstall = (): Promise<void> => {
    if (!updater) return Promise.resolve();
    if (installFlow) return installFlow;

    const downloadedVersion =
      currentStatus.state === "downloaded"
        ? currentStatus.version
        : activeTargetVersion ?? currentVersion;
    const downloadedUrl = activeReleaseUrl;
    const downloadedNotes = activeReleaseNotes;

    installFlow = (async () => {
      quittingForUpdate = true;
      broadcastStatus({
        state: "downloaded",
        version: downloadedVersion,
        releaseUrl: downloadedUrl,
        releaseNotes: downloadedNotes,
        installing: true,
      });

      try {
        await options.onBeforeInstall?.();
      } catch (err) {
        console.error(
          "[galaxia:updater] pre-install cleanup failed; proceeding anyway:",
          err,
        );
      }

      const previousAutoInstall = updater.autoInstallOnAppQuit;
      installWatchdogTimer = setTimeout(() => {
        installWatchdogTimer = null;
        if (appQuitting || disposed) return;
        quittingForUpdate = false;
        updater.autoInstallOnAppQuit = previousAutoInstall;
        broadcastStatus({
          state: "downloaded",
          version: downloadedVersion,
          releaseUrl: downloadedUrl,
          releaseNotes: downloadedNotes,
          installing: false,
        });
        void Promise.resolve(options.onInstallAborted?.()).catch((err) => {
          console.error("[galaxia:updater] install abort recovery failed:", err);
        });
      }, installWatchdogMs);

      try {
        updater.quitAndInstall(false, true);
      } catch (err) {
        if (installWatchdogTimer) {
          clearTimeout(installWatchdogTimer);
          installWatchdogTimer = null;
        }
        quittingForUpdate = false;
        const message = err instanceof Error ? err.message : String(err);
        broadcastStatus({
          state: "error",
          message,
          version: downloadedVersion,
          userInitiated: true,
        });
        void Promise.resolve(options.onInstallAborted?.()).catch(() => {});
      }
    })().finally(() => {
      installFlow = null;
    });

    return installFlow;
  };

  const handleWillQuit = (): void => {
    appQuitting = true;
    if (installWatchdogTimer) {
      clearTimeout(installWatchdogTimer);
      installWatchdogTimer = null;
    }
  };

  const handleBeforeQuitForUpdate = (): void => {
    quittingForUpdate = true;
    options.onBeforeQuitForUpdate?.();
  };

  electronApp.on("will-quit", handleWillQuit);
  if (platform === "darwin" && electronNativeUpdater?.on) {
    electronNativeUpdater.on("before-quit-for-update", handleBeforeQuitForUpdate);
  }
  electronPower?.on?.("resume", handlePowerResume);

  // Register IPC handlers (only the app renderer may call them).
  const handleTrusted = (
    channel: string,
    listener: (event: unknown, ...args: unknown[]) => unknown,
  ): void => {
    electronIpc.handle(channel, (event, ...args) => {
      if (ipcGuard && !ipcGuard(event)) {
        console.warn(`[galaxia:security] refused IPC ${channel} from untrusted sender`);
        throw new Error("Not allowed");
      }
      return listener(event, ...args);
    });
  };
  handleTrusted(
    IPC_CHANNELS.UPDATER_GET_STATUS,
    async (): Promise<DesktopUpdateStatus> => currentStatus,
  );

  handleTrusted(
    IPC_CHANNELS.UPDATER_CHECK,
    async (): Promise<ManualUpdateCheckResult> => performManualCheck(),
  );

  handleTrusted(IPC_CHANNELS.UPDATER_DOWNLOAD, async (): Promise<void> => {
    if (!updater) return;
    await updater.downloadUpdate();
  });

  handleTrusted(IPC_CHANNELS.UPDATER_INSTALL, async (): Promise<void> => {
    await performInstall();
  });

  handleTrusted(
    IPC_CHANNELS.UPDATER_GET_PREFERENCES,
    async (): Promise<UpdaterPreferences> => {
      await preferencesReady;
      return { automaticUpdates: automaticUpdatesEnabled };
    },
  );

  handleTrusted(
    IPC_CHANNELS.UPDATER_SET_AUTOMATIC_UPDATES,
    async (_event, enabled: unknown): Promise<UpdaterPreferences> => {
      if (typeof enabled !== "boolean") {
        throw new TypeError("automaticUpdates must be a boolean");
      }
      await preferencesReady;
      const wasEnabled = automaticUpdatesEnabled;
      const preferences: UpdaterPreferences = { automaticUpdates: enabled };
      await saveUpdaterPreferences(preferencesFilePath, preferences);
      automaticUpdatesEnabled = enabled;

      if (!enabled) {
        cancelBackgroundChecks();
      } else if (!wasEnabled) {
        if (startupCheckElapsed) {
          runAutomaticCheck("[galaxia:updater] check failed:");
        }
        scheduleBackgroundChecks();
      }

      return preferences;
    },
  );

  // Start background update checks once preferences are loaded.
  void preferencesReady.then((prefs) => {
    if (disposed) return;
    if (prefs.automaticUpdates) {
      scheduleBackgroundChecks();
    }
  });

  return {
    checkForUpdatesFromMenu: performManualCheck,
    getStatus: () => currentStatus,
    isQuittingForUpdate: () => quittingForUpdate,
    dispose: () => {
      disposed = true;
      cancelBackgroundChecks();
      if (installWatchdogTimer) {
        clearTimeout(installWatchdogTimer);
        installWatchdogTimer = null;
      }
      electronApp.removeListener?.("will-quit", handleWillQuit);
      if (platform === "darwin" && electronNativeUpdater?.removeListener) {
        electronNativeUpdater.removeListener(
          "before-quit-for-update",
          handleBeforeQuitForUpdate,
        );
      }
      electronPower?.removeListener?.("resume", handlePowerResume);
      electronIpc.removeHandler(IPC_CHANNELS.UPDATER_GET_STATUS);
      electronIpc.removeHandler(IPC_CHANNELS.UPDATER_CHECK);
      electronIpc.removeHandler(IPC_CHANNELS.UPDATER_DOWNLOAD);
      electronIpc.removeHandler(IPC_CHANNELS.UPDATER_INSTALL);
      electronIpc.removeHandler(IPC_CHANNELS.UPDATER_GET_PREFERENCES);
      electronIpc.removeHandler(IPC_CHANNELS.UPDATER_SET_AUTOMATIC_UPDATES);
    },
  };
}
