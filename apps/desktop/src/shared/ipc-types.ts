export type DesktopPlatformOS = "macos" | "windows" | "linux" | "unknown";

export interface DaemonStatus {
  running: boolean;
  connected: boolean;
  nodeId?: string;
  version?: string;
  pid?: number;
  serverWsUrl?: string;
  binaryFound?: boolean;
  error?: string;
}

export interface ServerStatus {
  running: boolean;
  url: string;
  managed: boolean;
  pid?: number;
  error?: string;
}

export interface UpdaterPreferences {
  automaticUpdates: boolean;
}

export type DesktopUpdateStatus =
  | { state: "idle" }
  | { state: "checking"; userInitiated?: boolean }
  | {
      state: "available";
      version: string;
      releaseUrl?: string;
      releaseNotes?: string;
      publishedAt?: string;
      manualOnly?: boolean;
      userInitiated?: boolean;
    }
  | {
      state: "not-available";
      currentVersion?: string;
      latestVersion?: string;
      checkedAt?: string;
      userInitiated?: boolean;
    }
  | {
      state: "downloading";
      version: string;
      percent: number;
      releaseUrl?: string;
      releaseNotes?: string;
    }
  | {
      state: "downloaded";
      version: string;
      releaseUrl?: string;
      releaseNotes?: string;
      installing?: boolean;
    }
  | {
      state: "error";
      message: string;
      version?: string;
      userInitiated?: boolean;
    };

export type ManualUpdateCheckResult =
  | {
      ok: true;
      currentVersion: string;
      latestVersion: string;
      available: boolean;
      releaseUrl?: string;
      releaseNotes?: string;
      manualOnly?: boolean;
    }
  | {
      ok: false;
      error: string;
    };

export interface DesktopRuntimeConfig {
  apiBaseUrl: string;
  wsBaseUrl: string;
  platform: DesktopPlatformOS;
  appVersion: string;
  isPackaged: boolean;
  serverManaged: boolean;
  daemonStatus: DaemonStatus;
}

export type DesktopShortcutAction =
  | "new-tab"
  | "close-tab"
  | "new-thread"
  | "settings"
  | "command-palette"
  | `switch-tab:${number}`;

export interface NotificationPayload {
  title: string;
  body: string;
}

export interface ChromeReportPayload {
  bg: string;
  isDark: boolean;
}

export interface Ton618DesktopAPI {
  runtimeConfig: DesktopRuntimeConfig;
  pickDirectory(defaultPath?: string): Promise<string | null>;
  openExternal(url: string): Promise<void>;
  notify(payload: NotificationPayload): Promise<void>;
  reportChrome(payload: ChromeReportPayload): void;
  closeWindow(): void;
  onShortcut(listener: (action: DesktopShortcutAction) => void): () => void;
  daemon: {
    getStatus(): Promise<DaemonStatus>;
    start(serverWsUrl?: string): Promise<DaemonStatus>;
    stop(): Promise<DaemonStatus>;
    onStatus(listener: (status: DaemonStatus) => void): () => void;
  };
  server: {
    getStatus(): Promise<ServerStatus>;
    restart(): Promise<void>;
  };
  updater: {
    getStatus(): Promise<DesktopUpdateStatus>;
    onStatus(listener: (status: DesktopUpdateStatus) => void): () => void;
    checkForUpdates(): Promise<ManualUpdateCheckResult>;
    downloadUpdate(): Promise<void>;
    installUpdate(): Promise<void>;
    getPreferences(): Promise<UpdaterPreferences>;
    setAutomaticUpdates(enabled: boolean): Promise<UpdaterPreferences>;
  };
}

export const IPC_CHANNELS = {
  RUNTIME_CONFIG_GET: "ton618:runtime-config:get",
  PICK_DIRECTORY: "ton618:dialog:pick-directory",
  OPEN_EXTERNAL: "ton618:shell:open-external",
  NOTIFY: "ton618:notification:show",
  REPORT_CHROME: "ton618:window:report-chrome",
  WINDOW_CLOSE: "ton618:window:close",
  SHORTCUT: "ton618:shortcut",
  DAEMON_GET_STATUS: "ton618:daemon:get-status",
  DAEMON_START: "ton618:daemon:start",
  DAEMON_STOP: "ton618:daemon:stop",
  DAEMON_STATUS: "ton618:daemon:status",
  SERVER_GET_STATUS: "ton618:server:get-status",
  SERVER_RESTART: "ton618:server:restart",
  UPDATER_GET_STATUS: "ton618:updater:get-status",
  UPDATER_STATUS: "ton618:updater:status",
  UPDATER_CHECK: "ton618:updater:check",
  UPDATER_DOWNLOAD: "ton618:updater:download",
  UPDATER_INSTALL: "ton618:updater:install",
  UPDATER_GET_PREFERENCES: "ton618:updater:get-preferences",
  UPDATER_SET_AUTOMATIC_UPDATES: "ton618:updater:set-automatic-updates",
} as const;

export function normalizePlatformOS(platform: string): DesktopPlatformOS {
  switch (platform) {
    case "darwin":
      return "macos";
    case "win32":
      return "windows";
    case "linux":
      return "linux";
    default:
      return "unknown";
  }
}

export function isDesktopShortcutAction(
  value: unknown,
): value is DesktopShortcutAction {
  if (typeof value !== "string") return false;
  if (
    value === "new-tab" ||
    value === "close-tab" ||
    value === "new-thread" ||
    value === "settings" ||
    value === "command-palette"
  ) {
    return true;
  }
  return /^switch-tab:[1-9]$/.test(value);
}
