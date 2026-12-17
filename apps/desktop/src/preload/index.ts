/**
 * Preload for the app window (TON-115). Exposes exactly one object, `window.galaxiaDesktop`: a
 * typed API whose every method maps to one fixed IPC channel. Nothing generic crosses the bridge
 * (no raw `ipcRenderer`, no `process.env`, no channel names chosen by the page), and main checks
 * that each message comes from the app renderer's own frame (see main/security.ts).
 *
 * The built-in browser tabs never load this preload: they run in their own session with no
 * preload at all.
 */
import { contextBridge, ipcRenderer, type IpcRendererEvent } from "electron";
import type {
  LocalAuthProbeResult,
  LocalDiscoveryResult,
  PlatformDesktopConnection,
} from "@galaxia/core";
import {
  IPC_CHANNELS,
  isDesktopShortcutAction,
  normalizePlatformOS,
  type BrowserViewPlacement,
  type ChromeReportPayload,
  type DaemonStatus,
  type DesktopAuthChangedPayload,
  type DesktopBrowserHostStatus,
  type DesktopBrowserNavAction,
  type DesktopBrowserTab,
  type DesktopEnrollRelayResult,
  type DesktopSignOutResult,
  type DesktopRuntimeConfig,
  type DesktopSetConnectionInput,
  type DesktopShortcutAction,
  type DesktopUpdateStatus,
  type ManualUpdateCheckResult,
  type NotificationPayload,
  type ServerStatus,
  type GalaxiaDesktopAPI,
  type UpdaterPreferences,
} from "../shared/ipc-types";

function fetchRuntimeConfig(): DesktopRuntimeConfig {
  try {
    const config = ipcRenderer.sendSync(
      IPC_CHANNELS.RUNTIME_CONFIG_GET,
    ) as DesktopRuntimeConfig | undefined;
    if (config && typeof config.apiBaseUrl === "string") {
      return config;
    }
  } catch {
    // Fall back to local defaults if sync IPC is unavailable.
  }
  return {
    apiBaseUrl: "http://127.0.0.1:8618",
    wsBaseUrl: "ws://127.0.0.1:8618",
    platform: normalizePlatformOS(process.platform),
    appVersion: "0.3.0",
    isPackaged: false,
    serverManaged: false,
    daemonStatus: {
      running: false,
      connected: false,
    },
  };
}

const runtimeConfig = fetchRuntimeConfig();

const galaxiaDesktop: GalaxiaDesktopAPI = {
  runtimeConfig,

  pickDirectory: (defaultPath?: string): Promise<string | null> =>
    ipcRenderer.invoke(IPC_CHANNELS.PICK_DIRECTORY, defaultPath),

  pickDirectories: (defaultPath?: string): Promise<string[]> =>
    ipcRenderer.invoke(IPC_CHANNELS.PICK_DIRECTORIES, defaultPath),

  openExternal: (url: string): Promise<void> =>
    ipcRenderer.invoke(IPC_CHANNELS.OPEN_EXTERNAL, url),

  notify: (payload: NotificationPayload): Promise<void> =>
    ipcRenderer.invoke(IPC_CHANNELS.NOTIFY, payload),

  reportChrome: (payload: ChromeReportPayload): void => {
    ipcRenderer.send(IPC_CHANNELS.REPORT_CHROME, payload);
  },

  closeWindow: (): void => {
    ipcRenderer.send(IPC_CHANNELS.WINDOW_CLOSE);
  },

  onShortcut: (listener: (action: DesktopShortcutAction) => void): (() => void) => {
    const handler = (_event: IpcRendererEvent, action: unknown) => {
      if (isDesktopShortcutAction(action)) {
        listener(action);
      }
    };
    ipcRenderer.on(IPC_CHANNELS.SHORTCUT, handler);
    return () => {
      ipcRenderer.removeListener(IPC_CHANNELS.SHORTCUT, handler);
    };
  },

  daemon: {
    getStatus: (): Promise<DaemonStatus> =>
      ipcRenderer.invoke(IPC_CHANNELS.DAEMON_GET_STATUS),

    start: (serverWsUrl?: string): Promise<DaemonStatus> =>
      ipcRenderer.invoke(IPC_CHANNELS.DAEMON_START, serverWsUrl),

    stop: (): Promise<DaemonStatus> =>
      ipcRenderer.invoke(IPC_CHANNELS.DAEMON_STOP),

    onStatus: (listener: (status: DaemonStatus) => void): (() => void) => {
      const handler = (_event: IpcRendererEvent, status: DaemonStatus) => {
        listener(status);
      };
      ipcRenderer.on(IPC_CHANNELS.DAEMON_STATUS, handler);
      return () => {
        ipcRenderer.removeListener(IPC_CHANNELS.DAEMON_STATUS, handler);
      };
    },
  },

  server: {
    getStatus: (): Promise<ServerStatus> =>
      ipcRenderer.invoke(IPC_CHANNELS.SERVER_GET_STATUS),

    restart: (): Promise<void> =>
      ipcRenderer.invoke(IPC_CHANNELS.SERVER_RESTART),
  },

  browser: {
    listTabs: (): Promise<DesktopBrowserTab[]> =>
      ipcRenderer.invoke(IPC_CHANNELS.BROWSER_LIST_TABS),

    openTab: (input: { threadId?: string; url?: string }): Promise<DesktopBrowserTab> =>
      ipcRenderer.invoke(IPC_CHANNELS.BROWSER_OPEN_TAB, input),

    navigate: (tabId: string, url: string): Promise<DesktopBrowserTab> =>
      ipcRenderer.invoke(IPC_CHANNELS.BROWSER_NAVIGATE, tabId, url),

    nav: (tabId: string, action: DesktopBrowserNavAction): Promise<DesktopBrowserTab> =>
      ipcRenderer.invoke(IPC_CHANNELS.BROWSER_NAV, tabId, action),

    closeTab: (tabId: string): Promise<void> =>
      ipcRenderer.invoke(IPC_CHANNELS.BROWSER_CLOSE_TAB, tabId),

    place: (placement: BrowserViewPlacement): void => {
      ipcRenderer.send(IPC_CHANNELS.BROWSER_PLACE, placement);
    },

    onTabs: (listener: (tabs: DesktopBrowserTab[]) => void): (() => void) => {
      const handler = (_event: IpcRendererEvent, tabs: DesktopBrowserTab[]) => {
        listener(tabs);
      };
      ipcRenderer.on(IPC_CHANNELS.BROWSER_TABS, handler);
      return () => {
        ipcRenderer.removeListener(IPC_CHANNELS.BROWSER_TABS, handler);
      };
    },

    getHostStatus: (): Promise<DesktopBrowserHostStatus> =>
      ipcRenderer.invoke(IPC_CHANNELS.BROWSER_HOST_STATUS),
  },

  updater: {
    getStatus: (): Promise<DesktopUpdateStatus> =>
      ipcRenderer.invoke(IPC_CHANNELS.UPDATER_GET_STATUS),

    onStatus: (
      listener: (status: DesktopUpdateStatus) => void,
    ): (() => void) => {
      const handler = (
        _event: IpcRendererEvent,
        status: DesktopUpdateStatus,
      ) => {
        listener(status);
      };
      ipcRenderer.on(IPC_CHANNELS.UPDATER_STATUS, handler);
      return () => {
        ipcRenderer.removeListener(IPC_CHANNELS.UPDATER_STATUS, handler);
      };
    },

    checkForUpdates: (): Promise<ManualUpdateCheckResult> =>
      ipcRenderer.invoke(IPC_CHANNELS.UPDATER_CHECK),

    downloadUpdate: (): Promise<void> =>
      ipcRenderer.invoke(IPC_CHANNELS.UPDATER_DOWNLOAD),

    installUpdate: (): Promise<void> =>
      ipcRenderer.invoke(IPC_CHANNELS.UPDATER_INSTALL),

    getPreferences: (): Promise<UpdaterPreferences> =>
      ipcRenderer.invoke(IPC_CHANNELS.UPDATER_GET_PREFERENCES),

    setAutomaticUpdates: (enabled: boolean): Promise<UpdaterPreferences> =>
      ipcRenderer.invoke(IPC_CHANNELS.UPDATER_SET_AUTOMATIC_UPDATES, enabled),
  },

  probeLocalAuth: (): Promise<LocalAuthProbeResult> =>
    ipcRenderer.invoke(IPC_CHANNELS.LOCAL_PROBE_AUTH),

  scanLocalSkillsAndMCP: (): Promise<LocalDiscoveryResult> =>
    ipcRenderer.invoke(IPC_CHANNELS.LOCAL_SCAN_SKILLS_MCP),

  desktopAuth: {
    getConnection: (): Promise<PlatformDesktopConnection> =>
      ipcRenderer.invoke(IPC_CHANNELS.AUTH_GET_CONNECTION),

    setConnection: (input: DesktopSetConnectionInput): Promise<void> =>
      ipcRenderer.invoke(IPC_CHANNELS.AUTH_SET_CONNECTION, input),

    startBrowserSignIn: (): Promise<void> =>
      ipcRenderer.invoke(IPC_CHANNELS.AUTH_START_BROWSER_SIGNIN),

    signOut: (): Promise<DesktopSignOutResult> =>
      ipcRenderer.invoke(IPC_CHANNELS.AUTH_SIGN_OUT),

    enrollRelay: (): Promise<DesktopEnrollRelayResult> =>
      ipcRenderer.invoke(IPC_CHANNELS.AUTH_ENROLL_RELAY),
    declineEnroll: (): Promise<void> =>
      ipcRenderer.invoke(IPC_CHANNELS.AUTH_DECLINE_ENROLL),
    beginInAppSignIn: (): Promise<string> =>
      ipcRenderer.invoke(IPC_CHANNELS.AUTH_BEGIN_INAPP_SIGNIN),
    completeInAppSignIn: (callbackUrl: string): Promise<{ ok: boolean; error?: string }> =>
      ipcRenderer.invoke(IPC_CHANNELS.AUTH_COMPLETE_INAPP_SIGNIN, callbackUrl),

    onAuthChanged: (
      listener: (payload: DesktopAuthChangedPayload) => void,
    ): (() => void) => {
      const handler = (
        _event: IpcRendererEvent,
        payload: DesktopAuthChangedPayload,
      ) => {
        listener(payload);
      };
      ipcRenderer.on(IPC_CHANNELS.AUTH_CHANGED, handler);
      return () => {
        ipcRenderer.removeListener(IPC_CHANNELS.AUTH_CHANGED, handler);
      };
    },
  },
};

// Context isolation is always on for the app window. If it were ever off, exposing anything would
// hand page scripts the preload's own `ipcRenderer`, so refuse instead.
if (process.contextIsolated) {
  contextBridge.exposeInMainWorld("galaxiaDesktop", Object.freeze(galaxiaDesktop));
} else {
  console.error("[galaxia] context isolation is off; the desktop bridge is not exposed");
}
