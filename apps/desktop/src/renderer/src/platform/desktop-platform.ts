import {
  createIndexedDbSnapshotCache,
  type PlatformAdapter,
  type PlatformBrowserBridge,
  type PlatformChromeState,
  type PlatformDaemonBridge,
  type PlatformDaemonStatus,
  type PlatformDesktopAuthBridge,
  type PlatformOS,
  type PlatformUpdaterBridge,
} from "@galaxia/core";

const DEFAULT_API_BASE_URL = "http://127.0.0.1:8618";
const DEFAULT_WS_BASE_URL = "ws://127.0.0.1:8618";
const HEX_RE = /^#([0-9a-f]{3}|[0-9a-f]{6}|[0-9a-f]{8})$/i;

function inferBrowserOs(): PlatformOS {
  if (typeof navigator === "undefined") return "unknown";
  const ua = navigator.userAgent.toLowerCase();
  if (ua.includes("mac")) return "macos";
  if (ua.includes("win")) return "windows";
  if (ua.includes("linux")) return "linux";
  return "unknown";
}

function toHexByte(n: number): string {
  return Math.max(0, Math.min(255, Math.round(n)))
    .toString(16)
    .padStart(2, "0");
}

/**
 * Resolve any CSS color (including OKLCH custom properties like `oklch(...)`)
 * into a 6-digit sRGB `#rrggbb` hex string suitable for Electron window chrome.
 */
function resolveCssColorToHex(color: string | undefined, isDark: boolean): string {
  const fallback = isDark ? "#121214" : "#f4f4f6";
  const trimmed = color?.trim();
  if (trimmed && HEX_RE.test(trimmed)) {
    return trimmed;
  }

  if (typeof document !== "undefined") {
    try {
      const canvas = document.createElement("canvas");
      canvas.width = 1;
      canvas.height = 1;
      const ctx = canvas.getContext("2d");
      if (ctx) {
        const candidate =
          trimmed || getComputedStyle(document.body).backgroundColor || fallback;
        ctx.fillStyle = fallback;
        ctx.fillStyle = candidate;
        ctx.fillRect(0, 0, 1, 1);
        const [r, g, b] = ctx.getImageData(0, 0, 1, 1).data;
        if (r !== undefined && g !== undefined && b !== undefined) {
          return `#${toHexByte(r)}${toHexByte(g)}${toHexByte(b)}`;
        }
      }
    } catch {
      // Fall back to default surface color below.
    }
  }

  return fallback;
}

export function createDesktopPlatformAdapter(): PlatformAdapter {
  const desktop = typeof window !== "undefined" ? window.galaxiaDesktop : undefined;
  const runtimeConfig = desktop?.runtimeConfig;

  const daemon: PlatformDaemonBridge | undefined = desktop
    ? {
        getStatus: (): Promise<PlatformDaemonStatus> =>
          desktop.daemon.getStatus(),
        start: async (): Promise<void> => {
          await desktop.daemon.start();
        },
        stop: async (): Promise<void> => {
          await desktop.daemon.stop();
        },
        restart: async (): Promise<void> => {
          await desktop.daemon.stop();
          await desktop.daemon.start();
        },
        onStatusChange: (listener: (status: PlatformDaemonStatus) => void) =>
          desktop.daemon.onStatus(listener),
      }
    : undefined;

  const updater: PlatformUpdaterBridge | undefined = desktop
    ? {
        currentVersion: runtimeConfig?.appVersion ?? "0.3.0",
        canInstall: Boolean(runtimeConfig?.isPackaged),
        getStatus: () => desktop.updater.getStatus(),
        onStatusChange: (listener) => desktop.updater.onStatus(listener),
        checkForUpdates: () => desktop.updater.checkForUpdates(),
        downloadUpdate: () => desktop.updater.downloadUpdate(),
        installUpdate: () => desktop.updater.installUpdate(),
        getPreferences: () => desktop.updater.getPreferences(),
        setAutomaticUpdates: (enabled) =>
          desktop.updater.setAutomaticUpdates(enabled),
      }
    : undefined;

  const browser: PlatformBrowserBridge | undefined = desktop?.browser
    ? {
        listTabs: () => desktop.browser.listTabs(),
        openTab: (input) => desktop.browser.openTab(input),
        navigate: (tabId, url) => desktop.browser.navigate(tabId, url),
        nav: (tabId, action) => desktop.browser.nav(tabId, action),
        closeTab: (tabId) => desktop.browser.closeTab(tabId),
        place: (placement) => desktop.browser.place(placement),
        onTabs: (listener) => desktop.browser.onTabs(listener),
      }
    : undefined;

  const desktopAuth: PlatformDesktopAuthBridge | undefined =
    desktop?.desktopAuth
      ? {
          getConnection: () => desktop.desktopAuth.getConnection(),
          setConnection: (input) => desktop.desktopAuth.setConnection(input),
          startBrowserSignIn: () => desktop.desktopAuth.startBrowserSignIn(),
          signOut: () => desktop.desktopAuth.signOut(),
          enrollRelay: () => desktop.desktopAuth.enrollRelay(),
          declineEnroll: () => desktop.desktopAuth.declineEnroll(),
          beginInAppSignIn: desktop.desktopAuth.beginInAppSignIn
            ? () => desktop.desktopAuth.beginInAppSignIn()
            : undefined,
          completeInAppSignIn: desktop.desktopAuth.completeInAppSignIn
            ? (url) => desktop.desktopAuth.completeInAppSignIn(url)
            : undefined,
        }
      : undefined;

  return {
    isDesktop: true,
    os: runtimeConfig?.platform ?? inferBrowserOs(),
    appVersion: runtimeConfig?.appVersion,
    apiBaseUrl: runtimeConfig?.apiBaseUrl ?? DEFAULT_API_BASE_URL,
    wsBaseUrl: runtimeConfig?.wsBaseUrl ?? DEFAULT_WS_BASE_URL,

    pickDirectory: desktop
      ? (options) => desktop.pickDirectory(options?.defaultPath)
      : undefined,
    pickDirectories: desktop?.pickDirectories
      ? (options) => desktop.pickDirectories(options?.defaultPath)
      : undefined,

    openExternal: async (url: string) => {
      if (desktop) {
        await desktop.openExternal(url);
        return;
      }
      if (typeof window !== "undefined") {
        window.open(url, "_blank", "noopener,noreferrer");
      }
    },

    notify: desktop
      ? async (options) => {
          await desktop.notify({
            title: options.title,
            body: options.body ?? "",
          });
        }
      : undefined,

    reportChrome: (state: PlatformChromeState) => {
      if (!desktop) return;
      const isDark =
        state.themeMode === "dark" ||
        (state.themeMode == null &&
          typeof document !== "undefined" &&
          document.documentElement.classList.contains("dark"));
      const bg = resolveCssColorToHex(state.backgroundColor, isDark);
      desktop.reportChrome({ bg, isDark });
    },

    daemon,
    updater,
    browser,
    probeLocalAuth: desktop ? () => desktop.probeLocalAuth() : undefined,
    scanLocalSkillsAndMCP: desktop
      ? () => desktop.scanLocalSkillsAndMCP()
      : undefined,
    desktopAuth,
    // IndexedDB in the renderer is stored on disk under the app's userData directory.
    snapshotCache: createIndexedDbSnapshotCache(),
  };
}
